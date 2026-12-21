package env

import (
	"errors"
	"slices"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// webInclude is a second fixture namespace.
const webInclude = "/ws/env/web"

// mergeFixture merges namespaces for environment with optional settings.
func mergeFixture(
	t *testing.T, namespaces *fakeNamespaces, environment string,
	includes []string, set resolvedSettings,
) (*mergedEnv, error) {
	t.Helper()
	s := newService(t, testWorkspace(), Dependencies{EnvNamespaces: namespaces})
	loaded, err := s.loadNamespaces(includes)
	if err != nil {
		return nil, err
	}
	return s.merge(loaded, operation{environment: environment, settings: set}), nil
}

// TestMergeSingleFile verifies per-environment selection, $default fallback,
// shorthand keys, and Origin.Winner.Key paths.
func TestMergeSingleFile(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, `
		host:
		  $default: localhost
		  production: prod-db
		port: 5432
		log-level:
		  $default: info
		  production: warn
		only_dev:
		  development: true
	`)
	merged, err := mergeFixture(
		t, namespaces, "production", []string{appInclude}, resolvedSettings{},
	)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}

	want := map[string]string{
		"HOST": "prod-db", "PORT": "5432", "LOG_LEVEL": "warn",
	}
	for key, text := range want {
		if got := merged.values[key].Literal(","); got != text {
			t.Errorf("%s = %q, want %q", key, got, text)
		}
	}
	if merged.present["ONLY_DEV"] {
		t.Error("ONLY_DEV should be omitted in production")
	}

	wantOrigin := Origin{
		Winner: Source{Path: appInclude + ".yaml", Key: "log-level.production"},
	}
	if got := merged.origins["LOG_LEVEL"]; !originEqual(got, wantOrigin) {
		t.Errorf("LOG_LEVEL origin = %+v, want %+v", got, wantOrigin)
	}
	if got := merged.origins["PORT"].Winner.Key; got != "port" {
		t.Errorf("PORT winner key = %q, want port", got)
	}
}

// TestMergeAcrossNamespaces verifies later namespaces replace earlier ones as a
// whole unit, record conflicts, and demote earlier winners oldest first.
func TestMergeAcrossNamespaces(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().
		base(t, appInclude, `
			host:
			  $default: app
			  development: app-dev
		`).
		base(t, webInclude, "host: web")
	merged, err := mergeFixture(
		t, namespaces, "development", []string{appInclude, webInclude}, resolvedSettings{},
	)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	want := Origin{
		Winner:   Source{Path: webInclude + ".yaml", Key: "host"},
		Shadowed: []Source{{Path: appInclude + ".yaml", Key: "host.development"}},
	}
	if got := merged.origins["HOST"]; !originEqual(got, want) {
		t.Errorf("HOST origin = %+v, want %+v", got, want)
	}
	if merged.conflicts["HOST"] == "" {
		t.Error("expected NAMESPACE_KEY_CONFLICT to be recorded for HOST")
	}
}

// TestMergeErrors verifies structural failures are fatal.
func TestMergeErrors(t *testing.T) {
	t.Parallel()

	collision := newFakeNamespaces().base(t, appInclude, `
		log-level: a
		log_level: b
	`)
	_, err := mergeFixture(
		t, collision, "development", []string{appInclude}, resolvedSettings{},
	)
	if !errors.Is(err, ErrKeyCollision) {
		t.Errorf("collision error = %v, want ErrKeyCollision", err)
	}

	_, err = mergeFixture(
		t, newFakeNamespaces(), "development", []string{appInclude}, resolvedSettings{},
	)
	if err == nil {
		t.Error("missing namespace merged")
	}
}

// TestAffixKey verifies prefix and suffix are uppercased and joined once.
func TestAffixKey(t *testing.T) {
	t.Parallel()

	if got := affixKey("HOST", "app_", "_v2"); got != "APP_HOST_V2" {
		t.Errorf("affixKey = %q, want APP_HOST_V2", got)
	}
	if got := affixKey("HOST", "", ""); got != "HOST" {
		t.Errorf("affixKey(empty) = %q, want HOST", got)
	}
}

