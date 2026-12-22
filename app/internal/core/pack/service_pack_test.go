package pack

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	workspacefilestore "github.com/go-envx/envx/v3/app/internal/core/workspace/filestore"
	"github.com/go-envx/envx/v3/app/internal/testutil"
	"gopkg.in/yaml.v3"
)

// TestPackWritesPerProjectDirectories verifies each project's selected files
// land in its own directory beside a root manifest and store, and a namespace
// both projects include is copied into each.
func TestPackWritesPerProjectDirectories(t *testing.T) {
	t.Parallel()
	f := newSampleFixture(t)
	f.write(t, "envx.local.env", "REGION=eu\n")
	f.write(t, "envx.local.keys", "age-pq1-private-key:00000000:PRIVATE\n")
	out := filepath.Join(t.TempDir(), "dist")

	result := f.pack(t, PackParams{Environments: []string{"production"}, OutDir: out})

	want := []string{
		"api/api.yaml",
		"api/app.yaml",
		"envx.secrets.yaml",
		"envx.yaml",
		"web/app.yaml",
	}
	if got := listFiles(t, out); !slices.Equal(got, want) {
		t.Errorf("bundle files = %v, want %v", got, want)
	}
	if !slices.Equal(result.Files, want) {
		t.Errorf("result files = %v, want %v", result.Files, want)
	}
	if result.OutDir != out || result.ManifestFile != "envx.yaml" {
		t.Errorf("result = %+v, want OutDir %s and envx.yaml", result, out)
	}
	if !slices.Equal(result.Projects, []string{"api", "web"}) {
		t.Errorf("projects = %v, want [api web]", result.Projects)
	}
	pruned := readFile(t, out, "api/app.yaml")
	if strings.Contains(pruned, "development:") {
		t.Errorf("pruned namespace still contains unselected development:\n%s", pruned)
	}
	keeps := []string{
		"# Shared app config", "$default: base", "production: prod", "$internal: true",
	}
	for _, keep := range keeps {
		if !strings.Contains(pruned, keep) {
			t.Errorf("pruned namespace missing %q:\n%s", keep, pruned)
		}
	}
	secretsOut := readFile(t, out, "envx.secrets.yaml")
	if strings.Contains(secretsOut, "dev/token") ||
		!strings.Contains(secretsOut, "shared/token=t0k") {
		t.Errorf("bundled secrets = %q, want only production secret", secretsOut)
	}
}

// TestPackRewritesManifestIncludes verifies includes point at per-project paths.
func TestPackRewritesManifestIncludes(t *testing.T) {
	t.Parallel()
	f := newSampleFixture(t)
	out := filepath.Join(t.TempDir(), "dist")

	f.pack(t, PackParams{OutDir: out})

	projects := manifestProjects(t, out)
	if got := projects["api"]; !slices.Equal(got, []string{"api/app", "api/api"}) {
		t.Errorf("api includes = %v, want [api/app api/api]", got)
	}
	if got := projects["web"]; !slices.Equal(got, []string{"web/app"}) {
		t.Errorf("web includes = %v, want [web/app]", got)
	}
}

