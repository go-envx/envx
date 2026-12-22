package validate

import (
	"errors"
	"slices"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// TestValidateDiagnosesEveryProjectEnvironment verifies each project is
// explained, masked, in each declared environment with the caller's overrides.
func TestValidateDiagnosesEveryProjectEnvironment(t *testing.T) {
	t.Parallel()
	f := newFixture("web", "api")
	f.explainer.entries["api"] = []env.ExplainEntry{
		failing("PASSWORD", diagnostic.SecretReferenceNotFound, "secret://shared/pw"),
	}
	prefix := "APP_"

	report := f.validate(t, ValidateParams{Options: workspace.Settings{Prefix: &prefix}})

	type call struct {
		project     string
		environment string
	}
	var got []call
	for _, params := range f.explainer.calls {
		if params.Reveal {
			t.Error("Explain revealed plaintext")
		}
		if p := params.Options.Prefix; p == nil || *p != prefix {
			t.Errorf("prefix = %v, want %q", p, prefix)
		}
		got = append(got, call{params.Project, *params.Options.Env})
	}
	want := []call{
		{"api", "development"},
		{"api", "production"},
		{"web", "development"},
		{"web", "production"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Explain calls = %v, want %v", got, want)
	}
	if report.Errors != 2 || !report.Failed {
		t.Fatalf("report = %+v, want 2 errors and a failed run", report)
	}
	found := report.Findings[0]
	if found.Project != "api" || found.Environment != "development" ||
		found.Key != "PASSWORD" || found.Level != severity.Error {
		t.Errorf("finding = %+v, want an api development PASSWORD error", found)
	}
}

// TestValidateGradesBySeverity verifies overrides regrade, disable, and enable
// findings and strict fails on a warning.
func TestValidateGradesBySeverity(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		overrides map[string]string
		strict    bool
		errors    int
		warnings  int
		failed    bool
	}{
		{"defaults", nil, false, 2, 0, true},
		{
			"warn passes",
			map[string]string{"secretReferenceNotFound": "warn"},
			false, 0, 2, false,
		},
		{
			"strict warn fails",
			map[string]string{"secretReferenceNotFound": "warn"},
			true, 0, 2, true,
		},
		{
			"off drops",
			map[string]string{"secretReferenceNotFound": "off"},
			true, 0, 0, false,
		},
		{
			"opt-in unavailable private key",
			map[string]string{"privateKeyIsUnavailable": "warn"},
			false, 2, 1, true,
		},
		{
			"opt-in algorithm mismatch",
			map[string]string{"algorithmMismatch": "warn"},
			false, 2, 2, true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture("api")
			f.ws.ValidateSeverities = tt.overrides
			entry := failing(
				"PASSWORD", diagnostic.SecretReferenceNotFound, "secret://legacy/token",
			)
			f.explainer.entries["api"] = []env.ExplainEntry{entry}
			f.inspector.audit = secrets.Audit{
				Secrets: []secrets.StoredSecret{
					stored("legacy", "token", true, false, true),
				},
				PublicKeys: []secrets.StoredPublicKey{
					{Group: "legacy", AlgorithmMismatch: true},
				},
				Keypairs: []secrets.KeypairMetadata{
					{Group: "remote", PrivateKeyStatus: secrets.PrivateKeyNotAvailable},
				},
			}

			report := f.validate(t, ValidateParams{Strict: tt.strict})

			if report.Errors != tt.errors || report.Warnings != tt.warnings ||
				report.Failed != tt.failed {
				t.Errorf("report = %+v, want %d errors, %d warnings, failed %t",
					report, tt.errors, tt.warnings, tt.failed)
			}
		})
	}
}

