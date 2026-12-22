package env

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// materializeFixture serves a namespace with optional failing keys.
func materializeFixture(t *testing.T, yaml string, host ...string) *Service {
	t.Helper()
	opener := &fakeOpener{plaintext: map[string]string{"secret://db/password": "s3cr3t"}}
	return newService(t, testWorkspace(), Dependencies{
		EnvNamespaces:    newFakeNamespaces().base(t, appInclude, yaml),
		HostEnvLookup:    hostOf(host...),
		NewValueResolver: opener.open,
	})
}

// TestMaterialize verifies the complete environment includes resolved,
// substituted, and host-only values.
func TestMaterialize(t *testing.T) {
	t.Parallel()

	s := materializeFixture(t, `
		password: secret://db/password
		url: "{{HOST}}:{{PASSWORD}}"
		host: file
		opaque: x
	`, "HOST=from-host", "OPAQUE=secret://db/missing", "HOST_ONLY=extra")
	result, err := s.Materialize(MaterializeParams{})
	if err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	want := map[string]string{
		"PASSWORD": "s3cr3t", "URL": "from-host:s3cr3t", "HOST": "from-host",
		"OPAQUE": "secret://db/missing", "HOST_ONLY": "extra",
	}
	got := result.Environment.All()
	if len(got) != len(want) {
		t.Errorf("All = %v, want %v", got, want)
	}
	for key, text := range want {
		if got[key] != text {
			t.Errorf("%s = %q, want %q", key, got[key], text)
		}
	}
	if result.Warnings != nil {
		t.Errorf("Warnings = %v, want nil", result.Warnings)
	}
	origin, ok := result.Environment.Origin("HOST_ONLY")
	if !ok || !origin.Winner.IsHost() {
		t.Errorf("HOST_ONLY origin = %+v", origin)
	}
}

// TestMaterializeStrict verifies every failure is reported in key order
// without values.
func TestMaterializeStrict(t *testing.T) {
	t.Parallel()

	s := materializeFixture(t, `
		b: secret://db/missing-b
		a: secret://db/missing-a
		password: secret://db/password
	`)
	_, err := s.Materialize(MaterializeParams{})
	if err == nil {
		t.Fatal("Materialize succeeded")
	}
	text := err.Error()
	if strings.Index(text, "resolving A") > strings.Index(text, "resolving B") ||
		strings.Contains(text, "s3cr3t") {
		t.Errorf("error = %q, want A before B and no plaintext", text)
	}

	_, err = materializeFixture(t, `loop: "{{LOOP}}"`).Materialize(MaterializeParams{})
	if !errors.Is(err, ErrCircularReference) {
		t.Errorf("cycle error = %v", err)
	}
}

// TestMaterializeTolerant verifies failures become sorted warnings and keys
// keep host values or are omitted.
func TestMaterializeTolerant(t *testing.T) {
	t.Parallel()

	s := materializeFixture(t, `
		dangling: secret://db/missing
		missing: "{{NOWHERE}}"
		loop: "{{LOOP}}"
		ok: fine
	`, "DANGLING=from-host", "LOOP=from-host")
	overload := workspace.Settings{Overload: ptr(true)}
	result, err := s.Materialize(MaterializeParams{
		Options: overload, IgnoreErrors: true,
	})
	if err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	all := result.Environment.All()
	if all["OK"] != "fine" || all["DANGLING"] != "from-host" ||
		all["LOOP"] != "from-host" {
		t.Errorf("environment = %v", all)
	}
	for _, key := range []string{"DANGLING", "LOOP"} {
		origin, ok := result.Environment.Origin(key)
		if !ok || !origin.Winner.IsHost() || len(origin.Shadowed) != 1 ||
			origin.Shadowed[0].IsHost() {
			t.Errorf("%s origin = %+v, want host winner over namespace", key, origin)
		}
	}
	if _, ok := all["MISSING"]; ok {
		t.Error("MISSING should be omitted")
	}
	if _, ok := result.Environment.Origin("MISSING"); ok {
		t.Error("MISSING should have no origin")
	}

	want := []diagnostic.Finding{
		{Code: diagnostic.SecretReferenceIsUnresolved, Key: "DANGLING"},
		{Code: diagnostic.CircularVariableReference, Key: "LOOP"},
		{Code: diagnostic.UnresolvedVariableReference, Key: "MISSING"},
	}
	if len(result.Warnings) != len(want) {
		t.Fatalf("Warnings = %+v, want %d", result.Warnings, len(want))
	}
	for i, w := range result.Warnings {
		if w.Code != want[i].Code || w.Key != want[i].Key || w.Level != severity.Warn ||
			w.Project != "app" || w.Environment != "development" {
			t.Errorf("warning %d = %+v, want %+v", i, w, want[i])
		}
	}
	if !strings.Contains(result.Warnings[0].Message, "keeping the value") ||
		!strings.HasPrefix(result.Warnings[2].Message, "omitting MISSING") {
		t.Errorf("messages = %q / %q", result.Warnings[0].Message, result.Warnings[2].Message)
	}
}