// TestPackNamesFiles verifies basename collisions across and within projects,
// unsafe project names, and includes outside the workspace each produce distinct,
// safe bundle paths.
func TestPackNamesFiles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		projects map[string][]string
		files    map[string]string
		want     map[string][]string
		contents map[string]string
	}{
		{
			name:     "same basename in two projects",
			projects: map[string][]string{"one": {"env/app"}, "two": {"svc/app"}},
			files:    map[string]string{"env/app.yaml": "A: 1\n", "svc/app.yaml": "A: 2\n"},
			want:     map[string][]string{"one": {"one/app"}, "two": {"two/app"}},
			contents: map[string]string{"one/app.yaml": "A: 1\n", "two/app.yaml": "A: 2\n"},
		},
		{
			name:     "same basename in one project",
			projects: map[string][]string{"one": {"env/app", "svc/app"}},
			files:    map[string]string{"env/app.yaml": "A: 1\n", "svc/app.yaml": "A: 2\n"},
			want:     map[string][]string{"one": {"one/app", "one/app-2"}},
			contents: map[string]string{"one/app.yaml": "A: 1\n", "one/app-2.yaml": "A: 2\n"},
		},
		{
			name:     "unsafe project name",
			projects: map[string][]string{"team/api": {"env/app"}},
			files:    map[string]string{"env/app.yaml": "A: 1\n"},
			want:     map[string][]string{"team/api": {"team_api/app"}},
			contents: map[string]string{"team_api/app.yaml": "A: 1\n"},
		},
		{
			name:     "include outside the workspace",
			projects: map[string][]string{"escape": {"../outside"}},
			files:    map[string]string{"../outside.yaml": "X: 1\n"},
			want:     map[string][]string{"escape": {"escape/outside"}},
			contents: map[string]string{"escape/outside.yaml": "X: 1\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "production")
			f.root = filepath.Join(f.root, "workspace")
			f.ws.Root = f.root
			f.ws.Path = f.write(t, "envx.yaml", manifestFor(tt.projects))
			for name, includes := range tt.projects {
				f.project(name, includes...)
			}
			for rel, body := range tt.files {
				f.write(t, rel, body)
			}
			out := filepath.Join(t.TempDir(), "dist")

			f.pack(t, PackParams{OutDir: out})

			got := manifestProjects(t, out)
			if !maps.EqualFunc(got, tt.want, slices.Equal[[]string]) {
				t.Errorf("manifest projects = %v, want %v", got, tt.want)
			}
			for rel, body := range tt.contents {
				if got := readFile(t, out, rel); got != body {
					t.Errorf("%s = %q, want %q", rel, got, body)
				}
			}
		})
	}
}

// TestPackSelectsEnvironmentsAndProjects verifies selections narrow environments
// and projects, default to everything, and prune the manifest.
func TestPackSelectsEnvironmentsAndProjects(t *testing.T) {
	t.Parallel()
	t.Run("all by default", func(t *testing.T) {
		t.Parallel()
		f := newSampleFixture(t)
		out := filepath.Join(t.TempDir(), "dist")
		result := f.pack(t, PackParams{OutDir: out})
		if !slices.Equal(result.Environments, []string{"development", "production"}) {
			t.Errorf("environments = %v, want all declared", result.Environments)
		}
		present(t, out, "api/app.yaml")
		present(t, out, "api/api.yaml")
		present(t, out, "web/app.yaml")
		got := readFile(t, out, "api/app.yaml")
		if !strings.Contains(got, "development: dev") ||
			!strings.Contains(got, "production: prod") {
			t.Errorf("api/app.yaml missing environments:\n%s", got)
		}
	})
	t.Run("declared order", func(t *testing.T) {
		t.Parallel()
		f := newSampleFixture(t)
		out := filepath.Join(t.TempDir(), "dist")
		result := f.pack(t, PackParams{
			Environments: []string{"production", "development"},
			OutDir:       out,
		})
		if !slices.Equal(result.Environments, []string{"development", "production"}) {
			t.Errorf("environments = %v, want declared order", result.Environments)
		}
	})
	t.Run("manifest declares only selected environments", func(t *testing.T) {
		t.Parallel()
		f := newSampleFixture(t)
		out := filepath.Join(t.TempDir(), "dist")
		f.pack(t, PackParams{Environments: []string{"production"}, OutDir: out})
		var doc struct {
			Environments []string `yaml:"environments"`
		}
		if err := yaml.Unmarshal([]byte(readFile(t, out, "envx.yaml")), &doc); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(doc.Environments, []string{"production"}) {
			t.Errorf("manifest environments = %v, want [production]", doc.Environments)
		}
	})
	t.Run("one project", func(t *testing.T) {
		t.Parallel()
		f := newSampleFixture(t)
		out := filepath.Join(t.TempDir(), "dist")
		f.pack(t, PackParams{Projects: []string{"web"}, OutDir: out})
		present(t, out, "web/app.yaml")
		absent(t, out, "api")
		got := manifestProjects(t, out)
		if _, ok := got["api"]; ok || len(got) != 1 {
			t.Errorf("manifest projects = %v, want only web", got)
		}
	})
}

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
	if err == nil || !strings.Contains(err.Error(), "env/missing") {
		t.Fatalf("err = %v, want an empty-include error", err)
	}
}

