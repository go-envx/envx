package pack

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestPackSelectsEnvironmentsInDeclaredOrder verifies environments default to
// all declared and keep declared order, since the first is the default.
func TestPackSelectsEnvironmentsInDeclaredOrder(t *testing.T) {
	t.Parallel()
	for _, requested := range [][]string{nil, {"production", "development"}} {
		f := newSampleFixture(t)
		out := filepath.Join(t.TempDir(), "dist")
		result := f.pack(t, PackParams{Environments: requested, OutDir: out})
		want := []string{"development", "production"}
		if !slices.Equal(result.Environments, want) {
			t.Errorf("environments for %v = %v, want %v", requested, result.Environments, want)
		}
		if got := loadWorkspace(t, out).Environments; !slices.Equal(got, want) {
			t.Errorf("manifest environments for %v = %v, want %v", requested, got, want)
		}
	}
}