// TestMaterializeReadsHostOnce verifies one host read serves merging within
// an operation and across operations.
func TestMaterializeReadsHostOnce(t *testing.T) {
	t.Parallel()

	reads := 0
	opener := &fakeOpener{}
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, "a: b"),
		HostEnvLookup: hostenv.NewLookup(hostenv.Options{Environ: func() []string {
			reads++
			return []string{"X=1"}
		}}),
		NewValueResolver: opener.open,
	})
	for range 2 {
		if _, err := s.Materialize(MaterializeParams{}); err != nil {
			t.Fatalf("Materialize: %v", err)
		}
	}
	if reads != 1 || opener.calls != 2 || !opener.reveal {
		t.Errorf(
			"reads = %d opens = %d reveal = %v",
			reads, opener.calls, opener.reveal,
		)
	}
}

// TestPostSubstitutionAffixesAndInternal verifies canonical substitution with
// prefix/suffix, affixed host overrides, raw host fallback, and $internal
// exclusion from Materialize.
func TestPostSubstitutionAffixesAndInternal(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, `
		db_host:
		  $internal: true
		  $required: true
		  development: localhost
		  production: db.internal.example.com
		port:
		  $type: port
		  $default: 5432
		database_url:
		  $required: true
		  $type: url
		  $default: postgres://app@{{ DB_HOST }}:{{ PORT }}/app
		home_ref: "{{ HOME }}"
	`)

	ws := testWorkspace()
	ws.Settings.Prefix = ptr("web")
	s := newService(t, ws, Dependencies{
		EnvNamespaces: namespaces,
		HostEnvLookup: hostOf("WEB_PORT=6432", "HOME=/home/dev"),
	})

	mat, err := s.Materialize(MaterializeParams{})
	if err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	if _, leaked := mat.Environment.Get("WEB_DB_HOST"); leaked {
		t.Error("internal variable WEB_DB_HOST leaked into Materialize output")
	}
	if _, leaked := mat.Environment.Get("DB_HOST"); leaked {
		t.Error("internal variable DB_HOST leaked into Materialize output")
	}
	const wantURL = "postgres://app@localhost:6432/app"
	if got, _ := mat.Environment.Get("WEB_DATABASE_URL"); got != wantURL {
		t.Errorf("WEB_DATABASE_URL = %q, want %s", got, wantURL)
	}
	if got, _ := mat.Environment.Get("WEB_HOME_REF"); got != "/home/dev" {
		t.Errorf("WEB_HOME_REF = %q, want /home/dev", got)
	}

	// Explain and Get retain $internal variables.
	gotInternal, err := s.Get(GetParams{Key: "WEB_DB_HOST", Reveal: true})
	if err != nil || gotInternal.Value != "localhost" {
		t.Errorf("Get(WEB_DB_HOST) = %+v, %v; want localhost", gotInternal, err)
	}
	explained, err := s.Explain(ExplainParams{})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	foundInternal := false
	for _, e := range explained.Entries {
		if e.Key == "WEB_DB_HOST" && e.Internal {
			foundInternal = true
		}
	}
	if !foundInternal {
		t.Errorf("Explain missing internal WEB_DB_HOST: %+v", explained.Entries)
	}
}

