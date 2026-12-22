package pack

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
)

// maxFilenameLen is the per-component filename limit on ext4, APFS, NTFS, and
// most other filesystems; pack errors rather than produce a longer name.
const maxFilenameLen = 255

// namespaceFile is one selected project's generated namespace.
type namespaceFile struct {
	// project is the manifest project name.
	project string
	// stem is the bundle filename without its extension, which is also the
	// project's include in the bundle manifest.
	stem string
	// specs are the project's variables reduced to the selected environments.
	specs map[string]namespace.Spec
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
		specs, err := s.mergeIncludes(p)
		if err != nil {
			return nil, fmt.Errorf("packing project %q: %w", p.name, err)
		}
		for key := range specs {
			specs[key] = specs[key].Select(environments)
		}
		data, err := namespace.Encode(specs)
		if err != nil {
			return nil, fmt.Errorf("packing project %q: %w", p.name, err)
		}
		files = append(files, namespaceFile{
			project: p.name, stem: stems[p.name], specs: specs, data: data,
		})
	}
	return files, nil
}

// mergeIncludes parses p's namespaces against every declared environment and
// merges them in include order, a later definition replacing an earlier one as a
// whole. Every key conflict is reported together when conflicts are errors.
func (s *Service) mergeIncludes(p project) (map[string]namespace.Spec, error) {
	merged := make(map[string]namespace.Spec)
	declaredIn := make(map[string]string)
	var conflicts []error
	for _, path := range p.IncludePaths {
		file, err := s.deps.Namespaces.Load(path)
		if err != nil {
			return nil, err
		}
		specs, err := namespace.Parse(file.Data, file.SourcePath, s.ws.Environments)
		if err != nil {
			return nil, err
		}
		for _, key := range slices.Sorted(maps.Keys(specs)) {
			if first, dup := declaredIn[key]; dup {
				conflicts = append(conflicts, fmt.Errorf(
					"%w: %s: variable declared in multiple namespaces (%s and %s)",
					env.ErrNamespaceKeyConflict, key, first, file.SourcePath,
				))
			} else {
				declaredIn[key] = file.SourcePath
			}
			merged[key] = specs[key]
		}
	}
	if s.rejectConflicts && len(conflicts) > 0 {
		return nil, errors.Join(conflicts...)
	}
	return merged, nil
}

// planWorkspace returns the source workspace reduced to the bundled projects
// and environments, with each project including only its generated namespace.
// hasStore reports whether the bundle holds a secrets store, which never carries
// public keys, so the check for them is turned off.
func (s *Service) planWorkspace(
	files []namespaceFile, environments []string, hasStore bool,
) *workspace.Workspace {
	ws := s.ws
	ws.Environments = environments
	ws.Settings = selectSettings(ws.Settings, environments)
	if hasStore {
		severities := map[string]string{}
		maps.Copy(severities, ws.ValidateSeverities)
		severities[diagnostic.ConfigKey(diagnostic.PublicKeyIsMissing)] = "off"
		ws.ValidateSeverities = severities
	}
	ws.Projects = make(map[string]workspace.Project, len(files))
	for _, file := range files {
		p := s.ws.Projects[file.project]
		p.Includes, p.IncludePaths = []string{file.stem}, nil
		p.Settings = selectSettings(p.Settings, environments)
		ws.Projects[file.project] = p
	}
	if bitwarden := ws.Secrets.Providers.Bitwarden; bitwarden != nil {
		selected := *bitwarden
		selected.Projects = selectKeys(selected.Projects, environments)
		ws.Secrets.Providers.Bitwarden = &selected
	}
	if passwordstate := ws.Secrets.Providers.Passwordstate; passwordstate != nil {
		selected := *passwordstate
		selected.ListIDs = selectKeys(selected.ListIDs, environments)
		ws.Secrets.Providers.Passwordstate = &selected
	}
	return &ws
}

// selectSettings drops a default environment the bundle does not hold, so the
// default falls back to a bundled one.
func selectSettings(
	settings workspace.Settings, environments []string,
) workspace.Settings {
	if settings.Env != nil && !slices.Contains(environments, *settings.Env) {
		settings.Env = nil
	}
	return settings
}

// selectKeys returns the entries of byEnv for environments.
func selectKeys[V any](byEnv map[string]V, environments []string) map[string]V {
	selected := make(map[string]V, len(environments))
	for _, environment := range environments {
		if value, ok := byEnv[environment]; ok {
			selected[environment] = value
		}
	}
	return selected
}

// assignStems maps each project to a unique, filesystem-safe filename stem that
// cannot name the manifest, suffixing "-2", "-3", … in order. Stems differ by
// more than case, so they stay distinct on case-insensitive filesystems.
func assignStems(projects []project) (map[string]string, error) {
	used := map[string]bool{strings.TrimSuffix(bundleManifestName, ".yaml"): true}
	stems := make(map[string]string, len(projects))
	for _, p := range projects {
		base := sanitizeName(p.name)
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
