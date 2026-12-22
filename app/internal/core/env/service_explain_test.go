package env

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/value"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// explainFixture serves secrets, templates, and failures for diagnosis.
func explainFixture(t *testing.T, host ...string) *Service {
	t.Helper()
	namespaces := newFakeNamespaces().base(t, appInclude, `
		password: secret://db/password
		host: db.local
		url: postgres://{{HOST}}:{{PASSWORD}}
		dangling: secret://db/missing
		loop: "{{LOOP}}"
		undefined: "{{NOWHERE}}"
		escaped: \{{HOST}}
		extra:
		  development: dev-only
		helper:
		  $internal: true
		  $default: hidden
	`)
	opener := &fakeOpener{plaintext: map[string]string{"secret://db/password": "s3cr3t"}}
	return newService(t, testWorkspace(), Dependencies{
		EnvNamespaces:    namespaces,
		HostEnvLookup:    hostOf(host...),
		NewValueResolver: opener.open,
	})
}

// explainEntries explains every key and indexes entries by key.
func explainEntries(
	t *testing.T, s *Service, params ExplainParams,
) map[string]ExplainEntry {
	t.Helper()
	result, err := s.Explain(params)
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	keys := make([]string, 0, len(result.Entries))
	out := make(map[string]ExplainEntry, len(result.Entries))
	for i := range result.Entries {
		keys = append(keys, result.Entries[i].Key)
		out[result.Entries[i].Key] = result.Entries[i]
	}
	if !slices.IsSorted(keys) {
		t.Errorf("keys = %v, want sorted", keys)
	}
	if result.WorkspaceDir != "/ws" {
		t.Errorf("WorkspaceDir = %q, want /ws", result.WorkspaceDir)
	}
	if result.Project != "app" {
		t.Errorf("Project = %q, want the implicitly selected app", result.Project)
	}
	return out
}

// TestExplainEvaluations verifies classification, masking, and findings.
func TestExplainEvaluations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// key is the explained key.
		key string
		// reveal requests plaintext.
		reveal bool
		// want is the expected evaluation, ignoring finding messages.
		want value.Evaluation
	}{
		{key: "HOST", want: value.Evaluation{Value: "db.local", Resolved: true}},
		{key: "PASSWORD", want: value.Evaluation{
			Kind: value.Secret, Value: "secret://db/password",
		}},
		{key: "PASSWORD", reveal: true, want: value.Evaluation{
			Kind: value.Secret, Value: "s3cr3t", Resolved: true,
		}},
		{key: "URL", want: value.Evaluation{Kind: value.Variable}},
		{key: "URL", reveal: true, want: value.Evaluation{
			Kind: value.Variable, Value: "postgres://db.local:s3cr3t", Resolved: true,
		}},
		{key: "ESCAPED", reveal: true, want: value.Evaluation{
			Value: "{{HOST}}", Resolved: true,
		}},
		{key: "DANGLING", want: value.Evaluation{
			Kind: value.Secret, Value: "secret://db/missing",
			Diagnostic: diagnostic.Finding{Code: diagnostic.SecretReferenceNotFound},
		}},
		{key: "LOOP", want: value.Evaluation{
			Kind:       value.Variable,
			Diagnostic: diagnostic.Finding{Code: diagnostic.CircularVariableReference},
		}},
		{key: "UNDEFINED", reveal: true, want: value.Evaluation{
			Kind:       value.Variable,
			Diagnostic: diagnostic.Finding{Code: diagnostic.UnresolvedVariableReference},
		}},
	}

	for _, tt := range tests {
		entries := explainEntries(t, explainFixture(t), ExplainParams{Reveal: tt.reveal})
		got := entries[tt.key].Evaluation
		if !tt.want.Diagnostic.IsZero() {
			def, _ := diagnostic.Lookup(tt.want.Diagnostic.Code)
			tt.want.Diagnostic.Level = def.Level
			tt.want.Diagnostic.Project = "app"
			tt.want.Diagnostic.Environment = "development"
			tt.want.Diagnostic.Key = tt.key
			tt.want.Diagnostic.YAMLKey = strings.ToLower(tt.key)
			tt.want.Diagnostic.Source = got.Diagnostic.Source
			tt.want.Diagnostic.Message = got.Diagnostic.Message
		}
		if got != tt.want {
			t.Errorf("%s reveal=%v = %+v, want %+v", tt.key, tt.reveal, got, tt.want)
		}
	}
}

