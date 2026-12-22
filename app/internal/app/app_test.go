package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/pack"
	"github.com/go-envx/envx/v3/app/internal/core/scaffold"
	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/core/validate"
	"github.com/go-envx/envx/v3/app/internal/core/value"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/naclbox"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// minimalWorkspace is the read-only composition fixture.
const minimalWorkspace = "testdata/minimal-workspace"

// countingFactory returns a factory whose environment serves environment and
// counts reads.
func countingFactory(environment ...string) (Factory, *atomic.Int32) {
	captures := &atomic.Int32{}
	return Factory{Environ: func() []string {
		captures.Add(1)
		return environment
	}}, captures
}

// writeFile replaces the file at path with data.
func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestConstructorsAreLazy verifies workspace constructors neither capture the
// host environment nor touch secret files.
func TestConstructorsAreLazy(t *testing.T) {
	t.Parallel()

	workspaceDir := testutil.CopyDir(t, minimalWorkspace)
	writeFile(t, filepath.Join(workspaceDir, "envx.local.env"), "A=\"unterminated\n")
	f, captures := countingFactory()
	if _, err := f.NewEnvService(workspaceDir); err != nil {
		t.Fatalf("NewEnvService: %v", err)
	}
	if _, err := f.NewSecretsService(workspaceDir); err != nil {
		t.Fatalf("NewSecretsService: %v", err)
	}
	if _, err := f.NewPackService(workspaceDir); err != nil {
		t.Fatalf("NewPackService: %v", err)
	}
	if _, err := f.NewValidateService(workspaceDir); err != nil {
		t.Fatalf("NewValidateService: %v", err)
	}
	if _, err := f.NewEmitService(workspaceDir); err != nil {
		t.Fatalf("NewEmitService: %v", err)
	}
	if got := captures.Load(); got != 0 {
		t.Errorf("environment read %d times, want 0", got)
	}
	entries, err := os.ReadDir(workspaceDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Errorf("workspace has %d entries after construction, want 3", len(entries))
	}
}

// TestNewEnvServiceReadsHostOnce verifies a revealed read decrypts through
// the store and keyring, that the resolver reads private-key overrides from the
// service's host lookup, and that the host is read once per service.
func TestNewEnvServiceReadsHostOnce(t *testing.T) {
	t.Parallel()

	workspaceDir := testutil.CopyDir(t, minimalWorkspace)
	f, _ := countingFactory()
	manager, err := f.NewSecretsService(workspaceDir)
	if err != nil {
		t.Fatalf("NewSecretsService: %v", err)
	}
	if _, err := manager.GenerateKeypair("app", ""); err != nil {
		t.Fatalf("GenerateKeypair: %v", err)
	}
	plaintext := func() (string, error) { return "s3cr3t", nil }
	if _, err := manager.SetSecret("app", "token", plaintext); err != nil {
		t.Fatalf("SetSecret: %v", err)
	}
	getParams := env.GetParams{
		Project: "app",
		Key:     "token",
		Reveal:  true,
	}

	f, captures := countingFactory()
	service, err := f.NewEnvService(workspaceDir)
	if err != nil {
		t.Fatalf("NewEnvService: %v", err)
	}
	got, err := service.Get(getParams)
	if err != nil || got.Value != "s3cr3t" {
		t.Errorf("Get = %q, %v; want s3cr3t", got.Value, err)
	}
	if _, err := service.Get(getParams); err != nil {
		t.Errorf("second Get: %v", err)
	}
	if count := captures.Load(); count != 1 {
		t.Errorf("environment read %d times, want 1", count)
	}

	f, _ = countingFactory("ENVX_PRIVATE_KEY=")
	service, err = f.NewEnvService(workspaceDir)
	if err != nil {
		t.Fatalf("NewEnvService: %v", err)
	}
	if _, err := service.Get(getParams); !errors.Is(err, secrets.ErrKeyNotAvailable) {
		t.Errorf("Get with empty ENVX_PRIVATE_KEY error = %v, want ErrKeyNotAvailable", err)
	}
	getParams.Reveal = false
	got, err = service.Get(getParams)
	if err != nil || got.Value != "secret://app/token" {
		t.Errorf("masked Get = %q, %v; want secret://app/token", got.Value, err)
	}
}

