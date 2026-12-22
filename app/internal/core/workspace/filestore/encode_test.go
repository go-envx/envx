package filestore

import (
	"reflect"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// encodeManifest parses source and returns the workspace and its encoding.
func encodeManifest(
	t *testing.T, source string,
) (ws *workspace.Workspace, encoded string) {
	t.Helper()
	ws, err := parseDocument([]byte(source), "/ws/envx.yaml")
	if err != nil {
		t.Fatalf("parsing source: %v", err)
	}
	data, err := Encode(ws)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return ws, string(data)
}

// TestEncodePreservesWorkspace verifies every manifest field other than the
// file locations loads back unchanged, including YAML merge keys and text the
// encoder must quote.
func TestEncodePreservesWorkspace(t *testing.T) {
	t.Parallel()
	source := testutil.YAML(`
		environments: [development, production]
		settings: &defaults
		  delimiter: "\n"
		  env: production
		  overload: true
		  prefix: web
		  referencePattern: '\$\{([^}]+)\}'
		  suffix: v2
		validate:
		  namespaceKeyConflict: off
		projects:
		  api: &base
		    includes: [env/app, "yes"]
		    settings:
		      <<: *defaults
		      overload: false
		      delimiter: " "
		  worker:
		    <<: *base
		secrets:
		  cipher: nacl-box
		  op: {}
		  bws:
		    timeout: 1m30s
		    project: {development: "123", production: prod}
		  passwordstate:
		    url: https://passwords.example.com
		    listId: {production: 200}
		    field: Password
	`)
	ws, encoded := encodeManifest(t, source)

	got, err := parseDocument([]byte(encoded), ws.Path)
	if err != nil {
		t.Fatalf("parsing encoded manifest: %v\n%s", err, encoded)
	}
	got.Indent = ws.Indent
	if !reflect.DeepEqual(got, ws) {
		t.Errorf("workspace = %+v\nwant %+v\nencoded:\n%s", got, ws, encoded)
	}
}

// TestEncodeOmitsDefaultsAndLocations verifies defaults and file locations are
// left out, while a provider with no settings stays enabled.
func TestEncodeOmitsDefaultsAndLocations(t *testing.T) {
	t.Parallel()
	_, got := encodeManifest(t, testutil.YAML(`
		# comment
		environments: [production]
		localEnvPath: ../machine.env
		localKeysPath: ../machine.keys
		projects:
		  api:
		    includes: [api]
		secrets:
		  path: private/vault.yaml
		  cipher: age-pq1
		  op:
		    timeout: 30s
	`))
	want := testutil.YAML(`
		environments:
		  - production
		projects:
		  api:
		    includes:
		      - api
		secrets:
		  op: {}
	`)
	if got != want {
		t.Errorf("encoded:\n%s\nwant:\n%s", got, want)
	}
}
