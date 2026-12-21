package scaffold

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/atomicfile"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
	"github.com/go-envx/envx/v3/app/internal/lib/git"
)

// Built-in template names, each matching a subdirectory of templates/.
const (
	// QuickStartTemplate is the multi-project starter template.
	QuickStartTemplate = "quick-start"
	// MinimalTemplate is the single-project starter template.
	MinimalTemplate = "minimal"
)

// embedded holds the built-in workspace templates under templates/, each laid
// out as a subdirectory matching its on-disk structure.
//
//go:embed all:templates
var embedded embed.FS

// CreateParams defines input parameters for scaffolding a workspace template.
type CreateParams struct {
	// Template is the name of the template to extract.
	Template string
	// TargetDir is the destination directory for the scaffolded files.
	TargetDir string
	// Force overwrites existing destination files when true.
	Force bool
}

// CreateResult represents the outcome of scaffolding a workspace template.
type CreateResult struct {
	// Written lists the destination paths of all files created.
	Written []string
}

// Service extracts workspace templates into a target directory. The zero value
// uses the embedded templates.
type Service struct {
	// Templates replaces the embedded templates; each top-level directory is
	// one template.
	Templates fs.FS
}

// Create scaffolds a template into the target directory with conflict checks.
func (s Service) Create(params CreateParams) (CreateResult, error) {
	root, rels, err := s.template(params.Template)
	if err != nil {
		return CreateResult{}, err
	}

	dests := make([]string, len(rels))
	for i, rel := range rels {
		dest, err := destination(params.TargetDir, rel)
		if err != nil {
			return CreateResult{}, err
		}
		dests[i] = dest
	}

	if !params.Force {
		if err := checkConflicts(dests); err != nil {
			return CreateResult{}, err
		}
	}

	for i, rel := range rels {
		data, err := fs.ReadFile(root, rel)
		if err != nil {
			return CreateResult{}, fmt.Errorf("reading template file %q: %w", rel, err)
		}
		if err := os.MkdirAll(filepath.Dir(dests[i]), 0o750); err != nil {
			return CreateResult{}, fmt.Errorf(
				"creating directory for %s: %w",
				dests[i],
				err,
			)
		}
		if err := atomicfile.Write(dests[i], data); err != nil {
			return CreateResult{}, err
		}
	}

	// The default local env file lets git decide whether the rule is needed.
	local := filepath.Join(params.TargetDir, "envx.local.env")
	if err := git.EnsureIgnoredRule(local, workspace.LocalFilePattern); err != nil {
		return CreateResult{}, err
	}

	return CreateResult{Written: dests}, nil
}

// template returns the named template's filesystem and its sorted file paths.
func (s Service) template(name string) (fs.FS, []string, error) {
	source := s.Templates
	if source == nil {
		sub, err := fs.Sub(embedded, "templates")
		if err != nil {
			return nil, nil, fmt.Errorf("opening embedded templates: %w", err)
		}
		source = sub
	}

	if name == "." || strings.Contains(name, "/") || !fs.ValidPath(name) {
		return nil, nil, fmt.Errorf("%w: %q", ErrTemplateNotFound, name)
	}
	root, err := fs.Sub(source, name)
	if err != nil {
		return nil, nil, fmt.Errorf(
			"%w: locating template %q: %w",
			ErrTemplateNotFound,
			name,
			err,
		)
	}

	rels, err := filex.CollectFiles(root)
	if err != nil {
		return nil, nil, fmt.Errorf(
			"%w: reading template %q: %w",
			ErrTemplateNotFound,
			name,
			err,
		)
	}
	if len(rels) == 0 {
		return nil, nil, fmt.Errorf(
			"%w: template %q has no files",
			ErrTemplateNotFound,
			name,
		)
	}
	return root, rels, nil
}

// destination maps a slash-separated template path into targetDir, rejecting
// paths that would land outside it.
func destination(targetDir, rel string) (string, error) {
	local := filepath.FromSlash(rel)
	if !filepath.IsLocal(local) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, rel)
	}
	return filepath.Join(targetDir, local), nil
}

// checkConflicts returns an error listing every path in dests that already
// exists.
func checkConflicts(dests []string) error {
	var conflicts []string
	for _, dest := range dests {
		switch _, err := os.Stat(dest); {
		case err == nil:
			conflicts = append(conflicts, dest)
		case !os.IsNotExist(err):
			return fmt.Errorf("checking %s: %w", dest, err)
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf(
			"%w: refusing to overwrite %d existing file(s):\n  %s",
			ErrConflict,
			len(conflicts),
			strings.Join(conflicts, "\n  "),
		)
	}
	return nil
}