// TestValidateReportsStoreFindings verifies each audit section maps onto its
// findings and a value referenced in any environment is not an orphan.
func TestValidateReportsStoreFindings(t *testing.T) {
	t.Parallel()
	audit := secrets.Audit{
		Secrets: []secrets.StoredSecret{
			stored("shared", "token", true, false, false),
			stored("shared", "escaped", true, false, false),
			stored("shared", "leaked", false, false, false),
			stored("shared", "unsupported", true, true, false),
			stored("legacy", "foreign", true, false, true),
			{
				Reference:       secrets.Reference{Group: "shared", Key: "stale"},
				Encrypted:       true,
				KeypairMismatch: true,
			},
		},
		PublicKeys: []secrets.StoredPublicKey{
			{Group: "shared"},
			{Group: "badpub", AlgorithmUnsupported: true},
			{Group: "legacy", AlgorithmMismatch: true},
		},
		Keypairs: []secrets.KeypairMetadata{
			{Group: "shared", PrivateKeyStatus: secrets.PrivateKeyValid},
			{Group: "broken", PrivateKeyStatus: secrets.PrivateKeyInvalid},
			{Group: "remote", PrivateKeyStatus: secrets.PrivateKeyNotAvailable},
		},
		GroupsMissingPublicKey: []string{"orphaned"},
	}

	type found struct {
		code diagnostic.Code
		key  string
	}
	collect := func(report Report) []found {
		var got []found
		for _, finding := range report.Findings {
			got = append(got, found{finding.Code, finding.Key})
		}
		return got
	}

	t.Run("defaults suppress algorithm mismatch", func(t *testing.T) {
		t.Parallel()
		f := newFixture("api")
		f.explainer.entries["api"] = []env.ExplainEntry{
			entry("TOKEN", "plain", "secret://Shared/token", `\secret://shared/escaped`),
		}
		f.inspector.audit = audit

		report := f.validate(t, ValidateParams{})

		want := []found{
			{diagnostic.AlgorithmUnsupported, "badpub"},
			{diagnostic.AlgorithmUnsupported, "shared/unsupported"},
			{diagnostic.PrivateKeyIsInvalid, "broken"},
			{diagnostic.PublicKeyIsMissing, "orphaned"},
			{diagnostic.SecretIsNotEncrypted, "shared/leaked"},
			{diagnostic.SecretIsNotReferenced, "legacy/foreign"},
			{diagnostic.SecretIsNotReferenced, "shared/escaped"},
			{diagnostic.SecretIsNotReferenced, "shared/leaked"},
			{diagnostic.SecretIsNotReferenced, "shared/stale"},
			{diagnostic.SecretIsNotReferenced, "shared/unsupported"},
			{diagnostic.SecretKeypairMismatch, "shared/stale"},
		}
		if got := collect(report); !slices.Equal(got, want) {
			t.Errorf("findings = %v, want %v", got, want)
		}
	})

	t.Run("opt-in algorithm mismatch reports public keys and secrets", func(t *testing.T) {
		t.Parallel()
		f := newFixture("api")
		f.ws.ValidateSeverities = map[string]string{
			"algorithmMismatch": "error",
		}
		f.explainer.entries["api"] = []env.ExplainEntry{
			entry("TOKEN", "secret://Shared/token", "secret://legacy/foreign"),
		}
		f.inspector.audit = audit

		report := f.validate(t, ValidateParams{})

		want := []found{
			{diagnostic.AlgorithmMismatch, "legacy"},
			{diagnostic.AlgorithmMismatch, "legacy/foreign"},
			{diagnostic.AlgorithmUnsupported, "badpub"},
			{diagnostic.AlgorithmUnsupported, "shared/unsupported"},
			{diagnostic.PrivateKeyIsInvalid, "broken"},
			{diagnostic.PublicKeyIsMissing, "orphaned"},
			{diagnostic.SecretIsNotEncrypted, "shared/leaked"},
			{diagnostic.SecretIsNotReferenced, "shared/escaped"},
			{diagnostic.SecretIsNotReferenced, "shared/leaked"},
			{diagnostic.SecretIsNotReferenced, "shared/stale"},
			{diagnostic.SecretIsNotReferenced, "shared/unsupported"},
			{diagnostic.SecretKeypairMismatch, "shared/stale"},
		}
		if got := collect(report); !slices.Equal(got, want) {
			t.Errorf("findings = %v, want %v", got, want)
		}
	})
}

