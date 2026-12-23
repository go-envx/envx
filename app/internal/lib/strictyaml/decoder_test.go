package strictyaml_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/lib/strictyaml"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// sampleRoot is a test fixture struct representing a top-level YAML document.
type sampleRoot struct {
	// Name is a sample scalar field.
	Name string `yaml:"name"`
	// Settings holds nested settings fields.
	Settings sampleSettings `yaml:"settings"`
	// Ignored is excluded from YAML decoding via the "-" tag.
	Ignored string `yaml:"-"`
	// Untagged has no yaml struct tag.
	Untagged string
}

// sampleSettings is a nested test fixture struct for decoder tests.
type sampleSettings struct {
	// Timeout is a sample integer setting.
	Timeout int `yaml:"timeout"`
	// Enabled is a sample boolean setting.
	Enabled bool `yaml:"enabled"`
}

// TestDecoderSuccess verifies valid YAML decodes into the target struct.
func TestDecoderSuccess(t *testing.T) {
	t.Parallel()

	input := testutil.YAML(`
		name: test
		settings:
		  timeout: 30
		  enabled: true
	`)
	dec := strictyaml.New(
		strictyaml.WithSchema[sampleRoot]("root field"),
	)

	var target sampleRoot
	if err := dec.Decode([]byte(input), &target); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if target.Name != "test" || target.Settings.Timeout != 30 {
		t.Errorf("decoded struct = %+v", target)
	}
}

// TestDecoderSuccessWithPointerSchema verifies WithSchema accepts pointer
// struct types.
func TestDecoderSuccessWithPointerSchema(t *testing.T) {
	t.Parallel()

	input := testutil.YAML(`
		name: test
		settings:
		  timeout: 30
		  enabled: true
	`)
	dec := strictyaml.New(
		strictyaml.WithSchema[*sampleRoot]("root field"),
		strictyaml.WithSchema[*sampleSettings]("setting"),
	)

	var target sampleRoot
	if err := dec.Decode([]byte(input), &target); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if target.Name != "test" || target.Settings.Timeout != 30 {
		t.Errorf("decoded struct = %+v", target)
	}
}

// TestDecoderUnknownFieldWithSuggestion verifies unknown fields report line
// numbers, labels, and nearest-key suggestions.
func TestDecoderUnknownFieldWithSuggestion(t *testing.T) {
	t.Parallel()

	input := testutil.YAML(`
		name: test
		settings:
		  time-out: 30
	`)
	dec := strictyaml.New(
		strictyaml.WithSchema[sampleSettings]("setting"),
	)

	var target sampleRoot
	err := dec.Decode([]byte(input), &target)
	if err == nil {
		t.Fatal("expected error for unknown field")
	}

	decErr, ok := errors.AsType[*strictyaml.DecodeError](err)
	if !ok {
		t.Fatalf("expected *strictyaml.DecodeError, got %T: %v", err, err)
	}

	if !decErr.HasUnknownFields() {
		t.Fatal("expected HasUnknownFields() to be true")
	}
	if len(decErr.UnknownFields) != 1 {
		t.Fatalf("expected 1 unknown field, got %d", len(decErr.UnknownFields))
	}

	uf := decErr.UnknownFields[0]
	if uf.Field != "time-out" {
		t.Errorf("Field = %q, want 'time-out'", uf.Field)
	}
	if uf.Line != 3 {
		t.Errorf("Line = %d, want 3", uf.Line)
	}
	if uf.Label != "setting" {
		t.Errorf("Label = %q, want 'setting'", uf.Label)
	}
	if uf.Suggestion != "timeout" {
		t.Errorf("Suggestion = %q, want 'timeout'", uf.Suggestion)
	}

	defaultStr := decErr.Error()
	if !strings.Contains(defaultStr, `unknown setting "time-out" (line 3)`) {
		t.Errorf("default Error() string should describe the field, got: %q", defaultStr)
	}
	if !strings.Contains(defaultStr, `did you mean "timeout"?`) {
		t.Errorf("default Error() string should include suggestion, got: %q", defaultStr)
	}
}

