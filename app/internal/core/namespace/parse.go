package namespace

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
)

// ErrKeyCollision indicates two distinct keys in the same namespace file
// normalize to the same variable name.
var ErrKeyCollision = errors.New("key collision detected")

// ErrInvalidKey indicates a namespace key cannot form a portable environment
// variable name.
var ErrInvalidKey = errors.New("invalid variable key")

// variableKeyPattern restricts raw namespace keys to those that normalize to a
// portable environment variable name. It applies before uppercasing, which can
// fold non-ASCII letters into ASCII ones.
var variableKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// Leaf is one unresolved YAML leaf, preserving scalar versus list shape.
type Leaf struct {
	// Items holds one scalar value or every item of a list.
	Items []string
	// List distinguishes a YAML list, including an empty one, from a scalar.
	List bool
	// Opaque marks a host value that bypasses resolution and substitution.
	Opaque bool
}

// DelimiterError indicates a list item contains the configured list delimiter.
type DelimiterError struct {
	// Index is the 1-based position of the offending list item.
	Index int
	// Path is the dotted provenance key path for the leaf.
	Path string
	// Delimiter is the configured list delimiter.
	Delimiter string
}

// Error formats the delimiter violation without exposing the item value.
func (e *DelimiterError) Error() string {
	return fmt.Sprintf(
		"list item %d at %q contains the delimiter %q", e.Index, e.Path, e.Delimiter,
	)
}

// Render joins a resolved leaf into its variable value. A list item containing
// the delimiter is rejected without exposing the item.
func (l Leaf) Render(path, delimiter string) (string, error) {
	if !l.List {
		return l.Items[0], nil
	}
	for i, item := range l.Items {
		if delimiter != "" && strings.Contains(item, delimiter) {
			return "", &DelimiterError{
				Index:     i + 1,
				Path:      path,
				Delimiter: delimiter,
			}
		}
	}
	return strings.Join(l.Items, delimiter), nil
}

// Literal joins a leaf's raw items without resolving or validating them.
func (l Leaf) Literal(delimiter string) string {
	if !l.List {
		return l.Items[0]
	}
	return strings.Join(l.Items, delimiter)
}

// Spec is one parsed variable definition from a namespace file.
type Spec struct {
	// RawKey is the top-level YAML key as written in the namespace file.
	RawKey string
	// Schema holds the variable's validated metadata and constraints.
	Schema Schema
	// shorthand reports whether the variable was declared as a bare scalar or list.
	shorthand bool
	// hasDefault reports whether a $default or shorthand value is defined.
	hasDefault bool
	// defaultVal holds the fallback leaf when no environment entry matches.
	defaultVal Leaf
	// byEnv maps declared environment names to their explicit leaves.
	byEnv map[string]Leaf
}

// ResolveForEnv selects the active value for env: explicit env -> $default -> unset.
// It returns the leaf, the dotted provenance key path, and whether a value is set.
func (s Spec) ResolveForEnv(env string) (leaf Leaf, sourceKey string, present bool) {
	if v, ok := s.byEnv[env]; ok {
		return v, s.RawKey + "." + env, true
	}
	if s.hasDefault {
		if s.shorthand {
			return s.defaultVal, s.RawKey, true
		}
		return s.defaultVal, s.RawKey + ".$default", true
	}
	return Leaf{}, s.RawKey, false
}

// supportedMetaKeys lists the $-prefixed metadata keys recognized in a spec.
var supportedMetaKeys = []string{
	"$default",
	"$required",
	"$type",
	"$enum",
	"$pattern",
	"$min",
	"$max",
	"$internal",
}

