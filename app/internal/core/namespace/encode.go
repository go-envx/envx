package namespace

import (
	"fmt"
	"maps"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
	"gopkg.in/yaml.v3"
)

// encodeIndent is the block indentation of an encoded namespace.
const encodeIndent = 2

// Select returns s reduced to envs, which must be non-empty and distinct,
// without changing the value or constraints it has in any of them. Entries for
// other environments are dropped, as is a $default that every environment
// overrides. An unconstrained variable with a single value becomes shorthand.
func (s Spec) Select(envs []string) Spec {
	out := s
	out.shorthand = false
	out.byEnv = make(map[string]Leaf, len(envs))
	for _, env := range envs {
		if leaf, ok := s.byEnv[env]; ok {
			out.byEnv[env] = leaf
		}
	}
	if len(out.byEnv) == len(envs) {
		out.hasDefault, out.defaultVal = false, Leaf{}
	}
	if s.Schema.constrained() {
		return out
	}
	switch {
	case out.hasDefault && len(out.byEnv) == 0:
		out.shorthand = true
	case len(envs) == 1 && len(out.byEnv) == 1:
		out.shorthand = true
		out.hasDefault, out.defaultVal = true, out.byEnv[envs[0]]
		out.byEnv = nil
	}
	return out
}

// Leaves returns every value s can resolve to: its default, then its
// environment entries sorted by name.
func (s Spec) Leaves() []Leaf {
	leaves := make([]Leaf, 0, len(s.byEnv)+1)
	if s.hasDefault {
		leaves = append(leaves, s.defaultVal)
	}
	for _, env := range slices.Sorted(maps.Keys(s.byEnv)) {
		leaves = append(leaves, s.byEnv[env])
	}
	return leaves
}

// Encode writes specs as a namespace document that Parse reads back unchanged.
// Variables and environments are sorted by name, and schema fields at their
// defaults are omitted. Values are written as strings, which is how Parse reads
// every scalar.
func Encode(specs map[string]Spec) ([]byte, error) {
	root := yamlx.NewMappingNode()
	for _, key := range slices.Sorted(maps.Keys(specs)) {
		spec := specs[key]
		yamlx.AppendMappingEntry(root, spec.RawKey, spec.node())
	}
	data, err := yamlx.Marshal(root, encodeIndent)
	if err != nil {
		return nil, fmt.Errorf("encoding namespace: %w", err)
	}
	return data, nil
}

// node returns the YAML form of s: a bare value for shorthand, otherwise a
// mapping of schema fields, then $default, then environment entries.
func (s Spec) node() *yaml.Node {
	if s.shorthand {
		return s.defaultVal.node()
	}
	mapping := yamlx.NewMappingNode()
	add := func(key string, value *yaml.Node) {
		yamlx.AppendMappingEntry(mapping, key, value)
	}
	schema := s.Schema
	if schema.Internal {
		add("$internal", yamlx.NewScalarNode(true))
	}
	if schema.Required {
		add("$required", yamlx.NewScalarNode(true))
	}
	if schema.effectiveType() != TypeString {
		add("$type", yamlx.NewScalarNode(string(schema.Type)))
	}
	if len(schema.Enum) > 0 {
		add("$enum", Leaf{Items: schema.Enum, List: true}.node())
	}
	if schema.HasPattern {
		add("$pattern", yamlx.NewScalarNode(schema.Pattern))
	}
	if schema.HasMin {
		add("$min", yamlx.NewScalarNode(schema.MinRaw))
	}
	if schema.HasMax {
		add("$max", yamlx.NewScalarNode(schema.MaxRaw))
	}
	if s.hasDefault {
		add("$default", s.defaultVal.node())
	}
	for _, env := range slices.Sorted(maps.Keys(s.byEnv)) {
		add(env, s.byEnv[env].node())
	}
	return mapping
}

// node returns the YAML form of l: a string, or a sequence of strings.
func (l Leaf) node() *yaml.Node {
	if !l.List {
		return yamlx.NewScalarNode(l.Items[0])
	}
	sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, item := range l.Items {
		sequence.Content = append(sequence.Content, yamlx.NewScalarNode(item))
	}
	return sequence
}
