package pack

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// TestPackRejectsInvalidRequests verifies selection and destination errors
// fail before anything is written.
func TestPackRejectsInvalidRequests(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		params PackParams
		want   error
	}{
		{"no output", PackParams{}, ErrOutputRequired},
		{
			"unknown environment",
			PackParams{Environments: []string{"ghost"}},
			ErrEnvironmentNotDeclared,
		},
		{"unknown project", PackParams{Projects: []string{"nope"}}, ErrProjectNotDeclared},
		{
			"unknown environment with force",
			PackParams{Environments: []string{"ghost"}, Force: true},
			ErrEnvironmentNotDeclared,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newSampleFixture(t)
			parent := t.TempDir()
			if !errors.Is(tt.want, ErrOutputRequired) {
				tt.params.OutDir = filepath.Join(parent, "dist")
			}
			_, err := f.service(t).Pack(tt.params)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if entries, _ := os.ReadDir(parent); len(entries) != 0 {
				t.Errorf("output parent holds %d entries after a failed pack", len(entries))
			}
		})
	}
}

// TestPackFailsOnEmptyInclude verifies an include matching no file fails.
func TestPackFailsOnEmptyInclude(t *testing.T) {
	t.Parallel()
	f := newSampleFixture(t)
	f.project("typo", "env/missing")

	_, err := f.service(t).Pack(PackParams{OutDir: filepath.Join(t.TempDir(), "dist")})
	if err == nil || !strings.Contains(err.Error(), filepath.Join("env", "missing")) {
		t.Fatalf("err = %v, want an empty-include error", err)
	}
}

// TestPackFiltersSecrets verifies the store keeps only values a bundled project
// can resolve to, verbatim and without public keys. Unselected environments,
// overridden defaults, replaced definitions, and schema fields ship nothing.
func TestPackFiltersSecrets(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "development", "production")
	f.ws.ValidateSeverities = map[string]string{"namespaceKeyConflict": "off"}
	f.project("one", "env/base", "env/one")
	f.project("two", "env/two")
	f.write(t, "env/base.yaml", "A: secret://shared/replaced\n")
	f.write(t, "env/one.yaml", testutil.YAML(`
		A: secret://shared/alpha
		L: [secret://Shared/beta]
		E:
		  $default: secret://shared/dead_default
		  development: secret://shared/development
		  production: secret://shared/production
	`))
	f.write(t, "env/two.yaml", testutil.YAML(`
		B:
		  production: secret://shared/beta
		C:
		  $enum: [secret://shared/enum, plain]
		  $default: plain
		D: secret://shared/ghost
		F:
		  $internal: true
		  $default: secret://shared/live_default
	`))
	f.useStore(t, "envx.secrets.yaml", secrets.Group{
		Name:      "Shared",
		PublicKey: "PUBKEY",
		Values: map[string]string{
			"alpha": "a0", "beta": "b0", "production": "p0", "live_default": "l0",
			"unused": "no", "replaced": "no", "dead_default": "no", "development": "no",
			"enum": "no",
		},
	})
	out := filepath.Join(t.TempDir(), "dist")

	f.pack(t, PackParams{Environments: []string{"production"}, OutDir: out})

	want := "Shared/alpha=a0\nShared/beta=b0\n" +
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

// TestPackProtectsLocalEnvFile verifies a forced destination that is or
// contains the local env file is refused, wherever the file lives.
func TestPackProtectsLocalEnvFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		out  func(t *testing.T, f *fixture) string
	}{
		{"default file itself", func(t *testing.T, f *fixture) string {
			f.ws.LocalEnvPath = f.write(t, "envx.local.yaml", "A: b\n")
			return f.ws.LocalEnvPath
		}},
		{"outside the root", func(t *testing.T, f *fixture) string {
			f.ws.LocalEnvPath = writeFile(t, t.TempDir(), "machine.env", "A=b\n")
			return filepath.Dir(f.ws.LocalEnvPath)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newSampleFixture(t)
			out := tt.out(t, f)

			_, err := f.service(t).Pack(PackParams{OutDir: out, Force: true})
			if !errors.Is(err, ErrOutputContainsSource) {
				t.Fatalf("err = %v, want ErrOutputContainsSource", err)
			}
			if _, statErr := os.Stat(f.ws.LocalEnvPath); statErr != nil {
				t.Errorf("local env file lost: %v", statErr)
			}
		})
	}
}

