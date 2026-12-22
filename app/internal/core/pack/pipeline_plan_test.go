package pack

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// packFiles packs f and returns the content of every bundle file by name.
func (f *fixture) packFiles(t *testing.T, params PackParams) map[string]string {
	t.Helper()
	params.OutDir = filepath.Join(t.TempDir(), "dist")
	result := f.pack(t, params)
	files := listFiles(t, params.OutDir)
	if !slices.Equal(result.Files, files) {
		t.Errorf("result files = %v, want the published %v", result.Files, files)
	}
	contents := make(map[string]string, len(files))
	for _, file := range files {
		contents[file] = readFile(t, params.OutDir, file)
	}
	return contents
}

// checkFiles reports every difference between two bundles.
func checkFiles(t *testing.T, got, want map[string]string) {
	t.Helper()
	names := slices.Sorted(maps.Keys(got))
	if wantNames := slices.Sorted(maps.Keys(want)); !slices.Equal(names, wantNames) {
		t.Errorf("bundle files = %v, want %v", names, wantNames)
	}
	for name, body := range want {
		if got[name] != body {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got[name], body)
		}
	}
}

// TestPackWritesMinimalBundle verifies the exact files generated for one
// environment and for a narrower project selection.
func TestPackWritesMinimalBundle(t *testing.T) {
	t.Parallel()
	web := testutil.YAML(`
		a: prod
		token:
		  $internal: true
		  production: secret://shared/token
	`)
	t.Run("all projects", func(t *testing.T) {
		t.Parallel()
		got := newSampleFixture(t).packFiles(t, PackParams{
			Environments: []string{"production"},
		})
		checkFiles(t, got, map[string]string{
			"api.yaml": testutil.YAML(`
				a: prod
				b: base
				token:
				  $internal: true
				  production: secret://shared/token
			`),
			"web.yaml":          web,
			"envx.secrets.yaml": "shared/token=t0k\n",
			"envx.yaml": testutil.YAML(`
				environments:
				  - production
				projects:
				  api:
				    includes:
				      - api
				  web:
				    includes:
				      - web
				validate:
				  publicKeyIsMissing: "off"
			`),
		})
	})
	t.Run("one project", func(t *testing.T) {
		t.Parallel()
		got := newSampleFixture(t).packFiles(t, PackParams{
			Environments: []string{"production"},
			Projects:     []string{"web"},
		})
		checkFiles(t, got, map[string]string{
			"web.yaml":          web,
			"envx.secrets.yaml": "shared/token=t0k\n",
			"envx.yaml": testutil.YAML(`
				environments:
				  - production
				projects:
				  web:
				    includes:
				      - web
				validate:
				  publicKeyIsMissing: "off"
			`),
		})
	})
}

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

// TestPackReducesManifest verifies the bundle manifest is trimmed to the
// selection however the source expresses it, keeps unrelated settings, and
// leaves a provider enabled after its last environment entry is dropped.
func TestPackReducesManifest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.load(t, testutil.YAML(`
		environments: [development, production]
		localEnvPath: ../machine.env
		settings:
		  env: &default development
		  delimiter: ";"
		projects:
		  api: &api
		    includes: &shared [env/app]
		    settings:
		      env: *default
		      prefix: api
		  jobs:
		    includes: *shared
		    settings: {env: production}
		  worker:
		    <<: *api
		secrets:
		  path: private/vault.yaml
		  bws:
		    project: {development: dev-proj}
		  passwordstate:
		    url: https://passwords.example.com
		    listId: {development: 100, production: 200}
	`))
	f.write(t, "env/app.yaml", "port: 8080\n")

	got := f.packFiles(t, PackParams{
		Environments: []string{"production"},
		Projects:     []string{"jobs", "worker"},
	})

	checkFiles(t, got, map[string]string{
		"jobs.yaml":   "port: \"8080\"\n",
		"worker.yaml": "port: \"8080\"\n",
		"envx.yaml": testutil.YAML(`
			environments:
			  - production
			settings:
			  delimiter: ";"
			projects:
			  jobs:
			    includes:
			      - jobs
			    settings:
			      env: production
			  worker:
			    includes:
			      - worker
			    settings:
			      prefix: api
			secrets:
			  bws: {}
			  passwordstate:
			    url: https://passwords.example.com
			    listId:
			      production: 200
		`),
	})
	if got := f.ws.Settings.Env; got == nil || *got != "development" {
		t.Errorf("source default environment = %v, want it unmodified", got)
	}
	if ids := f.ws.Secrets.Providers.Passwordstate.ListIDs; len(ids) != 2 {
		t.Errorf("source list IDs = %v, want them unmodified", ids)
	}
}

