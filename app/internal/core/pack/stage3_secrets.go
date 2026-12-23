package pack

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
)

// storeExists reports whether the workspace has a secrets store at path, which is
// empty when none is configured. Only a missing file counts as no store. One that
// cannot be inspected or is not a regular file is an error, so a bundle never
// silently ships without the secrets it references.
func storeExists(path string) (bool, error) {
	if path == "" {
		return false, nil
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("inspecting secrets store %s: %w", path, err)
	case !info.Mode().IsRegular():
		return false, fmt.Errorf("%w: %s", ErrStoreNotFile, path)
	}
	return true, nil
}

// exportSecrets returns the run-only store holding every value the bundled
// namespaces reference, or nil when none is stored. A reference the store does
// not hold is skipped so it surfaces at run time, as it would unpacked.
func (s *Service) exportSecrets(files []namespaceFile) ([]byte, error) {
	snapshots := make(map[string]secrets.Snapshot)
	positions := make(map[string]int)
	var groups []secrets.Group
	for _, ref := range references(files) {
		snapshot, read := snapshots[ref.Group]
		if !read {
			var err error
			if snapshot, err = s.deps.Secrets.Read(ref.Group); err != nil {
				return nil, fmt.Errorf(
					"reading secrets group %q from %s: %w",
					ref.Group, s.ws.Secrets.SecretsPath, err,
				)
			}
			snapshots[ref.Group] = snapshot
		}
		stored, found := snapshot.Group.Values[ref.Key]
		if !found {
			continue
		}
		i, grouped := positions[ref.Group]
		if !grouped {
			i = len(groups)
			positions[ref.Group] = i
			groups = append(groups, secrets.Group{
				Name:   snapshot.Group.Name,
				Values: make(map[string]string),
			})
		}
		groups[i].Values[ref.Key] = stored
	}
	if len(groups) == 0 {
		return nil, nil
	}

	var out bytes.Buffer
	if err := s.deps.Secrets.Export(&out, groups); err != nil {
		return nil, fmt.Errorf("exporting bundled secrets: %w", err)
	}
	return out.Bytes(), nil
}

// references returns the distinct store references in files, in order. Malformed
// references, which the resolver would reject, and those to external providers
// are ignored.
func references(files []namespaceFile) []secrets.Reference {
	seen := make(map[secrets.Reference]struct{})
	var refs []secrets.Reference
	for _, file := range files {
		for _, raw := range file.references {
			ref, err := secrets.ParseReference(raw, "")
			if err != nil {
				continue
			}
			if _, dup := seen[ref]; !dup {
				seen[ref] = struct{}{}
				refs = append(refs, ref)
			}
		}
	}
	return refs
}