// TestPackNeverBundlesLocalFiles verifies the local env and keys files at their
// default paths stay out of the bundle.
func TestPackNeverBundlesLocalFiles(t *testing.T) {
	t.Parallel()
	f := newSampleFixture(t)
	f.ws.LocalEnvPath = f.write(t, "envx.local.env", "A=b\n")
	f.ws.LocalKeysPath = f.write(t, "envx.local.keys", "age-pq1-private-key:00000000:k\n")
	out := filepath.Join(t.TempDir(), "dist")
	f.pack(t, PackParams{OutDir: out})
	for _, file := range listFiles(t, out) {
		if strings.Contains(file, "local") {
			t.Errorf("bundle holds %s", file)
		}
	}
}

// TestPackOutputDirectoryPolicy verifies non-empty and non-directory
// destinations are refused without force and replaced with it.
func TestPackOutputDirectoryPolicy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, out string)
		force bool
		want  error
	}{
		{"missing", func(*testing.T, string) {}, false, nil},
		{"empty", func(t *testing.T, out string) {
			if err := os.MkdirAll(out, 0o750); err != nil {
				t.Fatal(err)
			}
		}, false, nil},
		{"non-empty", func(t *testing.T, out string) {
			writeFile(t, out, "leftover.txt", "keep\n")
		}, false, ErrOutputNotEmpty},
		{"file", func(t *testing.T, out string) {
			writeFile(t, filepath.Dir(out), filepath.Base(out), "file\n")
		}, false, ErrOutputNotDirectory},
		{"forced non-empty", func(t *testing.T, out string) {
			writeFile(t, out, "leftover.txt", "delete\n")
		}, true, nil},
		{"forced file", func(t *testing.T, out string) {
			writeFile(t, filepath.Dir(out), filepath.Base(out), "file\n")
		}, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newSampleFixture(t)
			parent := t.TempDir()
			out := filepath.Join(parent, "dist")
			tt.setup(t, out)

			_, err := f.service(t).Pack(PackParams{OutDir: out, Force: tt.force})
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if entries, _ := os.ReadDir(parent); len(entries) != 1 {
				t.Errorf("output parent holds %d entries, want only dist", len(entries))
			}
			if tt.want != nil {
				return
			}
			present(t, out, "envx.yaml")
			absent(t, out, "leftover.txt")
		})
	}
}

// TestPackPreservesDestinationOnFailure verifies a forced pack that fails
// while staging leaves the previous bundle intact and no staging behind.
func TestPackPreservesDestinationOnFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		fail func(f *fixture)
	}{
		{"read failure", func(f *fixture) { f.store.readErr = errors.New("boom") }},
		{"export failure", func(f *fixture) { f.store.exportErr = errors.New("boom") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newSampleFixture(t)
			tt.fail(f)
			parent := t.TempDir()
			out := filepath.Join(parent, "dist")
			writeFile(t, out, "envx.yaml", "previous\n")

			if _, err := f.service(t).Pack(PackParams{OutDir: out, Force: true}); err == nil {
				t.Fatal("Pack succeeded, want an error")
			}
			if got := readFile(t, out, "envx.yaml"); got != "previous\n" {
				t.Errorf("previous bundle changed to %q", got)
			}
			if entries, _ := os.ReadDir(parent); len(entries) != 1 {
				t.Errorf("output parent holds %d entries, want only dist", len(entries))
			}
		})
	}
}

