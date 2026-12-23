package pack

import (
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
)

// maxFilenameLen is the per-component filename limit on ext4, APFS, NTFS, and
// most other filesystems; pack errors rather than produce a longer name.
const maxFilenameLen = 255

// stemPrefix starts every namespace filename, so none can be the manifest, the
// secrets store, or a name that Windows reserves, such as "aux.yaml".
const stemPrefix = "envx-"

// namespaceFile is one selected project's generated namespace.
type namespaceFile struct {
	// project is the manifest project name.
	project string
	// stem is the bundle filename without its extension, which is also the
	// project's include in the bundle manifest.
	stem string
	// references lists the secret references in the values the project's
	// variables can resolve to in the selected environments.
	references []string
	// data is the encoded namespace.
	data []byte
}

// name returns the bundle-relative filename.
func (f namespaceFile) name() string {
	return f.stem + ".yaml"
}

// planNamespaces generates one namespace file per project.
func (s *Service) planNamespaces(
	projects []project, environments []string,
) ([]namespaceFile, error) {
	stems, err := assignStems(projects)
	if err != nil {
		return nil, err
	}
	files := make([]namespaceFile, 0, len(projects))
	for _, p := range projects {
		// Definitions are checked against every declared environment, not only the
		// selected ones.
		definitions, err := s.pipeline.Open(resolve.OpenParams{Project: p.name})
		if err != nil {
			return nil, fmt.Errorf("packing project %q: %w", p.name, err)
		}
		specs := definitions.Specs()
		for key := range specs {
			specs[key] = specs[key].Select(environments)
		}
		data, err := namespace.Encode(specs)
		if err != nil {
			return nil, fmt.Errorf("packing project %q: %w", p.name, err)
		}
		files = append(files, namespaceFile{
			project: p.name, stem: stems[p.name],
			references: definitions.SecretReferences(specs), data: data,
		})
	}
	return files, nil
}

// assignStems maps each project to a unique, filesystem-safe filename stem,
// suffixing "-2", "-3", … in order. Stems differ by more than case, so they stay
// distinct on case-insensitive filesystems.
func assignStems(projects []project) (map[string]string, error) {
	used := make(map[string]bool, len(projects))
	stems := make(map[string]string, len(projects))
	for _, p := range projects {
		base := stemPrefix + sanitizeName(p.name)
		candidate := base
		for n := 2; used[strings.ToLower(candidate)]; n++ {
			candidate = fmt.Sprintf("%s-%d", base, n)
		}
		if len(candidate+".yaml") > maxFilenameLen {
			return nil, fmt.Errorf(
				"cannot pack project %q: its bundle filename exceeds the"+
					" %d-character filename limit",
				p.name, maxFilenameLen,
			)
		}
		used[strings.ToLower(candidate)] = true
		stems[p.name] = candidate
	}
	return stems, nil
}

// sanitizeName keeps [A-Za-z0-9-] and collapses every other run of characters,
// including "_", "." and "/", into one "_", so a project cannot escape the
// bundle root. A name that sanitizes to empty becomes "project".
func sanitizeName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	prevUnderscore := false
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-':
			b.WriteRune(r)
			prevUnderscore = false
		case !prevUnderscore:
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	if b.Len() == 0 {
		return "project"
	}
	return b.String()
}
