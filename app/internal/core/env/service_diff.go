package env

import (
	"maps"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
)

// DiffParams selects two environments of one project to compare.
type DiffParams struct {
	// Project names the declared project; empty selects the only project.
	Project string
	// EnvironmentA is the "before" environment; empty uses the default.
	EnvironmentA string
	// EnvironmentB is the "after" environment; empty uses the default.
	EnvironmentB string
	// Options are setting overrides that win over the manifest; their
	// environment is the default for an empty side.
	Options workspace.Settings
}

// Change is one differing key and the declared literal of each side.
type Change struct {
	// Key is the variable name.
	Key string
	// Before is the value in EnvironmentA; empty for an addition.
	Before string
	// After is the value in EnvironmentB; empty for a removal.
	After string
}

// DiffResult is the comparison of two environments, each list sorted by key.
type DiffResult struct {
	// Added lists keys present only in EnvironmentB.
	Added []Change
	// Removed lists keys present only in EnvironmentA.
	Removed []Change
	// Changed lists keys present in both with differing values.
	Changed []Change
}

// Diff compares the declared literals of two environments over one read of the
// included namespaces without resolving secrets. Host values are ignored: one
// would win on both sides, so it could only hide a difference.
func (s *Service) Diff(params DiffParams) (DiffResult, error) {
	definitions, err := s.pipeline.Open(resolve.OpenParams{
		Project: params.Project, Overrides: params.Options,
	})
	if err != nil {
		return DiffResult{}, err
	}
	before, err := s.diffSide(definitions, params.EnvironmentA)
	if err != nil {
		return DiffResult{}, err
	}
	after, err := s.diffSide(definitions, params.EnvironmentB)
	if err != nil {
		return DiffResult{}, err
	}

	keys := make(map[string]struct{}, len(before)+len(after))
	for key := range before {
		keys[key] = struct{}{}
	}
	for key := range after {
		keys[key] = struct{}{}
	}
	var result DiffResult
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		a, inBefore := before[key]
		b, inAfter := after[key]
		switch {
		case inBefore && inAfter && a == b:
			continue
		case inBefore && inAfter:
			result.Changed = append(result.Changed, Change{Key: key, Before: a, After: b})
		case inBefore:
			result.Removed = append(result.Removed, Change{Key: key, Before: a})
		default:
			result.Added = append(result.Added, Change{Key: key, After: b})
		}
	}
	return result, nil
}

// diffSide returns the literal declared for each present key in environment;
// empty uses the default.
func (s *Service) diffSide(
	definitions *resolve.Definitions, environment string,
) (map[string]string, error) {
	declared, err := definitions.Declare(resolve.DeclareParams{
		Environment: environment, IgnoreHostOverrides: true,
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	for _, declaration := range declared.All() {
		if declaration.Present() {
			out[declaration.Key] = declaration.Literal()
		}
	}
	return out, nil
}
