package filestore_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/core/workspace/filestore"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// minimalManifest is a valid single-project manifest for discovery tests.
var minimalManifest = testutil.YAML(`
	environments: [dev]
	projects:
	  app:
	    includes: [env/app]
`)

// writeManifest writes a manifest file into a fresh temp dir and returns its path.
func writeManifest(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "envx.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// newRepository constructs a filestore Repository for path using the
// conventional filename.
func newRepository(t *testing.T, path string) *filestore.Repository {
	t.Helper()
	repo, err := filestore.New(filestore.Params{
		Path: path,
	})
	if err != nil {
		t.Fatalf("filestore.New: %v", err)
	}
	return repo
}

// TestNewDefaultsFilename verifies construction defaults to the conventional
// filename when omitted.
func TestNewDefaultsFilename(t *testing.T) {
	t.Parallel()

	repo, err := filestore.New(filestore.Params{})
	if err != nil {
		t.Fatalf("filestore.New: %v", err)
	}
	if repo == nil {
		t.Fatal("expected non-nil repository")
	}
}

// TestNewCustomFilename verifies construction respects a custom manifest filename.
func TestNewCustomFilename(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	customFile := "custom.yaml"
	manifestPath := filepath.Join(dir, customFile)
	if err := os.WriteFile(manifestPath, []byte(minimalManifest), 0o600); err != nil {
		t.Fatal(err)
	}

	repo, err := filestore.New(filestore.Params{
		Path:     dir,
		Filename: customFile,
	})
	if err != nil {
		t.Fatalf("filestore.New: %v", err)
	}
	ws, err := repo.Load()
	if err != nil {
		t.Fatalf("repo.Load: %v", err)
	}
	if len(ws.Environments) != 1 || ws.Environments[0] != "dev" {
		t.Errorf("got environments %v, want [dev]", ws.Environments)
	}
}

// TestLoadValid verifies a well-formed manifest parses with its path recorded.
func TestLoadValid(t *testing.T) {
	t.Parallel()

	path := writeManifest(t, testutil.YAML(`
		environments: [development, production]
		secrets:
		  path: ./private/secrets.yaml
		  cipher: age-pq1
		projects:
		  api:
		    includes:
		      - env/postgres
	`))
	ws, err := newRepository(t, path).Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ws.Path != path {
		t.Errorf("Path = %q, want %q", ws.Path, path)
	}
	if ws.Root != filepath.Dir(path) {
		t.Errorf("Root = %q, want %q", ws.Root, filepath.Dir(path))
	}
	if !ws.HasEnvironment("production") {
		t.Error("expected production environment to be present")
	}
	wantSecrets := filepath.Join(ws.Root, "private", "secrets.yaml")
	if ws.Secrets.SecretsPath != wantSecrets {
		t.Errorf("SecretsPath = %q, want %q", ws.Secrets.SecretsPath, wantSecrets)
	}
	if ws.Secrets.Cipher != "age-pq1" {
		t.Errorf("Cipher = %q, want age-pq1", ws.Secrets.Cipher)
	}
	if _, ok := ws.LookupProject("api"); !ok {
		t.Error("expected project api to be present")
	}
}

// TestLoadProviders verifies declared providers load with default timeouts and
// undeclared providers stay disabled.
func TestLoadProviders(t *testing.T) {
	t.Parallel()

	path := writeManifest(t, testutil.YAML(`
		environments: [development, production]
		projects:
		  app:
		    includes: [env/app]
		secrets:
		  op: {}
		  bws:
		    project:
		      development: web-app-dev
		      production: 3f2a0c1e-0000-0000-0000-000000000000
		  passwordstate:
		    url: https://pw.example.com
		    listId:
		      development: 1988
		      production: 1990
		    field: GenericField1
		    timeout: 5s
	`))
	ws, err := newRepository(t, path).Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := workspace.ProvidersConfig{
		OnePassword: &workspace.CLIProviderConfig{Timeout: 30 * time.Second},
		Bitwarden: &workspace.BitwardenConfig{
			Timeout: 30 * time.Second,
			Projects: map[string]string{
				"development": "web-app-dev",
				"production":  "3f2a0c1e-0000-0000-0000-000000000000",
			},
		},
		Passwordstate: &workspace.PasswordstateConfig{
			Timeout: 5 * time.Second,
			URL:     "https://pw.example.com",
			ListIDs: map[string]int{"development": 1988, "production": 1990},
			Field:   "GenericField1",
		},
	}
	if !reflect.DeepEqual(ws.Secrets.Providers, want) {
		t.Errorf("Providers = %+v, want %+v", ws.Secrets.Providers, want)
	}
}

// TestLoadProvidersRejectsInvalid verifies unknown providers and invalid
// provider settings fail at load.
func TestLoadProvidersRejectsInvalid(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		body string
		want string
	}{
		"unknown provider": {
			body: testutil.YAML(`
				secrets:
				  vault: {}
			`),
			want: `unknown secrets setting "vault"`,
		},
		"secrets.providers rejected": {
			body: testutil.YAML(`
				secrets:
				  providers:
				    op: {}
			`),
			want: `unknown secrets setting "providers"`,
		},
		"bad timeout": {
			body: testutil.YAML(`
				secrets:
				  bws:
				    timeout: soon
			`),
			want: "positive duration",
		},
		"negative timeout": {
			body: testutil.YAML(`
				secrets:
				  op:
				    timeout: -1s
			`),
			want: "positive duration",
		},
		"zero listId": {
			body: testutil.YAML(`
				secrets:
				  passwordstate:
				    listId: {dev: 0}
			`),
			want: `listId for environment "dev" must be a positive integer`,
		},
		"non-numeric listId": {
			body: testutil.YAML(`
				secrets:
				  passwordstate:
				    listId: {dev: web}
			`),
			want: `listId for environment "dev" must be a positive integer`,
		},
		"scalar listId": {
			body: testutil.YAML(`
				secrets:
				  passwordstate:
				    listId: 1990
			`),
			want: `listId must map each environment to a value, ` +
				`such as "listId: {development: 1988}"`,
		},
		"undeclared listId environment": {
			body: testutil.YAML(`
				secrets:
				  passwordstate:
				    listId: {qa: 1}
			`),
			want: `secrets.passwordstate.listId: environment "qa" is not declared`,
		},
		"scalar project": {
			body: testutil.YAML(`
				secrets:
				  bws:
				    project: web-app
			`),
			want: `project must map each environment to a value, ` +
				`such as "project: {development: web-app-dev}"`,
		},
		"empty project": {
			body: testutil.YAML(`
				secrets:
				  bws:
				    project: {dev: ""}
			`),
			want: `project for environment "dev" must be a non-empty project name or ID`,
		},
		"nested project": {
			body: testutil.YAML(`
				secrets:
				  bws:
				    project: {dev: [a]}
			`),
			want: `project for environment "dev" must be a non-empty project name or ID`,
		},
		"undeclared project environment": {
			body: testutil.YAML(`
				secrets:
				  bws:
				    project: {qa: app}
			`),
			want: `secrets.bws.project: environment "qa" is not declared`,
		},
		"empty field": {
			body: testutil.YAML(`
				secrets:
				  passwordstate:
				    field: ""
			`),
			want: "field must be a non-empty string",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := writeManifest(t, minimalManifest+tt.body)
			_, err := newRepository(t, path).Load()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Load error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

// TestLoadFromDirectoryPath verifies a directory manifest path resolves to the
// conventional manifest inside it.
func TestLoadFromDirectoryPath(t *testing.T) {
	t.Parallel()

	manifestPath := writeManifest(t, minimalManifest)
	dir := filepath.Dir(manifestPath)
	ws, err := newRepository(t, dir).Load()
	if err != nil {
		t.Fatalf("Load from directory: %v", err)
	}
	if ws.Path != manifestPath {
		t.Errorf("Path = %q, want %q", ws.Path, manifestPath)
	}
}

// TestLoadFromDirectoryMissingManifest verifies a directory manifest path with no
// manifest inside reports an actionable error wrapping ErrNotFound.
func TestLoadFromDirectoryMissingManifest(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, err := newRepository(t, dir).Load()
	if err == nil {
		t.Fatal("expected an error for a directory without a manifest")
	}
	if !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
	got := err.Error()
	if !strings.Contains(got, "envx.yaml") || !strings.Contains(got, dir) {
		t.Errorf("error %q should name the manifest filename and directory", got)
	}
}

// TestLoadMissingManifest verifies an absent manifest returns ErrNotFound.
func TestLoadMissingManifest(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "missing.yaml")
	_, err := newRepository(t, path).Load()
	if err == nil {
		t.Fatal("expected error for missing manifest")
	}
	if !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
}

// TestLoadWalksUpFromWorkDir verifies discovery without an explicit path finds
// the manifest in an ancestor of the work directory.
func TestLoadWalksUpFromWorkDir(t *testing.T) {
	t.Parallel()

	manifestPath := writeManifest(t, minimalManifest)
	nested := filepath.Join(filepath.Dir(manifestPath), "apps", "api")
	if err := os.MkdirAll(nested, 0o750); err != nil {
		t.Fatal(err)
	}

	repo, err := filestore.New(filestore.Params{WorkDir: nested})
	if err != nil {
		t.Fatalf("filestore.New: %v", err)
	}
	ws, err := repo.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ws.Path != manifestPath {
		t.Errorf("Path = %q, want %q", ws.Path, manifestPath)
	}
}

// TestLoadWalkUpStopsAtGitRoot verifies discovery does not escape the git
// repository containing the work directory.
func TestLoadWalkUpStopsAtGitRoot(t *testing.T) {
	t.Parallel()

	manifestPath := writeManifest(t, minimalManifest)
	repoRoot := filepath.Join(filepath.Dir(manifestPath), "repo")
	if err := os.MkdirAll(filepath.Join(repoRoot, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}

	repo, err := filestore.New(filestore.Params{WorkDir: repoRoot})
	if err != nil {
		t.Fatalf("filestore.New: %v", err)
	}
	if _, err := repo.Load(); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
}