// TestValidateReportsStoreProblemsOnce verifies a store-owned code carried by
// every reference to a value is reported once, by the audit, while
// resolution-owned codes stay per reference.
func TestValidateReportsStoreProblemsOnce(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		code  diagnostic.Code
		audit secrets.Audit
	}{
		{
			"plaintext",
			diagnostic.SecretIsNotEncrypted,
			secrets.Audit{Secrets: []secrets.StoredSecret{
				stored("shared", "pw", false, false, false),
			}},
		},
		{
			"unsupported algorithm",
			diagnostic.AlgorithmUnsupported,
			secrets.Audit{Secrets: []secrets.StoredSecret{
				stored("shared", "pw", true, true, false),
			}},
		},
		{
			"algorithm mismatch",
			diagnostic.AlgorithmMismatch,
			secrets.Audit{Secrets: []secrets.StoredSecret{
				stored("shared", "pw", true, false, true),
			}},
		},
		{
			"key id mismatch",
			diagnostic.SecretKeypairMismatch,
			secrets.Audit{Secrets: []secrets.StoredSecret{
				{
					Reference:       secrets.Reference{Group: "shared", Key: "pw"},
					Encrypted:       true,
					KeypairMismatch: true,
				},
			}},
		},
		{
			"invalid private key",
			diagnostic.PrivateKeyIsInvalid,
			secrets.Audit{Keypairs: []secrets.KeypairMetadata{
				{Group: "shared", PrivateKeyStatus: secrets.PrivateKeyInvalid},
			}},
		},
		{
			"unavailable private key",
			diagnostic.PrivateKeyIsUnavailable,
			secrets.Audit{Keypairs: []secrets.KeypairMetadata{
				{Group: "shared", PrivateKeyStatus: secrets.PrivateKeyNotAvailable},
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture("api", "web")
			for _, project := range []string{"api", "web"} {
				f.explainer.entries[project] = []env.ExplainEntry{
					failing("PASSWORD", tt.code, "secret://shared/pw"),
					failing("DSN", tt.code, "secret://shared/pw"),
					failing("MISSING", diagnostic.SecretReferenceNotFound, "secret://x/y"),
				}
			}
			f.inspector.audit = tt.audit
			if tt.code == diagnostic.PrivateKeyIsUnavailable {
				f.ws.ValidateSeverities = map[string]string{
					"privateKeyIsUnavailable": "warn",
				}
			}
			if tt.code == diagnostic.AlgorithmMismatch {
				f.ws.ValidateSeverities = map[string]string{
					"algorithmMismatch": "warn",
				}
			}

			report := f.validate(t, ValidateParams{})

			if n := count(report.Findings, tt.code); n != 1 {
				t.Errorf("%s reported %d times, want once: %v",
					tt.code, n, codes(report.Findings))
			}
			// One per project and environment.
			if n := count(report.Findings, diagnostic.SecretReferenceNotFound); n != 4 {
				t.Errorf("SECRET_REFERENCE_NOT_FOUND reported %d times, want 4", n)
			}
		})
	}
}

// TestValidateDeduplicatesFindings verifies a subject reported twice by an
// adapter yields one finding, and a store-owned code on an entry stays
// unreported when only resolution checks run.
func TestValidateDeduplicatesFindings(t *testing.T) {
	t.Parallel()
	t.Run("duplicate audit entries", func(t *testing.T) {
		t.Parallel()
		f := newFixture("api")
		leaked := stored("shared", "leaked", false, false, false)
		f.inspector.audit = secrets.Audit{
			Secrets:                []secrets.StoredSecret{leaked, leaked},
			GroupsMissingPublicKey: []string{"bare", "bare"},
		}
		report := f.validate(t, ValidateParams{})
		for _, code := range []diagnostic.Code{
			diagnostic.SecretIsNotEncrypted,
			diagnostic.SecretIsNotReferenced,
			diagnostic.PublicKeyIsMissing,
		} {
			if n := count(report.Findings, code); n != 1 {
				t.Errorf("%s reported %d times, want once", code, n)
			}
		}
	})
	t.Run("store code under resolution selection", func(t *testing.T) {
		t.Parallel()
		f := newFixture("api")
		f.explainer.entries["api"] = []env.ExplainEntry{
			failing("PASSWORD", diagnostic.SecretIsNotEncrypted, "secret://shared/pw"),
		}
		report := f.validate(t, ValidateParams{
			Selected: []diagnostic.Code{diagnostic.SecretReferenceNotFound},
		})
		if len(report.Findings) != 0 {
			t.Errorf("findings = %v, want none", codes(report.Findings))
		}
	})
}