// Parse decodes a single-file v3 namespace YAML document, validating flat keys,
// node shapes, $ metadata fields, type-bounded constraints, and declared
// environment names.
func Parse(
	data []byte, sourcePath string, declaredEnvs []string,
) (map[string]Spec, error) {
	doc, err := yamlx.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", sourcePath, err)
	}
	specs := make(map[string]Spec)
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return specs, nil
	}
	root := unwrapAlias(doc.Content[0])
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return specs, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf(
			"parsing %s: line %d: namespace root must be a YAML mapping",
			sourcePath, root.Line,
		)
	}

	rawKeys := make(map[string]string, len(root.Content)/2)
	for i := 0; i+1 < len(root.Content); i += 2 {
		keyNode := unwrapAlias(root.Content[i])
		valNode := unwrapAlias(root.Content[i+1])
		if keyNode.Kind != yaml.ScalarNode || strings.TrimSpace(keyNode.Value) == "" {
			return nil, fmt.Errorf(
				"parsing %s: line %d: variable key must be a non-empty scalar",
				sourcePath, keyNode.Line,
			)
		}
		rawKey := keyNode.Value
		if !variableKeyPattern.MatchString(rawKey) {
			return nil, fmt.Errorf(
				"parsing %s: line %d: %w %q (must match %s)",
				sourcePath, keyNode.Line, ErrInvalidKey, rawKey, variableKeyPattern,
			)
		}
		normKey := normalizeVarKey(rawKey)
		if existing, collision := rawKeys[normKey]; collision {
			first, second := min(existing, rawKey), max(existing, rawKey)
			return nil, fmt.Errorf(
				"parsing %s: %w: %q and %q both produce key %q",
				sourcePath, ErrKeyCollision, first, second, normKey,
			)
		}
		rawKeys[normKey] = rawKey

		spec, err := parseVarNode(rawKey, valNode, declaredEnvs)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", sourcePath, err)
		}
		specs[normKey] = spec
	}
	return specs, nil
}

// parseVarNode parses either a shorthand scalar/list or a specification mapping.
func parseVarNode(
	rawKey string, node *yaml.Node, declaredEnvs []string,
) (Spec, error) {
	switch node.Kind {
	case yaml.ScalarNode, yaml.SequenceNode:
		leaf, err := parseLeafNode(node, rawKey)
		if err != nil {
			return Spec{}, err
		}
		return Spec{
			RawKey:     rawKey,
			Schema:     Schema{Type: TypeString},
			shorthand:  true,
			hasDefault: true,
			defaultVal: leaf,
		}, nil
	case yaml.MappingNode:
		return parseSpecMapping(rawKey, node, declaredEnvs)
	default:
		return Spec{}, fmt.Errorf(
			"line %d: variable %q has unsupported YAML node kind", node.Line, rawKey,
		)
	}
}

// parseSpecMapping decodes a variable specification mapping containing $ metadata
// keys and/or declared environment entries.
func parseSpecMapping(
	rawKey string, mapping *yaml.Node, declaredEnvs []string,
) (Spec, error) {
	spec := Spec{
		RawKey: rawKey,
		Schema: Schema{Type: TypeString},
		byEnv:  make(map[string]Leaf),
	}

	for i := 0; i+1 < len(mapping.Content); i += 2 {
		kNode := unwrapAlias(mapping.Content[i])
		vNode := unwrapAlias(mapping.Content[i+1])
		if kNode.Kind != yaml.ScalarNode {
			return Spec{}, fmt.Errorf(
				"line %d: %q contains a non-scalar key", kNode.Line, rawKey,
			)
		}
		field := kNode.Value
		if strings.HasPrefix(field, "$") {
			if err := spec.parseMetaField(field, vNode); err != nil {
				return Spec{}, fmt.Errorf("line %d: %w", vNode.Line, err)
			}
			continue
		}
		if !slices.Contains(declaredEnvs, field) {
			if suggestion, ok := str.Closest(field, declaredEnvs, 3); ok {
				return Spec{}, fmt.Errorf(
					"line %d: %q: undeclared environment %q (did you mean %q?)",
					kNode.Line, rawKey, field, suggestion,
				)
			}
			return Spec{}, fmt.Errorf(
				"line %d: %q: undeclared environment %q (declared: %s)",
				kNode.Line, rawKey, field, strings.Join(declaredEnvs, ", "),
			)
		}
		leaf, err := parseLeafNode(vNode, rawKey+"."+field)
		if err != nil {
			return Spec{}, err
		}
		spec.byEnv[field] = leaf
	}

	if err := spec.Schema.compileAndValidate(rawKey); err != nil {
		return Spec{}, fmt.Errorf("line %d: %w", mapping.Line, err)
	}
	return spec, nil
}