// TestTwoPhaseValidation verifies offline static pass skips unrevealed secrets
// while runtime pass validates decrypted/substituted/host values and downgrades
// under IgnoreErrors.
func TestTwoPhaseValidation(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, `
		port:
		  $type: port
		  $default: secret://app/port
		bad_static:
		  $type: integer
		  $default: not-a-number
		missing_req:
		  $required: true
		  production: ok
		ports:
		  $type: port
		  $default: [80, 443]
	`)
	opener := &fakeOpener{plaintext: map[string]string{"secret://app/port": "99999"}}
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces:    namespaces,
		NewValueResolver: opener.open,
	})

	// Offline masked Explain: PORT is unrevealed secret so no INVALID_VARIABLE_VALUE,
	// while BAD_STATIC and MISSING_REQ fail statically.
	masked := explainEntries(t, s, ExplainParams{Reveal: false})
	if code := masked["PORT"].Evaluation.Diagnostic.Code; code != "" {
		t.Errorf("masked PORT code = %q, want empty (unrevealed secret)", code)
	}
	if code := masked["BAD_STATIC"].Evaluation.Diagnostic.Code; code !=
		diagnostic.InvalidVariableValue {
		t.Errorf("masked BAD_STATIC code = %q, want INVALID_VARIABLE_VALUE", code)
	}
	if code := masked["MISSING_REQ"].Evaluation.Diagnostic.Code; code !=
		diagnostic.MissingRequiredVariable {
		t.Errorf("masked MISSING_REQ code = %q, want MISSING_REQUIRED_VARIABLE", code)
	}

	// Runtime revealed Explain: PORT decrypts to "99999" and fails port validation.
	revealed := explainEntries(t, s, ExplainParams{Reveal: true})
	if code := revealed["PORT"].Evaluation.Diagnostic.Code; code !=
		diagnostic.InvalidVariableValue {
		t.Errorf("revealed PORT code = %q, want INVALID_VARIABLE_VALUE", code)
	}

	// Materialize strict fails; tolerant downgrades to warnings.
	if _, err := s.Materialize(MaterializeParams{}); err == nil {
		t.Error("Materialize strict succeeded despite validation failures")
	}
	tol, err := s.Materialize(MaterializeParams{IgnoreErrors: true})
	if err != nil {
		t.Fatalf("Materialize tolerant: %v", err)
	}
	if len(tol.Warnings) != 3 {
		t.Errorf("tolerant warnings = %+v, want 3 warnings", tol.Warnings)
	}
	for _, w := range tol.Warnings {
		if w.Level != severity.Warn {
			t.Errorf("warning level = %v, want Warn", w.Level)
		}
	}
	if got, ok := tol.Environment.Get("PORTS"); !ok || got != "80,443" {
		t.Errorf("PORTS = %q, %v; want 80,443", got, ok)
	}
}