// TestRotateKeypairAppendsToLocalKeys verifies rotating a keypair appends the
// new private key to envx.local.keys and decrypts with it.
func TestRotateKeypairAppendsToLocalKeys(t *testing.T) {
	t.Parallel()

	workspaceDir := testutil.CopyDir(t, minimalWorkspace)
	f, _ := countingFactory()
	manager, err := f.NewSecretsService(workspaceDir)
	if err != nil {
		t.Fatalf("NewSecretsService: %v", err)
	}
	gen, err := manager.GenerateKeypair("app", "")
	if err != nil {
		t.Fatalf("GenerateKeypair: %v", err)
	}
	if _, err := manager.SetSecret("app", "token", func() (string, error) {
		return "s3cr3t", nil
	}); err != nil {
		t.Fatalf("SetSecret: %v", err)
	}
	rot, err := manager.RotateKeypair("app", "")
	if err != nil {
		t.Fatalf("RotateKeypair: %v", err)
	}
	if rot.Keypair.PublicKey == gen.Keypair.PublicKey {
		t.Error("RotateKeypair did not replace the public key")
	}

	service, err := f.NewEnvService(workspaceDir)
	if err != nil {
		t.Fatalf("NewEnvService: %v", err)
	}
	got, err := service.Get(env.GetParams{Project: "app", Key: "token", Reveal: true})
	if err != nil || got.Value != "s3cr3t" {
		t.Errorf("Get after rotate = %q, %v; want s3cr3t", got.Value, err)
	}
}

// TestRotateKeypairWithProcessKeyWritesFileAndWarns verifies rotating while
// ENVX_PRIVATE_KEY holds the current key commits, appends the new key to
// envx.local.keys, warns, and decrypts from the file once the variable is gone.
func TestRotateKeypairWithProcessKeyWritesFileAndWarns(t *testing.T) {
	t.Parallel()

	workspaceDir, key := localKeysWorkspace(t)
	f, _ := countingFactory("ENVX_PRIVATE_KEY=" + key)
	manager, err := f.NewSecretsService(workspaceDir)
	if err != nil {
		t.Fatalf("NewSecretsService: %v", err)
	}
	rot, err := manager.RotateKeypair("app", "")
	if err != nil {
		t.Fatalf("RotateKeypair: %v", err)
	}
	if len(rot.Warnings) != 1 || !strings.Contains(rot.Warnings[0], "ENVX_PRIVATE_KEY") {
		t.Errorf("Warnings = %q, want one naming ENVX_PRIVATE_KEY", rot.Warnings)
	}

	f, _ = countingFactory()
	manager, err = f.NewSecretsService(workspaceDir)
	if err != nil {
		t.Fatalf("NewSecretsService: %v", err)
	}
	got, err := manager.GetSecret("app", "token")
	if err != nil || got.Value != "s3cr3t" {
		t.Errorf("GetSecret from envx.local.keys = %q, %v; want s3cr3t", got.Value, err)
	}
}

// localKeysWorkspace returns a workspace with a secret and a {{REGION}}
// reference to resolve, and its private key removed from envx.local.keys.
func localKeysWorkspace(t *testing.T) (dir, key string) {
	t.Helper()
	dir = testutil.CopyDir(t, minimalWorkspace)
	f, _ := countingFactory()
	manager, err := f.NewSecretsService(dir)
	if err != nil {
		t.Fatalf("NewSecretsService: %v", err)
	}
	if _, err := manager.GenerateKeypair("app", ""); err != nil {
		t.Fatalf("GenerateKeypair: %v", err)
	}
	plaintext := func() (string, error) { return "s3cr3t", nil }
	if _, err := manager.SetSecret("app", "token", plaintext); err != nil {
		t.Fatalf("SetSecret: %v", err)
	}
	keysPath := filepath.Join(dir, "envx.local.keys")
	data, err := os.ReadFile(keysPath) //nolint:gosec // test-local path
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if !strings.HasPrefix(line, "#") {
			key = strings.TrimSpace(line)
		}
	}
	if err := os.Remove(keysPath); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "env", "app.yaml"), testutil.YAML(`
		greeting: hello
		token: secret://app/token
		url: "api.{{REGION}}"
	`))
	return dir, key
}

