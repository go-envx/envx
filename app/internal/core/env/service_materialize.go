package env

import (
	"errors"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// MaterializeParams selects the environment to materialize and the failure
// policy.
type MaterializeParams struct {
	// Project names the declared project; empty selects the only project.
	Project string
	// IgnoreErrors downgrades per-key failures to warnings.
	IgnoreErrors bool
	// Options are setting overrides that win over the manifest.
	Options workspace.Settings
}

// MaterializeResult is a complete environment and any downgraded failures.
type MaterializeResult struct {
	// Project is the materialized project, including when selected implicitly.
	Project string
	// EnvironmentName is the selected environment.
	EnvironmentName string
	// Environment is the complete materialized environment, including host-only
	// variables.
	Environment Environment
	// Declared lists the sorted keys in Environment that the project's namespaces
	// declare, excluding host-only variables.
	Declared []string
	// Warnings lists downgraded failures sorted by key; nil in fail-closed mode.
	Warnings []diagnostic.Finding
}

// Materialize decrypts, substitutes, and validates every winner over the
// complete effective environment, stripping $internal variables from the output.
// By default any per-key failure is fatal, so no partial environment escapes,
// and each root cause is reported once. With IgnoreErrors each failure becomes a
// warning and the key keeps its host value or is omitted. Structural failures
// are fatal in both modes.
func (s *Service) Materialize(params MaterializeParams) (MaterializeResult, error) {
	declared, err := s.declare(params.Project, params.Options)
	if err != nil {
		return MaterializeResult{}, err
	}
	resolved, err := declared.Resolve(true)
	if err != nil {
		return MaterializeResult{}, err
	}
	result := MaterializeResult{
		Project:         declared.Project(),
		EnvironmentName: declared.Environment(),
		Environment:     newEnvironment(declared.HostOnly()),
	}
	var failures []error
	for _, declaration := range declared.All() {
		text, err := resolved.Value(declaration)
		origin := declaration.Origin
		present := declaration.Present()
		if err != nil {
			if !params.IgnoreErrors {
				failures = append(failures, err)
				continue
			}
			warning := newWarning(declared, declaration, err)
			text, origin, present = declared.HostFallback(declaration)
			if present && !declaration.Internal() {
				warning.Message += "; keeping the value set in the environment"
			} else {
				warning.Message = "omitting " + warning.Message
			}
			result.Warnings = append(result.Warnings, warning)
		}
		if present && !declaration.Internal() {
			result.Environment.set(declaration.Key, text, origin)
			result.Declared = append(result.Declared, declaration.Key)
		}
	}
	if err := resolve.JoinErrors(failures); err != nil {
		return MaterializeResult{}, err
	}
	return result, nil
}

// newWarning downgrades a variable's failure to a warning that locates it.
func newWarning(
	declared *resolve.Declared, declaration *resolve.Declaration, err error,
) diagnostic.Finding {
	warning := diagnostic.Finding{
		Level:       severity.Warn,
		Project:     declared.Project(),
		Environment: declared.Environment(),
		Key:         declaration.Key,
		YAMLKey:     declaration.Location.YAMLKey,
		Source:      declaration.Location.Position(),
		Message:     err.Error(),
	}
	if failure, ok := errors.AsType[*resolve.VariableError](err); ok {
		warning.Code, warning.Message = failure.Code, failure.Summary()
	}
	return warning
}
