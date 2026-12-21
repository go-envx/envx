package env

import (
	"errors"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/env/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/env/syntax"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
)

// symbolTable is the substitution engine's view of the namespace.
type symbolTable struct {
	// declared reports whether name is a present namespace variable.
	declared func(name string) bool
	// opaque reports whether name's value must not be substituted.
	opaque func(name string) bool
	// leaf returns name's unsubstituted leaf and provenance key path; called at
	// most once per name.
	leaf func(name string) (namespace.Leaf, string, error)
}

// composedLeaf holds the substituted items and rendered string of one variable.
type composedLeaf struct {
	// items holds the substituted leaf items.
	items []string
	// list reports whether the leaf is a YAML list.
	list bool
	// rendered is the final rendered string value.
	rendered string
}

// substituter composes {{ }} references over a symbol table and the host
// environment, memoizing each composed variable and detecting cycles.
type substituter struct {
	// grammar tokenizes values.
	grammar *syntax.Grammar
	// symbols is the namespace view.
	symbols symbolTable
	// host supplies host variables for references.
	host map[string]hostenv.Var
	// delimiter joins list items.
	delimiter string
	// overload prefers namespace variables over host variables.
	overload bool
	// composed memoizes composed leaves.
	composed map[string]composedLeaf
	// raw memoizes unsubstituted leaves and their errors.
	raw map[string]rawLeaf
	// stack is the active resolution path for cycle detection.
	stack []string
}

// rawLeaf memoizes one symbol's unsubstituted leaf.
type rawLeaf struct {
	// leaf is the unsubstituted leaf returned by the symbol table.
	leaf namespace.Leaf
	// path is the dotted provenance key path for the leaf.
	path string
	// err records any error returned while loading the leaf.
	err error
}

// newSubstituter builds an engine for one operation.
func newSubstituter(op operation, symbols symbolTable) *substituter {
	return &substituter{
		grammar:   op.grammar,
		symbols:   symbols,
		host:      op.host,
		delimiter: op.settings.delimiter,
		overload:  op.settings.overload,
		composed:  make(map[string]composedLeaf),
		raw:       make(map[string]rawLeaf),
	}
}

// resolve returns key's fully composed string value.
func (s *substituter) resolve(key string) (string, error) {
	c, err := s.resolveLeaf(key)
	if err != nil {
		return "", err
	}
	return c.rendered, nil
}

// resolveLeaf returns key's fully composed items, list flag, and rendered
// value. Opaque values are returned untouched. Missing references and cycles
// are typed errors without values.
func (s *substituter) resolveLeaf(key string) (composedLeaf, error) {
	if c, ok := s.composed[key]; ok {
		return c, nil
	}
	if slices.Contains(s.stack, key) {
		start := slices.Index(s.stack, key)
		cycle := append(slices.Clone(s.stack[start:]), key)
		return composedLeaf{}, &CircularReferenceError{Cycle: cycle}
	}

	raw, ok := s.raw[key]
	if !ok {
		leaf, path, err := s.symbols.leaf(key)
		raw = rawLeaf{leaf: leaf, path: path, err: err}
		s.raw[key] = raw
	}
	if raw.err != nil {
		return composedLeaf{}, raw.err
	}
	if s.symbols.opaque(key) {
		rendered, err := raw.leaf.Render(raw.path, s.delimiter)
		if err != nil {
			return composedLeaf{}, err
		}
		c := composedLeaf{items: raw.leaf.Items, list: raw.leaf.List, rendered: rendered}
		s.composed[key] = c
		return c, nil
	}

	s.stack = append(s.stack, key)
	items := make([]string, len(raw.leaf.Items))
	var subErr error
	for i, item := range raw.leaf.Items {
		items[i], subErr = s.grammar.Substitute(item, func(name string) (string, error) {
			return s.reference(name, key)
		})
		if subErr != nil {
			break
		}
	}
	s.stack = s.stack[:len(s.stack)-1]
	if subErr != nil {
		return composedLeaf{}, subErr
	}

	rendered, err := (namespace.Leaf{Items: items, List: raw.leaf.List}).Render(
		raw.path, s.delimiter,
	)
	if err != nil {
		return composedLeaf{}, err
	}
	c := composedLeaf{items: items, list: raw.leaf.List, rendered: rendered}
	s.composed[key] = c
	return c, nil
}

// reference resolves one canonical reference name. Present namespace variables
// already reflect host override precedence (including affixed host overrides);
// non-namespace references fall back to raw host lookup.
func (s *substituter) reference(name, key string) (string, error) {
	if s.symbols.declared(name) {
		return s.resolve(name)
	}
	if hostVar, inHost := s.host[name]; inHost {
		return hostVar.Value, nil
	}
	return "", &MissingReferenceError{Key: key, Reference: name}
}

// substitutionCode classifies a substitution failure.
func substitutionCode(err error) diagnostic.Code {
	if errors.Is(err, ErrCircularReference) {
		return diagnostic.CircularVariableReference
	}
	return diagnostic.UnresolvedVariableReference
}