// TestDecoderUnknownFieldNoSuggestion verifies distant unknown keys omit a
// suggestion.
func TestDecoderUnknownFieldNoSuggestion(t *testing.T) {
	t.Parallel()

	input := testutil.YAML(`
		name: test
		bogus_key: 123
	`)
	dec := strictyaml.New(
		strictyaml.WithSchema[sampleRoot]("root field"),
	)

	var target sampleRoot
	err := dec.Decode([]byte(input), &target)
	if err == nil {
		t.Fatal("expected error for unknown field")
	}

	decErr, ok := errors.AsType[*strictyaml.DecodeError](err)
	if !ok {
		t.Fatalf("expected *strictyaml.DecodeError, got %T: %v", err, err)
	}

	if len(decErr.UnknownFields) != 1 {
		t.Fatalf("expected 1 unknown field, got %d", len(decErr.UnknownFields))
	}

	uf := decErr.UnknownFields[0]
	if uf.Field != "bogus_key" {
		t.Errorf("Field = %q, want 'bogus_key'", uf.Field)
	}
	if uf.Suggestion != "" {
		t.Errorf("expected no suggestion, got %q", uf.Suggestion)
	}
}

// TestDecoderUnknownContextFallback verifies unregistered types fall back to
// the default "key" label.
func TestDecoderUnknownContextFallback(t *testing.T) {
	t.Parallel()

	input := "unknown_top: true\n"
	dec := strictyaml.New()

	var target sampleRoot
	err := dec.Decode([]byte(input), &target)
	if err == nil {
		t.Fatal("expected error for unknown field")
	}

	decErr, ok := errors.AsType[*strictyaml.DecodeError](err)
	if !ok {
		t.Fatalf("expected *strictyaml.DecodeError, got %T: %v", err, err)
	}

	if len(decErr.UnknownFields) != 1 {
		t.Fatalf("expected 1 unknown field, got %d", len(decErr.UnknownFields))
	}

	uf := decErr.UnknownFields[0]
	if uf.Label != "key" {
		t.Errorf("expected fallback label 'key', got %q", uf.Label)
	}
}

// TestDecoderCustomThreshold verifies custom edit-distance thresholds and
// ignores non-positive values.
func TestDecoderCustomThreshold(t *testing.T) {
	t.Parallel()

	input := testutil.YAML(`
		name: test
		settings:
		  time-out: 30
	`)
	// Edit distance between "time-out" and "timeout" is 1.
	dec := strictyaml.New(
		strictyaml.WithSchema[sampleSettings]("setting"),
		strictyaml.WithSuggestionThreshold(1),
		strictyaml.WithSuggestionThreshold(0), // non-positive ignored
	)

	var target sampleRoot
	err := dec.Decode([]byte(input), &target)
	if err == nil {
		t.Fatal("expected error")
	}

	decErr, ok := errors.AsType[*strictyaml.DecodeError](err)
	if !ok || len(decErr.UnknownFields) != 1 {
		t.Fatalf("expected 1 unknown field error, got: %v", err)
	}
	if decErr.UnknownFields[0].Suggestion != "timeout" {
		t.Errorf("expected suggestion 'timeout', got %q", decErr.UnknownFields[0].Suggestion)
	}
}

// TestDecoderOtherErrorsPassthrough verifies non-unknown-field type errors are
// preserved in DecodeError.OtherErrors.
func TestDecoderOtherErrorsPassthrough(t *testing.T) {
	t.Parallel()

	// A type error that is not an unknown field error
	// (e.g. string value where int expected).
	input := testutil.YAML(`
		name: test
		settings:
		  timeout: not-a-number
	`)
	dec := strictyaml.New(
		strictyaml.WithSchema[sampleRoot]("root field"),
		strictyaml.WithSchema[sampleSettings]("setting"),
	)

	var target sampleRoot
	err := dec.Decode([]byte(input), &target)
	if err == nil {
		t.Fatal("expected error for type mismatch")
	}

	decErr, ok := errors.AsType[*strictyaml.DecodeError](err)
	if !ok {
		t.Fatalf("expected *strictyaml.DecodeError, got %T: %v", err, err)
	}

	if decErr.HasUnknownFields() {
		t.Errorf("expected HasUnknownFields() to be false, got true")
	}
	if len(decErr.OtherErrors) == 0 {
		t.Fatal("expected OtherErrors to contain type mismatch error")
	}
	if !strings.Contains(decErr.Error(), "cannot unmarshal") {
		t.Errorf("expected Error() to include type mismatch message, got: %q", decErr.Error())
	}
}

// TestDecoderSyntaxError verifies malformed YAML returns the raw syntax error
// rather than a *DecodeError.
func TestDecoderSyntaxError(t *testing.T) {
	t.Parallel()

	// Malformed YAML should return a non-DecodeError directly.
	input := "name: [invalid yaml"
	dec := strictyaml.New()

	var target sampleRoot
	err := dec.Decode([]byte(input), &target)
	if err == nil {
		t.Fatal("expected error for malformed yaml")
	}

	if decErr, ok := errors.AsType[*strictyaml.DecodeError](err); ok {
		t.Fatalf("expected raw syntax error, got *strictyaml.DecodeError: %v", decErr)
	}
}
