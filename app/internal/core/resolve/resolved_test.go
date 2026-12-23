package resolve

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/value"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// TestValueComposes verifies references compose through chains, repeats, host
// variables, and escapes, always by unaffixed name.
func TestValueComposes(t *testing.T) {
	t.Parallel()

	f := newFixture(`
		region: eu
		host: "${REGION}.db.local"
		url: "${ HOST }:${PORT}/${HOME}"
		port: 5432
		twice: "${REGION}${REGION}"
		escaped: \${HOST}
	`, "WEB_PORT=6432", "PORT=1", "HOME=/me")
	f.settings.Prefix = ptr("web")
	resolved := f.resolve(t, true)
	for key, want := range map[string]string{
		"WEB_URL": "eu.db.local:6432//me", "WEB_TWICE": "eueu", "WEB_ESCAPED": "${HOST}",
	} {
		got, err := resolved.Value(find(t, resolved.Declared, key))
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", key, got, err, want)
		}
	}
}

// TestValueLiterals verifies decrypted and host values are never templates, in
// themselves or once composed.
func TestValueLiterals(t *testing.T) {
	t.Parallel()

	f := newFixture(`
		secret: ${secret://a/b}
		from_secret: "<${SECRET}>"
		host: x
		from_host: "<${HOST}>"
	`, `HOST=\${SECRET}`)
	//nolint:gosec // Fixture, not a credential.
	f.secrets = map[string]string{"secret://a/b": `${HOST}\${x}`}
	resolved := f.resolve(t, true)
	//nolint:gosec // Fixture, not a credential.
	for key, want := range map[string]string{
		"SECRET": `${HOST}\${x}`, "FROM_SECRET": `<${HOST}\${x}>`,
		"HOST": `\${SECRET}`, "FROM_HOST": `<\${SECRET}>`,
	} {
		got, err := resolved.Value(find(t, resolved.Declared, key))
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", key, got, err, want)
		}
	}
}

// TestInlineSecrets verifies a secret reference inside other text resolves in
// place, makes the variable secret, and stays masked in canonical form.
func TestInlineSecrets(t *testing.T) {
	t.Parallel()

	f := newFixture(`
		host: db
		url: pg://u:${secret://a/b}@${HOST}/\${secret://a/b}
		uses_url: "<${URL}>"
		typed:
		  $type: port
		  $default: "1${secret://a/b}"
		broken: ${secret://a/x}${secret://a/x}-${secret://a/y}
	`)
	f.secrets = map[string]string{"secret://a/b": "p${HOST}"}

	revealed := f.resolve(t, true)
	for key, want := range map[string]string{
		"URL":      "pg://u:p${HOST}@db/${secret://a/b}",
		"USES_URL": "<pg://u:p${HOST}@db/${secret://a/b}>",
	} {
		got, err := revealed.Value(find(t, revealed.Declared, key))
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", key, got, err, want)
		}
	}
	typed := revealed.Variable(find(t, revealed.Declared, "TYPED"))
	if !errors.Is(typed.Err, ErrValidationFailed) {
		t.Errorf("TYPED error = %v, want ErrValidationFailed", typed.Err)
	}

	masked := f.resolve(t, false)
	const declared = `pg://u:${secret://a/b}@${HOST}/\${secret://a/b}`
	if got, err := masked.Value(find(t, masked.Declared, "URL")); err != nil ||
		got != declared {
		t.Errorf("masked URL = %q, %v; want %q", got, err, declared)
	}
	for _, key := range []string{"URL", "USES_URL", "TYPED"} {
		got := masked.Variable(find(t, masked.Declared, key))
		if !got.Secret || got.Evaluation.Resolved || len(got.Findings) > 0 {
			t.Errorf("masked %s = %+v, want an unresolved secret", key, got)
		}
	}

	// Each distinct reference is reported once, and the first one is the error.
	for _, resolved := range []*Resolved{masked, revealed} {
		broken := resolved.Variable(find(t, resolved.Declared, "BROKEN"))
		if len(broken.Findings) != 2 {
			t.Errorf("reveal=%v BROKEN findings = %+v, want two",
				resolved.reveal, broken.Findings)
		}
		if resolved.reveal && (broken.Err == nil ||
			!strings.Contains(broken.Err.Error(), "secret://a/x is not stored")) {
			t.Errorf("BROKEN error = %v, want secret://a/x", broken.Err)
		}
	}
}

