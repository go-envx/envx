package diagnostic_test

import (
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// TestDefinitions_ReturnsCopy verifies mutating the slice returned by
// Definitions does not affect the internal registry.
func TestDefinitions_ReturnsCopy(t *testing.T) {
	t.Parallel()

	defs := diagnostic.Definitions()
	defs[0].Summary = "mutated"
	if diagnostic.Definitions()[0].Summary == "mutated" {
		t.Error("Definitions() exposed internal registry")
	}
}

// TestLookup verifies Lookup, ConfigKey, and FlagName across known, unknown,
// and non-reportable codes.
func TestLookup(t *testing.T) {
	t.Parallel()

	def, ok := diagnostic.Lookup(diagnostic.PrivateKeyIsUnavailable)
	if !ok || def.Level != severity.Warn {
		t.Errorf("Lookup(PrivateKeyIsUnavailable) = %+v, %v", def, ok)
	}
	if def, ok := diagnostic.Lookup(diagnostic.AlgorithmUnsupported); !ok ||
		def.Level != severity.Error {
		t.Errorf("Lookup(AlgorithmUnsupported) = %+v, %v", def, ok)
	}
	if def, ok := diagnostic.Lookup(diagnostic.AlgorithmMismatch); !ok ||
		def.Level != severity.None {
		t.Errorf("Lookup(AlgorithmMismatch) = %+v, %v", def, ok)
	}
	if got := diagnostic.ConfigKey(
		diagnostic.AlgorithmUnsupported,
	); got != "algorithmUnsupported" {
		t.Errorf("ConfigKey(AlgorithmUnsupported) = %q, want algorithmUnsupported", got)
	}
	if got := diagnostic.FlagName(
		diagnostic.AlgorithmUnsupported,
	); got != "algorithm-unsupported" {
		t.Errorf("FlagName(AlgorithmUnsupported) = %q, want algorithm-unsupported", got)
	}
	for _, code := range []diagnostic.Code{diagnostic.OK, "NOPE", ""} {
		if _, ok := diagnostic.Lookup(code); ok {
			t.Errorf("Lookup(%q) ok = true, want false", code)
		}
	}
}

// TestFinding_Outranks verifies severity ranking between zero and non-zero
// findings.
func TestFinding_Outranks(t *testing.T) {
	t.Parallel()

	var zero diagnostic.Finding
	warn := diagnostic.Finding{Code: "W", Level: severity.Warn}
	errFinding := diagnostic.Finding{Code: "E", Level: severity.Error}

	cases := []struct {
		name  string
		f     diagnostic.Finding
		other diagnostic.Finding
		want  bool
	}{
		{name: "zero never outranks", f: zero, other: zero, want: false},
		{name: "any finding outranks zero", f: warn, other: zero, want: true},
		{name: "higher level outranks", f: errFinding, other: warn, want: true},
		{name: "lower level does not", f: warn, other: errFinding, want: false},
		{name: "equal level does not", f: warn, other: warn, want: false},
	}
	for _, tc := range cases {
		if got := tc.f.Outranks(tc.other); got != tc.want {
			t.Errorf("%s: Outranks = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestFinding_IsZero verifies IsZero reports true only for the zero Finding.
func TestFinding_IsZero(t *testing.T) {
	t.Parallel()

	var zero diagnostic.Finding
	if !zero.IsZero() {
		t.Errorf("zero finding IsZero() = false, want true")
	}

	cases := []struct {
		name    string
		finding diagnostic.Finding
	}{
		{
			name: "with code",
			finding: diagnostic.Finding{
				Code: diagnostic.Code("TEST_CODE"),
			},
		},
		{
			name: "with level",
			finding: diagnostic.Finding{
				Level: severity.Error,
			},
		},
		{
			name: "with project",
			finding: diagnostic.Finding{
				Project: "api",
			},
		},
		{
			name: "with environment",
			finding: diagnostic.Finding{
				Environment: "production",
			},
		},
		{
			name: "with key",
			finding: diagnostic.Finding{
				Key: "DATABASE_URL",
			},
		},
		{
			name: "with message",
			finding: diagnostic.Finding{
				Message: "something is wrong",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.finding.IsZero() {
				t.Errorf("%s: IsZero() = true, want false", tc.name)
			}
		})
	}
}
