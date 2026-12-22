package env

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/namespace"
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

// failure is one key's materialization failure.
type failure struct {
	// err is the underlying failure, which never contains a value.
	err error
	// code classifies the failure; empty when no diagnostic code applies.
	code diagnostic.Code
}

// Materialize decrypts, substitutes, and validates every winner over the
// complete effective environment, stripping $internal variables from the output.
// By default any per-key failure is fatal, so no partial environment escapes.
// With IgnoreErrors each failure becomes a warning and the key keeps its host
// value or is omitted. Structural failures are fatal in both modes.
func (s *Service) Materialize(params MaterializeParams) (MaterializeResult, error) {
	op, err := s.begin(params.Project, params.Options)
	if err != nil {
		return MaterializeResult{}, err
	}
	merged, err := s.load(op, true)
	if err != nil {
		return MaterializeResult{}, err
	}
	if err := merged.checkConflicts(op); err != nil {
		return MaterializeResult{}, err
	}
	resolver, err := s.newValueResolver(ResolverParams{
		Reveal: true,
	})
	if err != nil {
		return MaterializeResult{}, err
	}

	result := MaterializeResult{Project: op.project, EnvironmentName: op.environment}
	if params.IgnoreErrors {
		result.Environment, result.Warnings = s.materializeTolerant(merged, resolver, op)
	} else {
		result.Environment, err = s.materializeStrict(merged, resolver, op)
		if err != nil {
			return MaterializeResult{}, err
		}
	}
	for key := range merged.specs {
		outKey := affixKey(key, op.settings.prefix, op.settings.suffix)
		if _, ok := result.Environment.Get(outKey); ok {
			result.Declared = append(result.Declared, outKey)
		}
	}
	slices.Sort(result.Declared)
	return result, nil
}

// materializeStrict materializes, substitutes, and validates every winner,
// failing on any resolution, substitution, or schema validation failure.
func (s *Service) materializeStrict(
	merged *mergedEnv, resolver ValueResolver, op operation,
) (Environment, error) {
	leaves, failures := s.materializeLeaves(merged, resolver, op)
	if len(failures) > 0 {
		errs := make([]error, 0, len(failures))
		for _, key := range slices.Sorted(maps.Keys(failures)) {
			outKey := affixKey(key, op.settings.prefix, op.settings.suffix)
			errs = append(errs, fmt.Errorf("resolving %s: %w", outKey, failures[key].err))
		}
		return Environment{}, errors.Join(errs...)
	}

	symbols := s.leafSymbols(leaves, merged)
	symbols.validate = merged.validator(op)
	engine := newSubstituter(op, symbols)
	out := make(map[string]string, len(leaves)+len(merged.hostOnly))
	origins := make(map[string]Origin, len(leaves)+len(merged.hostOnly))

	var validationErrs []error
	for _, key := range slices.Sorted(maps.Keys(leaves)) {
		composed, err := engine.resolveLeaf(key)
		if err != nil {
			if ve, ok := errors.AsType[*validationError](err); ok {
				if ve.key == key {
					validationErrs = append(validationErrs, ve)
				}
				continue
			}
			return Environment{}, err
		}
		spec := merged.specs[key]
		if spec.Schema.Internal {
			continue
		}
		outKey := affixKey(key, op.settings.prefix, op.settings.suffix)
		out[outKey] = composed.rendered
		origins[outKey] = merged.origins[key]
	}
	if len(validationErrs) > 0 {
		return Environment{}, errors.Join(validationErrs...)
	}

	maps.Copy(out, merged.hostOnly)
	maps.Copy(origins, merged.hostOnlyOrigins)
	return Environment{values: out, origins: origins}, nil
}