// TestPackUsesDefaultFilenames verifies a renamed manifest and store are
// published under the names a bundle is discovered by.
func TestPackUsesDefaultFilenames(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "production")
	f.ws.Path = f.write(t, "config.yaml", "")
	f.project("app", "env/app")
	f.write(t, "env/app.yaml", "TOKEN: secret://shared/token\n")
	f.useStore(t, "private/vault.yaml", secrets.Group{
		Name: "shared", Values: map[string]string{"token": "t0k"},
	})
	got := slices.Sorted(maps.Keys(f.packFiles(t, PackParams{})))
	if want := []string{"app.yaml", "envx.secrets.yaml", "envx.yaml"}; !slices.Equal(
		got, want,
	) {
		t.Errorf("bundle files = %v, want %v", got, want)
	}
}

// TestPackMergesIncludes verifies a later include replaces a variable as a
// whole when conflicts are allowed, and includes resolve to the same files a
// run reads, whatever their names.
func TestPackMergesIncludes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "production")
	f.root = filepath.Join(f.root, "workspace")
	f.ws.ValidateSeverities = map[string]string{"namespaceKeyConflict": "warn"}
	f.project("app", "env/app", "svc/app.yaml", "../outside", "env/odd.yaml.yaml")
	f.write(t, "env/app.yaml", "port: {$type: port, $default: 1}\nkept: env\n")
	f.write(t, "svc/app.yaml", "PORT: 2\n")
	f.write(t, "../outside.yaml", "outside: 3\n")
	f.write(t, "env/odd.yaml.yaml", "odd: 4\n")

	got := f.packFiles(t, PackParams{})["app.yaml"]
	want := "kept: env\nodd: \"4\"\noutside: \"3\"\nPORT: \"2\"\n"
	if got != want {
		t.Errorf("app.yaml:\n%s\nwant:\n%s", got, want)
	}
}

// TestPackRejectsKeyConflicts verifies a conflict that is an error fails the
// pack, naming every key, but only for a selected project.
func TestPackRejectsKeyConflicts(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "production")
	f.project("bad", "env/one", "env/two")
	f.project("good", "env/one")
	f.write(t, "env/one.yaml", "a: 1\nb: 1\n")
	f.write(t, "env/two.yaml", "A: 2\nb: 2\n")

	_, err := f.service(t).Pack(PackParams{OutDir: filepath.Join(t.TempDir(), "dist")})
	if !errors.Is(err, env.ErrNamespaceKeyConflict) {
		t.Fatalf("err = %v, want ErrNamespaceKeyConflict", err)
	}
	for _, want := range []string{`"bad"`, ": A: ", ": B: "} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", err, want)
		}
	}
	f.packFiles(t, PackParams{Projects: []string{"good"}})
}

