package pack

import (
	"maps"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
)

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