// TestLocalFilesFeedGet verifies the local env file supplies {{VAR}} values,
// the local keys file supplies the private key, and the process environment
// wins over both.
func TestLocalFilesFeedGet(t *testing.T) {
	t.Parallel()

	dir, key := localKeysWorkspace(t)
	writeFile(t, filepath.Join(dir, "envx.local.env"), "REGION=eu\n")
	writeFile(t, filepath.Join(dir, "envx.local.keys"), "# app\n"+key+"\n")

	f, _ := countingFactory()
	service, err := f.NewEnvService(dir)
	if err != nil {
		t.Fatalf("NewEnvService: %v", err)
	}
	for param, want := range map[string]string{"url": "api.eu", "token": "s3cr3t"} {
		got, err := service.Get(env.GetParams{Project: "app", Key: param, Reveal: true})
		if err != nil || got.Value != want {
			t.Errorf("Get %s = %q, %v; want %q", param, got.Value, err, want)
		}
	}

	writeFile(t, filepath.Join(dir, "envx.local.keys"), "")
	f, _ = countingFactory("REGION=us", "ENVX_PRIVATE_KEY="+key)
	service, err = f.NewEnvService(dir)
	if err != nil {
		t.Fatalf("NewEnvService: %v", err)
	}
	for param, want := range map[string]string{"url": "api.us", "token": "s3cr3t"} {
		got, err := service.Get(env.GetParams{Project: "app", Key: param, Reveal: true})
		if err != nil || got.Value != want {
			t.Errorf("process Get %s = %q, %v; want %q", param, got.Value, err, want)
		}
	}
}

// TestLocalFileVarsSelectFiles verifies ENVX_LOCAL_ENV_PATH and ENVX_LOCAL_KEYS_PATH
// select files outside the workspace.
func TestLocalFileVarsSelectFiles(t *testing.T) {
	t.Parallel()

	dir, key := localKeysWorkspace(t)
	outside := t.TempDir()
	localEnv := filepath.Join(outside, "machine.env")
	localKeys := filepath.Join(outside, "machine.keys")
	writeFile(t, localEnv, "REGION=ap\n")
	writeFile(t, localKeys, key+"\n")

	f, _ := countingFactory(
		"ENVX_LOCAL_ENV_PATH="+localEnv,
		"ENVX_LOCAL_KEYS_PATH="+localKeys,
	)
	service, err := f.NewEnvService(dir)
	if err != nil {
		t.Fatalf("NewEnvService: %v", err)
	}
	for param, want := range map[string]string{"url": "api.ap", "token": "s3cr3t"} {
		got, err := service.Get(env.GetParams{Project: "app", Key: param, Reveal: true})
		if err != nil || got.Value != want {
			t.Errorf("Get %s = %q, %v; want %q", param, got.Value, err, want)
		}
	}
}

// TestNewEnvServiceRegistersDeclaredProviders verifies every declared provider
// masks its references without contacting the provider.
func TestNewEnvServiceRegistersDeclaredProviders(t *testing.T) {
	t.Parallel()

	workspaceDir := testutil.CopyDir(t, minimalWorkspace)
	writeFile(t, filepath.Join(workspaceDir, "envx.yaml"), testutil.YAML(`
		environments: [dev]
		secrets:
		  op: {}
		  bws: {}
		  passwordstate: {}
		projects:
		  app:
		    includes: [env/app]
	`))
	writeFile(t, filepath.Join(workspaceDir, "env", "app.yaml"), testutil.YAML(`
		one: op://vault/item/field
		two: bws://project/key
		three: passwordstate://42
	`))
	f, _ := countingFactory()
	service, err := f.NewEnvService(workspaceDir)
	if err != nil {
		t.Fatalf("NewEnvService: %v", err)
	}
	result, err := service.Explain(env.ExplainParams{Project: "app"})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	entries := make(map[string]env.ExplainEntry)
	for _, entry := range result.Entries {
		entries[entry.Key] = entry
	}
	op := entries["ONE"].Evaluation
	if op.Kind != value.Secret || op.Value != "op://vault/item/field" ||
		!op.Diagnostic.IsZero() {
		t.Errorf("op evaluation = %+v, want masked secret", op)
	}
	bws := entries["TWO"].Evaluation
	if bws.Kind != value.Secret || bws.Value != "bws://project/key" ||
		!bws.Diagnostic.IsZero() {
		t.Errorf("bws evaluation = %+v, want masked secret", bws)
	}
	pws := entries["THREE"].Evaluation
	if pws.Kind != value.Secret || pws.Value != "passwordstate://42" ||
		!pws.Diagnostic.IsZero() {
		t.Errorf("passwordstate evaluation = %+v, want masked secret", pws)
	}
}

