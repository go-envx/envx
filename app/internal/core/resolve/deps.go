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

// ValueResolver dereferences and diagnoses one secret reference, such as
// "secret://group/key". It never receives plain text.
type ValueResolver interface {
	// Resolve materializes reference under the resolver's reveal policy.
	Resolve(reference, environment string) (string, error)
	// Evaluate diagnoses reference without returning an error.
	Evaluate(reference, environment string) value.Evaluation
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
	// NewValueResolver creates an operation-scoped resolver; nil leaves secret
	// references unresolved.
	NewValueResolver func(params ResolverParams) (ValueResolver, error)
}