// TestPackRejectsOutputContainingSources verifies a forced destination that is
// or contains a source, directly or through a symlink, is refused untouched.
func TestPackRejectsOutputContainingSources(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		out  func(t *testing.T, f *fixture) string
	}{
		{"workspace root", func(_ *testing.T, f *fixture) string { return f.root }},
		{"workspace parent", func(_ *testing.T, f *fixture) string {
			return filepath.Dir(f.root)
		}},
		{"namespace directory", func(_ *testing.T, f *fixture) string {
			return filepath.Join(f.root, "env")
		}},
		{"symlink to root", func(t *testing.T, f *fixture) string {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(f.root, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			return link
		}},
		{"store directory", func(t *testing.T, f *fixture) string {
			f.useStore(t, "vault/secrets.yaml")
			return filepath.Join(f.root, "vault")
		}},
		{"unselected project directory", func(t *testing.T, f *fixture) string {
			f.project("other", "other/x")
			f.write(t, "other/x.yaml", "X: 1\n")
			return filepath.Join(f.root, "other")
		}},
		{"directory of a symlinked source", func(t *testing.T, f *fixture) string {
			shared := writeFile(t, t.TempDir(), "app.yaml", "A: shared\n")
			link := filepath.Join(f.root, "env", "app.yaml")
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(shared, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			return filepath.Join(f.root, "env")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newSampleFixture(t)
			out := tt.out(t, f)

			_, err := f.service(t).Pack(PackParams{
				Projects: []string{"api"},
				OutDir:   out,
				Force:    true,
			})
			if !errors.Is(err, ErrOutputContainsSource) {
				t.Fatalf("err = %v, want ErrOutputContainsSource", err)
			}
			present(t, f.root, "envx.yaml")
			present(t, f.root, "env/app.yaml")
		})
	}
}

// TestPackForceKeepsDirectoryIdentity verifies a forced pack into an existing
// directory swaps its entries, keeping the directory and its mode.
func TestPackForceKeepsDirectoryIdentity(t *testing.T) {
	t.Parallel()
	f := newSampleFixture(t)
	out := filepath.Join(t.TempDir(), "dist")
	// A mode other than the staged 0750 reveals a replaced directory.
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, out, "nested/leftover.txt", "delete\n")
	before, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}

	f.pack(t, PackParams{OutDir: out, Force: true})

	after, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || after.Mode() != before.Mode() {
		t.Errorf("destination replaced: mode %v -> %v", before.Mode(), after.Mode())
	}
	if got := listFiles(t, out); slices.Contains(got, "nested/leftover.txt") ||
		!slices.Contains(got, "envx.yaml") {
		t.Errorf("bundle files = %v, want fresh bundle only", got)
	}
	absent(t, out, scratchName)
}

// TestPackForceReplacesSymlink verifies a forced pack replaces a destination
// symlink itself, leaving the directory it pointed at untouched.
func TestPackForceReplacesSymlink(t *testing.T) {
	t.Parallel()
	f := newSampleFixture(t)
	elsewhere := t.TempDir()
	writeFile(t, elsewhere, "keep.txt", "keep\n")
	out := filepath.Join(t.TempDir(), "dist")
	if err := os.Symlink(elsewhere, out); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	f.pack(t, PackParams{OutDir: out, Force: true})

	if info, err := os.Lstat(out); err != nil || !info.IsDir() {
		t.Errorf("destination is not a directory: %v", err)
	}
	if got := listFiles(t, elsewhere); !slices.Equal(got, []string{"keep.txt"}) {
		t.Errorf("symlink target files = %v, want [keep.txt]", got)
	}
}

// TestPackRefusesInterruptedScratch verifies a scratch directory left by an
// interrupted pack blocks publishing rather than being overwritten.
func TestPackRefusesInterruptedScratch(t *testing.T) {
	t.Parallel()
	f := newSampleFixture(t)
	out := filepath.Join(t.TempDir(), "dist")
	writeFile(t, out, scratchName+"/previous/envx.yaml", "previous\n")

	_, err := f.service(t).Pack(PackParams{OutDir: out, Force: true})
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("err = %v, want an interrupted-pack error", err)
	}
	if got := readFile(t, out, scratchName+"/previous/envx.yaml"); got != "previous\n" {
		t.Errorf("recovery data changed to %q", got)
	}
}