// TestValidateReportsMaskedResolutionFindings verifies a resolution finding is
// reported even when a store-owned finding on the same value outranks it.
func TestValidateReportsMaskedResolutionFindings(t *testing.T) {
	t.Parallel()
	f := newFixture("api")
	f.ws.Environments = []string{"production"}
	mixed := failing("HOSTS", diagnostic.SecretIsNotEncrypted,
		"secret://shared/plain", "secret://shared/missing")
	def, _ := diagnostic.Lookup(diagnostic.SecretReferenceNotFound)
	mixed.Findings = append(mixed.Findings, diagnostic.Finding{
		Code: diagnostic.SecretReferenceNotFound, Level: def.Level, Message: "m",
	})
	f.explainer.entries["api"] = []env.ExplainEntry{mixed}

	report := f.validate(t, ValidateParams{
		Selected: []diagnostic.Code{diagnostic.SecretReferenceNotFound},
	})

	want := []diagnostic.Code{diagnostic.SecretReferenceNotFound}
	if got := codes(report.Findings); !slices.Equal(got, want) {
		t.Errorf("findings = %v, want %v", got, want)
	}
}

// TestValidatePreservesDistinctInvalidVariableMessages verifies multiple
// distinct INVALID_VARIABLE_VALUE findings on the same key (such as separate
// invalid list items) are all reported rather than collapsed.
func TestValidatePreservesDistinctInvalidVariableMessages(t *testing.T) {
	t.Parallel()
	f := newFixture("api")
	f.ws.Environments = []string{"production"}
	def, _ := diagnostic.Lookup(diagnostic.InvalidVariableValue)
	entry := env.ExplainEntry{
		Key: "PORTS",
		Findings: []diagnostic.Finding{
			{
				Code:        diagnostic.InvalidVariableValue,
				Level:       def.Level,
				Project:     "api",
				Environment: "production",
				Key:         "PORTS",
				Message:     "list item 1 must be a valid port",
			},
			{
				Code:        diagnostic.UnresolvedVariableReference,
				Level:       def.Level,
				Project:     "api",
				Environment: "production",
				Key:         "PORTS",
				Message:     "references an undefined variable",
			},
			{
				Code:        diagnostic.InvalidVariableValue,
				Level:       def.Level,
				Project:     "api",
				Environment: "production",
				Key:         "PORTS",
				Message:     "list item 3 must be a valid port",
			},
			{
				Code:        diagnostic.InvalidVariableValue,
				Level:       def.Level,
				Project:     "api",
				Environment: "production",
				Key:         "PORTS",
				Message:     "list item 3 must be a valid port",
			},
		},
	}
	f.explainer.entries["api"] = []env.ExplainEntry{entry}

	report := f.validate(t, ValidateParams{})

	if n := count(report.Findings, diagnostic.InvalidVariableValue); n != 2 {
		t.Errorf(
			"INVALID_VARIABLE_VALUE reported %d times, want 2: %+v",
			n, report.Findings,
		)
	}
	if n := count(report.Findings, diagnostic.UnresolvedVariableReference); n != 1 {
		t.Errorf(
			"UNRESOLVED_VARIABLE_REFERENCE reported %d times, want 1: %+v",
			n, report.Findings,
		)
	}
}

// TestValidateCountsOverriddenReferences verifies a stored value referenced
// only by a namespace value a host value replaced is not an orphan.
func TestValidateCountsOverriddenReferences(t *testing.T) {
	t.Parallel()
	f := newFixture("api")
	overridden := entry("PASSWORD", "secret://shared/pw")
	f.explainer.entries["api"] = []env.ExplainEntry{overridden}
	f.inspector.audit = secrets.Audit{Secrets: []secrets.StoredSecret{
		stored("shared", "pw", true, false, false),
	}}

	report := f.validate(t, ValidateParams{})

	if len(report.Findings) != 0 {
		t.Errorf("findings = %v, want none", codes(report.Findings))
	}
}

