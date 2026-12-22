package env

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/namespace"
)

var (
	// ErrProjectNotFound indicates that a requested project is not declared.
	ErrProjectNotFound = errors.New("project not declared")
	// ErrEnvironmentNotDeclared indicates that a requested environment is not
	// declared.
	ErrEnvironmentNotDeclared = errors.New("environment not declared")
	// ErrKeyNotFound indicates a requested variable is not in the environment.
	ErrKeyNotFound = errors.New("key not found")
	// ErrKeyCollision indicates two distinct keys in the same namespace file
	// normalize to the same variable name.
	ErrKeyCollision = namespace.ErrKeyCollision
	// ErrInvalidAffix indicates a prefix or suffix cannot form a portable
	// environment variable name.
	ErrInvalidAffix = errors.New("invalid key affix")
	// ErrNamespaceKeyConflict indicates the same normalized variable key is
	// declared across multiple included namespaces.
	ErrNamespaceKeyConflict = errors.New("namespace key conflict detected")
	// ErrCircularReference indicates variable substitution encountered a cycle.
	ErrCircularReference = errors.New("circular variable reference detected")
	// ErrUnresolved indicates a materializing operation found values that did
	// not resolve.
	ErrUnresolved = errors.New("unresolved values")
	// ErrValidationFailed indicates a variable failed its declared schema rules.
	ErrValidationFailed = errors.New("variable validation failed")
)

// MissingReferenceError reports a reference that resolves in neither the
// namespace nor the host environment. It carries only names, never values.
type MissingReferenceError struct {
	// Key is the variable whose value holds the dangling reference.
	Key string
	// Reference is the variable name that resolves nowhere.
	Reference string
}

// Error describes the dangling reference without exposing any value.
func (e *MissingReferenceError) Error() string {
	return fmt.Sprintf(
		"variable %q references %q, which is set in neither the namespace "+
			"nor the environment",
		e.Key, e.Reference,
	)
}

// CircularReferenceError reports a reference cycle as an ordered path of
// variable names. It carries only names, never values.
type CircularReferenceError struct {
	// Cycle is the ordered path of variable names, ending where it began.
	Cycle []string
}

// Error describes the cycle as a name path without exposing any value.
func (e *CircularReferenceError) Error() string {
	return "circular reference: " + strings.Join(e.Cycle, " -> ")
}

// Unwrap returns ErrCircularReference.
func (e *CircularReferenceError) Unwrap() error {
	return ErrCircularReference
}