// materializeTolerant materializes, substitutes, and validates every winner,
// downgrading each failure to a warning. A failed non-internal key keeps its
// host value, with the host as its winning source, when one exists and is
// otherwise omitted.
func (s *Service) materializeTolerant(
	merged *mergedEnv, resolver ValueResolver, op operation,
) (Environment, []diagnostic.Finding) {
	leaves, failures := s.materializeLeaves(merged, resolver, op)
	symbols := s.leafSymbols(leaves, merged)
	symbols.validate = merged.validator(op)
	engine := newSubstituter(op, symbols)
	out := make(map[string]string, len(leaves)+len(merged.hostOnly))
	origins := make(map[string]Origin, len(leaves)+len(merged.hostOnly))

	for _, key := range slices.Sorted(maps.Keys(leaves)) {
		composed, err := engine.resolveLeaf(key)
		if err != nil {
			if ve, ok := errors.AsType[*validationError](err); ok {
				if ve.key == key {
					failures[key] = failure{
						err:  fmt.Errorf("%w: %s", ErrValidationFailed, ve.msg),
						code: ve.code,
					}
				} else {
					failures[key] = failure{
						err: fmt.Errorf(
							"depends on invalid variable %s: %w: %s",
							ve.outKey, ErrValidationFailed, ve.msg,
						),
						code: ve.code,
					}
				}
				continue
			}
			failures[key] = failure{err: err, code: substitutionCode(err)}
			continue
		}
		spec := merged.specs[key]
		if spec.Schema.Internal {
			continue
		}
		outKey := affixKey(key, op.settings.prefix, op.settings.suffix)
		out[outKey] = composed.rendered
		origins[outKey] = merged.origins[key]
	}

	var warnings []diagnostic.Finding
	for _, key := range slices.Sorted(maps.Keys(failures)) {
		f := failures[key]
		spec := merged.specs[key]
		outKey := affixKey(key, op.settings.prefix, op.settings.suffix)
		warning := diagnostic.Finding{
			Code:        f.code,
			Level:       severity.Warn,
			Project:     op.project,
			Environment: op.environment,
			Key:         outKey,
			Message:     fmt.Sprintf("omitting %s: %v", outKey, f.err),
		}
		if !spec.Schema.Internal {
			if hostVar, ok := op.host[outKey]; ok {
				out[outKey] = hostVar.Value
				origins[outKey] = s.hostFallback(merged.origins[key], outKey, hostVar.File)
				warning.Message = fmt.Sprintf(
					"%s: %v; keeping the value set in the environment", outKey, f.err,
				)
			}
		}
		warnings = append(warnings, warning)
	}

	maps.Copy(out, merged.hostOnly)
	maps.Copy(origins, merged.hostOnlyOrigins)
	return Environment{values: out, origins: origins}, warnings
}

// hostFallback promotes the shadowed host source of key to winner, shadowing
// the namespace winner in its place. file is the local env file that supplied
// the host value, or empty for a process variable.
func (s *Service) hostFallback(prev Origin, key, file string) Origin {
	if prev.Winner.IsHost() {
		return prev
	}
	shadowed := make([]Source, 0, len(prev.Shadowed)+1)
	for _, source := range prev.Shadowed {
		if !source.IsHost() {
			shadowed = append(shadowed, source)
		}
	}
	shadowed = append(shadowed, prev.Winner)
	return Origin{Winner: newHostSource(key, file), Shadowed: shadowed}
}

// materializeLeaves resolves every present winner and records missing required
// variables, capturing per-key failures instead of aborting. Shadowed values
// never reach the resolver.
func (s *Service) materializeLeaves(
	merged *mergedEnv, resolver ValueResolver, op operation,
) (leaves map[string]namespace.Leaf, failures map[string]failure) {
	leaves = make(map[string]namespace.Leaf, len(merged.values))
	failures = make(map[string]failure)
	for key := range merged.specs {
		if !merged.present[key] {
			if merged.specs[key].Schema.Required {
				failures[key] = failure{
					err: fmt.Errorf(
						"%w: required variable is unset or blank",
						ErrValidationFailed,
					),
					code: diagnostic.MissingRequiredVariable,
				}
			}
			continue
		}
		leaf := merged.values[key]
		resolved, err := resolveLeaf(leaf, resolver, op.environment)
		if err != nil {
			failures[key] = failure{
				err:  err,
				code: diagnostic.SecretReferenceIsUnresolved,
			}
			continue
		}
		leaves[key] = resolved
	}
	return leaves, failures
}

// leafSymbols is a symbol table over already resolved leaves.
func (s *Service) leafSymbols(
	leaves map[string]namespace.Leaf, merged *mergedEnv,
) symbolTable {
	return symbolTable{
		declared: func(name string) bool { _, ok := leaves[name]; return ok },
		known:    func(name string) bool { _, ok := merged.specs[name]; return ok },
		opaque:   merged.opaque,
		leaf: func(name string) (namespace.Leaf, string, error) {
			return leaves[name], merged.origins[name].Winner.Key, nil
		},
	}
}
