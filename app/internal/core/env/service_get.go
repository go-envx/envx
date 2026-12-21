package env

import (
	"fmt"
	"strings"

	"github.com/go-envx/envx/v2/app/internal/core/env/namespace"
	"github.com/go-envx/envx/v2/app/internal/core/workspace"
)

// GetParams selects one key and the reveal policy.
type GetParams struct {
	// Project names the declared project; empty selects the only project.
	Project string
	// Key is the case-insensitive variable name.
	Key string
	// Reveal decrypts secrets and substitutes references.
	Reveal bool
	// Options are setting overrides that win over the manifest.
	Options workspace.Settings
}

// GetResult is one resolved value and its provenance.
type GetResult struct {
	// Key is the canonical variable name.
	Key string
	// Value is the rendered value under the reveal policy.
	Value string
	// Origin records the winning and shadowed sources.
	Origin Origin
}

// Get resolves one key. Masked, the leaf is resolved without substitution so
// references are canonicalized but templates stay as declared. Revealed, only
// the key's transitive dependencies are resolved and validated against the
// variable's schema, so failures behind unrelated keys never block the read.
// Errors never contain the value.
func (s *Service) Get(params GetParams) (GetResult, error) {
	op, err := s.begin(params.Project, params.Options)
	if err != nil {
		return GetResult{}, err
	}
	merged, err := s.load(op, false)
	if err != nil {
		return GetResult{}, err
	}
	if err := merged.checkConflicts(op); err != nil {
		return GetResult{}, err
	}

	canonical, ok := merged.findByOutputKey(params.Key, op)
	if !ok {
		return GetResult{}, fmt.Errorf("%w: %q", ErrKeyNotFound, strings.ToUpper(params.Key))
	}
	spec := merged.specs[canonical]
	outKey := affixKey(canonical, op.settings.prefix, op.settings.suffix)
	if !merged.present[canonical] {
		if spec.Schema.Required {
			return GetResult{}, fmt.Errorf(
				"validating %s: %w: required variable is unset or blank",
				outKey, ErrValidationFailed,
			)
		}
		return GetResult{}, fmt.Errorf("%w: %q", ErrKeyNotFound, outKey)
	}

	leaf := merged.values[canonical]
	origin := merged.origins[canonical]

	resolver, err := s.newValueResolver(ResolverParams{
		Reveal: params.Reveal,
	})
	if err != nil {
		return GetResult{}, err
	}

	var rendered string
	if params.Reveal {
		var composed composedLeaf
		engine := newSubstituter(op, merged.symbols(resolver, op))
		composed, err = engine.resolveLeaf(canonical)
		if err != nil {
			return GetResult{}, err
		}
		code, msg := spec.Schema.ValidateItems(
			composed.items, composed.list, composed.rendered,
		)
		if code != "" {
			return GetResult{}, fmt.Errorf(
				"validating %s: %w: %s", outKey, ErrValidationFailed, msg,
			)
		}
		rendered = composed.rendered
	} else {
		var resolved namespace.Leaf
		if resolved, err = resolveLeaf(leaf, resolver, op.environment); err == nil {
			rendered, err = resolved.Render(origin.Winner.Key, op.settings.delimiter)
		}
		if err != nil {
			return GetResult{}, err
		}
	}
	return GetResult{Key: outKey, Value: rendered, Origin: origin}, nil
}
