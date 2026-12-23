package app

import (
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/pack"
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/validate"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// locationPattern matches where a message says a variable is declared.
var locationPattern = regexp.MustCompile(` \([^()]*\.yaml:\d+[^()]*\)`)

// packedView is everything resolution reports about one project and
// environment, apart from source locations.
type packedView struct {
	// Values is the complete materialized environment.
	Values map[string]string
	// Warnings are the failures downgraded while materializing.
	Warnings []string
	// Masked and Revealed are the explained entries in Go syntax, without their
	// origins, locations, or errors.
	Masked, Revealed []string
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
	for i := range materialized.Warnings {
		view.Warnings = append(view.Warnings, unlocated(materialized.Warnings[i]).Message)
	}
	explain := func(reveal bool) []string {
		result, err := service.Explain(env.ExplainParams{
			Project: project, Reveal: reveal, Options: options,
		})
		if err != nil {
			t.Fatalf("Explain(%s, %s): %v", project, environment, err)
		}
		entries := make([]string, len(result.Entries))
		for i := range result.Entries {
			entry := &result.Entries[i]
			entry.Origin, entry.Location = resolve.Origin{}, resolve.Location{}
			entry.Err = nil
			entry.Evaluation.Diagnostic = unlocated(entry.Evaluation.Diagnostic)
			for j := range entry.Findings {
				entry.Findings[j] = unlocated(entry.Findings[j])
			}
			entries[i] = fmt.Sprintf("%#v", *entry)
		}
		return entries
	}
	view.Masked, view.Revealed = explain(false), explain(true)
	return view
}

// unlocated strips the source position from a finding and its message.
func unlocated(found diagnostic.Finding) diagnostic.Finding {
	found.Source = ""
	found.Message = locationPattern.ReplaceAllString(found.Message, "")
	return found
}

// TestPackPreservesResolution verifies a bundle resolves exactly as its source
// does for every project and environment it holds, across every selection. The
// workspace covers aliases, merge keys, affixes, templates, secrets,
// host overrides, replaced definitions, and values that fail validation.
func TestPackPreservesResolution(t *testing.T) {
	t.Parallel()
	dir, key := localKeysWorkspace(t)
	writeFile(t, filepath.Join(dir, "envx.yaml"), testutil.YAML(`
		environments: [development, staging, production]
		settings:
		  env: &default staging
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
		  $default: "postgres://app:${TOKEN}@${DB_HOST}:${PORT}/app"
		port:
		  $type: port
		  $min: 1024
		  $max: 9000
		  $default: 5432
		  staging: 80
		token:
		  development: plain
		  staging: &secret ${secret://app/token}
		  production: *secret
		bare_token: secret://app/token
		inline_token: "x-${secret://app/token}-${DB_HOST}"
		hosts:
		  $default: "${DB_HOST},backup"
		  production: a,c
		level:
		  $enum: [info, debug]
		  development: verbose
		home_dir: "${ HOME }/${HOME}/\\${ESCAPED}"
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
	writeFile(t, filepath.Join(dir, "env", "app.yaml"), "token: ${secret://app/token}\n")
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