// TestApplyHost verifies host source selection under each overload and union
// combination.
func TestApplyHost(t *testing.T) {
	t.Parallel()

	baseSource := Source{Path: appInclude + ".yaml", Key: "host"}
	hostSource := Source{Key: "HOST", Kind: SourceProcess}
	tests := []struct {
		// name labels the case.
		name string
		// union adds host-only keys.
		union bool
		// overload lets namespace values win.
		overload bool
		// wantHost is the expected HOST literal.
		wantHost string
		// wantOrigin is the expected HOST origin.
		wantOrigin Origin
		// wantOnly reports whether HOST_ONLY is present in hostOnly.
		wantOnly bool
	}{
		{
			name: "host wins", wantHost: "from-host",
			wantOrigin: Origin{Winner: hostSource, Shadowed: []Source{baseSource}},
		},
		{
			name: "overload", overload: true, wantHost: "from-file",
			wantOrigin: Origin{Winner: baseSource, Shadowed: []Source{hostSource}},
		},
		{
			name: "union", union: true, wantHost: "from-host", wantOnly: true,
			wantOrigin: Origin{Winner: hostSource, Shadowed: []Source{baseSource}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			namespaces := newFakeNamespaces().base(t, appInclude, "host: from-file")
			merged, err := mergeFixture(
				t, namespaces, "development", []string{appInclude}, resolvedSettings{},
			)
			if err != nil {
				t.Fatalf("merge: %v", err)
			}
			op := operation{
				host:     hostVars("HOST=from-host", "HOST_ONLY=x"),
				settings: resolvedSettings{overload: tt.overload},
			}
			merged.applyHost(op, tt.union)

			if got := merged.values["HOST"].Literal(","); got != tt.wantHost {
				t.Errorf("HOST = %q, want %q", got, tt.wantHost)
			}
			if got := merged.origins["HOST"]; !originEqual(got, tt.wantOrigin) {
				t.Errorf("HOST origin = %+v, want %+v", got, tt.wantOrigin)
			}
			if _, ok := merged.hostOnly["HOST_ONLY"]; ok != tt.wantOnly {
				t.Errorf("HOST_ONLY present = %v, want %v", ok, tt.wantOnly)
			}
			if merged.opaque("HOST") == tt.overload {
				t.Errorf("HOST opaque = %v, want %v", merged.opaque("HOST"), !tt.overload)
			}
		})
	}
}

// TestLoadNamespacesOncePerDiff verifies a diff reads each namespace once for
// both sides.
func TestLoadNamespacesOncePerDiff(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().base(t, appInclude, "host: a")
	s := newService(t, testWorkspace(), Dependencies{EnvNamespaces: namespaces})
	if _, err := s.Diff(DiffParams{
		EnvironmentA: "development", EnvironmentB: "production",
	}); err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if namespaces.reads != 1 {
		t.Errorf("reads = %d, want 1", namespaces.reads)
	}
}