// TestBareReferences verifies a reference without ${} is a secret only as a whole
// value of an enabled scheme, and that one to an undeclared provider is untouched
// text with a finding.
func TestBareReferences(t *testing.T) {
	t.Parallel()

	const yaml = `
		store: secret://a/b
		store_escaped: \secret://a/b
		op: op://v/i/f
		op_escaped: \op://v/i/f
		inside: x-op://v/i/f
		typo: op1://v/i/f
		url: https://example.com
	`
	plain := map[string]string{
		"STORE": "s", "STORE_ESCAPED": "secret://a/b",
		"OP": "op://v/i/f", "OP_ESCAPED": `\op://v/i/f`,
		"INSIDE": "x-op://v/i/f", "TYPO": "op1://v/i/f", "URL": "https://example.com",
	}
	declared := maps.Clone(plain)
	declared["OP"], declared["OP_ESCAPED"] = "o", "op://v/i/f"
	enabled := workspace.ProvidersConfig{OnePassword: &workspace.CLIProviderConfig{}}
	tests := []struct {
		name      string
		providers workspace.ProvidersConfig
		want      map[string]string
		reported  []string
	}{
		{name: "undeclared", want: plain, reported: []string{"OP"}},
		{name: "declared", providers: enabled, want: declared},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(yaml)
			f.providers = tt.providers
			f.secrets = map[string]string{"secret://a/b": "s", "op://v/i/f": "o"}
			for _, reveal := range []bool{false, true} {
				resolved := f.resolve(t, reveal)
				var reported []string
				for _, declaration := range resolved.All() {
					got := resolved.Variable(declaration)
					for _, found := range got.Findings {
						if found.Code != diagnostic.ExternalProviderNotEnabled ||
							found.Level != severity.Error {
							t.Errorf("%s finding = %+v", got.Key, found)
						}
						reported = append(reported, got.Key)
					}
					want := tt.want[got.Key]
					if secret := want == "s" || want == "o"; got.Secret != secret {
						t.Errorf("%s Secret = %v, want %v", got.Key, got.Secret, secret)
					}
					if reveal && (got.Err != nil || got.Evaluation.Value != want) {
						t.Errorf("%s = %q, %v; want %q",
							got.Key, got.Evaluation.Value, got.Err, want)
					}
				}
				if !slices.Equal(reported, tt.reported) {
					t.Errorf("reveal=%v reported = %v, want %v", reveal, reported, tt.reported)
				}
			}
		})
	}
}

// TestValueErrors verifies every failure leads with the YAML key and position,
// adds the exported name only when an affix changes it, and has a typed cause.
func TestValueErrors(t *testing.T) {
	t.Parallel()

	const yaml = `
		first: "${SECOND}"
		second: "${FIRST}"
		into-loop: "${FIRST}"
		undefined: "${NOWHERE}"
		unset:
		  prod: x
		uses_unset: "${UNSET}"
		bad:
		  $type: port
		  $default: 70000
		uses_bad: "${BAD}"
		needed:
		  $required: true
		dangling: ${secret://a/missing}
	`
	tests := []struct {
		key    string
		prefix string
		want   string
		code   diagnostic.Code
		is     error
	}{
		{
			key: "FIRST",
			want: "circular reference: first -> second -> first\n" +
				"  first   env/app.yaml:1\n" +
				"  second  env/app.yaml:2",
			code: diagnostic.CircularVariableReference, is: ErrCircularReference,
		},
		{
			key: "WEB_SECOND", prefix: "web",
			want: "circular reference: second -> first -> second\n" +
				"  second  env/app.yaml:2  (exported as WEB_SECOND)\n" +
				"  first   env/app.yaml:1  (exported as WEB_FIRST)",
			code: diagnostic.CircularVariableReference, is: ErrCircularReference,
		},
		{
			key: "INTO_LOOP",
			want: "into-loop (env/app.yaml:3): depends on first (env/app.yaml:1): " +
				"circular reference: first -> second -> first",
			code: diagnostic.CircularVariableReference, is: ErrCircularReference,
		},
		{
			key: "UNDEFINED",
			want: `undefined (env/app.yaml:4): references "NOWHERE", which is set in ` +
				"neither the project's namespaces nor the host environment",
			code: diagnostic.UnresolvedVariableReference,
		},
		{
			key: "USES_UNSET",
			want: "uses_unset (env/app.yaml:7): references unset (env/app.yaml:5), " +
				`which has no value in "dev"`,
			code: diagnostic.UnresolvedVariableReference,
		},
		{
			key: "WEB_BAD", prefix: "web",
			want: "bad (env/app.yaml:10, exported as WEB_BAD): " +
				"variable validation failed: must be a valid port (1-65535)",
			code: diagnostic.InvalidVariableValue, is: ErrValidationFailed,
		},
		{
			key: "USES_BAD",
			want: "uses_bad (env/app.yaml:11): depends on bad (env/app.yaml:10): " +
				"variable validation failed: must be a valid port (1-65535)",
			code: diagnostic.InvalidVariableValue, is: ErrValidationFailed,
		},
		{
			key: "NEEDED",
			want: "needed (env/app.yaml:12): variable validation failed: " +
				"required variable is unset or blank",
			code: diagnostic.MissingRequiredVariable, is: ErrValidationFailed,
		},
		{
			key:  "DANGLING",
			want: "dangling (env/app.yaml:14): secret://a/missing is not stored",
			code: diagnostic.SecretReferenceNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			t.Parallel()

			f := newFixture(yaml)
			f.settings = workspace.Settings{Prefix: &tt.prefix}
			resolved := f.resolve(t, true)
			_, err := resolved.Value(find(t, resolved.Declared, tt.key))
			failure, ok := errors.AsType[*VariableError](err)
			if !ok || failure.Code != tt.code {
				t.Fatalf("error = %#v, want a VariableError with %s", err, tt.code)
			}
			if err.Error() != tt.want {
				t.Errorf("error =\n%s\nwant\n%s", err, tt.want)
			}
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("error = %v, want it to wrap %v", err, tt.is)
			}
		})
	}
}

