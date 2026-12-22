package app

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/pack"
	"github.com/go-envx/envx/v3/app/internal/core/validate"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// packedView is everything resolution reports about one project and
// environment, apart from source locations.
type packedView struct {
	// Values is the complete materialized environment.
	Values map[string]string
	// Warnings are the failures downgraded while materializing.
	Warnings []string
	// Masked and Revealed are the explained entries without their origins.
	Masked, Revealed []env.ExplainEntry
}

// viewOf resolves project in environment for the workspace in dir.
func viewOf(t *testing.T, f Factory, dir, project, environment string) packedView {
	t.Helper()
	service, err := f.NewEnvService(dir)
	if err != nil {
		t.Fatalf("NewEnvService(%s): %v", dir, err)
	}
	options := workspace.Settings{Env: &environment}
	materialized, err := service.Materialize(env.MaterializeParams{
		Project: project, IgnoreErrors: true, Options: options,
	})
	if err != nil {
		t.Fatalf("Materialize(%s, %s): %v", project, environment, err)
	}
	view := packedView{Values: materialized.Environment.All()}
	for _, warning := range materialized.Warnings {
		view.Warnings = append(view.Warnings, warning.Message)
	}
	explain := func(reveal bool) []env.ExplainEntry {
		result, err := service.Explain(env.ExplainParams{
			Project: project, Reveal: reveal, Options: options,
		})
		if err != nil {
			t.Fatalf("Explain(%s, %s): %v", project, environment, err)
		}
		for i := range result.Entries {
			result.Entries[i].Origin = env.Origin{}
		}
		return result.Entries
	}
	view.Masked, view.Revealed = explain(false), explain(true)
	return view
}

// TestPackPreservesResolution verifies a bundle resolves exactly as its source
// does for every project and environment it holds, across every selection. The
// workspace covers aliases, merge keys, affixes, templates, lists, secrets,
// host overrides, replaced definitions, and values that fail validation.
func TestPackPreservesResolution(t *testing.T) {
	t.Parallel()
	dir, key := localKeysWorkspace(t)
	writeFile(t, filepath.Join(dir, "envx.yaml"), testutil.YAML(`
		environments: [development, staging, production]
		settings:
		  env: &default staging
		  delimiter: "\n"
		validate:
		  namespaceKeyConflict: off
		projects:
		  web: &web
		    includes: &shared
		      - env/app
		      - env/override.yaml
		    settings:
		      env: *default
		      prefix: web
		  api:
		    includes: *shared
		    settings:
		      overload: true
		      referencePattern: '\$\{([^}]+)\}'
		  worker:
		    <<: *web
	`))
	writeFile(t, filepath.Join(dir, "env", "app.yaml"), testutil.YAML(`
		# Shared settings
		db-host:
		  $internal: true
		  $required: true
		  $default: &local localhost
		  production: db.internal
		db_url:
		  $type: url
		  $default: "postgres://app:{{ TOKEN }}@{{DB_HOST}}:{{ PORT }}/app"
		port:
		  $type: port
		  $min: 1024
		  $max: 9000
		  $default: 5432
		  staging: 80
		token:
		  development: plain
		  staging: &secret secret://app/token
		  production: *secret
		hosts:
		  $default: [*local, "{{ DB_HOST }}"]
		  production: [a, c]
		delimited: ["a\nb", c]
		level:
		  $enum: [info, debug]
		  development: verbose
		home_dir: "{{ HOME }}/${HOME}/\\{{ESCAPED}}"
		replaced:
		  $required: true
		  $type: integer
		certificate: |

		  -----BEGIN-----
		    abc

		must_set:
		  $required: true
		  production: set
		optional:
		  $pattern: "^x"
		  development: x1
		blank:
	`))
	writeFile(t, filepath.Join(dir, "env", "override.yaml"), "REPLACED: text\n")

	f, _ := countingFactory(
		"ENVX_PRIVATE_KEY="+key, "HOME=/home/me", "WEB_LEVEL=info", "PORT=1", "OPTIONAL=no",
	)
	packer, err := f.NewPackService(dir)
	if err != nil {
		t.Fatalf("NewPackService: %v", err)
	}
	all := []string{"development", "staging", "production"}
	selections := []struct{ projects, environments []string }{
		{[]string{"api", "web", "worker"}, all},
		{[]string{"worker"}, []string{"production"}},
		{[]string{"api"}, []string{"staging"}},
		{[]string{"web", "worker"}, []string{"development", "production"}},
	}
	for _, selection := range selections {
		name := strings.Join(append(selection.projects, selection.environments...), " ")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out := filepath.Join(t.TempDir(), "bundle")
			if _, err := packer.Pack(pack.PackParams{
				Projects:     selection.projects,
				Environments: selection.environments,
				OutDir:       out,
			}); err != nil {
				t.Fatalf("Pack: %v", err)
			}
			for _, project := range selection.projects {
				for _, environment := range selection.environments {
					got := viewOf(t, f, out, project, environment)
					want := viewOf(t, f, dir, project, environment)
					if !reflect.DeepEqual(got, want) {
						t.Errorf("%s in %s resolves to\n%+v\nwant\n%+v",
							project, environment, got, want)
					}
				}
			}
		})
	}
}