// TestNewValidateServiceOpensEnvOnlyForMergeChecks verifies store-only checks run
// without assembling the environment service.
func TestNewValidateServiceOpensEnvOnlyForMergeChecks(t *testing.T) {
	t.Parallel()

	workspaceDir := testutil.CopyDir(t, minimalWorkspace)
	writeFile(t, filepath.Join(workspaceDir, "env", "app.yaml"), "[unterminated\n")
	f, _ := countingFactory()
	service, err := f.NewValidateService(workspaceDir)
	if err != nil {
		t.Fatalf("NewValidateService: %v", err)
	}

	report, err := service.Validate(validate.ValidateParams{
		Selected: []diagnostic.Code{diagnostic.PublicKeyIsMissing},
	})
	if err != nil || report.Failed {
		t.Errorf("store-only Validate = %+v, %v; want pass", report, err)
	}
	if _, err := service.Validate(validate.ValidateParams{}); err == nil {
		t.Error("Validate of all checks succeeded over a malformed namespace")
	}
}

// TestNewValidateServiceChecksProvidersOffline verifies validate reports each
// referenced, unavailable provider once and malformed references per entry.
func TestNewValidateServiceChecksProvidersOffline(t *testing.T) {
	t.Parallel()

	workspaceDir := testutil.CopyDir(t, minimalWorkspace)
	writeFile(t, filepath.Join(workspaceDir, "envx.yaml"), testutil.YAML(`
		environments: [dev, prod]
		secrets:
		  bws: {project: {dev: app}}
		  passwordstate: {}
		projects:
		  app:
		    includes: [env/app]
	`))
	writeFile(t, filepath.Join(workspaceDir, "env", "app.yaml"), testutil.YAML(`
		one: bws://project/key
		two: bws://BARE_KEY
		three: passwordstate://42
	`))
	f, _ := countingFactory()
	service, err := f.NewValidateService(workspaceDir)
	if err != nil {
		t.Fatalf("NewValidateService: %v", err)
	}

	report, err := service.Validate(validate.ValidateParams{
		Selected: []diagnostic.Code{
			diagnostic.ExternalProviderUnavailable,
			diagnostic.InvalidExternalReference,
		},
	})
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	var got []string
	for _, found := range report.Findings {
		got = append(got, string(found.Code)+" "+found.Environment+" "+found.Key)
	}
	want := []string{
		"EXTERNAL_PROVIDER_UNAVAILABLE  bws",
		"EXTERNAL_PROVIDER_UNAVAILABLE  passwordstate",
		"INVALID_EXTERNAL_REFERENCE prod TWO",
	}
	if !slices.Equal(got, want) {
		t.Errorf("findings = %q, want %q", got, want)
	}
}

// TestCipherIsRequiredOnlyByConsumers verifies an unsupported cipher fails the
// features that decrypt and leaves packing and lazy validation usable.
func TestCipherIsRequiredOnlyByConsumers(t *testing.T) {
	t.Parallel()

	workspaceDir := testutil.CopyDir(t, minimalWorkspace)
	writeFile(t, filepath.Join(workspaceDir, "envx.yaml"), testutil.YAML(`
		environments: [dev]
		secrets:
		  cipher: rot13
		projects:
		  app:
		    includes: [env/app]
	`))
	f, _ := countingFactory()

	if _, err := f.NewEnvService(workspaceDir); err == nil {
		t.Error("NewEnvService succeeded with an unsupported cipher")
	}
	if _, err := f.NewSecretsService(workspaceDir); err == nil {
		t.Error("NewSecretsService succeeded with an unsupported cipher")
	}
	if _, err := f.NewPackService(workspaceDir); err != nil {
		t.Errorf("NewPackService: %v", err)
	}
	service, err := f.NewValidateService(workspaceDir)
	if err != nil {
		t.Fatalf("NewValidateService: %v", err)
	}
	if _, err := service.Validate(validate.ValidateParams{}); err == nil {
		t.Error("Validate succeeded with an unsupported cipher")
	}
}