// TestPackFiltersSecrets verifies the store keeps only referenced values from
// the union of selected projects, verbatim and without public keys.
func TestPackFiltersSecrets(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "production")
	f.project("one", "env/one")
	f.project("two", "env/two")
	f.write(t, "env/one.yaml", testutil.YAML(`
		A: secret://shared/alpha
		L: [secret://Shared/beta]
	`))
	f.write(t, "env/two.yaml", testutil.YAML(`
		B:
		  production: secret://shared/beta
		D: secret://shared/ghost
	`))
	f.useStore(t, "envx.secrets.yaml", secrets.Group{
		Name:      "Shared",
		PublicKey: "PUBKEY",
		Values:    map[string]string{"alpha": "a0", "beta": "b0", "gamma": "g0"},
	})
	f.write(t, "envx.yaml", manifestFor(map[string][]string{
		"one": {"env/one"}, "two": {"env/two"},
	}))
	out := filepath.Join(t.TempDir(), "dist")

	f.pack(t, PackParams{OutDir: out})

	want := "Shared/alpha=a0\nShared/beta=b0\n"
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

// TestPackStandardizesManifest verifies the bundle uses default filenames and
// drops an explicit secrets path, removing a secrets block left empty.
func TestPackStandardizesManifest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		block      string
		keepCipher bool
	}{
		{
			name: "keeps other settings",
			block: testutil.YAML(`
				secrets:
				  path: private/vault.yaml
				  cipher: nacl-box
			`),
			keepCipher: true,
		},
		{
			name: "drops empty block",
			block: testutil.YAML(`
				secrets:
				  path: private/vault.yaml
			`),
			keepCipher: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "production")
			f.ws.Path = f.write(t, "config.yaml",
				"environments: [production]\n"+tt.block+testutil.YAML(`
					projects:
					  app:
					    includes: [env/app]
				`),
			)
			f.project("app", "env/app")
			f.write(t, "env/app.yaml", "TOKEN: secret://shared/token\n")
			f.useStore(t, "private/vault.yaml", secrets.Group{
				Name: "shared", Values: map[string]string{"token": "t0k"},
			})
			out := filepath.Join(t.TempDir(), "dist")

			f.pack(t, PackParams{OutDir: out})

			if got := listFiles(t, out); !slices.Equal(
				got, []string{"app/app.yaml", "envx.secrets.yaml", "envx.yaml"},
			) {
				t.Errorf("bundle files = %v", got)
			}
			manifest := readFile(t, out, "envx.yaml")
			if strings.Contains(manifest, "vault.yaml") {
				t.Errorf("manifest kept the source secrets path:\n%s", manifest)
			}
			if got := strings.Contains(manifest, "cipher:"); got != tt.keepCipher {
				t.Errorf("cipher kept = %t, want %t:\n%s", got, tt.keepCipher, manifest)
			}
			if got := strings.Contains(manifest, "secrets:"); got != tt.keepCipher {
				t.Errorf("secrets block kept = %t, want %t:\n%s", got, tt.keepCipher, manifest)
			}
		})
	}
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

