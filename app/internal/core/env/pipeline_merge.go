package env

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// loadedNamespace is one operation-local parsed namespace file, reusable across
// environments.
type loadedNamespace struct {
	// include is the include path the namespace was loaded from.
	include string
	// file is the namespace file's source path.
	file string
	// specs holds the parsed variable specifications keyed by normalized name.
	specs map[string]namespace.Spec
}

// mergedEnv is one environment merged from namespace files and host values,
// holding unresolved winners, specs, and provenance under canonical un-affixed
// namespace keys. It never contains resolved plaintext.
type mergedEnv struct {
	// specs holds the winning variable specification per canonical key.
	specs map[string]namespace.Spec
	// values holds the unresolved winning leaf per canonical key that has a value.
	values map[string]namespace.Leaf
	// present reports whether a canonical key has a value for the active env
	// (from namespace or host).
	present map[string]bool
	// origins records the winner and shadowed sources per canonical key.
	origins map[string]Origin
	// overridden holds namespace leaves replaced by host values.
	overridden map[string]namespace.Leaf
	// conflicts records cross-include key conflicts keyed by canonical key.
	conflicts map[string]string
	// hostOnly holds process variables not matching any declared namespace key.
	hostOnly map[string]string
	// hostOnlyOrigins records provenance for hostOnly keys.
	hostOnlyOrigins map[string]Origin
}

// loadNamespaces reads and parses every included namespace file once per
// operation. Read, YAML, and schema failures are fatal.
func (s *Service) loadNamespaces(includes []string) ([]loadedNamespace, error) {
	loaded := make([]loadedNamespace, 0, len(includes))
	for _, include := range includes {
		file, err := s.deps.EnvNamespaces.Load(include)
		if err != nil {
			return nil, err
		}
		specs, err := namespace.Parse(file.Data, file.SourcePath, s.environments)
		if err != nil {
			return nil, err
		}
		loaded = append(loaded, loadedNamespace{
			include: include,
			file:    file.SourcePath,
			specs:   specs,
		})
	}
	return loaded, nil
}

// merge layers each namespace in declaration order (last wins as a whole unit)
// for op's active environment, recording cross-include conflicts and preserving
// canonical un-affixed keys.
func (s *Service) merge(namespaces []loadedNamespace, op operation) *mergedEnv {
	merged := &mergedEnv{
		specs:           make(map[string]namespace.Spec),
		values:          make(map[string]namespace.Leaf),
		present:         make(map[string]bool),
		origins:         make(map[string]Origin),
		overridden:      make(map[string]namespace.Leaf),
		conflicts:       make(map[string]string),
		hostOnly:        make(map[string]string),
		hostOnlyOrigins: make(map[string]Origin),
	}
	firstFile := make(map[string]string)

	for _, ns := range namespaces {
		for _, key := range slices.Sorted(maps.Keys(ns.specs)) {
			spec := ns.specs[key]
			leaf, sourceKey, hasValue := spec.ResolveForEnv(op.environment)
			src := Source{Path: ns.file, Key: sourceKey, Unset: !hasValue}

			if prevFile, dup := firstFile[key]; dup {
				merged.conflicts[key] = fmt.Sprintf(
					"variable declared in multiple namespaces (%s and %s)",
					prevFile, ns.file,
				)
			} else {
				firstFile[key] = ns.file
			}

			var shadowed []Source
			if existing, ok := merged.origins[key]; ok {
				shadowed = append(shadowed, existing.Shadowed...)
				shadowed = append(shadowed, existing.Winner)
			}
			merged.origins[key] = Origin{Winner: src, Shadowed: shadowed}
			merged.specs[key] = spec

			if hasValue {
				merged.values[key] = leaf
				merged.present[key] = true
			} else {
				delete(merged.values, key)
				delete(merged.present, key)
			}
		}
	}
	return merged
}

// checkConflicts returns an error wrapping ErrNamespaceKeyConflict when
// op.conflictLevel is Error and at least one cross-include key conflict exists.
func (m *mergedEnv) checkConflicts(op operation) error {
	if op.conflictLevel != severity.Error || len(m.conflicts) == 0 {
		return nil
	}
	errs := make([]error, 0, len(m.conflicts))
	for _, key := range slices.Sorted(maps.Keys(m.conflicts)) {
		outKey := affixKey(key, op.settings.prefix, op.settings.suffix)
		errs = append(errs, fmt.Errorf(
			"%w: %s: %s", ErrNamespaceKeyConflict, outKey, m.conflicts[key],
		))
	}
	return errors.Join(errs...)
}

// affixKey applies the uppercased prefix and suffix to a canonical key.
func affixKey(key, prefix, suffix string) string {
	if prefix == "" && suffix == "" {
		return key
	}
	p := strings.ToUpper(strings.TrimRight(prefix, "_"))
	s := strings.ToUpper(strings.TrimLeft(suffix, "_"))
	if p != "" {
		key = p + "_" + key
	}
	if s != "" {
		key += "_" + s
	}
	return key
}