// TestExplainSummary verifies the summary counts failed entries and reports
// the worst severity.
func TestExplainSummary(t *testing.T) {
	t.Parallel()

	result, err := explainFixture(t).Explain(ExplainParams{Reveal: true})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	got := result.Summary
	if got.Errors != 3 || got.Warnings != 0 || got.Severity() != severity.Error {
		t.Errorf("Summary = %+v (severity %v), want 3 errors", got, got.Severity())
	}
	if clean := (ExplanationSummary{}); clean.Severity() != severity.OK {
		t.Errorf("empty Summary severity = %v, want OK", clean.Severity())
	}
}

// TestExplainEntryMetadata verifies declared text, provenance, and secret
// derivation.
func TestExplainEntryMetadata(t *testing.T) {
	t.Parallel()

	entries := explainEntries(t, explainFixture(t), ExplainParams{})

	const reference = "secret://db/password"
	if got := entries["PASSWORD"]; got.Raw != reference || got.Declared != reference {
		t.Errorf("PASSWORD raw = %q declared = %q", got.Raw, got.Declared)
	}
	if !entries["HELPER"].Internal || entries["HOST"].Internal {
		t.Error("Internal should be true for HELPER and false for HOST")
	}
	if got := entries["EXTRA"].Origin.Winner; got.Path != appInclude+".yaml" ||
		got.Key != "extra.development" {
		t.Errorf("EXTRA winner = %+v", got)
	}
	for key, want := range map[string]bool{
		"PASSWORD": true, "URL": true, "HOST": false, "LOOP": false,
	} {
		if entries[key].Secret != want {
			t.Errorf("%s Secret = %v, want %v", key, entries[key].Secret, want)
		}
	}
}

// TestExplainHostValues verifies host values are opaque, masked unless
// revealed, and stay secret when they override a secret.
func TestExplainHostValues(t *testing.T) {
	t.Parallel()

	s := explainFixture(t, "PASSWORD=from-host", "HOST=h", "HOST_ONLY=x")
	entries := explainEntries(t, s, ExplainParams{})
	password := entries["PASSWORD"]
	if password.Raw != "" || password.Evaluation.Value != "" ||
		password.Evaluation.Resolved || !password.Secret {
		t.Errorf("masked host entry = %+v", password)
	}
	if password.Declared != "secret://db/password" {
		t.Errorf("PASSWORD declared = %q, want the replaced text", password.Declared)
	}
	if entries["HOST"].Secret || entries["HOST"].Raw != "" {
		t.Errorf("host override of config = %+v", entries["HOST"])
	}
	if !entries["URL"].Secret {
		t.Error("URL should derive from the host value standing in for a secret")
	}
	if _, ok := entries["HOST_ONLY"]; ok {
		t.Error("host-only key explained")
	}

	revealed := explainEntries(t, s, ExplainParams{Reveal: true})
	if got := revealed["PASSWORD"].Evaluation; got.Value != "from-host" || !got.Resolved {
		t.Errorf("revealed host evaluation = %+v", got)
	}

	overloaded := explainEntries(t, s, ExplainParams{
		Options: workspace.Settings{Overload: ptr(true)},
	})
	if !overloaded["URL"].Secret {
		t.Error("URL should derive from the namespace secret under overload")
	}
}

// TestExplainSecretThroughCycle verifies secret derivation through a
// host-broken cycle does not depend on which key is evaluated first.
func TestExplainSecretThroughCycle(t *testing.T) {
	t.Parallel()

	opener := &fakeOpener{plaintext: map[string]string{"secret://db/password": "s3cr3t"}}
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, `
			a: "{{B}}{{C}}"
			b: "{{A}}"
			c: secret://db/password
		`),
		HostEnvLookup:    hostOf("A=from-host"),
		NewValueResolver: opener.open,
	})
	for key, entry := range explainEntries(t, s, ExplainParams{Reveal: true}) {
		if !entry.Secret {
			t.Errorf("%s Secret = false, want true", key)
		}
	}
}