// TestPackDropsLocalPaths verifies the bundle manifest drops localEnvPath and
// localKeysPath.
func TestPackDropsLocalPaths(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "production")
	f.ws.Path = f.write(t, "envx.yaml", testutil.YAML(`
		environments: [production]
		localEnvPath: ../machine.env
		localKeysPath: ../machine.keys
		projects:
		  app:
		    includes: [env/app]
	`))
	f.project("app", "env/app")
	f.write(t, "env/app.yaml", "A: b\n")
	out := filepath.Join(t.TempDir(), "dist")

	f.pack(t, PackParams{OutDir: out})

	manifest := readFile(t, out, "envx.yaml")
	if strings.Contains(manifest, "localEnvPath") ||
		strings.Contains(manifest, "localKeysPath") {
		t.Errorf("manifest kept a local path:\n%s", manifest)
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

// TestPackRejectsUndeclaredEnvironmentInNamespace verifies pack validates each
// source namespace against all declared environments before pruning, so a
// misspelled environment fails instead of being silently discarded.
func TestPackRejectsUndeclaredEnvironmentInNamespace(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "development", "production")
	f.ws.Path = f.write(t, "envx.yaml", testutil.YAML(`
		environments: [development, production]
		projects:
		  api:
		    includes: [env/app]
	`))
	f.project("api", "env/app")
	f.write(t, "env/app.yaml", testutil.YAML(`
		port:
		  $default: 1234
		  producton: 5678
	`))

	out := filepath.Join(t.TempDir(), "dist")
	_, err := f.service(t).Pack(PackParams{
		OutDir:       out,
		Environments: []string{"production"},
	})
	if err == nil {
		t.Fatal("Pack succeeded with undeclared environment in namespace, want error")
	}
	if !strings.Contains(err.Error(), `undeclared environment "producton"`) {
		t.Errorf("Pack error = %q, want undeclared environment error", err)
	}
}

// TestPackTrimsProviderEnvironments verifies pack prunes unselected
// environment keys from secrets.bws.project and secrets.passwordstate.listId
// so the packed manifest passes workspace validation.
func TestPackTrimsProviderEnvironments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		secretsBlock string
		selected     []string
		wantContains []string
		wantAbsent   []string
	}{
		{
			name: "keeps selected bws and passwordstate entries",
			secretsBlock: testutil.YAML(`
				secrets:
				  bws:
				    timeout: 20s
				    project:
				      development: dev-proj
				      production: prod-proj
				  passwordstate:
				    url: https://passwords.example.com
				    listId:
				      development: 100
				      production: 200
			`),
			selected:     []string{"production"},
			wantContains: []string{"prod-proj", "200", "timeout: 20s"},
			wantAbsent:   []string{"dev-proj", "development:"},
		},
		{
			name: "drops provider block when no selected environment remains",
			secretsBlock: testutil.YAML(`
				secrets:
				  bws:
				    project:
				      development: dev-proj
			`),
			selected:   []string{"production"},
			wantAbsent: []string{"bws:", "project:", "dev-proj", "secrets:"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "development", "production")
			f.ws.Path = f.write(t, "envx.yaml",
				"environments: [development, production]\n"+tt.secretsBlock+testutil.YAML(`
					projects:
					  api:
					    includes: [env/app]
				`),
			)
			f.project("api", "env/app")
			f.write(t, "env/app.yaml", "port: 8080\n")

			out := filepath.Join(t.TempDir(), "dist")
			f.pack(t, PackParams{OutDir: out, Environments: tt.selected})

			manifest := readFile(t, out, "envx.yaml")
			for _, sub := range tt.wantContains {
				if !strings.Contains(manifest, sub) {
					t.Errorf("packed manifest missing %q:\n%s", sub, manifest)
				}
			}
			for _, sub := range tt.wantAbsent {
				if strings.Contains(manifest, sub) {
					t.Errorf("packed manifest should not contain %q:\n%s", sub, manifest)
				}
			}

			repo, err := workspacefilestore.New(workspacefilestore.Params{
				Path: filepath.Join(out, "envx.yaml"),
			})
			if err != nil {
				t.Fatalf("workspacefilestore.New: %v", err)
			}
			ws, err := repo.Load()
			if err != nil {
				t.Fatalf("loading packed manifest failed: %v\n%s", err, manifest)
			}
			if err := ws.Validate(); err != nil {
				t.Fatalf("packed workspace Validate() failed: %v\n%s", err, manifest)
			}
		})
	}
}

