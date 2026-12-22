package resolve

import (
	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/value"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
)

// NamespaceReader loads single-file namespace definitions.
type NamespaceReader interface {
	// Load reads <include>.yaml for an include path.
	Load(includePath string) (namespace.File, error)
}

// ValueResolver dereferences and diagnoses one declared value, returning
// unrecognized values unchanged.
type ValueResolver interface {
	// Resolve materializes raw under the resolver's reveal policy.
	Resolve(raw, environment string) (string, error)
	// Evaluate classifies and diagnoses raw without returning an error.
	Evaluate(raw, environment string) value.Evaluation
}

// ResolverParams configures one operation-scoped value resolver.
type ResolverParams struct {
	// Reveal decrypts or fetches values instead of masking them.
	Reveal bool
}

// Dependencies are the adapters a Pipeline uses. Only Namespaces is required.
type Dependencies struct {
	// Namespaces loads namespace files.
	Namespaces NamespaceReader
	// Host serves host variables; nil is empty.
	Host *hostenv.Lookup
	// NewValueResolver creates an operation-scoped resolver; nil is identity
	// resolution.
	NewValueResolver func(params ResolverParams) (ValueResolver, error)
}