// TestTwoPhaseValidationMixedLists verifies offline validation determines
// static eligibility independently for each item in a substituted list.
func TestTwoPhaseValidationMixedLists(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, `
		static_bad:
		  $default: 70000
		ports_host_mix:
		  $type: port
		  $default: [70000, "{{ REVIEW_PORT }}"]
		ports_secret_mix:
		  $type: port
		  $default: [secret://app/port, "{{ STATIC_BAD }}"]
		ports_host_bad:
		  $type: port
		  $default: [80, "{{ BAD_HOST_PORT }}"]
	`)
	opener := &fakeOpener{plaintext: map[string]string{"secret://app/port": "99999"}}
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces:    namespaces,
		HostEnvLookup:    hostOf("REVIEW_PORT=80", "BAD_HOST_PORT=70000"),
		NewValueResolver: opener.open,
	})

	masked := explainEntries(t, s, ExplainParams{Reveal: false})
	if d := masked["PORTS_HOST_MIX"].Evaluation.Diagnostic; d.Code !=
		diagnostic.InvalidVariableValue || !strings.Contains(d.Message, "list item 1") {
		t.Errorf(
			"masked PORTS_HOST_MIX = %+v, want INVALID_VARIABLE_VALUE for list item 1",
			d,
		)
	}
	if d := masked["PORTS_SECRET_MIX"].Evaluation.Diagnostic; d.Code !=
		diagnostic.InvalidVariableValue || !strings.Contains(d.Message, "list item 2") {
		t.Errorf(
			"masked PORTS_SECRET_MIX = %+v, want INVALID_VARIABLE_VALUE for list item 2",
			d,
		)
	}
	if code := masked["PORTS_HOST_BAD"].Evaluation.Diagnostic.Code; code != "" {
		t.Errorf("masked PORTS_HOST_BAD code = %q, want empty (unrevealed host ref)", code)
	}

	revealed := explainEntries(t, s, ExplainParams{Reveal: true})
	if d := revealed["PORTS_HOST_BAD"].Evaluation.Diagnostic; d.Code !=
		diagnostic.InvalidVariableValue || !strings.Contains(d.Message, "list item 2") {
		t.Errorf(
			"revealed PORTS_HOST_BAD = %+v, want INVALID_VARIABLE_VALUE for list item 2",
			d,
		)
	}
}

// TestTwoPhaseValidationUnresolvedWithInvalidStaticSibling verifies an
// undefined reference does not suppress validation of independently resolvable
// static items in the same list.
func TestTwoPhaseValidationUnresolvedWithInvalidStaticSibling(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, `
		static_bad:
		  $default: 70000
		ports:
		  $type: port
		  $default: [70000, "{{ REVIEW_PORT }}", "{{ STATIC_BAD }}"]
	`)
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: namespaces,
	})

	masked := explainEntries(t, s, ExplainParams{Reveal: false})
	findings := masked["PORTS"].Findings
	var hasUnresolved, hasItem1Invalid, hasItem3Invalid bool
	for _, f := range findings {
		if f.Code == diagnostic.UnresolvedVariableReference {
			hasUnresolved = true
		}
		if f.Code == diagnostic.InvalidVariableValue {
			if strings.Contains(f.Message, "list item 1") {
				hasItem1Invalid = true
			}
			if strings.Contains(f.Message, "list item 3") {
				hasItem3Invalid = true
			}
		}
	}
	if !hasUnresolved || !hasItem1Invalid || !hasItem3Invalid {
		t.Errorf(
			"masked PORTS findings = %+v, want UNRESOLVED_VARIABLE_REFERENCE "+
				"and INVALID_VARIABLE_VALUE for list items 1 and 3",
			findings,
		)
	}
}