// TestPackTrimsDefaultEnvironments verifies pack removes workspace- and
// project-level settings.env entries that point to an excluded environment,
// while preserving retained defaults and unrelated settings.
func TestPackTrimsDefaultEnvironments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		manifest     string
		selected     []string
		projects     []string
		wantContains []string
		wantAbsent   []string
		wantWSEnv    string
		wantAPIEnv   string
	}{
		{
			name: "drops excluded workspace and project defaults",
			manifest: testutil.YAML(`
				environments: [development, production]
				settings:
				  env: development
				projects:
				  api:
				    includes: [env/app]
				    settings:
				      env: development
				      prefix: api
			`),
			selected:     []string{"production"},
			wantContains: []string{"prefix: api"},
			wantAbsent:   []string{"env: development"},
		},
		{
			name: "keeps selected workspace and project defaults",
			manifest: testutil.YAML(`
				environments: [development, production]
				settings:
				  env: production
				projects:
				  api:
				    includes: [env/app]
				    settings:
				      env: production
			`),
			selected:     []string{"production"},
			wantContains: []string{"env: production"},
			wantWSEnv:    "production",
			wantAPIEnv:   "production",
		},
		{
			name: "drops aliased excluded defaults without leaving dangling anchors",
			manifest: testutil.YAML(`
				environments: [development, production]
				settings:
				  env: &default development
				projects:
				  api:
				    includes: [env/app]
				    settings:
				      env: *default
			`),
			selected:   []string{"production"},
			wantAbsent: []string{"default", "development"},
		},
		{
			name: "inlines retained alias when anchor lived in excluded project",
			manifest: testutil.YAML(`
				environments: [development, production]
				projects:
				  web:
				    includes: [env/app]
				    settings:
				      env: &prod production
				  api:
				    includes: [env/app]
				    settings:
				      env: *prod
			`),
			selected:     []string{"production"},
			projects:     []string{"api"},
			wantContains: []string{"env: production"},
			wantAbsent:   []string{"*prod", "&prod"},
			wantAPIEnv:   "production",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "development", "production")
			f.ws.Path = f.write(t, "envx.yaml", tt.manifest)
			f.project("api", "env/app")
			if len(tt.projects) > 0 {
				f.project("web", "env/app")
			}
			f.write(t, "env/app.yaml", "port: 8080\n")

			out := filepath.Join(t.TempDir(), "dist")
			f.pack(t, PackParams{
				OutDir:       out,
				Environments: tt.selected,
				Projects:     tt.projects,
			})

			manifest := readFile(t, out, "envx.yaml")
			for _, sub := range tt.wantContains {
				if !strings.Contains(manifest, sub) {
					t.Errorf("packed manifest missing %q:\n%s", sub, manifest)
				}
			}
			for _, sub := range tt.wantAbsent {
				if strings.Contains(manifest, sub) {
					t.Errorf("packed manifest should not contain %q:\n%s", sub, manifest)
				}
			}

			repo, err := workspacefilestore.New(workspacefilestore.Params{
				Path: filepath.Join(out, "envx.yaml"),
			})
			if err != nil {
				t.Fatalf("workspacefilestore.New: %v", err)
			}
			ws, err := repo.Load()
			if err != nil {
				t.Fatalf("loading packed manifest failed: %v\n%s", err, manifest)
			}
			if err := ws.Validate(); err != nil {
				t.Fatalf("packed workspace Validate() failed: %v\n%s", err, manifest)
			}
			gotWSEnv := ""
			if ws.Settings.Env != nil {
				gotWSEnv = *ws.Settings.Env
			}
			if gotWSEnv != tt.wantWSEnv {
				t.Errorf("ws.Settings.Env = %q, want %q", gotWSEnv, tt.wantWSEnv)
			}
			gotAPIEnv := ""
			if ws.Projects["api"].Settings.Env != nil {
				gotAPIEnv = *ws.Projects["api"].Settings.Env
			}
			if gotAPIEnv != tt.wantAPIEnv {
				t.Errorf("api.Settings.Env = %q, want %q", gotAPIEnv, tt.wantAPIEnv)
			}
		})
	}
}