// TestValidateReportsUnavailableProvidersOnce verifies an unavailable provider
// is reported once however many winners reference it, while escaped values and
// host winners do not count as references.
func TestValidateReportsUnavailableProvidersOnce(t *testing.T) {
	t.Parallel()
	f := newFixture("api", "web")
	hostWinner := entry("PS", "passwordstate://13138")
	hostWinner.Origin.Winner.Kind = env.SourceProcess
	for _, project := range []string{"api", "web"} {
		f.explainer.entries[project] = []env.ExplainEntry{
			entry("A", "op://vault/item/a"),
			entry("B", "op://vault/item/b", "bws://project/key"),
			entry("ESCAPED", `\op://vault/item/c`),
			hostWinner,
		}
	}
	f.providers.unavailable = map[string]error{
		"op":            errors.New("op CLI not found"),
		"passwordstate": errors.New("key not set"),
	}

	report := f.validate(t, ValidateParams{})

	if !slices.Equal(f.providers.checked, []string{"bws", "op"}) {
		t.Errorf("checked = %v, want [bws op]", f.providers.checked)
	}
	if len(report.Findings) != 1 {
		t.Fatalf("findings = %v, want one", codes(report.Findings))
	}
	found := report.Findings[0]
	if found.Code != diagnostic.ExternalProviderUnavailable || found.Key != "op" ||
		found.Project != "" || found.Message != "op CLI not found" ||
		found.Level != severity.Error {
		t.Errorf("finding = %+v, want an op provider error", found)
	}
}

// TestValidateOpensProvidersOnlyWhenNeeded verifies the provider inspector is
// opened only when its check runs and a winner references a provider.
func TestValidateOpensProvidersOnlyWhenNeeded(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		items    []string
		selected []diagnostic.Code
		opens    int
	}{
		{"referenced", []string{"op://v/i/f"}, nil, 1},
		{
			"provider check only",
			[]string{"op://v/i/f"},
			[]diagnostic.Code{diagnostic.ExternalProviderUnavailable},
			1,
		},
		{"no references", []string{"plain"}, nil, 0},
		{
			"not selected",
			[]string{"op://v/i/f"},
			[]diagnostic.Code{diagnostic.SecretReferenceNotFound},
			0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture("api")
			f.explainer.entries["api"] = []env.ExplainEntry{entry("V", tt.items...)}

			f.validate(t, ValidateParams{Selected: tt.selected})

			if f.providersOpens != tt.opens {
				t.Errorf("providers opened %d times, want %d", f.providersOpens, tt.opens)
			}
		})
	}
}