// TestExplainDelimiterViolationReportsFinding verifies list items containing
// the configured delimiter produce INVALID_VARIABLE_VALUE without leaking the
// item value, through both masked and revealed evaluation.
func TestExplainDelimiterViolationReportsFinding(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, `
		plain: ["a,b", "c"]
		with_secret: ["a,b", secret://app/ok]
		secret_comma: ["ok", secret://app/comma]
		part: "a,b"
		substituted: ["{{ PART }}", "c"]
	`)
	opener := &fakeOpener{plaintext: map[string]string{
		"secret://app/ok":    "ok",
		"secret://app/comma": "top,secret",
	}}
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces:    namespaces,
		NewValueResolver: opener.open,
	})

	masked := explainEntries(t, s, ExplainParams{Reveal: false})
	for _, key := range []string{"PLAIN", "WITH_SECRET", "SUBSTITUTED"} {
		entry := masked[key]
		if entry.Evaluation.Resolved {
			t.Errorf("masked %s Resolved = true, want false", key)
		}
		d := entry.Evaluation.Diagnostic
		if d.Code != diagnostic.InvalidVariableValue ||
			!strings.Contains(d.Message, "list item 1") ||
			strings.Contains(d.Message, "a,b") {
			t.Errorf(
				"masked %s diagnostic = %+v, want INVALID_VARIABLE_VALUE "+
					"mentioning list item 1 without value",
				key, d,
			)
		}
	}
	if code := masked["SECRET_COMMA"].Evaluation.Diagnostic.Code; code != "" {
		t.Errorf("masked SECRET_COMMA code = %q, want empty", code)
	}

	revealed := explainEntries(t, s, ExplainParams{Reveal: true})
	for _, tc := range []struct {
		key    string
		item   string
		secret string
	}{
		{"PLAIN", "list item 1", "a,b"},
		{"WITH_SECRET", "list item 1", "a,b"},
		{"SECRET_COMMA", "list item 2", "top,secret"},
		{"SUBSTITUTED", "list item 1", "a,b"},
	} {
		entry := revealed[tc.key]
		if entry.Evaluation.Resolved {
			t.Errorf("revealed %s Resolved = true, want false", tc.key)
		}
		d := entry.Evaluation.Diagnostic
		if d.Code != diagnostic.InvalidVariableValue ||
			!strings.Contains(d.Message, tc.item) ||
			strings.Contains(d.Message, tc.secret) {
			t.Errorf(
				"revealed %s diagnostic = %+v, want INVALID_VARIABLE_VALUE "+
					"mentioning %s without value",
				tc.key, d, tc.item,
			)
		}
	}
}

// TestHostFallbackRecordsFile verifies the fallback winner names the file.
func TestHostFallbackRecordsFile(t *testing.T) {
	t.Parallel()

	const file = "/work/envx.local.yaml"
	prev := Origin{Winner: Source{Path: "ns.yaml", Key: "k"}}
	got := (&Service{}).hostFallback(prev, "K", file)
	want := Origin{
		Winner:   Source{Path: file, Key: "K", Kind: SourceLocalEnv},
		Shadowed: []Source{prev.Winner},
	}
	if !originEqual(got, want) {
		t.Errorf("origin = %+v, want %+v", got, want)
	}
}

// TestMaterializeSubstitutesFileValue verifies {{VAR}} resolves from the file
// and a failed key falls back to its file value with the file as source.
func TestMaterializeSubstitutesFileValue(t *testing.T) {
	t.Parallel()

	host, file := fileHostOf(t, "DANGLING=from-file\nREGION=eu\n")
	opener := &fakeOpener{}
	s := newService(t, testWorkspace(), Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, `
			url: "api.{{REGION}}"
			dangling: secret://db/missing
		`),
		HostEnvLookup:    host,
		NewValueResolver: opener.open,
	})
	result, err := s.Materialize(MaterializeParams{
		Options: workspace.Settings{Overload: ptr(true)}, IgnoreErrors: true,
	})
	if err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	all := result.Environment.All()
	if all["URL"] != "api.eu" || all["DANGLING"] != "from-file" {
		t.Errorf("environment = %v", all)
	}
	origin, ok := result.Environment.Origin("DANGLING")
	if !ok || origin.Winner.Path != file || origin.Winner.Kind != SourceLocalEnv {
		t.Errorf("DANGLING origin = %+v, want host winner from %s", origin, file)
	}
}

