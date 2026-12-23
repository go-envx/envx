package pack

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// TestPackFiltersSecrets verifies the store keeps only values a bundled project
// can resolve to, verbatim and without public keys. Unselected environments,
// overridden defaults, replaced definitions, and schema fields ship nothing.
func TestPackFiltersSecrets(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "development", "production")
	f.ws.ValidateSeverities = map[string]string{"namespaceKeyConflict": "off"}
	f.project("one", "env/base", "env/one")
	f.project("two", "env/two")
	f.write(t, "env/base.yaml", "A: ${secret://shared/replaced}\n")
	f.write(t, "env/one.yaml", testutil.YAML(`
		A: ${secret://shared/alpha}
		L: ${secret://Shared/beta}
		E:
		  $default: ${secret://shared/dead_default}
		  development: ${secret://shared/development}
		  production: ${secret://shared/production}
	`))
	f.write(t, "env/two.yaml", testutil.YAML(`
		B:
		  production: ${secret://shared/beta}
		C:
		  $enum: ["${secret://shared/enum}", plain]
		  $default: plain
		D: ${secret://shared/ghost}
		F:
		  $internal: true
		  $default: ${secret://shared/live_default}
		G: "x-${secret://shared/inline}-\\${secret://shared/enum}"
		H: secret://shared/bare
		I: \secret://shared/unused
	`))
	f.useStore(t, "envx.secrets.yaml", secrets.Group{
		Name:      "Shared",
		PublicKey: "PUBKEY",
		Values: map[string]string{
			"alpha": "a0", "beta": "b0", "production": "p0", "live_default": "l0",
			"unused": "no", "replaced": "no", "dead_default": "no", "development": "no",
			"enum": "no", "inline": "i0", "bare": "h0",
		},
	})
	out := filepath.Join(t.TempDir(), "dist")

	f.pack(t, PackParams{Environments: []string{"production"}, OutDir: out})

	want := "Shared/alpha=a0\nShared/bare=h0\nShared/beta=b0\nShared/inline=i0\n" +
		"Shared/live_default=l0\nShared/production=p0\n"
	if got := readFile(t, out, "envx.secrets.yaml"); got != want {
		t.Errorf("bundled store = %q, want %q", got, want)
	}
	testutil.AssertPerm(t, filepath.Join(out, "envx.secrets.yaml"), 0o600)
}

// TestPackOmitsStore verifies no store is written without a source store or
// without a stored referenced value.
func TestPackOmitsStore(t *testing.T) {
	t.Parallel()
	t.Run("no source store", func(t *testing.T) {
		t.Parallel()
		f := newSampleFixture(t)
		if err := os.Remove(f.ws.Secrets.SecretsPath); err != nil {
			t.Fatal(err)
		}
		f.store.readErr = errors.New("store must not be read")
		out := filepath.Join(t.TempDir(), "dist")
		f.pack(t, PackParams{OutDir: out})
		absent(t, out, "envx.secrets.yaml")
	})
	t.Run("nothing referenced", func(t *testing.T) {
		t.Parallel()
		f := newSampleFixture(t)
		f.write(t, "env/app.yaml", "A: base\n")
		out := filepath.Join(t.TempDir(), "dist")
		f.pack(t, PackParams{OutDir: out})
		absent(t, out, "envx.secrets.yaml")
		if f.store.exported != nil {
			t.Errorf("exported %v, want no export", f.store.exported)
		}
	})
}

// TestPackRejectsUnusableStore verifies a store path that exists but cannot hold
// a store, or cannot be inspected, fails the pack before anything is written.
func TestPackRejectsUnusableStore(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		path func(t *testing.T) string
		want error
	}{
		{"directory", func(t *testing.T) string { return t.TempDir() }, ErrStoreNotFile},
		{"invalid path", func(*testing.T) string { return "store\x00.yaml" }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newSampleFixture(t)
			f.ws.Secrets.SecretsPath = tt.path(t)
			parent := t.TempDir()

			_, err := f.service(t).Pack(PackParams{OutDir: filepath.Join(parent, "dist")})
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if entries, _ := os.ReadDir(parent); len(entries) != 0 {
				t.Errorf("output parent holds %d entries after a failed pack", len(entries))
			}
		})
	}
}
