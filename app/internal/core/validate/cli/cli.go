// Package cli implements "envx validate", the workspace-wide gate that resolves
// every project against every declared environment and checks the secrets store.
// It selects which checks run, delegates the diagnosis to
// internal/core/validate, renders the findings, and returns a non-zero exit
// when the graded report fails.
package cli

import (
	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/validate"
	"github.com/go-envx/envx/v3/app/internal/lib/cliflags"
	"github.com/spf13/cobra"
)

// Flags local to the validate command.
var (
	// strictFlag fails validation on warnings as well as errors.
	strictFlag = cliflags.Spec[bool]{
		Name:  "strict",
		Usage: "fail on warnings as well as errors",
	}

	// outputFlag selects the rendering format.
	outputFlag = cliflags.Spec[string]{
		Name:  "output",
		Short: "o",
		Usage: "output format: table|json",
	}
)

// selectionFlag describes the flag that selects check. Its name is the check
// code in kebab case (SECRET_IS_NOT_ENCRYPTED -> "secret-is-not-encrypted"),
// the twin of its camelCase envx.yaml severity key
// (validate.secretIsNotEncrypted); both derive from the code so they cannot drift.
func selectionFlag(check validate.Check) cliflags.Spec[bool] {
	return cliflags.Spec[bool]{
		Name:  diagnostic.FlagName(check.Code),
		Usage: "run only this check: " + check.Summary + " [" + string(check.Group) + "]",
	}
}

// bindSelectionFlags registers one boolean selection flag per check.
func bindSelectionFlags(cmd *cobra.Command) {
	for _, check := range validate.Checks() {
		selectionFlag(check).Bind(cmd)
	}
}

// selectedChecks returns the codes whose selection flags were set, in catalog
// order. An empty slice indicates that no checks were explicitly selected.
func selectedChecks(cmd *cobra.Command) []diagnostic.Code {
	var selected []diagnostic.Code
	for _, check := range validate.Checks() {
		if selectionFlag(check).Value(cmd) {
			selected = append(selected, check.Code)
		}
	}
	return selected
}

// Factory defines the capabilities required for the validate command.
type Factory interface {
	// NewValidateService creates a validate service for the given configuration path.
	NewValidateService(configPath string) (*validate.Service, error)
}