// TestMissingWorkspace verifies workspace constructors report a missing
// manifest.
func TestMissingWorkspace(t *testing.T) {
	t.Parallel()

	emptyDir := t.TempDir()
	f, _ := countingFactory()
	constructors := map[string]func(string) error{
		"NewEnvService": func(path string) error {
			_, err := f.NewEnvService(path)
			return err
		},
		"NewSecretsService": func(path string) error {
			_, err := f.NewSecretsService(path)
			return err
		},
		"NewPackService": func(path string) error {
			_, err := f.NewPackService(path)
			return err
		},
		"NewValidateService": func(path string) error {
			_, err := f.NewValidateService(path)
			return err
		},
		"NewEmitService": func(path string) error {
			_, err := f.NewEmitService(path)
			return err
		},
	}
	for name, construct := range constructors {
		if err := construct(emptyDir); !errors.Is(err, workspace.ErrNotFound) {
			t.Errorf("%s error = %v, want ErrNotFound", name, err)
		}
	}
}

// TestPackAndValidateRoundTripWithAliases verifies packing a subset of
// environments resolves aliases whose anchors live in pruned environments so
// the resulting bundle validates cleanly and resolves secrets and values.
func TestPackAndValidateRoundTripWithAliases(t *testing.T) {
	t.Parallel()

	t.Run("without secrets", func(t *testing.T) {
		t.Parallel()
		dir := testutil.CopyDir(t, minimalWorkspace)
		writeFile(t, filepath.Join(dir, "envx.yaml"), testutil.YAML(`
			environments: [development, production]
			projects:
			  app:
			    includes: [env/app]
		`))
		writeFile(t, filepath.Join(dir, "env", "app.yaml"), testutil.YAML(`
			api_url:
			  development: &shared_url https://api.example.com
			  production: *shared_url
			fallback_url:
			  $default: *shared_url
			hosts:
			  development:
			    - &primary a.internal
			    - b.internal
			  production:
			    - *primary
			    - c.internal
		`))

		outDir := filepath.Join(t.TempDir(), "bundle")
		f, _ := countingFactory()

		packer, err := f.NewPackService(dir)
		if err != nil {
			t.Fatalf("NewPackService: %v", err)
		}
		if _, err := packer.Pack(pack.PackParams{
			Environments: []string{"production"},
			OutDir:       outDir,
		}); err != nil {
			t.Fatalf("Pack: %v", err)
		}

		validator, err := f.NewValidateService(outDir)
		if err != nil {
			t.Fatalf("NewValidateService: %v", err)
		}
		report, err := validator.Validate(validate.ValidateParams{Strict: true})
		if err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if report.Failed || len(report.Findings) != 0 {
			t.Fatalf("Validate failed with findings: %+v", report.Findings)
		}

		envSvc, err := f.NewEnvService(outDir)
		if err != nil {
			t.Fatalf("NewEnvService: %v", err)
		}
		want := map[string]string{
			"api_url":      "https://api.example.com",
			"fallback_url": "https://api.example.com",
			"hosts":        "a.internal,c.internal",
		}
		for k, wantVal := range want {
			got, err := envSvc.Get(env.GetParams{
				Project: "app",
				Key:     k,
				Reveal:  true,
			})
			if err != nil || got.Value != wantVal {
				t.Errorf("Get(%s) = %q, %v; want %q", k, got.Value, err, wantVal)
			}
		}
	})

	t.Run("with aliased secret", func(t *testing.T) {
		t.Parallel()
		dir, key := localKeysWorkspace(t)
		writeFile(t, filepath.Join(dir, "envx.yaml"), testutil.YAML(`
			environments: [development, production]
			projects:
			  app:
			    includes: [env/app]
		`))
		writeFile(t, filepath.Join(dir, "env", "app.yaml"), testutil.YAML(`
			token:
			  development: &shared_tok secret://app/token
			  production: *shared_tok
		`))

		outDir := filepath.Join(t.TempDir(), "bundle")
		f, _ := countingFactory("ENVX_PRIVATE_KEY=" + key)

		packer, err := f.NewPackService(dir)
		if err != nil {
			t.Fatalf("NewPackService: %v", err)
		}
		if _, err := packer.Pack(pack.PackParams{
			Environments: []string{"production"},
			OutDir:       outDir,
		}); err != nil {
			t.Fatalf("Pack: %v", err)
		}

		envSvc, err := f.NewEnvService(outDir)
		if err != nil {
			t.Fatalf("NewEnvService: %v", err)
		}
		got, err := envSvc.Get(env.GetParams{
			Project: "app",
			Key:     "token",
			Reveal:  true,
		})
		if err != nil || got.Value != "s3cr3t" {
			t.Errorf("Get(token) = %q, %v; want s3cr3t", got.Value, err)
		}
	})

	t.Run("with aliased manifest includes and defaults", func(t *testing.T) {
		t.Parallel()
		dir := testutil.CopyDir(t, minimalWorkspace)
		writeFile(t, filepath.Join(dir, "envx.yaml"), testutil.YAML(`
			environments: [development, production]
			settings:
			  env: &default_env development
			projects:
			  web:
			    includes: &shared
			      - &common env/common
			      - env/web
			    settings:
			      env: *default_env
			  api:
			    includes: *shared
			    settings:
			      env: *default_env
			  worker:
			    includes:
			      - *common
			      - env/worker
		`))
		writeFile(t, filepath.Join(dir, "env", "common.yaml"), testutil.YAML(`
			port:
			  development: 3000
			  production: 8080
		`))
		writeFile(t, filepath.Join(dir, "env", "web.yaml"), "role: frontend\n")
		writeFile(t, filepath.Join(dir, "env", "worker.yaml"), "role: worker\n")

		f, _ := countingFactory()
		packer, err := f.NewPackService(dir)
		if err != nil {
			t.Fatalf("NewPackService: %v", err)
		}

		// Pack only api (excluding web, which holds the &shared and &common anchors).
		apiOnlyDir := filepath.Join(t.TempDir(), "api-only")
		if _, err := packer.Pack(pack.PackParams{
			Environments: []string{"production"},
			Projects:     []string{"api"},
			OutDir:       apiOnlyDir,
		}); err != nil {
			t.Fatalf("Pack api-only: %v", err)
		}
		validator, err := f.NewValidateService(apiOnlyDir)
		if err != nil {
			t.Fatalf("NewValidateService(api-only): %v", err)
		}
		report, err := validator.Validate(validate.ValidateParams{Strict: true})
		if err != nil || report.Failed {
			t.Fatalf("Validate(api-only) = %+v, %v", report.Findings, err)
		}
		envSvc, err := f.NewEnvService(apiOnlyDir)
		if err != nil {
			t.Fatalf("NewEnvService(api-only): %v", err)
		}
		for k, want := range map[string]string{"port": "8080", "role": "frontend"} {
			got, err := envSvc.Get(env.GetParams{Project: "api", Key: k, Reveal: true})
			if err != nil || got.Value != want {
				t.Errorf("api-only Get(%s) = %q, %v; want %q", k, got.Value, err, want)
			}
		}

		// Pack all projects and verify every project resolves its own rewritten includes.
		allDir := filepath.Join(t.TempDir(), "all")
		if _, err := packer.Pack(pack.PackParams{
			Environments: []string{"production"},
			OutDir:       allDir,
		}); err != nil {
			t.Fatalf("Pack all: %v", err)
		}
		validator, err = f.NewValidateService(allDir)
		if err != nil {
			t.Fatalf("NewValidateService(all): %v", err)
		}
		report, err = validator.Validate(validate.ValidateParams{Strict: true})
		if err != nil || report.Failed {
			t.Fatalf("Validate(all) = %+v, %v", report.Findings, err)
		}
		envSvc, err = f.NewEnvService(allDir)
		if err != nil {
			t.Fatalf("NewEnvService(all): %v", err)
		}
		for proj, wantRole := range map[string]string{
			"web":    "frontend",
			"api":    "frontend",
			"worker": "worker",
		} {
			gotPort, err := envSvc.Get(env.GetParams{Project: proj, Key: "port", Reveal: true})
			if err != nil || gotPort.Value != "8080" {
				t.Errorf("all Get(%s, port) = %q, %v; want 8080", proj, gotPort.Value, err)
			}
			gotRole, err := envSvc.Get(env.GetParams{Project: proj, Key: "role", Reveal: true})
			if err != nil || gotRole.Value != wantRole {
				t.Errorf("all Get(%s, role) = %q, %v; want %q", proj, gotRole.Value, err, wantRole)
			}
		}
	})
}

