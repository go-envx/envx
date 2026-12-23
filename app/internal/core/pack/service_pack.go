package pack

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/resolve"
)

// PackParams are the caller's selections and destination.
type PackParams struct {
	// Projects selects the projects to bundle; empty selects every project.
	Projects []string
	// Environments selects the environments to bundle; empty selects every
	// declared environment.
	Environments []string
	// OutDir is the destination directory.
	OutDir string
	// Force replaces an existing non-empty destination.
	Force bool
}

// PackResult reports what a completed pack published.
type PackResult struct {
	// OutDir is the absolute destination.
	OutDir string
	// ManifestFile is the bundle-relative manifest filename.
	ManifestFile string
	// Files are the bundle-relative paths written, sorted.
	Files []string
	// Projects are the bundled projects, sorted by name.
	Projects []string
	// Environments are the bundled environments, in declared order.
	Environments []string
}

// Pack plans, stages, and publishes a bundle into params.OutDir. A non-empty
// destination is refused unless params.Force is set; a destination that is or
// contains a source is always refused. Nothing is published unless every read
// and write succeeds, and a replaced destination survives a failed swap.
func (s *Service) Pack(params PackParams) (PackResult, error) {
	if strings.TrimSpace(params.OutDir) == "" {
		return PackResult{}, ErrOutputRequired
	}
	outDir, err := filepath.Abs(params.OutDir)
	if err != nil {
		return PackResult{}, fmt.Errorf(
			"resolving output directory %q: %w", params.OutDir, err,
		)
	}
	if !params.Force {
		if err := ensureOutDirEmpty(outDir); err != nil {
			return PackResult{}, err
		}
	}

	if len(s.ws.Environments) == 0 {
		return PackResult{}, ErrNoEnvironments
	}
	environments, err := selectDeclared(
		s.ws.Environments, params.Environments,
		func(name string) string { return name }, ErrEnvironmentNotDeclared,
	)
	if err != nil {
		return PackResult{}, err
	}
	projects, err := selectDeclared(
		s.projects, params.Projects,
		func(p project) string { return p.name }, ErrProjectNotDeclared,
	)
	if err != nil {
		return PackResult{}, err
	}
	if err := s.ensureOutsideSources(outDir); err != nil {
		return PackResult{}, err
	}

	var b bundle
	if b.namespaces, err = s.planNamespaces(projects, environments); err != nil {
		return PackResult{}, err
	}
	hasStore, err := storeExists(s.ws.Secrets.SecretsPath)
	if err != nil {
		return PackResult{}, err
	}
	if hasStore {
		if b.store, err = s.exportSecrets(b.namespaces); err != nil {
			return PackResult{}, err
		}
	}
	ws := s.planWorkspace(b.namespaces, environments, b.store != nil)
	if err := resolve.ValidateSettings(ws); err != nil {
		return PackResult{}, err
	}
	if b.manifest, err = s.deps.EncodeManifest(ws); err != nil {
		return PackResult{}, err
	}

	if err := publish(outDir, b, params.Force); err != nil {
		return PackResult{}, err
	}

	names := make([]string, len(projects))
	for i, p := range projects {
		names[i] = p.name
	}
	return PackResult{
		OutDir:       outDir,
		ManifestFile: bundleManifestName,
		Files:        b.files(),
		Projects:     names,
		Environments: environments,
	}, nil
}
