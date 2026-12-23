// Package cli provides CLI commands for workspace scaffolding.
package cli

import (
	"github.com/go-envx/envx/v3/app/internal/core/scaffold"
	"github.com/go-envx/envx/v3/app/internal/lib/cliflags"
)

// Flags local to scaffold commands.
var (
	// forceFlag overwrites existing files instead of stopping on conflicts.
	forceFlag = cliflags.Spec[bool]{
		Name:  "force",
		Usage: "overwrite existing files",
	}

	// targetDirFlag is the directory to scaffold into.
	targetDirFlag = cliflags.Spec[string]{
		Name:  "target-dir",
		Usage: "directory to scaffold into",
	}
)

// templateSpec describes the metadata for a single template subcommand.
type templateSpec struct {
	// Name is the template identifier and subcommand name.
	Name string
	// Short is the one-line subcommand description.
	Short string
	// Long is the detailed subcommand help text.
	Long string
}

// targetDirFlag returns a copy of targetDirFlag defaulted to the template name.
func (t templateSpec) targetDirFlag() cliflags.Spec[string] {
	spec := targetDirFlag
	spec.Default = t.Name
	return spec
}

// Factory defines the capabilities required for the scaffold commands.
type Factory interface {
	// NewScaffoldService constructs a scaffold service.
	NewScaffoldService() (*scaffold.Service, error)
}
