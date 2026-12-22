package pack

import (
	"bytes"
	"fmt"
	"maps"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
)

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

// references returns the distinct secret references among the values the
// bundled variables can resolve to, in file and key order. Values that are not
// references, including malformed ones the resolver would reject, are ignored.
func references(files []namespaceFile) []secrets.Reference {
	seen := make(map[secrets.Reference]struct{})
	var refs []secrets.Reference
	for _, file := range files {
		for _, key := range slices.Sorted(maps.Keys(file.specs)) {
			for _, leaf := range file.specs[key].Leaves() {
				for _, item := range leaf.Items {
					ref, err := secrets.ParseReference(item, "")
					if err != nil {
						continue
					}
					if _, dup := seen[ref]; !dup {
						seen[ref] = struct{}{}
						refs = append(refs, ref)
					}
				}
			}
		}
	}
	return refs
}
