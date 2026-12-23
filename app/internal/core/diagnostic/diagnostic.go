package diagnostic

import "github.com/go-envx/envx/v3/app/internal/lib/severity"

// Code is a stable identifier for an application diagnostic condition.
type Code string

// OK marks a value that resolved with no problem; it is never a reportable finding.
const OK Code = "OK"

// Definition describes a reportable code and its built-in severity.
type Definition struct {
	// Code is the canonical diagnostic identifier.
	Code Code
	// Level is the built-in severity; severity.None means the check is disabled.
	Level severity.Level
	// Summary is a short description of the diagnostic condition.
	Summary string
}

// Definitions returns a copy of every reportable definition in stable order.
func Definitions() []Definition {
	out := make([]Definition, len(definitions))
	copy(out, definitions)
	return out
}

// Lookup returns the definition for code, and false for OK or an unknown code.
func Lookup(code Code) (Definition, bool) {
	for _, def := range definitions {
		if def.Code == code {
			return def, true
		}
	}
	return Definition{}, false
}

// Finding represents a structured diagnostic observation without secret material.
// The zero finding represents no finding.
type Finding struct {
	// Code identifies the diagnostic condition.
	Code Code
	// Level is the resolved severity of the finding.
	Level severity.Level
	// Project is the project associated with the finding, if any.
	Project string
	// Environment is the environment associated with the finding, if any.
	Environment string
	// Key is the variable or subject key associated with the finding, if any.
	Key string
	// YAMLKey is the variable's key as written in its namespace file, if any.
	YAMLKey string
	// Source is the "file:line" that declares the variable, if any.
	Source string
	// Reference is the variable name or secret reference at fault, if any. It
	// tells apart findings with the same code on one variable.
	Reference string
	// Message is a human-readable description of the finding.
	Message string
}

// IsZero reports whether the finding is the zero value (no finding).
func (f Finding) IsZero() bool {
	return f == Finding{}
}

// Outranks reports whether f is more severe than other. A zero finding
// outranks nothing, and any other finding outranks a zero one.
func (f Finding) Outranks(other Finding) bool {
	if f.IsZero() {
		return false
	}
	return other.IsZero() || f.Level.Rank() > other.Level.Rank()
}