// TestNamespaceKeyConflictPolicy verifies strict-by-default conflicts and
// opt-out whole-key override behavior.
func TestNamespaceKeyConflictPolicy(t *testing.T) {
	t.Parallel()

	namespaces := newFakeNamespaces().
		base(t, appInclude, `
			port:
			  $type: integer
			  $default: 3000
		`).
		base(t, webInclude, "port: 4000\n")

	wsStrict := testWorkspace()
	wsStrict.Projects["app"] = workspace.Project{
		Includes:     []string{"env/app", "env/web"},
		IncludePaths: []string{appInclude, webInclude},
	}
	sStrict := newService(t, wsStrict, Dependencies{EnvNamespaces: namespaces})

	_, err := sStrict.Materialize(MaterializeParams{})
	if !errors.Is(err, ErrNamespaceKeyConflict) {
		t.Errorf("Materialize err = %v, want ErrNamespaceKeyConflict", err)
	}
	_, err = sStrict.Get(GetParams{Key: "port"})
	if !errors.Is(err, ErrNamespaceKeyConflict) {
		t.Errorf("Get err = %v, want ErrNamespaceKeyConflict", err)
	}
	_, err = sStrict.Diff(DiffParams{EnvironmentB: "production"})
	if !errors.Is(err, ErrNamespaceKeyConflict) {
		t.Errorf("Diff err = %v, want ErrNamespaceKeyConflict", err)
	}
	explained, err := sStrict.Explain(ExplainParams{})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if explained.Summary.Errors != 1 ||
		explained.Entries[0].Evaluation.Diagnostic.Code != diagnostic.NamespaceKeyConflict {
		t.Errorf("Explain = %+v, want 1 NAMESPACE_KEY_CONFLICT error", explained)
	}

	wsRelaxed := wsStrict
	wsRelaxed.ValidateSeverities = map[string]string{"namespaceKeyConflict": "off"}
	sRelaxed := newService(t, wsRelaxed, Dependencies{EnvNamespaces: namespaces})
	got, err := sRelaxed.Get(GetParams{Key: "port", Reveal: true})
	if err != nil {
		t.Fatalf("relaxed Get: %v", err)
	}
	if got.Value != "4000" || len(got.Origin.Shadowed) != 1 {
		t.Errorf("relaxed Get = %+v, want 4000 with 1 shadowed source", got)
	}
}

// TestNamespaceKeyConflictWarnAbsent verifies an optional variable replaced by
// an environment-scoped definition in a later namespace is marked Absent while
// preserving its warning-level conflict diagnostic.
func TestNamespaceKeyConflictWarnAbsent(t *testing.T) {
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

// TestApplyHostLocalFile verifies a file value carries its path as provenance
// and union adds only process-only keys.
func TestApplyHostLocalFile(t *testing.T) {
	t.Parallel()

	const file = "/work/envx.local.yaml"
	baseSource := Source{Path: appInclude + ".yaml", Key: "host"}
	fileSource := Source{Path: file, Key: "HOST", Kind: SourceLocalEnv}
	host := map[string]hostenv.Var{
		"HOST":      {Value: "from-file", File: file},
		"FILE_ONLY": {Value: "f", File: file},
		"PROC_ONLY": {Value: "p"},
	}

	tests := []struct {
		name       string
		overload   bool
		union      bool
		wantOrigin Origin
	}{
		{
			name:       "file winner",
			wantOrigin: Origin{Winner: fileSource, Shadowed: []Source{baseSource}},
		},
		{
			name: "file shadowed under overload", overload: true,
			wantOrigin: Origin{Winner: baseSource, Shadowed: []Source{fileSource}},
		},
		{
			name: "union skips file-only key", union: true,
			wantOrigin: Origin{Winner: fileSource, Shadowed: []Source{baseSource}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			namespaces := newFakeNamespaces().base(t, appInclude, "host: from-ns")
			merged, err := mergeFixture(
				t, namespaces, "development", []string{appInclude}, resolvedSettings{},
			)
			if err != nil {
				t.Fatalf("merge: %v", err)
			}
			merged.applyHost(operation{
				host: host, settings: resolvedSettings{overload: tt.overload},
			}, tt.union)

			if got := merged.origins["HOST"]; !originEqual(got, tt.wantOrigin) {
				t.Errorf("HOST origin = %+v, want %+v", got, tt.wantOrigin)
			}
			if _, ok := merged.hostOnly["FILE_ONLY"]; ok {
				t.Error("FILE_ONLY present, want skipped")
			}
			if _, ok := merged.hostOnly["PROC_ONLY"]; ok != tt.union {
				t.Errorf("PROC_ONLY present = %v, want %v", ok, tt.union)
			}
		})
	}
}

// originEqual compares two origins.
func originEqual(a, b Origin) bool {
	return a.Winner == b.Winner && slices.Equal(a.Shadowed, b.Shadowed)
}