// parseMetaField decodes one $-prefixed metadata field into s.
func (s *Spec) parseMetaField(field string, node *yaml.Node) error {
	switch field {
	case "$default":
		leaf, err := parseLeafNode(node, s.RawKey+".$default")
		if err != nil {
			return err
		}
		s.hasDefault = true
		s.defaultVal = leaf
	case "$required":
		b, err := parseBoolNode(node, s.RawKey+".$required")
		if err != nil {
			return err
		}
		s.Schema.Required = b
	case "$internal":
		b, err := parseBoolNode(node, s.RawKey+".$internal")
		if err != nil {
			return err
		}
		s.Schema.Internal = b
	case "$type":
		if node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
			return fmt.Errorf("%q: $type must be a string", s.RawKey)
		}
		s.Schema.HasType = true
		s.Schema.Type = VarType(node.Value)
	case "$pattern":
		if node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
			return fmt.Errorf("%q: $pattern must be a string", s.RawKey)
		}
		s.Schema.HasPattern = true
		s.Schema.Pattern = node.Value
	case "$min":
		if node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
			return fmt.Errorf("%q: $min must be a scalar", s.RawKey)
		}
		s.Schema.HasMin = true
		s.Schema.MinRaw = node.Value
	case "$max":
		if node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
			return fmt.Errorf("%q: $max must be a scalar", s.RawKey)
		}
		s.Schema.HasMax = true
		s.Schema.MaxRaw = node.Value
	case "$enum":
		if node.Kind != yaml.SequenceNode || len(node.Content) == 0 {
			return fmt.Errorf("%q: $enum must be a non-empty list of scalars", s.RawKey)
		}
		choices := make([]string, len(node.Content))
		for i, item := range node.Content {
			item = unwrapAlias(item)
			if item.Kind != yaml.ScalarNode {
				return fmt.Errorf(
					"%q: $enum item %d must be a scalar", s.RawKey, i+1,
				)
			}
			choices[i] = scalarNodeValue(item)
		}
		s.Schema.Enum = choices
	default:
		if suggestion, ok := str.Closest(field, supportedMetaKeys, 3); ok {
			return fmt.Errorf(
				"%q: unknown metadata key %q (did you mean %q?)",
				s.RawKey, field, suggestion,
			)
		}
		return fmt.Errorf(
			"%q: unknown metadata key %q (supported: %s)",
			s.RawKey, field, strings.Join(supportedMetaKeys, ", "),
		)
	}
	return nil
}

// parseLeafNode decodes a scalar or sequence of scalars.
func parseLeafNode(node *yaml.Node, path string) (Leaf, error) {
	switch node.Kind {
	case yaml.ScalarNode:
		return Leaf{Items: []string{scalarNodeValue(node)}}, nil
	case yaml.SequenceNode:
		items := make([]string, len(node.Content))
		for i, item := range node.Content {
			item = unwrapAlias(item)
			if item.Kind != yaml.ScalarNode {
				return Leaf{}, fmt.Errorf(
					"line %d: list at %q has a non-scalar item", item.Line, path,
				)
			}
			items[i] = scalarNodeValue(item)
		}
		return Leaf{Items: items, List: true}, nil
	default:
		return Leaf{}, fmt.Errorf(
			"line %d: value at %q must be a scalar or list of scalars", node.Line, path,
		)
	}
}

// parseBoolNode decodes a YAML boolean scalar.
func parseBoolNode(node *yaml.Node, path string) (bool, error) {
	if node.Kind != yaml.ScalarNode || node.Tag != "!!bool" {
		return false, fmt.Errorf("%q must be a boolean (true or false)", path)
	}
	var b bool
	if err := node.Decode(&b); err != nil {
		return false, fmt.Errorf("%q must be a boolean (true or false)", path)
	}
	return b, nil
}

// scalarNodeValue extracts the string representation of a scalar node, mapping
// YAML null to "".
func scalarNodeValue(node *yaml.Node) string {
	if node.Tag == "!!null" {
		return ""
	}
	return node.Value
}

// unwrapAlias resolves a YAML alias node to its target.
func unwrapAlias(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.AliasNode && node.Alias != nil {
		return node.Alias
	}
	return node
}

// normalizeVarKey normalizes a top-level YAML key to an environment variable
// name by replacing hyphens with underscores and uppercasing.
func normalizeVarKey(raw string) string {
	return strings.ToUpper(strings.ReplaceAll(raw, "-", "_"))
}