// TestMaterializeDependencyValidationPropagation verifies schema failures on
// dependencies (including $internal helpers) propagate to dependents regardless
// of key sort order, in strict/tolerant Materialize and revealed Explain.
func TestMaterializeDependencyValidationPropagation(t *testing.T) {
	t.Parallel()

	const yaml = `
		aaa_endpoint: "localhost:{{ ZZZ_BADPORT }}"
		zzz_badport:
		  $internal: true
		  $type: port
		  $default: 70000
		ok: fine
	`

	s := materializeFixture(t, yaml)

	// Strict Materialize rejects with ErrValidationFailed once for ZZZ_BADPORT.
	_, err := s.Materialize(MaterializeParams{})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Materialize strict error = %v, want ErrValidationFailed", err)
	}
	if strings.Contains(err.Error(), "70000") ||
		strings.Count(err.Error(), "ZZZ_BADPORT") != 1 {
		t.Errorf("Materialize strict error = %q, want single ZZZ_BADPORT without value", err)
	}

	// Tolerant Materialize omits AAA_ENDPOINT instead of exporting localhost:70000.
	tol, err := s.Materialize(MaterializeParams{IgnoreErrors: true})
	if err != nil {
		t.Fatalf("Materialize tolerant: %v", err)
	}
	all := tol.Environment.All()
	if all["OK"] != "fine" {
		t.Errorf("OK = %q, want fine", all["OK"])
	}
	if _, leaked := all["AAA_ENDPOINT"]; leaked {
		t.Errorf("AAA_ENDPOINT should be omitted, got %q", all["AAA_ENDPOINT"])
	}
	if _, leaked := all["ZZZ_BADPORT"]; leaked {
		t.Errorf("ZZZ_BADPORT should be omitted, got %q", all["ZZZ_BADPORT"])
	}
	if len(tol.Warnings) != 2 {
		t.Fatalf("Warnings = %+v, want 2", tol.Warnings)
	}
	if tol.Warnings[0].Key != "AAA_ENDPOINT" ||
		tol.Warnings[0].Code != diagnostic.InvalidVariableValue ||
		!strings.Contains(tol.Warnings[0].Message, "ZZZ_BADPORT") ||
		strings.Contains(tol.Warnings[0].Message, "70000") {
		t.Errorf(
			"warning[0] = %+v, want AAA_ENDPOINT InvalidVariableValue referencing ZZZ_BADPORT",
			tol.Warnings[0],
		)
	}
	if tol.Warnings[1].Key != "ZZZ_BADPORT" ||
		tol.Warnings[1].Code != diagnostic.InvalidVariableValue ||
		strings.Contains(tol.Warnings[1].Message, "70000") {
		t.Errorf("warning[1] = %+v, want ZZZ_BADPORT InvalidVariableValue", tol.Warnings[1])
	}

	// Under overload + IgnoreErrors, a dependent with a host value falls back to host.
	withHost := materializeFixture(t, yaml, "AAA_ENDPOINT=localhost:8080")
	tolHost, err := withHost.Materialize(MaterializeParams{
		Options:      workspace.Settings{Overload: ptr(true)},
		IgnoreErrors: true,
	})
	if err != nil {
		t.Fatalf("Materialize tolerant with host: %v", err)
	}
	if got, _ := tolHost.Environment.Get("AAA_ENDPOINT"); got != "localhost:8080" {
		t.Errorf("AAA_ENDPOINT = %q, want host fallback localhost:8080", got)
	}

	// Revealed single-key Explain surfaces the dependency validation failure.
	explained, err := s.Explain(ExplainParams{Key: "AAA_ENDPOINT", Reveal: true})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if len(explained.Entries) != 1 {
		t.Fatalf("Entries = %+v, want 1", explained.Entries)
	}
	entry := explained.Entries[0]
	if entry.Evaluation.Resolved ||
		entry.Evaluation.Diagnostic.Code != diagnostic.InvalidVariableValue ||
		!strings.Contains(entry.Evaluation.Diagnostic.Message, "ZZZ_BADPORT") {
		t.Errorf(
			"Explain(AAA_ENDPOINT) = %+v, want InvalidVariableValue for ZZZ_BADPORT",
			entry,
		)
	}
}

