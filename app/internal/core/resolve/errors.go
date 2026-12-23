package resolve

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
)

var (
	// ErrProjectNotFound indicates that a requested project is not declared.
	ErrProjectNotFound = errors.New("project not declared")
	// ErrEnvironmentNotDeclared indicates that a requested environment is not
	// declared.
	ErrEnvironmentNotDeclared = errors.New("environment not declared")
	// ErrInvalidAffix indicates a prefix or suffix cannot form a portable
	// environment variable name.
	ErrInvalidAffix = errors.New("invalid key affix")
	// ErrNamespaceKeyConflict indicates the same variable is declared by more
	// than one included namespace.
	ErrNamespaceKeyConflict = errors.New("namespace key conflict detected")
	// ErrCircularReference indicates variable substitution encountered a cycle.
	ErrCircularReference = errors.New("circular variable reference detected")
	// ErrValidationFailed indicates a variable failed its declared schema rules.
	ErrValidationFailed = errors.New("variable validation failed")
)

// VariableError explains why one variable has no usable value. Like every error
// it wraps, it carries names and locations, never values.
type VariableError struct {
	// Variable is the variable that failed.
	Variable Location
	// Code classifies the failure.
	Code diagnostic.Code
	// Err is the cause.
	Err error
	// Secondary reports that another variable's error already explains this one:
	// a dependency failed, or the cycle is reported by another member.
	Secondary bool
	// Others lists the variable's own further failures, which neither Err nor
	// another variable's error reports.
	Others []error
}

// Error names the variable and its cause. A cycle is described by its members,
// each on its own line.
func (e *VariableError) Error() string {
	_, dependent := errors.AsType[*DependencyError](e.Err)
	if cycle, ok := errors.AsType[*CircularReferenceError](e.Err); ok && !dependent {
		return cycle.detail()
	}
	return e.Summary()
}

// Summary names the variable and its cause on one line.
func (e *VariableError) Summary() string {
	return fmt.Sprintf("%v: %v", e.Variable, e.Err)
}

// Unwrap returns the cause.
func (e *VariableError) Unwrap() error {
	return e.Err
}

// DependencyError reports that a referenced variable failed.
type DependencyError struct {
	// Dependency is the referenced variable.
	Dependency Location
	// Err is the dependency's own failure.
	Err error
}

// Error names the dependency and its failure.
func (e *DependencyError) Error() string {
	return fmt.Sprintf("depends on %v: %v", e.Dependency, e.Err)
}

// Unwrap returns the dependency's failure.
func (e *DependencyError) Unwrap() error {
	return e.Err
}

// MissingReferenceError reports a reference to a variable that has no value.
type MissingReferenceError struct {
	// Reference is the referenced name.
	Reference string
	// Declared locates the variable when a namespace declares it without a value
	// for Environment; nil when nothing declares it.
	Declared *Location
	// Environment is the active environment.
	Environment string
}

// Error names the reference and why it has no value.
func (e *MissingReferenceError) Error() string {
	if e.Declared != nil {
		return fmt.Sprintf(
			"references %v, which has no value in %q", *e.Declared, e.Environment,
		)
	}
	return fmt.Sprintf(
		"references %q, which is set in neither the project's namespaces nor the "+
			"host environment", e.Reference,
	)
}

// CircularReferenceError reports a reference cycle.
type CircularReferenceError struct {
	// Cycle is the ordered path of variables, ending where it began.
	Cycle []Location
}

// Error describes the cycle on one line, by YAML key.
func (e *CircularReferenceError) Error() string {
	keys := make([]string, len(e.Cycle))
	for i := range e.Cycle {
		keys[i] = e.Cycle[i].YAMLKey
	}
	return "circular reference: " + strings.Join(keys, " -> ")
}

// detail describes the cycle followed by each member's location.
func (e *CircularReferenceError) detail() string {
	members := e.Cycle[:max(0, len(e.Cycle)-1)]
	width := 0
	for i := range members {
		width = max(width, len(members[i].YAMLKey))
	}
	var b strings.Builder
	b.WriteString(e.Error())
	for i := range members {
		m := &members[i]
		fmt.Fprintf(&b, "\n  %-*s  %s", width, m.YAMLKey, m.Position())
		if m.Exported != "" {
			fmt.Fprintf(&b, "  (exported as %s)", m.Exported)
		}
	}
	return b.String()
}

// Unwrap returns ErrCircularReference.
func (e *CircularReferenceError) Unwrap() error {
	return ErrCircularReference
}

// JoinErrors joins errs, dropping secondary variable errors so each root cause
// is reported once, and adding each variable's other failures. It returns nil
// when errs holds no error.
func JoinErrors(errs []error) error {
	primary := make([]error, 0, len(errs))
	for _, err := range errs {
		failure, ok := errors.AsType[*VariableError](err)
		if !ok || !failure.Secondary {
			primary = append(primary, err)
		}
		if ok {
			primary = append(primary, failure.Others...)
		}
	}
	if len(primary) == 0 {
		primary = errs
	}
	return errors.Join(primary...)
}