// TestPackRejectsInvalidSettings verifies settings that would fail every run of
// the bundle fail the pack and leave an existing destination untouched. A project
// value replaces the workspace one, and unselected projects are ignored.
func TestPackRejectsInvalidSettings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// global and project are the workspace and selected project settings.
		global, project string
		// want is the expected error text; empty expects success.
		want string
	}{
		{name: "project prefix", project: "prefix: bad-name", want: `prefix "bad-name"`},
		{name: "project suffix", project: "suffix: a=b", want: `suffix "a=b"`},
		{name: "inherited prefix", global: "prefix: bad-name", want: `prefix "bad-name"`},
		{name: "inherited suffix", global: "suffix: a=b", want: `suffix "a=b"`},
		{
			name: "project pattern", project: "referencePattern: (bad",
			want: "reference pattern",
		},
		{name: "replaced prefix", global: "prefix: bad-name", project: "prefix: good"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.load(t, testutil.YAML(`
				environments: [production]
				settings: {`+tt.global+`}
				projects:
				  app:
				    includes: [env/app]
				    settings: {`+tt.project+`}
				  other:
				    includes: [env/app]
				    settings: {prefix: other-bad, referencePattern: (other}
			`))
			f.write(t, "env/app.yaml", "a: 1\n")
			out := t.TempDir()
			writeFile(t, out, "previous.yaml", "")

			_, err := f.service(t).Pack(PackParams{
				Projects: []string{"app"}, OutDir: out, Force: true,
			})
			if tt.want == "" {
				if err != nil {
					t.Errorf("Pack: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) ||
				!strings.Contains(err.Error(), `project "app"`) {
				t.Errorf("err = %v, want project \"app\" and %q", err, tt.want)
			}
			if got := listFiles(t, out); !slices.Equal(got, []string{"previous.yaml"}) {
				t.Errorf("destination files = %v, want it untouched", got)
			}
		})
	}
}

// TestPackRejectsInvalidNamespace verifies a source is validated against every
// declared environment, so a misspelled one is not silently dropped.
func TestPackRejectsInvalidNamespace(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "development", "production")
	f.project("api", "env/app")
	f.write(t, "env/app.yaml", "port:\n  $default: 1234\n  developmnt: 5678\n")

	_, err := f.service(t).Pack(PackParams{
		OutDir:       filepath.Join(t.TempDir(), "dist"),
		Environments: []string{"production"},
	})
	if err == nil || !strings.Contains(
		err.Error(), `undeclared environment "developmnt"`,
	) {
		t.Errorf("err = %v, want an undeclared environment error", err)
	}
}

// TestAssignStems verifies filenames are sanitized, never name the manifest,
// and stay distinct even on case-insensitive filesystems.
func TestAssignStems(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		projects []string
		want     map[string]string
	}{
		{
			name:     "safe names",
			projects: []string{"api", "secrets"},
			want:     map[string]string{"api": "api", "secrets": "secrets"},
		},
		{
			name:     "manifest and store names",
			projects: []string{"Envx", "envx", "envx.secrets"},
			want: map[string]string{
				"Envx": "Envx-2", "envx": "envx-3", "envx.secrets": "envx_secrets",
			},
		},
		{
			name:     "sanitized collision",
			projects: []string{"a/b", "a:b"},
			want:     map[string]string{"a/b": "a_b", "a:b": "a_b-2"},
		},
		{
			name:     "case collision",
			projects: []string{"API", "api"},
			want:     map[string]string{"API": "API", "api": "api-2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			projects := make([]project, len(tt.projects))
			for i, name := range tt.projects {
				projects[i] = project{name: name}
			}
			got, err := assignStems(projects)
			if err != nil {
				t.Fatalf("assignStems: %v", err)
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("stems = %v, want %v", got, tt.want)
			}
		})
	}

	_, err := assignStems([]project{{name: strings.Repeat("p", 251)}})
	if err == nil || !strings.Contains(err.Error(), "filename limit") {
		t.Errorf("overlong name err = %v, want a filename-limit error", err)
	}
}

// FuzzSanitizeName verifies every project name becomes one safe, non-empty path
// component that cannot escape the bundle root.
func FuzzSanitizeName(f *testing.F) {
	for _, seed := range []string{"api", "a/b", "../escape", "..", ".", "", "a__b"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		got := sanitizeName(name)
		if got == "" || strings.Contains(got, "__") ||
			strings.ContainsFunc(got, func(r rune) bool {
				return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') &&
					(r < '0' || r > '9') && r != '-' && r != '_'
			}) {
			t.Errorf("sanitizeName(%q) = %q, want one safe component", name, got)
		}
	})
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
		omit func(*Dependencies)
	}{
		{"no namespace reader", workspace.Workspace{}, func(d *Dependencies) {
			d.Namespaces = nil
		}},
		{"no manifest encoder", workspace.Workspace{}, func(d *Dependencies) {
			d.EncodeManifest = nil
		}},
		{"no store", workspace.Workspace{}, func(d *Dependencies) { d.Secrets = nil }},
		{"unresolved includes", unresolved, func(*Dependencies) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newFixture(t).deps()
			tt.omit(&deps)
			if _, err := New(tt.ws, deps); err == nil {
				t.Error("New succeeded, want an error")
			}
		})
	}
}