// applyHost selects between namespace and op's host values using affixed keys
// to match host overrides. Without overload a host value wins and the namespace
// source is shadowed; with overload a present namespace value wins and the host
// source is shadowed. When union is true, process-only host variables (excluding
// local env file entries) are also recorded in hostOnly.
func (m *mergedEnv) applyHost(op operation, union bool) {
	overload := op.settings.overload
	claimedHostKeys := make(map[string]bool, len(m.specs))

	for _, key := range slices.Sorted(maps.Keys(m.specs)) {
		extKey := affixKey(key, op.settings.prefix, op.settings.suffix)
		claimedHostKeys[extKey] = true

		v, inHost := op.host[extKey]
		if !inHost {
			continue
		}
		hostSource := newHostSource(extKey, v.File)
		prev := m.origins[key]
		hasNS := m.present[key]

		switch {
		case hasNS && !overload:
			shadowed := append(append([]Source{}, prev.Shadowed...), prev.Winner)
			m.overridden[key] = m.values[key]
			m.values[key] = m.hostLeaf(v.Value)
			m.present[key] = true
			m.origins[key] = Origin{Winner: hostSource, Shadowed: shadowed}
		case hasNS && overload:
			shadowed := append(append([]Source{}, prev.Shadowed...), hostSource)
			m.origins[key] = Origin{Winner: prev.Winner, Shadowed: shadowed}
		default:
			// Namespace has no value for the active environment: host supplies it.
			shadowed := append(append([]Source{}, prev.Shadowed...), prev.Winner)
			m.values[key] = m.hostLeaf(v.Value)
			m.present[key] = true
			m.origins[key] = Origin{Winner: hostSource, Shadowed: shadowed}
		}
	}

	if union {
		for hk, v := range op.host {
			if claimedHostKeys[hk] || v.File != "" {
				continue
			}
			m.hostOnly[hk] = v.Value
			m.hostOnlyOrigins[hk] = Origin{Winner: newHostSource(hk, "")}
		}
	}
}

// activeKeys returns canonical keys that are either present, required, or have
// a reportable cross-include conflict, sorted by their affixed output key.
func (m *mergedEnv) activeKeys(op operation) []string {
	includeConflicts := op.conflictLevel != severity.None
	var keys []string
	for key := range m.specs {
		req := m.specs[key].Schema.Required
		hasConflict := includeConflicts && m.conflicts[key] != ""
		if m.present[key] || req || hasConflict {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		ka := affixKey(a, op.settings.prefix, op.settings.suffix)
		kb := affixKey(b, op.settings.prefix, op.settings.suffix)
		return strings.Compare(ka, kb)
	})
	return keys
}

// findByOutputKey resolves a case-insensitive affixed output key to its
// canonical namespace key.
func (m *mergedEnv) findByOutputKey(outputKey string, op operation) (string, bool) {
	target := strings.ToUpper(outputKey)
	for key := range m.specs {
		if affixKey(key, op.settings.prefix, op.settings.suffix) == target {
			return key, true
		}
	}
	return "", false
}

// opaque reports whether key's winning value is a host value.
func (m *mergedEnv) opaque(key string) bool {
	return m.values[key].Opaque
}

// symbols returns a lazy symbolTable that resolves winning leaves on demand.
func (m *mergedEnv) symbols(resolver ValueResolver, op operation) symbolTable {
	return symbolTable{
		declared: func(name string) bool { return m.present[name] },
		known:    func(name string) bool { _, ok := m.specs[name]; return ok },
		opaque:   m.opaque,
		leaf: func(name string) (namespace.Leaf, string, error) {
			resolved, err := resolveLeaf(m.values[name], resolver, op.environment)
			if err != nil {
				return namespace.Leaf{}, "", err
			}
			return resolved, m.origins[name].Winner.Key, nil
		},
	}
}

// validator returns a schema validation hook for the substituter.
func (m *mergedEnv) validator(op operation) func(string, composedLeaf) error {
	return func(name string, composed composedLeaf) error {
		spec, ok := m.specs[name]
		if !ok {
			return nil
		}
		code, msg := spec.Schema.ValidateItems(
			composed.items, composed.list, composed.rendered,
		)
		if code == "" {
			return nil
		}
		return &validationError{
			key:    name,
			outKey: affixKey(name, op.settings.prefix, op.settings.suffix),
			code:   code,
			msg:    msg,
		}
	}
}

// hostLeaf wraps a host value as an opaque scalar.
func (m *mergedEnv) hostLeaf(text string) namespace.Leaf {
	return namespace.Leaf{Items: []string{text}, Opaque: true}
}
