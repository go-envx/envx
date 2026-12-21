package env

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/value"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/lib/process"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// secretPrefix marks values the fake resolver treats as secret references.
const secretPrefix = "secret://"

// fakeNamespaces is an in-memory NamespaceReader keyed by include path.
type fakeNamespaces struct {
	// files maps an include path to its raw YAML bytes.
	files map[string][]byte
	// reads counts Load calls.
	reads int
}

// fakeResolver resolves "secret://" references from a plaintext table.
type fakeResolver struct {
	// reveal decrypts references instead of masking them.
	reveal bool
	// plaintext maps references to their plaintext.
	plaintext map[string]string
	// codes maps references to the finding code they report.
	codes map[string]diagnostic.Code
}

// fakeOpener opens fakeResolvers and records each call.
type fakeOpener struct {
	// plaintext is handed to every opened resolver.
	plaintext map[string]string
	// codes is handed to every opened resolver.
	codes map[string]diagnostic.Code
	// calls counts opened resolvers.
	calls int
	// reveal records the last reveal policy.
	reveal bool
}

// fakeExecutor records the command it would run.
type fakeExecutor struct {
	// command is the last command executed.
	command process.Command
	// calls counts executions.
	calls int
	// err is returned from every execution.
	err error
}

// newFakeNamespaces returns an empty namespace reader.
func newFakeNamespaces() *fakeNamespaces {
	return &fakeNamespaces{
		files: make(map[string][]byte),
	}
}

// base sets an include's single-file namespace document from YAML.
func (f *fakeNamespaces) base(t *testing.T, include, text string) *fakeNamespaces {
	t.Helper()
	f.files[include] = []byte(testutil.YAML(text))
	return f
}

// Load implements NamespaceReader.
func (f *fakeNamespaces) Load(include string) (NamespaceFile, error) {
	f.reads++
	data, ok := f.files[include]
	if !ok {
		return NamespaceFile{}, fmt.Errorf("loading %s.yaml: %w", include, os.ErrNotExist)
	}
	return NamespaceFile{Data: data, SourcePath: include + ".yaml"}, nil
}

// Resolve implements ValueResolver.
func (r fakeResolver) Resolve(raw, _ string) (string, error) {
	if !strings.HasPrefix(raw, secretPrefix) || !r.reveal {
		return raw, nil
	}
	plaintext, ok := r.plaintext[raw]
	if !ok {
		return "", fmt.Errorf("secret %s not found", raw)
	}
	return plaintext, nil
}

// Evaluate implements ValueResolver.
func (r fakeResolver) Evaluate(raw, _ string) value.Evaluation {
	if !strings.HasPrefix(raw, secretPrefix) {
		return value.Evaluation{Kind: value.Config, Value: raw, Resolved: true}
	}
	eval := value.Evaluation{Kind: value.Secret, Value: raw}
	if code, ok := r.codes[raw]; ok {
		def, _ := diagnostic.Lookup(code)
		eval.Diagnostic = diagnostic.Finding{Code: code, Level: def.Level, Message: "m"}
		return eval
	}
	plaintext, ok := r.plaintext[raw]
	if !ok {
		eval.Diagnostic = diagnostic.Finding{
			Code:    diagnostic.SecretReferenceNotFound,
			Level:   severity.Error,
			Message: "not found",
		}
		return eval
	}
	if r.reveal {
		eval.Value, eval.Resolved = plaintext, true
	}
	return eval
}

// open implements Dependencies.NewValueResolver.
func (o *fakeOpener) open(params ResolverParams) (ValueResolver, error) {
	o.calls++
	o.reveal = params.Reveal
	return fakeResolver{
		reveal:    params.Reveal,
		plaintext: o.plaintext,
		codes:     o.codes,
	}, nil
}

// run implements Executor.
func (e *fakeExecutor) run(command process.Command) error {
	e.calls++
	e.command = command
	return e.err
}

// hostOf returns a lookup over KEY=value pairs.
func hostOf(environ ...string) *hostenv.Lookup {
	return hostenv.From(environ)
}

// hostVars returns the variables of KEY=value pairs as an operation's host map.
func hostVars(environ ...string) map[string]hostenv.Var {
	vars, _ := hostOf(environ...).All()
	return vars
}

// fileHostOf returns a lookup over a local env file with content and the given
// process KEY=value pairs, plus the file path.
func fileHostOf(
	t *testing.T, content string, environ ...string,
) (lookup *hostenv.Lookup, path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "envx.local.env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return hostenv.NewLookup(hostenv.Options{
		File:    path,
		Environ: func() []string { return environ },
	}), path
}