// TestExplainFindings verifies findings carry the exported key and the YAML that
// declares it, masked and revealed.
func TestExplainFindings(t *testing.T) {
	t.Parallel()

	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, `
			host: db.local
			api-port:
			  $type: port
			  development: http
		`),
	})
	want := diagnostic.Finding{
		Code: diagnostic.InvalidVariableValue, Level: severity.Error,
		Project: "app", Environment: "development",
		Key: "WEB_API_PORT", YAMLKey: "api-port", Source: "env/app.yaml:4",
		Message: "must be a valid port (1-65535)",
	}
	for _, reveal := range []bool{false, true} {
		entries := explainEntries(t, s, ExplainParams{
			Reveal: reveal, Options: workspace.Settings{Prefix: ptr("web")},
		})
		port := entries["WEB_API_PORT"]
		if !slices.Equal(port.Findings, []diagnostic.Finding{want}) ||
			port.Evaluation.Diagnostic != want || port.Evaluation.Resolved {
			t.Errorf("reveal=%v port = %+v, want only %+v", reveal, port, want)
		}
		if host := entries["WEB_HOST"].Findings; host != nil {
			t.Errorf("reveal=%v host findings = %+v, want none", reveal, host)
		}
	}
}

// TestExplainKey verifies single-key selection is case-insensitive and a
// missing key fails.
func TestExplainKey(t *testing.T) {
	t.Parallel()

	s := explainFixture(t)
	result, err := s.Explain(ExplainParams{Key: "host"})
	if err != nil || len(result.Entries) != 1 || result.Entries[0].Key != "HOST" {
		t.Errorf("Explain(host) = %+v, %v", result, err)
	}
	if _, err := s.Explain(ExplainParams{Key: "nope"}); !errors.Is(err, ErrKeyNotFound) {
		t.Errorf("Explain(missing key) error = %v, want ErrKeyNotFound", err)
	}
}

// stubResolver delegates Resolve and Evaluate to closures for focused tests.
type stubResolver struct {
	resolve  func(raw, env string) (string, error)
	evaluate func(raw, env string) value.Evaluation
}

// Resolve implements ValueResolver.
func (r stubResolver) Resolve(raw, env string) (string, error) {
	return r.resolve(raw, env)
}

// Evaluate implements ValueResolver.
func (r stubResolver) Evaluate(raw, env string) value.Evaluation {
	return r.evaluate(raw, env)
}

// TestExplainEscapedLiteralStaticValidation verifies offline static validation
// validates the unescaped plaintext of escaped reference literals so static
// and runtime validation agree.
func TestExplainEscapedLiteralStaticValidation(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, `
		literal_url:
		  $type: url
		  $default: '\secret://example/path'
	`)
	open := func(resolve.ResolverParams) (resolve.ValueResolver, error) {
		unescape := func(raw string) string {
			if rest, ok := strings.CutPrefix(raw, `\secret://`); ok {
				return "secret://" + rest
			}
			return raw
		}
		return stubResolver{
			resolve: func(raw, _ string) (string, error) {
				return unescape(raw), nil
			},
			evaluate: func(raw, _ string) value.Evaluation {
				return value.Evaluation{
					Kind:     value.Config,
					Value:    unescape(raw),
					Resolved: true,
				}
			},
		}, nil
	}
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces:    namespaces,
		NewValueResolver: open,
	})

	for _, reveal := range []bool{false, true} {
		entries := explainEntries(t, s, ExplainParams{Reveal: reveal})
		entry := entries["LITERAL_URL"]
		if !entry.Evaluation.Diagnostic.IsZero() || len(entry.Findings) > 0 {
			t.Errorf(
				"reveal=%v LITERAL_URL got findings %+v, want none",
				reveal, entry.Findings,
			)
		}
		if entry.Evaluation.Value != "secret://example/path" || !entry.Evaluation.Resolved {
			t.Errorf(
				"reveal=%v LITERAL_URL = %+v, want resolved secret://example/path",
				reveal, entry.Evaluation,
			)
		}
	}
}

// TestExplainIgnoreHostOverrides verifies IgnoreHostOverrides evaluates
// declared namespace values even when ambient host overrides are present, while
// still allowing pure host references to resolve.
func TestExplainIgnoreHostOverrides(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, `
		port:
		  $type: port
		  development: wrong
		home_dir: '{{ HOME }}'
	`)
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: namespaces,
		HostEnvLookup: hostOf("PORT=8080", "HOME=/home/dev"),
	})

	entries := explainEntries(t, s, ExplainParams{IgnoreHostOverrides: true})
	port := entries["PORT"]
	if len(port.Findings) != 1 ||
		port.Findings[0].Code != diagnostic.InvalidVariableValue {
		t.Errorf("PORT findings = %+v, want InvalidVariableValue", port.Findings)
	}
	if got := entries["HOME_DIR"].Findings; len(got) != 0 {
		t.Errorf("HOME_DIR findings = %+v, want none", got)
	}
}