// TestValidateSelectsChecks verifies a selection runs only its checks, opens
// only the inspectors they need, and audits only their sections.
func TestValidateSelectsChecks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		selected []diagnostic.Code
		envOpens int
		scopes   []secrets.AuditScope
		want     []diagnostic.Code
	}{
		{
			name:     "store values only",
			selected: []diagnostic.Code{diagnostic.SecretIsNotEncrypted},
			scopes:   []secrets.AuditScope{{Secrets: true}},
			want:     []diagnostic.Code{diagnostic.SecretIsNotEncrypted},
		},
		{
			name:     "unsupported algorithm",
			selected: []diagnostic.Code{diagnostic.AlgorithmUnsupported},
			scopes:   []secrets.AuditScope{{Secrets: true, PublicKeys: true}},
			want:     []diagnostic.Code{diagnostic.AlgorithmUnsupported},
		},
		{
			name:     "algorithm mismatch",
			selected: []diagnostic.Code{diagnostic.AlgorithmMismatch},
			scopes:   []secrets.AuditScope{{Secrets: true, PublicKeys: true}},
			want:     []diagnostic.Code{diagnostic.AlgorithmMismatch},
		},
		{
			name:     "keypairs only",
			selected: []diagnostic.Code{diagnostic.PrivateKeyIsInvalid},
			scopes:   []secrets.AuditScope{{Keypairs: true}},
			want:     []diagnostic.Code{diagnostic.PrivateKeyIsInvalid},
		},
		{
			name:     "missing public keys only",
			selected: []diagnostic.Code{diagnostic.PublicKeyIsMissing},
			scopes:   []secrets.AuditScope{{MissingPublicKeys: true}},
			want:     []diagnostic.Code{diagnostic.PublicKeyIsMissing},
		},
		{
			name:     "unreferenced values merge",
			selected: []diagnostic.Code{diagnostic.SecretIsNotReferenced},
			envOpens: 1,
			scopes:   []secrets.AuditScope{{Secrets: true}},
			want:     []diagnostic.Code{diagnostic.SecretIsNotReferenced},
		},
		{
			name:     "resolution only",
			selected: []diagnostic.Code{diagnostic.SecretReferenceNotFound},
			envOpens: 1,
			want:     []diagnostic.Code{diagnostic.SecretReferenceNotFound},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture("api")
			f.explainer.entries["api"] = []env.ExplainEntry{
				failing("MISSING", diagnostic.SecretReferenceNotFound, "secret://x/y"),
			}
			f.ws.Environments = []string{"production"}
			f.inspector.audit = secrets.Audit{
				Secrets: []secrets.StoredSecret{
					stored("shared", "leaked", false, false, false),
				},
				PublicKeys: []secrets.StoredPublicKey{
					{Group: "badpub", AlgorithmUnsupported: true},
					{Group: "legacy", AlgorithmMismatch: true},
				},
				Keypairs: []secrets.KeypairMetadata{
					{Group: "shared", PrivateKeyStatus: secrets.PrivateKeyInvalid},
				},
				GroupsMissingPublicKey: []string{"bare"},
			}
			f.ws.ValidateSeverities = map[string]string{
				"algorithmMismatch": "warn",
			}

			report := f.validate(t, ValidateParams{Selected: tt.selected})

			if f.envOpens != tt.envOpens {
				t.Errorf("explainer opened %d times, want %d", f.envOpens, tt.envOpens)
			}
			if f.secretsOpens != len(tt.scopes) {
				t.Errorf("inspector opened %d times, want %d",
					f.secretsOpens, len(tt.scopes))
			}
			if !slices.Equal(f.inspector.scopes, tt.scopes) {
				t.Errorf("audit scopes = %v, want %v", f.inspector.scopes, tt.scopes)
			}
			if got := codes(report.Findings); !slices.Equal(got, tt.want) {
				t.Errorf("findings = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestValidateSortsFindings verifies errors precede warnings, then store
// findings precede provider and resolution findings, then code, project, and
// key order.
func TestValidateSortsFindings(t *testing.T) {
	t.Parallel()
	f := newFixture("web", "api")
	f.ws.Environments = []string{"production"}
	f.explainer.entries["web"] = []env.ExplainEntry{
		failing("TOKEN", diagnostic.SecretReferenceNotFound, "secret://shared/token"),
	}
	f.explainer.entries["api"] = []env.ExplainEntry{
		failing("PASSWORD", diagnostic.SecretReferenceNotFound, "secret://shared/pw"),
		entry("OP", "op://vault/item/field"),
	}
	f.providers.unavailable = map[string]error{"op": errors.New("no op")}
	f.inspector.audit = secrets.Audit{
		Secrets: []secrets.StoredSecret{stored("shared", "leaked", false, false, false)},
		Keypairs: []secrets.KeypairMetadata{
			{Group: "shared", PrivateKeyStatus: secrets.PrivateKeyNotAvailable},
		},
	}
	f.ws.ValidateSeverities = map[string]string{
		"secretIsNotReferenced":   "off",
		"privateKeyIsUnavailable": "warn",
	}

	report := f.validate(t, ValidateParams{})

	var got []string
	for _, found := range report.Findings {
		got = append(got, string(found.Code)+" "+found.Project+" "+found.Key)
	}
	want := []string{
		"SECRET_IS_NOT_ENCRYPTED  shared/leaked",
		"EXTERNAL_PROVIDER_UNAVAILABLE  op",
		"SECRET_REFERENCE_NOT_FOUND api PASSWORD",
		"SECRET_REFERENCE_NOT_FOUND web TOKEN",
		"PRIVATE_KEY_IS_UNAVAILABLE  shared",
	}
	if !slices.Equal(got, want) {
		t.Errorf("findings = %q, want %q", got, want)
	}
}

// TestValidateFails verifies operational failures are errors, not findings.
func TestValidateFails(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	tests := []struct {
		name   string
		params ValidateParams
		setup  func(f *fixture)
		want   error
	}{
		{
			name:   "unknown check",
			params: ValidateParams{Selected: []diagnostic.Code{"NOPE"}},
			setup:  func(*fixture) {},
			want:   ErrUnknownCheck,
		},
		{
			name:  "explain failure",
			setup: func(f *fixture) { f.explainer.err = boom },
			want:  boom,
		},
		{
			name:  "audit failure",
			setup: func(f *fixture) { f.inspector.err = boom },
			want:  boom,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture("api")
			tt.setup(f)
			if _, err := f.service(t).Validate(tt.params); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

// TestValidateOpenerFailures verifies a failing opener aborts the run.
func TestValidateOpenerFailures(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	ok := func() (Explainer, error) { return &fakeExplainer{}, nil }
	openProviders := func() (ProviderInspector, error) { return &fakeProviders{}, nil }
	tests := []struct {
		name string
		deps Dependencies
	}{
		{"env", Dependencies{
			OpenEnv:       func() (Explainer, error) { return nil, boom },
			OpenSecrets:   func() (Inspector, error) { return &fakeInspector{}, nil },
			OpenProviders: openProviders,
		}},
		{"secrets", Dependencies{
			OpenEnv:       ok,
			OpenSecrets:   func() (Inspector, error) { return nil, boom },
			OpenProviders: openProviders,
		}},
		{"providers", Dependencies{
			OpenEnv: func() (Explainer, error) {
				return &fakeExplainer{entries: map[string][]env.ExplainEntry{
					"api": {entry("OP", "op://vault/item/field")},
				}}, nil
			},
			OpenSecrets:   func() (Inspector, error) { return &fakeInspector{}, nil },
			OpenProviders: func() (ProviderInspector, error) { return nil, boom },
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			service, err := New(newFixture("api").ws, tt.deps)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.Validate(ValidateParams{}); !errors.Is(err, boom) {
				t.Errorf("err = %v, want %v", err, boom)
			}
		})
	}
}

// TestNewRejectsInvalidConfiguration verifies construction requires every
// opener and valid severity overrides.
func TestNewRejectsInvalidConfiguration(t *testing.T) {
	t.Parallel()
	openEnv := func() (Explainer, error) { return &fakeExplainer{}, nil }
	openSecrets := func() (Inspector, error) { return &fakeInspector{}, nil }
	openProviders := func() (ProviderInspector, error) { return &fakeProviders{}, nil }
	tests := []struct {
		name string
		ws   workspace.Workspace
		deps Dependencies
	}{
		{"no env opener", workspace.Workspace{}, Dependencies{
			OpenSecrets: openSecrets, OpenProviders: openProviders,
		}},
		{"no secrets opener", workspace.Workspace{}, Dependencies{
			OpenEnv: openEnv, OpenProviders: openProviders,
		}},
		{"no providers opener", workspace.Workspace{}, Dependencies{
			OpenEnv: openEnv, OpenSecrets: openSecrets,
		}},
		{
			"invalid severity",
			workspace.Workspace{
				ValidateSeverities: map[string]string{"secretIsNotEncrypted": "loud"},
			},
			Dependencies{
				OpenEnv: openEnv, OpenSecrets: openSecrets, OpenProviders: openProviders,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := New(tt.ws, tt.deps); err == nil {
				t.Error("New succeeded, want an error")
			}
		})
	}
}