// TestNewScaffoldServiceNeedsNoWorkspace verifies the scaffold service extracts the
// embedded templates without a manifest.
func TestNewScaffoldServiceNeedsNoWorkspace(t *testing.T) {
	t.Parallel()

	targetDir := t.TempDir()
	svc, err := Factory{}.NewScaffoldService()
	if err != nil {
		t.Fatalf("NewScaffoldService: %v", err)
	}
	result, err := svc.Create(scaffold.CreateParams{
		Template:  scaffold.QuickStartTemplate,
		TargetDir: targetDir,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(result.Written) == 0 {
		t.Error("Create wrote no files")
	}
}

// TestNewCiphersWiresAllSupportedCiphers verifies newCiphers registers every
// supported cipher while selecting the requested target algorithm.
func TestNewCiphersWiresAllSupportedCiphers(t *testing.T) {
	t.Parallel()

	agePub := "age-pq1-public-key:00000000:age1pq1x"
	naclPub := "nacl-box-public-key:00000000:AAAA"

	for _, target := range []string{age.Algorithm, naclbox.Algorithm} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			ciphers, err := newCiphers(target)
			if err != nil {
				t.Fatalf("newCiphers(%q): %v", target, err)
			}
			if got := ciphers.Target().Algorithm(); got != target {
				t.Errorf("Target().Algorithm() = %q, want %q", got, target)
			}
			for _, alg := range []string{age.Algorithm, naclbox.Algorithm} {
				if c, ok := ciphers.ForAlgorithm(alg); !ok || c.Algorithm() != alg {
					t.Errorf("ForAlgorithm(%q) = (%v, %v)", alg, c, ok)
				}
			}
			if c, ok := ciphers.ForPublicKey(agePub); !ok ||
				c.Algorithm() != age.Algorithm {
				t.Errorf("ForPublicKey(age) = (%v, %v)", c, ok)
			}
			if c, ok := ciphers.ForPublicKey(naclPub); !ok ||
				c.Algorithm() != naclbox.Algorithm {
				t.Errorf("ForPublicKey(naclbox) = (%v, %v)", c, ok)
			}
		})
	}

	if _, err := newCiphers("rot13"); err == nil {
		t.Error("newCiphers(rot13) succeeded, want error")
	}
}