// TestExplainBlankRequiredFindings verifies a blank required value reports only
// the missing variable, whether literal or composed and in both masked and
// revealed modes.
func TestExplainBlankRequiredFindings(t *testing.T) {
	t.Parallel()

	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, `
			blank: ""
			literal:
			  $required: true
			  $type: integer
			  $default: ""
			whitespace:
			  $required: true
			  $type: integer
			  $default: "  "
			composed:
			  $required: true
			  $type: integer
			  $default: "{{ BLANK }}"
			optional:
			  $type: integer
			  $default: ""
		`),
	})
	want := map[string]diagnostic.Code{
		"LITERAL":    diagnostic.MissingRequiredVariable,
		"WHITESPACE": diagnostic.MissingRequiredVariable,
		"COMPOSED":   diagnostic.MissingRequiredVariable,
		"OPTIONAL":   diagnostic.InvalidVariableValue,
	}
	for _, reveal := range []bool{false, true} {
		entries := explainEntries(t, s, ExplainParams{Reveal: reveal})
		for key, code := range want {
			entry := entries[key]
			if len(entry.Findings) != 1 || entry.Findings[0].Code != code ||
				entry.Evaluation.Diagnostic.Code != code {
				t.Errorf(
					"reveal=%v %s findings = %+v, want only %s",
					reveal, key, entry.Findings, code,
				)
			}
		}
	}
}

// TestExplainSharedDependenciesEvaluateLinearly verifies masked evaluation of a
// layered graph, where every variable references the next one twice, does not
// revisit shared dependencies once per path.
func TestExplainSharedDependenciesEvaluateLinearly(t *testing.T) {
	t.Parallel()

	const depth = 14
	var doc strings.Builder
	for i := range depth {
		fmt.Fprintf(&doc, "v%d: \"{{V%d}}{{V%d}}\"\n", i, i+1, i+1)
	}
	fmt.Fprintf(&doc, "v%d: \"\"\n", depth)

	evaluations := 0
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, doc.String()),
		NewValueResolver: func(resolve.ResolverParams) (resolve.ValueResolver, error) {
			return stubResolver{
				resolve: func(raw, _ string) (string, error) { return raw, nil },
				evaluate: func(raw, _ string) value.Evaluation {
					evaluations++
					return value.Evaluation{Kind: value.Config, Value: raw, Resolved: true}
				},
			}, nil
		},
	})
	explainEntries(t, s, ExplainParams{})
	if limit := 10 * (depth + 1); evaluations > limit {
		t.Errorf("evaluations = %d, want at most %d", evaluations, limit)
	}
}

// TestExplainConflictWarningOnAbsent verifies an optional variable replaced by
// an environment-scoped definition in a later namespace is marked Absent while
// preserving its warning-level conflict diagnostic.
func TestExplainConflictWarningOnAbsent(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().
		base(t, appInclude, `
			x: first
			y: keep
		`).
		base(t, webInclude, `
			x:
			  development: second
		`)

	ws := testWorkspace()
	ws.Projects["app"] = workspace.Project{
		Includes:     []string{"env/app", "env/web"},
		IncludePaths: []string{appInclude, webInclude},
	}
	ws.ValidateSeverities = map[string]string{"namespaceKeyConflict": "warn"}
	s := newService(t, ws, Dependencies{EnvNamespaces: namespaces})

	prod := "production"
	explained, err := s.Explain(ExplainParams{
		Reveal:  true,
		Options: workspace.Settings{Env: &prod},
	})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if explained.Summary.Errors != 0 || explained.Summary.Warnings != 1 {
		t.Fatalf("Summary = %+v, want 0 errors and 1 warning", explained.Summary)
	}

	byKey := make(map[string]ExplainEntry, len(explained.Entries))
	for _, entry := range explained.Entries {
		byKey[entry.Key] = entry
	}
	x, ok := byKey["X"]
	if !ok {
		t.Fatalf("missing X in %+v", explained.Entries)
	}
	if !x.Absent || x.Evaluation.Resolved ||
		x.Evaluation.Diagnostic.Code != diagnostic.NamespaceKeyConflict ||
		x.Evaluation.Diagnostic.Level != severity.Warn {
		t.Errorf("X = %+v, want Absent with warn NAMESPACE_KEY_CONFLICT", x)
	}
	y, ok := byKey["Y"]
	if !ok {
		t.Fatalf("missing Y in %+v", explained.Entries)
	}
	if y.Absent || !y.Evaluation.Resolved || y.Evaluation.Value != "keep" {
		t.Errorf("Y = %+v, want present resolved \"keep\"", y)
	}
}