// TestPackedSecretsValidate verifies a bundle holding secrets passes strict
// validation with and without the private key, while the source still reports a
// missing public key and the bundle still reports other store problems.
func TestPackedSecretsValidate(t *testing.T) {
	t.Parallel()
	dir, key := localKeysWorkspace(t)
	writeFile(t, filepath.Join(dir, "envx.yaml"), testutil.YAML(`
		environments: [production]
		validate:
		  publicKeyIsMissing: error
		projects:
		  app:
		    includes: [env/app]
	`))
	writeFile(t, filepath.Join(dir, "env", "app.yaml"), "token: secret://app/token\n")
	findings := func(dir string, environment ...string) []diagnostic.Code {
		f, _ := countingFactory(environment...)
		validator, err := f.NewValidateService(dir)
		if err != nil {
			t.Fatalf("NewValidateService: %v", err)
		}
		report, err := validator.Validate(validate.ValidateParams{Strict: true})
		if err != nil {
			t.Fatalf("Validate: %v", err)
		}
		var codes []diagnostic.Code
		for _, found := range report.Findings {
			codes = append(codes, found.Code)
		}
		return codes
	}

	f, _ := countingFactory()
	packer, err := f.NewPackService(dir)
	if err != nil {
		t.Fatalf("NewPackService: %v", err)
	}
	out := filepath.Join(t.TempDir(), "bundle")
	if _, err := packer.Pack(pack.PackParams{OutDir: out}); err != nil {
		t.Fatalf("Pack: %v", err)
	}
	if got := findings(out); len(got) != 0 {
		t.Errorf("bundle findings without the key = %v, want none", got)
	}
	if got := findings(out, "ENVX_PRIVATE_KEY="+key); len(got) != 0 {
		t.Errorf("bundle findings with the key = %v, want none", got)
	}

	plaintext := "secrets:\n  app:\n    token: plaintext\n"
	writeFile(t, filepath.Join(out, "envx.secrets.yaml"), plaintext)
	want := []diagnostic.Code{diagnostic.SecretIsNotEncrypted}
	if got := findings(out); !slices.Equal(got, want) {
		t.Errorf("bundle findings for a plaintext store = %v, want %v", got, want)
	}
	writeFile(t, filepath.Join(dir, "envx.secrets.yaml"), plaintext)
	if got := findings(dir); !slices.Contains(got, diagnostic.PublicKeyIsMissing) {
		t.Errorf("source findings = %v, want PUBLIC_KEY_IS_MISSING", got)
	}
}
