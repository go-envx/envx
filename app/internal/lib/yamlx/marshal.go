package yamlx

import (
	"bytes"
	"strings"

	"gopkg.in/yaml.v3"
)

// blockStyles are the block scalar styles.
const blockStyles = yaml.LiteralStyle | yaml.FoldedStyle

// scalarStyles are the style bits that select a scalar's presentation, leaving
// out yaml.TaggedStyle.
const scalarStyles = blockStyles | yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle

// Marshal encodes node as YAML using indent spaces per nesting level,
// preserving comments, key order, and styles on a pre-parsed node tree. A
// multiline scalar whose style the encoder cannot write without changing its
// value is restyled in place as literal or double-quoted.
func Marshal(node *yaml.Node, indent int) ([]byte, error) {
	restyleLossyScalars(node, false, indent)
	return encode(node, indent)
}

// encode writes node as YAML using indent spaces per nesting level.
func encode(node *yaml.Node, indent int) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(indent)
	if err := encoder.Encode(node); err != nil {
		_ = encoder.Close()
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// restyleLossyScalars restyles each scalar under node that yaml.v3 would encode
// to a different value. The encoder adds line breaks to folded scalars that end
// in blank lines or hold more-indented lines, and drops leading line breaks from
// literal ones. inSequence reports whether node is a sequence item, which
// changes how the encoder indents it.
func restyleLossyScalars(node *yaml.Node, inSequence bool, indent int) {
	if node == nil {
		return
	}
	if node.Kind != yaml.ScalarNode {
		for _, child := range node.Content {
			restyleLossyScalars(child, node.Kind == yaml.SequenceNode, indent)
		}
		return
	}
	if node.Style&blockStyles == 0 && !strings.Contains(node.Value, "\n") {
		return
	}
	if scalarRoundTrips(node.Value, node.Style, inSequence, indent) {
		return
	}
	style := yaml.DoubleQuotedStyle
	if scalarRoundTrips(node.Value, yaml.LiteralStyle, inSequence, indent) {
		style = yaml.LiteralStyle
	}
	node.Style = node.Style&^scalarStyles | style
}

// scalarRoundTrips reports whether value survives encoding in style and
// decoding again.
func scalarRoundTrips(
	value string, style yaml.Style, inSequence bool, indent int,
) bool {
	probe := &yaml.Node{
		Kind: yaml.ScalarNode, Tag: "!!str", Value: value, Style: style & scalarStyles,
	}
	if inSequence {
		probe = &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{probe}}
	}
	data, err := encode(&yaml.Node{
		Kind: yaml.MappingNode,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "probe"},
			probe,
			{Kind: yaml.ScalarNode, Value: "next"},
			{Kind: yaml.ScalarNode, Value: "end"},
		},
	}, indent)
	if err != nil {
		return false
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return false
	}
	decoded := doc.Content[0].Content[1]
	if inSequence {
		decoded = decoded.Content[0]
	}
	return decoded.Value == value
}