// TestJoinErrorsReportsRootCauses verifies failures explained by another
// variable are dropped, including the other members of a cycle.
func TestJoinErrorsReportsRootCauses(t *testing.T) {
	t.Parallel()

	resolved := newFixture(`
		a: "${B}"
		b: "${A}"
		into: "${B}"
		bad:
		  $type: port
		  $default: x
		uses_bad: "${BAD}"
	`).resolve(t, true)
	var errs []error
	for _, declaration := range resolved.All() {
		if _, err := resolved.Value(declaration); err != nil {
			errs = append(errs, err)
		}
	}
	const want = "circular reference: a -> b -> a\n" +
		"  a  env/app.yaml:1\n" +
		"  b  env/app.yaml:2\n" +
		"bad (env/app.yaml:6): variable validation failed: " +
		"must be a valid port (1-65535)"
	if err := JoinErrors(errs); len(errs) != 5 || err.Error() != want {
		t.Errorf("%d errors joined as\n%v\nwant 5 joined as\n%s", len(errs), err, want)
	}
	if err := JoinErrors(nil); err != nil {
		t.Errorf("JoinErrors(nil) = %v, want nil", err)
	}
}

// TestJoinErrorsKeepsIndependentFailures verifies a variable's own failures are
// each reported once, even when another variable explains its main error.
func TestJoinErrorsKeepsIndependentFailures(t *testing.T) {
	t.Parallel()

	missing := func(variable, reference string) string {
		return variable + `: references "` + reference + `", which is set in ` +
			"neither the project's namespaces nor the host environment"
	}
	const cycle = "circular reference: a -> b -> a\n" +
		"  a  env/app.yaml:1\n  b  env/app.yaml:2"
	tests := []struct {
		name string
		yaml string
		want []string
	}{
		{
			name: "failed dependency",
			yaml: `
				a: "${B}/${GONE}/${GONE}/${LOST}"
				b: "${NOWHERE}"
			`,
			want: []string{
				missing("a (env/app.yaml:1)", "GONE"),
				missing("a (env/app.yaml:1)", "LOST"),
				missing("b (env/app.yaml:2)", "NOWHERE"),
			},
		},
		{
			name: "cycle",
			yaml: `
				a: "${B}${GONE}"
				b: "${A}${LOST}"
			`,
			want: []string{
				cycle,
				missing("a (env/app.yaml:1)", "GONE"),
				missing("b (env/app.yaml:2)", "LOST"),
			},
		},
		{
			name: "missing secrets",
			yaml: `a: "${secret://a/x}${secret://a/y}${GONE}"`,
			want: []string{
				"a (env/app.yaml:1): secret://a/x is not stored",
				"a (env/app.yaml:1): secret://a/y is not stored",
				missing("a (env/app.yaml:1)", "GONE"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			resolved := newFixture(tt.yaml).resolve(t, true)
			var errs []error
			for _, declaration := range resolved.All() {
				if _, err := resolved.Value(declaration); err != nil {
					errs = append(errs, err)
				}
			}
			want := strings.Join(tt.want, "\n")
			if err := JoinErrors(errs); err == nil || err.Error() != want {
				t.Errorf("joined as\n%v\nwant\n%s", err, want)
			}
		})
	}
}

// TestEvaluationOrderIndependent verifies a variable's result never depends on
// which variable was evaluated first, even among overlapping cycles.
func TestEvaluationOrderIndependent(t *testing.T) {
	t.Parallel()

	f := newFixture(`
		loop_a: "${LOOP_B}"
		loop_b: "${PLAIN}${LOOP_C}"
		loop_c: "${LOOP_A}${LOOP_B}"
		into_loop: "${LOOP_B}"
		plain: x
		uses_plain: "${PLAIN}${PLAIN}"
		secret: ${secret://a/b}
		uses_secret: "${PLAIN}${SECRET}"
		broken: "${NOWHERE}"
		uses_broken: "${BROKEN}"
	`)
	f.secrets = map[string]string{"secret://a/b": "s"}
	for _, reveal := range []bool{false, true} {
		var want map[string]Variable
		for _, first := range f.declare(t, DeclareParams{}).All() {
			resolved := f.resolve(t, reveal)
			resolved.Variable(find(t, resolved.Declared, first.Key))
			got := make(map[string]Variable)
			for _, declaration := range resolved.All() {
				got[declaration.Key] = resolved.Variable(declaration)
			}
			if want == nil {
				want = got
			}
			for _, key := range slices.Sorted(maps.Keys(want)) {
				if !reflect.DeepEqual(got[key], want[key]) {
					t.Errorf("reveal=%v after %s: %s = %+v, want %+v",
						reveal, first.Key, key, got[key], want[key])
				}
			}
		}
	}
}

// TestReportsEveryBadReference verifies each distinct reference without a value
// is reported once, naming itself, whatever else is wrong with the variable.
func TestReportsEveryBadReference(t *testing.T) {
	t.Parallel()

	const (
		cycle   = diagnostic.CircularVariableReference
		secret  = diagnostic.SecretReferenceNotFound
		missing = diagnostic.UnresolvedVariableReference
	)
	f := newFixture(`
		loop: "${LOOP}${secret://a/x}${NOWHERE}"
		through: "${BACK}${secret://a/x}"
		back: "${THROUGH}"
		secrets: "${secret://a/x}${secret://a/y}${secret://a/x}"
		variables: "${NOWHERE}${GONE}${NOWHERE}"
		dependent: "${VARIABLES}${GONE}"
		one: ${secret://a/x}
	`)
	want := map[string][]diagnostic.Finding{
		"LOOP": {
			{Code: cycle},
			{Code: secret, Reference: "secret://a/x"},
			{Code: missing, Reference: "NOWHERE"},
		},
		"THROUGH": {{Code: cycle}, {Code: secret, Reference: "secret://a/x"}},
		"BACK":    {{Code: cycle}},
		"SECRETS": {
			{Code: secret, Reference: "secret://a/x", Message: "secret://a/x: m"},
			{Code: secret, Reference: "secret://a/y", Message: "secret://a/y: m"},
		},
		"VARIABLES": {
			{Code: missing, Reference: "NOWHERE"}, {Code: missing, Reference: "GONE"},
		},
		"DEPENDENT": {{Code: missing}, {Code: missing, Reference: "GONE"}},
		"ONE":       {{Code: secret, Reference: "secret://a/x", Message: "m"}},
	}
	resolved := f.resolve(t, false)
	for key, findings := range want {
		got := resolved.Variable(find(t, resolved.Declared, key)).Findings
		if !slices.EqualFunc(got, findings, func(a, b diagnostic.Finding) bool {
			return a.Code == b.Code && a.Reference == b.Reference &&
				(b.Message == "" || a.Message == b.Message)
		}) {
			t.Errorf("%s findings = %+v, want %+v", key, got, findings)
		}
	}
}

// TestRevealedCycleReadsNoSecrets verifies revealing a cyclic variable never
// dereferences its secrets, which no value could use.
func TestRevealedCycleReadsNoSecrets(t *testing.T) {
	t.Parallel()

	f := newFixture(`loop: "${LOOP}${secret://a/b}"`)
	f.secrets = map[string]string{"secret://a/b": "s"}
	resolved := f.resolve(t, true)
	got := resolved.Variable(find(t, resolved.Declared, "LOOP"))
	if !errors.Is(got.Err, ErrCircularReference) || len(f.evaluated) != 0 {
		t.Errorf("error = %v after reading %v, want a cycle and no reads",
			got.Err, f.evaluated)
	}
}

// TestMaskedChecksOnlyKnownValues verifies masking validates values composed of
// YAML text, stays silent about those that need a secret or host value, and
// still reports broken references.
func TestMaskedChecksOnlyKnownValues(t *testing.T) {
	t.Parallel()

	f := newFixture(`
		part: abc
		secret: ${secret://a/b}
		static:
		  $type: port
		  $default: "${PART}"
		from_secret:
		  $type: port
		  $default: "${SECRET}"
		from_host:
		  $type: port
		  $default: "${HOME}"
		broken:
		  $type: port
		  $default: "${SECRET}${NOWHERE}"
		uses_static: "${STATIC}"
		uses_broken: "${BROKEN}"
	`, "HOME=/me")
	f.secrets = map[string]string{"secret://a/b": "s3cr3t"}
	want := map[string][]diagnostic.Code{
		"PART": nil, "SECRET": nil, "FROM_SECRET": nil, "FROM_HOST": nil,
		"STATIC": {diagnostic.InvalidVariableValue}, "USES_STATIC": nil,
		"BROKEN":      {diagnostic.UnresolvedVariableReference},
		"USES_BROKEN": {diagnostic.UnresolvedVariableReference},
	}
	resolved := f.resolve(t, false)
	for key, codes := range want {
		got := resolved.Variable(find(t, resolved.Declared, key))
		var found []diagnostic.Code
		for _, finding := range got.Findings {
			found = append(found, finding.Code)
		}
		if !slices.Equal(found, codes) {
			t.Errorf("%s findings = %v, want %v", key, found, codes)
		}
		if strings.Contains(got.Evaluation.Value, "s3cr3t") {
			t.Errorf("%s = %q, want it masked", key, got.Evaluation.Value)
		}
	}
	if got := resolved.Variable(find(t, resolved.Declared, "SECRET")); got.Evaluation !=
		(value.Evaluation{Kind: value.Secret, Value: "${secret://a/b}"}) {
		t.Errorf("SECRET = %+v, want its masked reference", got.Evaluation)
	}
}

// TestValueReadsOnlyDependencies verifies reading one variable dereferences
// what it depends on once and nothing else.
func TestValueReadsOnlyDependencies(t *testing.T) {
	t.Parallel()

	f := newFixture(`
		used: ${secret://a/used}
		unused: ${secret://a/unused}
		url: "${USED}${USED}"
	`)
	f.secrets = map[string]string{"secret://a/used": "u", "secret://a/unused": "n"}
	resolved := f.resolve(t, true)
	for range 2 {
		got, err := resolved.Value(find(t, resolved.Declared, "URL"))
		if err != nil || got != "uu" {
			t.Fatalf("URL = %q, %v; want uu", got, err)
		}
	}
	want := map[string]int{"secret://a/used": 1}
	if !maps.Equal(f.evaluated, want) {
		t.Errorf("evaluated = %v, want %v", f.evaluated, want)
	}
}

// TestValidateSettings verifies effective affixes are judged per project without
// overrides.
func TestValidateSettings(t *testing.T) {
	t.Parallel()

	ws := func(global, project workspace.Settings) *workspace.Workspace {
		return &workspace.Workspace{
			Settings: global,
			Projects: map[string]workspace.Project{"app": {Settings: project}},
		}
	}
	bad := workspace.Settings{Prefix: ptr("bad-name")}
	good := workspace.Settings{Prefix: ptr("good")}
	if err := ValidateSettings(ws(bad, good)); err != nil {
		t.Errorf("replaced prefix error = %v, want nil", err)
	}
	if err := ValidateSettings(ws(bad, workspace.Settings{})); !errors.Is(
		err, ErrInvalidAffix,
	) {
		t.Errorf("inherited prefix error = %v, want ErrInvalidAffix", err)
	}
}
