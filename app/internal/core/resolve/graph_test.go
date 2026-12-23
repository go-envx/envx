package resolve

import (
	"fmt"
	"strings"
	"testing"
)

// TestHostBreaksCycle verifies a host value ends a cycle it replaces a member
// of, while a variable still counts as secret through the replaced text.
func TestHostBreaksCycle(t *testing.T) {
	t.Parallel()

	f := newFixture(`
		a: "${B}"
		b: "${A}${secret://x/y}"
		c: "${D}"
		d: "${C}"
		plain: x
	`, "B=host")
	f.secrets = map[string]string{"secret://x/y": "s"}
	resolved := f.resolve(t, true)
	for key, want := range map[string]struct {
		text           string
		secret, failed bool
	}{
		"A": {text: "host", secret: true}, "B": {text: "host", secret: true},
		"C": {failed: true}, "D": {failed: true}, "PLAIN": {text: "x"},
	} {
		got := resolved.Variable(find(t, resolved.Declared, key))
		if got.Evaluation.Value != want.text || got.Secret != want.secret ||
			(got.Err != nil) != want.failed {
			t.Errorf("%s = %+v, want %+v", key, got, want)
		}
	}
}

// BenchmarkResolve measures evaluating every variable of long chains and of
// many variables that share their dependencies.
func BenchmarkResolve(b *testing.B) {
	chain := func(n int) string {
		var yaml strings.Builder
		yaml.WriteString("v0: x\n")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&yaml, "v%d: \"${V%d}\"\n", i, i-1)
		}
		return yaml.String()
	}
	shared := func(n int) string {
		var yaml strings.Builder
		yaml.WriteString("v0: x\nv1: x\n")
		for i := 2; i < n; i++ {
			fmt.Fprintf(&yaml, "v%d: \"${V%d}${V%d}\"\n", i, i/2, i/2-1)
		}
		return yaml.String()
	}
	for _, shape := range []struct {
		name string
		yaml func(int) string
	}{{"chain", chain}, {"shared", shared}} {
		for _, n := range []int{100, 1000} {
			b.Run(fmt.Sprintf("%s/%d", shape.name, n), func(b *testing.B) {
				declared := newFixture(shape.yaml(n)).declare(b, DeclareParams{})
				for b.Loop() {
					resolved, err := declared.Resolve(false)
					if err != nil {
						b.Fatal(err)
					}
					for _, declaration := range declared.All() {
						resolved.Variable(declaration)
					}
				}
			})
		}
	}
}