// TestExistingGroupSurvivesDefaultCipherChange verifies that a group created
// under nacl-box continues to support env resolution, secret writes/reads,
// keypair inspection, and explicit nacl-box rotation after secrets.cipher
// changes to age-pq1, while an unflagged rotation migrates it to age-pq1 and
// new groups use age-pq1.
func TestExistingGroupSurvivesDefaultCipherChange(t *testing.T) {
	t.Parallel()

	workspaceDir := testutil.CopyDir(t, minimalWorkspace)
	manifestPath := filepath.Join(workspaceDir, "envx.yaml")
	writeFile(t, manifestPath, testutil.YAML(`
		environments: [dev]
		secrets:
		  cipher: nacl-box
		projects:
		  app:
		    includes:
		      - env/app
	`))

	f, _ := countingFactory()
	secSvc, err := f.NewSecretsService(workspaceDir)
	if err != nil {
		t.Fatalf("NewSecretsService(nacl-box): %v", err)
	}
	naclGen, err := secSvc.GenerateKeypair("app", "")
	if err != nil {
		t.Fatalf("GenerateKeypair(app): %v", err)
	}
	if !strings.HasPrefix(naclGen.Keypair.PublicKey, "nacl-box-public-key:") {
		t.Fatalf("initial public key = %q, want nacl-box", naclGen.Keypair.PublicKey)
	}
	if _, err := secSvc.SetSecret(
		"app", "token", func() (string, error) { return "first", nil },
	); err != nil {
		t.Fatalf("SetSecret(token): %v", err)
	}

	// Switch workspace default cipher to age-pq1.
	writeFile(t, manifestPath, testutil.YAML(`
		environments: [dev]
		secrets:
		  cipher: age-pq1
		projects:
		  app:
		    includes:
		      - env/app
	`))

	secSvc, err = f.NewSecretsService(workspaceDir)
	if err != nil {
		t.Fatalf("NewSecretsService(age-pq1): %v", err)
	}
	envSvc, err := f.NewEnvService(workspaceDir)
	if err != nil {
		t.Fatalf("NewEnvService(age-pq1): %v", err)
	}

	// Existing secret resolves via EnvService.
	gotEnv, err := envSvc.Get(env.GetParams{
		Project: "app",
		Key:     "token",
		Reveal:  true,
		Options: workspace.Settings{
			Env: new("dev"),
		},
	})
	if err != nil {
		t.Fatalf("env.Get: %v", err)
	}
	if gotEnv.Value != "first" {
		t.Errorf("TOKEN = %q, want first", gotEnv.Value)
	}

	// Existing group continues to inspect, write, read, and rotate in nacl-box
	// when requested explicitly, and migrates to age-pq1 on a default rotate.
	meta, err := secSvc.InspectKeypair("app")
	if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyValid {
		t.Fatalf("InspectKeypair(app) = %+v, %v", meta, err)
	}
	if _, err := secSvc.SetSecret(
		"app", "token", func() (string, error) { return "second", nil },
	); err != nil {
		t.Fatalf("SetSecret(second): %v", err)
	}
	rot, err := secSvc.RotateKeypair("app", naclbox.Algorithm)
	if err != nil {
		t.Fatalf("RotateKeypair(app, nacl-box): %v", err)
	}
	if !strings.HasPrefix(rot.Keypair.PublicKey, "nacl-box-public-key:") {
		t.Errorf("rotated public key = %q, want nacl-box", rot.Keypair.PublicKey)
	}
	gotSecret, err := secSvc.GetSecret("app", "token")
	if err != nil || gotSecret.Value != "second" {
		t.Errorf("GetSecret(app/token) = %+v, %v", gotSecret, err)
	}

	migrated, err := secSvc.RotateKeypair("app", "")
	if err != nil {
		t.Fatalf("RotateKeypair(app, \"\"): %v", err)
	}
	if migrated.PreviousAlgorithm != naclbox.Algorithm ||
		migrated.Algorithm != age.Algorithm {
		t.Errorf(
			"migrated algorithms = (%q -> %q), want (%q -> %q)",
			migrated.PreviousAlgorithm, migrated.Algorithm,
			naclbox.Algorithm, age.Algorithm,
		)
	}
	if !strings.HasPrefix(migrated.Keypair.PublicKey, "age-pq1-public-key:") {
		t.Errorf("migrated public key = %q, want age-pq1", migrated.Keypair.PublicKey)
	}
	gotSecret, err = secSvc.GetSecret("app", "token")
	if err != nil || gotSecret.Value != "second" {
		t.Errorf("GetSecret(app/token) after migrate = %+v, %v", gotSecret, err)
	}

	// New groups use the updated workspace default cipher (age-pq1).
	newGen, err := secSvc.GenerateKeypair("billing", "")
	if err != nil {
		t.Fatalf("GenerateKeypair(billing): %v", err)
	}
	if !strings.HasPrefix(newGen.Keypair.PublicKey, "age-pq1-public-key:") {
		t.Errorf("new group public key = %q, want age-pq1", newGen.Keypair.PublicKey)
	}
}
