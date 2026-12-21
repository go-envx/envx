package value

import "github.com/go-envx/envx/v3/app/internal/core/diagnostic"

// Kind classifies the syntactic structure and source of an environment value.
type Kind uint8

// Kind values classifying an environment variable value.
const (
	// Config represents a static literal value with no dereferencing.
	Config Kind = iota
	// Secret represents a reference resolved from the secrets store.
	Secret
	// Variable represents a value composed from other variables via substitution.
	Variable
)

// String returns the canonical lowercase identifier for Kind.
func (k Kind) String() string {
	switch k {
	case Config:
		return "config"
	case Secret:
		return "secret"
	case Variable:
		return "variable"
	default:
		return "unknown"
	}
}

// Evaluation holds the outcome of evaluating an environment variable value.
// A masked secret can carry a canonical reference in Value while Resolved
// remains false.
type Evaluation struct {
	// Kind is the syntactic classification of the evaluated value.
	Kind Kind
	// Value is the raw, masked, or resolved string representation.
	Value string
	// Resolved reports whether the value was fully resolved.
	Resolved bool
	// Diagnostic holds any finding produced while evaluating the value.
	Diagnostic diagnostic.Finding
}

// IsZero reports whether the evaluation is the zero value.
func (e Evaluation) IsZero() bool {
	return e == Evaluation{}
}