// TestPackIgnoresSchemaMetadataSecretReferences verifies secret-shaped values
// in schema metadata ($enum, $pattern) are not exported to envx.secrets.yaml,
// while references in shorthand, $default, and retained environments are.
func TestPackIgnoresSchemaMetadataSecretReferences(t *testing.T) {
	t.Parallel()

	f := newFixture(t, "development", "production")
	f.ws.Path = f.write(t, "envx.yaml", testutil.YAML(`
		environments: [development, production]
		projects:
		  api:
		    includes: [env/app]
	`))
	f.project("api", "env/app")
	f.write(t, "env/app.yaml", testutil.YAML(`
		shorthand_secret: secret://app/shorthand
		default_secret:
		  $default: secret://app/default
		env_secret:
		  production: secret://app/prod
		enum_only:
		  $enum: [secret://app/from_enum, plain]
		  $default: plain
		pattern_only:
		  $pattern: 'secret://app/from_pattern'
		  $default: other
	`))
	f.useStore(t, "envx.secrets.yaml", secrets.Group{
		Name: "app",
		Values: map[string]string{
			"shorthand":    "v1",
			"default":      "v2",
			"prod":         "v3",
			"from_enum":    "leaked-enum",
			"from_pattern": "leaked-pattern",
		},
	})

	out := filepath.Join(t.TempDir(), "dist")
	f.pack(t, PackParams{OutDir: out, Environments: []string{"production"}})

	exported := readFile(t, out, "envx.secrets.yaml")
	for _, want := range []string{"app/shorthand=v1", "app/default=v2", "app/prod=v3"} {
		if !strings.Contains(exported, want) {
			t.Errorf("bundled secrets missing %q:\n%s", want, exported)
		}
	}
	for _, unwanted := range []string{"from_enum", "from_pattern"} {
		if strings.Contains(exported, unwanted) {
			t.Errorf("bundled secrets unexpectedly exported %q:\n%s", unwanted, exported)
		}
	}
}

