package env

import (
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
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
	Origin resolve.Origin
}

// Get resolves one key. Masked, references are canonicalized but templates stay
// as declared. Revealed, only the key's transitive dependencies are resolved and
// validated, so failures behind unrelated keys never block the read. Errors
// never contain the value.
func (s *Service) Get(params GetParams) (GetResult, error) {
	declared, err := s.declare(params.Project, params.Options)
	if err != nil {
		return GetResult{}, err
	}
	declaration, ok := declared.Find(params.Key)
	if !ok || !declaration.Reportable() {
		return GetResult{}, fmt.Errorf(
			"%w: %q", ErrKeyNotFound, strings.ToUpper(params.Key),
		)
	}
	resolved, err := declared.Resolve(params.Reveal)
	if err != nil {
		return GetResult{}, err
	}
	text, err := resolved.Value(declaration)
	if err != nil {
		return GetResult{}, err
	}
	if !declaration.Present() {
		return GetResult{}, fmt.Errorf("%w: %q", ErrKeyNotFound, declaration.Key)
	}
	return GetResult{
		Key: declaration.Key, Value: text, Origin: declaration.Origin,
	}, nil
}