// TestDeclaredUnsetDoesNotFallbackToRawHost verifies a declared namespace
// variable that is unset for the active environment never falls back to an
// unaffixed raw host variable during substitution, while genuinely undeclared
// references (like HOME) still fall back and affixed host overrides still work.
func TestDeclaredUnsetDoesNotFallbackToRawHost(t *testing.T) {
	t.Parallel()

	const yaml = `
		worker_limit:
		  $type: integer
		  development: 4
		result: "{{ WORKER_LIMIT }}"
		home_ref: "{{ HOME }}"
	`
	ws := testWorkspace()
	ws.Settings.Prefix = ptr("web")

	// Unaffixed host WORKER_LIMIT must NOT satisfy {{ WORKER_LIMIT }} in production.
	s := newService(t, ws, Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, yaml),
		HostEnvLookup: hostOf("WORKER_LIMIT=not-an-int", "HOME=/home/prod"),
	})
	prodOpts := workspace.Settings{Env: ptr("production")}

	if _, err := s.Get(GetParams{
		Key: "WEB_RESULT", Reveal: true, Options: prodOpts,
	}); err == nil {
		t.Error("Get(WEB_RESULT) succeeded, want MissingReferenceError")
	} else if _, ok := errors.AsType[*MissingReferenceError](err); !ok {
		t.Errorf("Get(WEB_RESULT) error = %v, want MissingReferenceError", err)
	}

	if _, err := s.Materialize(MaterializeParams{
		Options: prodOpts,
	}); err == nil {
		t.Error("Materialize(prod) succeeded, want MissingReferenceError")
	} else if _, ok := errors.AsType[*MissingReferenceError](err); !ok {
		t.Errorf("Materialize(prod) error = %v, want MissingReferenceError", err)
	}

	explained, err := s.Explain(ExplainParams{
		Key: "WEB_RESULT", Reveal: true, Options: prodOpts,
	})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if len(explained.Entries) != 1 ||
		explained.Entries[0].Evaluation.Diagnostic.Code !=
			diagnostic.UnresolvedVariableReference {
		t.Errorf(
			"Explain(WEB_RESULT) = %+v, want UnresolvedVariableReference",
			explained.Entries,
		)
	}

	// Pure host-only reference still resolves from raw host.
	homeGot, err := s.Get(GetParams{
		Key: "WEB_HOME_REF", Reveal: true, Options: prodOpts,
	})
	if err != nil || homeGot.Value != "/home/prod" {
		t.Errorf("Get(WEB_HOME_REF) = %+v, %v; want /home/prod", homeGot, err)
	}

	// Affixed host override WEB_WORKER_LIMIT supplies and validates WORKER_LIMIT.
	withAffixed := newService(t, ws, Dependencies{
		EnvNamespaces: newFakeNamespaces().base(t, appInclude, yaml),
		HostEnvLookup: hostOf(
			"WEB_WORKER_LIMIT=8",
			"WORKER_LIMIT=not-an-int",
			"HOME=/home/prod",
		),
	})
	mat, err := withAffixed.Materialize(MaterializeParams{Options: prodOpts})
	if err != nil {
		t.Fatalf("Materialize with affixed override: %v", err)
	}
	if got, _ := mat.Environment.Get("WEB_RESULT"); got != "8" {
		t.Errorf("WEB_RESULT = %q, want 8", got)
	}
}

// TestMaterializeTolerantDelimiterFailure verifies tolerant materialization
// classifies list delimiter violations as INVALID_VARIABLE_VALUE without
// leaking the offending value.
func TestMaterializeTolerantDelimiterFailure(t *testing.T) {
	t.Parallel()

	s := materializeFixture(t, `
		part: "secret,value"
		direct: ["top,secret", "ok"]
		composed: ["{{ PART }}", "ok"]
		good: fine
	`)
	result, err := s.Materialize(MaterializeParams{IgnoreErrors: true})
	if err != nil {
		t.Fatalf("Materialize tolerant: %v", err)
	}
	if got, _ := result.Environment.Get("GOOD"); got != "fine" {
		t.Errorf("GOOD = %q, want fine", got)
	}
	if len(result.Warnings) != 2 {
		t.Fatalf("Warnings = %+v, want 2", result.Warnings)
	}
	for _, w := range result.Warnings {
		if w.Code != diagnostic.InvalidVariableValue {
			t.Errorf("warning for %s has code %q, want INVALID_VARIABLE_VALUE", w.Key, w.Code)
		}
		if strings.Contains(w.Message, "secret,value") ||
			strings.Contains(w.Message, "top,secret") {
			t.Errorf("warning for %s leaked value: %q", w.Key, w.Message)
		}
	}
}
