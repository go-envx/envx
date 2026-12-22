package yamlx_test

import (
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
	"gopkg.in/yaml.v3"
)

// TestUnwrapAlias verifies alias chains resolve to their target and nil,
// non-alias, and cyclic inputs are handled safely.
func TestUnwrapAlias(t *testing.T) {
	t.Parallel()

	t.Run("nil node", func(t *testing.T) {
		t.Parallel()
		if got := yamlx.UnwrapAlias(nil); got != nil {
			t.Errorf("UnwrapAlias(nil) = %#v, want nil", got)
		}
	})

	t.Run("non-alias scalar", func(t *testing.T) {
		t.Parallel()
		scalar := &yaml.Node{Kind: yaml.ScalarNode, Value: "plain"}
		if got := yamlx.UnwrapAlias(scalar); got != scalar {
			t.Errorf("UnwrapAlias(scalar) = %p, want %p", got, scalar)
		}
	})

	t.Run("multi-hop alias chain", func(t *testing.T) {
		t.Parallel()
		target := &yaml.Node{Kind: yaml.ScalarNode, Value: "leaf"}
		hop1 := &yaml.Node{Kind: yaml.AliasNode, Alias: target}
		hop2 := &yaml.Node{Kind: yaml.AliasNode, Alias: hop1}
		if got := yamlx.UnwrapAlias(hop2); got != target {
			t.Errorf("UnwrapAlias(chain) = %#v, want target %#v", got, target)
		}
	})

	t.Run("cyclic aliases terminate", func(t *testing.T) {
		t.Parallel()
		a := &yaml.Node{Kind: yaml.AliasNode}
		b := &yaml.Node{Kind: yaml.AliasNode, Alias: a}
		a.Alias = b
		if got := yamlx.UnwrapAlias(a); got == nil {
			t.Error("UnwrapAlias(cycle) = nil, want non-nil node")
		}
	})
}

// TestResolveDanglingAliases verifies dangling aliases are inlined with their
// own comments while retained anchors stay aliases and cycles terminate.
func TestResolveDanglingAliases(t *testing.T) {
	t.Parallel()

	t.Run("nil document", func(t *testing.T) {
		t.Parallel()
		yamlx.ResolveDanglingAliases(nil)
	})

	t.Run("inlines pruned anchor and preserves alias comments", func(t *testing.T) {
		t.Parallel()
		src := []byte(
			"pruned: &dead val # anchor comment\n" +
				"kept: &live ok\n" +
				"from_dead: *dead # alias comment\n" +
				"from_live: *live\n",
		)
		doc, err := yamlx.Parse(src)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		yamlx.DeleteMappingEntry(doc.Content[0], "pruned")

		yamlx.ResolveDanglingAliases(doc)

		out, err := yamlx.Marshal(doc, 2)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		got := string(out)
		if !strings.Contains(got, "from_dead: val # alias comment") {
			t.Errorf("expected inlined value with alias comment, got:\n%s", got)
		}
		if strings.Contains(got, "anchor comment") {
			t.Errorf("pruned anchor comment leaked into output:\n%s", got)
		}
		if !strings.Contains(got, "from_live: *live") {
			t.Errorf("expected retained alias to remain an alias, got:\n%s", got)
		}
	})

	t.Run("inlines nested dangling aliases in pruned container", func(t *testing.T) {
		t.Parallel()
		src := []byte(
			"removed_item: &item hello\n" +
				"removed_list: &list [*item, world]\n" +
				"kept: *list\n",
		)
		doc, err := yamlx.Parse(src)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		yamlx.DeleteMappingEntry(doc.Content[0], "removed_item")
		yamlx.DeleteMappingEntry(doc.Content[0], "removed_list")

		yamlx.ResolveDanglingAliases(doc)

		out, err := yamlx.Marshal(doc, 2)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		reparsed, err := yamlx.Parse(out)
		if err != nil {
			t.Fatalf("reparsing output failed: %v\n%s", err, out)
		}
		val, ok := yamlx.Lookup(reparsed, "kept")
		if !ok || val.Kind != yaml.SequenceNode || len(val.Content) != 2 ||
			val.Content[0].Value != "hello" || val.Content[1].Value != "world" {
			t.Errorf("unexpected reparsed kept node: %#v\n%s", val, out)
		}
	})

	t.Run("cyclic dangling target terminates", func(t *testing.T) {
		t.Parallel()
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Anchor: "loop"}
		selfAlias := &yaml.Node{Kind: yaml.AliasNode, Alias: seq}
		seq.Content = []*yaml.Node{selfAlias}

		root := yamlx.NewMappingNode()
		yamlx.AppendMappingEntry(root, "ref", &yaml.Node{
			Kind:  yaml.AliasNode,
			Alias: seq,
		})
		doc := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}

		yamlx.ResolveDanglingAliases(doc)

		val, ok := yamlx.Lookup(doc, "ref")
		if !ok || val.Kind != yaml.SequenceNode {
			t.Errorf("ref = %#v, want inlined SequenceNode", val)
		}
	})
}
