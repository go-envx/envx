// Package cli provides CLI commands for resolving, inspecting, comparing, and
// running project environments.
package cli

import (
	"fmt"
	"path/filepath"

	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/lib/cliflags"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
)

// Flags local to environment commands.
var (
	// revealFlag decrypts referenced secret values instead of masking them.
	revealFlag = cliflags.Spec[bool]{
		Name:  "reveal",
		Usage: "decrypt secret references instead of masking them",
	}

	// absoluteFlag renders source paths absolutely instead of relative to envx.yaml.
	absoluteFlag = cliflags.Spec[bool]{
		Name:  "absolute",
		Usage: "show absolute source paths instead of paths relative to envx.yaml",
	}

	// outputFlag selects the rendering format for tabular commands.
	outputFlag = cliflags.Spec[string]{
		Name:  "output",
		Short: "o",
		Usage: "output format: table|json",
	}

	// ignoreErrorsFlag downgrades resolution failures to warnings.
	ignoreErrorsFlag = cliflags.Spec[bool]{
		Name:  "ignore-errors",
		Usage: "warn on unresolved values and omit them instead of aborting",
	}

	// verboseFlag lists the injected variables before the child starts.
	verboseFlag = cliflags.Spec[bool]{
		Name:  "verbose",
		Usage: "list injected variables and their sources on stderr, without values",
	}
)

// Factory defines the capabilities required for the environment commands.
type Factory interface {
	// NewEnvService builds an environment Service for the workspace at configPath.
	NewEnvService(configPath string) (*env.Service, error)
}

// sourceLabel names where a value came from: "file:line" for a namespace file,
// the file alone for the local env file, or "(process)" for a process variable.
// Files are relative to workspaceDir unless absolute.
func sourceLabel(s resolve.Source, workspaceDir string, absolute bool) string {
	if s.Kind == resolve.SourceProcess {
		return "(process)"
	}
	label := s.Path
	if !absolute {
		label = filepath.ToSlash(filex.RelativeTo(workspaceDir, s.Path))
	}
	if s.Line > 0 {
		label = fmt.Sprintf("%s:%d", label, s.Line)
	}
	return label
}
