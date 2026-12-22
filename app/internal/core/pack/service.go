package pack

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

const (
	// bundleManifestName is the default manifest filename written to a bundle.
	bundleManifestName = "envx.yaml"
	// bundleSecretsName is the default secrets store filename written to a bundle.
	bundleSecretsName = "envx.secrets.yaml" //nolint:gosec // filename, not a secret
)

// Service generates environment-scoped bundles of a workspace and publishes
// them for deployment.
type Service struct {
	// ws is the source workspace, which is never modified.
	ws workspace.Workspace
	// projects lists the declared projects sorted by name.
	projects []project
	// rejectConflicts fails a project whose includes declare the same key.
	rejectConflicts bool
	// protected are workspace files and include directories, whether selected
	// or not, that no destination may be or contain.
	protected []string
	// deps holds the adapters.
	deps Dependencies
}

// project is one declared project and its name.
type project struct {
	workspace.Project
	// name is the manifest project name.
	name string
}

// New validates the workspace configuration without performing I/O. The caller
// must not modify ws's maps or slices afterwards.
func New(ws workspace.Workspace, deps Dependencies) (*Service, error) {
	if deps.Namespaces == nil {
		return nil, errors.New("namespace reader is required")
	}
	if deps.EncodeManifest == nil {
		return nil, errors.New("manifest encoder is required")
	}
	if deps.Secrets == nil {
		return nil, errors.New("secrets store is required")
	}
	conflictLevel, err := diagnostic.ResolveLevel(
		ws.ValidateSeverities, diagnostic.NamespaceKeyConflict,
	)
	if err != nil {
		return nil, err
	}
	protected := []string{ws.Path}
	localPaths := []string{ws.Secrets.SecretsPath, ws.LocalEnvPath, ws.LocalKeysPath}
	for _, path := range localPaths {
		if path != "" {
			protected = append(protected, path)
		}
	}
	projects := make([]project, 0, len(ws.Projects))
	for name, p := range ws.Projects {
		if len(p.IncludePaths) != len(p.Includes) {
			return nil, fmt.Errorf("project %q has unresolved include paths", name)
		}
		for _, path := range p.IncludePaths {
			protected = append(protected, filepath.Dir(path))
		}
		projects = append(projects, project{Project: p, name: name})
	}
	slices.SortFunc(projects, func(a, b project) int {
		return cmp.Compare(a.name, b.name)
	})
	return &Service{
		ws:              ws,
		projects:        projects,
		rejectConflicts: conflictLevel == severity.Error,
		protected:       protected,
		deps:            deps,
	}, nil
}

// exists reports whether path names an existing regular file.
func exists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