// TestPackRewritesAliasedIncludes verifies pack materializes independent
// bundle-relative include lists when projects use YAML aliases for an entire
// includes sequence or individual include paths.
func TestPackRewritesAliasedIncludes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		manifest     string
		projects     map[string][]string
		selectedProj []string
		wantIncludes map[string][]string
		wantAbsent   []string
	}{
		{
			name: "alias whose anchor belongs to excluded project",
			manifest: testutil.YAML(`
				environments: [development, production]
				projects:
				  web:
				    includes: &shared [env/common]
				  api:
				    includes: *shared
			`),
			projects: map[string][]string{
				"web": {"env/common"},
				"api": {"env/common"},
			},
			selectedProj: []string{"api"},
			wantIncludes: map[string][]string{
				"api": {"api/common"},
			},
			wantAbsent: []string{"*shared", "&shared"},
		},
		{
			name: "two retained projects sharing an anchored include sequence",
			manifest: testutil.YAML(`
				environments: [development, production]
				projects:
				  web:
				    includes: &shared [env/common]
				  api:
				    includes: *shared
			`),
			projects: map[string][]string{
				"web": {"env/common"},
				"api": {"env/common"},
			},
			wantIncludes: map[string][]string{
				"web": {"web/common"},
				"api": {"api/common"},
			},
			wantAbsent: []string{"*shared", "&shared"},
		},
		{
			name: "individual aliased include paths",
			manifest: testutil.YAML(`
				environments: [development, production]
				projects:
				  web:
				    includes:
				      - &common env/common
				      - env/web
				  api:
				    includes:
				      - *common
				      - env/api
			`),
			projects: map[string][]string{
				"web": {"env/common", "env/web"},
				"api": {"env/common", "env/api"},
			},
			wantIncludes: map[string][]string{
				"web": {"web/common", "web/web"},
				"api": {"api/common", "api/api"},
			},
			wantAbsent: []string{"*common", "&common"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "development", "production")
			f.ws.Path = f.write(t, "envx.yaml", tt.manifest)
			for proj, incs := range tt.projects {
				f.project(proj, incs...)
			}
			f.write(t, "env/common.yaml", "port: 8080\n")
			f.write(t, "env/web.yaml", "web_var: web\n")
			f.write(t, "env/api.yaml", "api_var: api\n")

			out := filepath.Join(t.TempDir(), "dist")
			f.pack(t, PackParams{
				OutDir:       out,
				Environments: []string{"production"},
				Projects:     tt.selectedProj,
			})

			manifest := readFile(t, out, "envx.yaml")
			for _, sub := range tt.wantAbsent {
				if strings.Contains(manifest, sub) {
					t.Errorf("packed manifest should not contain %q:\n%s", sub, manifest)
				}
			}

			repo, err := workspacefilestore.New(workspacefilestore.Params{
				Path: filepath.Join(out, "envx.yaml"),
			})
			if err != nil {
				t.Fatalf("workspacefilestore.New: %v", err)
			}
			ws, err := repo.Load()
			if err != nil {
				t.Fatalf("loading packed manifest failed: %v\n%s", err, manifest)
			}
			if err := ws.Validate(); err != nil {
				t.Fatalf("packed workspace Validate() failed: %v\n%s", err, manifest)
			}
			if len(ws.Projects) != len(tt.wantIncludes) {
				t.Fatalf("packed projects = %d, want %d\n%s",
					len(ws.Projects), len(tt.wantIncludes), manifest)
			}
			for proj, want := range tt.wantIncludes {
				got := ws.Projects[proj].Includes
				if !slices.Equal(got, want) {
					t.Errorf("project %q includes = %v, want %v\n%s",
						proj, got, want, manifest)
				}
				for _, inc := range got {
					p := filepath.Join(out, filepath.FromSlash(inc)+".yaml")
					if _, err := os.Stat(p); err != nil {
						t.Errorf("expected packed namespace %s: %v", p, err)
					}
				}
			}
		})
	}
}

// TestNewRequiresDependencies verifies construction rejects missing adapters
// and unresolved include paths.
func TestNewRequiresDependencies(t *testing.T) {
	t.Parallel()
	unresolved := workspace.Workspace{Projects: map[string]workspace.Project{
		"app": {Includes: []string{"env/app"}},
	}}
	tests := []struct {
		name string
		ws   workspace.Workspace
		deps Dependencies
	}{
		{"no store", workspace.Workspace{}, Dependencies{}},
		{"unresolved includes", unresolved, Dependencies{Secrets: newMemSecrets()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := New(tt.ws, tt.deps); err == nil {
				t.Error("New succeeded, want an error")
			}
		})
	}
}

// manifestFor returns a manifest declaring production and projects.
func manifestFor(projects map[string][]string) string {
	var b strings.Builder
	b.WriteString("environments: [production]\nprojects:\n")
	for _, name := range slices.Sorted(maps.Keys(projects)) {
		quoted := make([]string, len(projects[name]))
		for i, include := range projects[name] {
			quoted[i] = fmt.Sprintf("'%s'", include)
		}
		fmt.Fprintf(&b, "  %q:\n    includes: [%s]\n", name, strings.Join(quoted, ", "))
	}
	return b.String()
}
