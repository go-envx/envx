package pack

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/testutil"
)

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
		  overload: true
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
			  overload: true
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
