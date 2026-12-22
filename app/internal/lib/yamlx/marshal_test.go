package yamlx_test

import (
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
	"github.com/go-envx/envx/v3/app/internal/testutil"
	"gopkg.in/yaml.v3"
)

// TestMarshalPreservesIndentAndComments verifies encoding a parsed node tree
// keeps its comments and applies the requested indentation width.
func TestMarshalPreservesIndentAndComments(t *testing.T) {
	t.Parallel()

	var doc yaml.Node
	if err := yaml.Unmarshal(
		[]byte(testutil.YAML(`
			root:
			  # keep me
			  child: value
		`)),
		&doc,
	); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}

	out, err := yamlx.Marshal(&doc, 4)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	got := string(out)
	if !strings.Contains(got, "# keep me") {
		t.Errorf("Marshal() dropped comment:\n%s", got)
	}
	if !strings.Contains(got, "\n    child: value") {
		t.Errorf("Marshal() did not apply 4-space indent:\n%s", got)
	}
}

// TestMarshalPreservesMultilineValues verifies scalars the encoder would
// corrupt keep their value, and that only those scalars change style.
func TestMarshalPreservesMultilineValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		value     string
		style     yaml.Style
		wantStyle yaml.Style
	}{
		{"folded safe", "a\nb\n", yaml.FoldedStyle, yaml.FoldedStyle},
		{"folded trailing blanks", "a\nb\n\n", yaml.FoldedStyle, yaml.LiteralStyle},
		{"folded more-indented", "a\n  b\nc", yaml.FoldedStyle, yaml.LiteralStyle},
		{"folded leading blank", "\na\n b", yaml.FoldedStyle, yaml.DoubleQuotedStyle},
		{"literal safe", "a\n\nb\n\n", yaml.LiteralStyle, yaml.LiteralStyle},
		{"literal leading blank", "\na", yaml.LiteralStyle, yaml.DoubleQuotedStyle},
		{"plain leading blank", "\na", 0, yaml.DoubleQuotedStyle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, indent := range []int{2, 4} {
				scalar := func() *yaml.Node {
					return &yaml.Node{
						Kind: yaml.ScalarNode, Tag: "!!str", Value: tt.value, Style: tt.style,
					}
				}
				entry, item := scalar(), scalar()
				doc := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
					{Kind: yaml.ScalarNode, Value: "entry"},
					entry,
					{Kind: yaml.ScalarNode, Value: "list"},
					{Kind: yaml.SequenceNode, Content: []*yaml.Node{item}},
				}}

				out, err := yamlx.Marshal(doc, indent)
				if err != nil {
					t.Fatalf("Marshal() error = %v", err)
				}
				var got struct {
					Entry string
					List  []string
				}
				if err := yaml.Unmarshal(out, &got); err != nil {
					t.Fatalf("Unmarshal() error = %v\n%s", err, out)
				}
				if got.Entry != tt.value || len(got.List) != 1 || got.List[0] != tt.value {
					t.Errorf("indent %d: got %+v, want %q\n%s", indent, got, tt.value, out)
				}
				if entry.Style != tt.wantStyle {
					t.Errorf("indent %d: style = %d, want %d", indent, entry.Style, tt.wantStyle)
				}
			}
		})
	}
}
