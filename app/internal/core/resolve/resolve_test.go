package resolve

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/value"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// secretScheme marks text the fake resolver treats as a secret reference.
const secretScheme = "secret://"

// fixture is a one-project workspace over in-memory namespaces and secrets.
type fixture struct {
	// files maps an include name to its YAML.
	files map[string]string
	// includes lists the project's includes in order.
	includes []string
	// settings are the workspace settings.
	settings workspace.Settings
	// severities are the manifest's validate overrides.
	severities map[string]string
	// host serves host variables.
	host *hostenv.Lookup
	// secrets maps a reference to its plaintext.
	secrets map[string]string
	// evaluated counts evaluations of each declared text.
	evaluated map[string]int
}

// newFixture returns a fixture whose only namespace is env/app.yaml.
func newFixture(yaml string, host ...string) *fixture {
	return &fixture{
		files:     map[string]string{"env/app": testutil.YAML(yaml)},
		includes:  []string{"env/app"},
		host:      hostenv.From(host),
		evaluated: make(map[string]int),
	}
}

// Load implements NamespaceReader.
func (f *fixture) Load(include string) (namespace.File, error) {
	data, ok := f.files[strings.TrimPrefix(include, "/ws/")]
	if !ok {
		return namespace.File{}, os.ErrNotExist
	}
	return namespace.File{Data: []byte(data), SourcePath: include + ".yaml"}, nil
}

// fakeResolver resolves the fixture's secrets.
type fakeResolver struct {
	*fixture
	// reveal returns plaintext instead of masking references.
	reveal bool
}

// Resolve implements ValueResolver.
func (r fakeResolver) Resolve(raw, _ string) (string, error) {
	plaintext, ok := r.secrets[raw]
	if !r.reveal || !strings.HasPrefix(raw, secretScheme) {
		return raw, nil
	}
	if !ok {
		return "", fmt.Errorf("%s is not stored", raw)
	}
	return plaintext, nil
}

// Evaluate implements ValueResolver.
func (r fakeResolver) Evaluate(raw, _ string) value.Evaluation {
	r.evaluated[raw]++
	if !strings.HasPrefix(raw, secretScheme) {
		return value.Evaluation{Value: raw, Resolved: true}
	}
	out := value.Evaluation{Kind: value.Secret, Value: raw}
	plaintext, ok := r.secrets[raw]
	switch {
	case !ok:
		out.Diagnostic = diagnostic.Finding{
			Code: diagnostic.SecretReferenceNotFound, Level: severity.Error, Message: "m",
		}
	case r.reveal:
		out.Value, out.Resolved = plaintext, true
	}
	return out
}

// open opens the fixture's project.
func (f *fixture) open(t *testing.T) (*Definitions, error) {
	t.Helper()
	paths := make([]string, len(f.includes))
	for i, include := range f.includes {
		paths[i] = "/ws/" + include
	}
	pipeline, err := New(workspace.Workspace{
		Root:               "/ws",
		Environments:       []string{"dev", "prod"},
		Settings:           f.settings,
		ValidateSeverities: f.severities,
		Projects: map[string]workspace.Project{
			"app": {Includes: f.includes, IncludePaths: paths},
		},
	}, Dependencies{
		Namespaces: f,
		Host:       f.host,
		NewValueResolver: func(params ResolverParams) (ValueResolver, error) {
			return fakeResolver{fixture: f, reveal: params.Reveal}, nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return pipeline.Open(OpenParams{})
}

// declare returns the project's declarations.
func (f *fixture) declare(t *testing.T, params DeclareParams) *Declared {
	t.Helper()
	definitions, err := f.open(t)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	declared, err := definitions.Declare(params)
	if err != nil {
		t.Fatalf("Declare: %v", err)
	}
	return declared
}

// resolve returns the first environment ready to evaluate.
func (f *fixture) resolve(t *testing.T, reveal bool) *Resolved {
	t.Helper()
	resolved, err := f.declare(t, DeclareParams{}).Resolve(reveal)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return resolved
}

// find returns the declaration exported as key.
func find(t *testing.T, declared *Declared, key string) *Declaration {
	t.Helper()
	declaration, ok := declared.Find(key)
	if !ok {
		t.Fatalf("%s is not declared", key)
	}
	return declaration
}

// ptr returns a pointer to v.
func ptr[T any](v T) *T {
	return &v
}
