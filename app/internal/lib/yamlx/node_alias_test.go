package yamlx_test

import (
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
