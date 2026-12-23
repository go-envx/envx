package diagnostic_test

import (
	"errors"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// TestResolve verifies Resolve maps camelCase keys and severity strings to
// canonical codes and levels.
func TestResolve(t *testing.T) {
	t.Parallel()

	got, err := diagnostic.Resolve(map[string]string{
		"secretIsNotReferenced":   "off",
		"privateKeyIsUnavailable": "error",
		"namespaceKeyConflict":    "warn",
		"missingRequiredVariable": "error",
		"invalidVariableValue":    "warn",
		"algorithmUnsupported":    "warn",
		"algorithmMismatch":       "error",
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	want := map[diagnostic.Code]severity.Level{
		diagnostic.SecretIsNotReferenced:   severity.None,
		diagnostic.PrivateKeyIsUnavailable: severity.Error,
		diagnostic.NamespaceKeyConflict:    severity.Warn,
		diagnostic.MissingRequiredVariable: severity.Error,
		diagnostic.InvalidVariableValue:    severity.Warn,
		diagnostic.AlgorithmUnsupported:    severity.Warn,
		diagnostic.AlgorithmMismatch:       severity.Error,
	}
	if len(got) != len(want) {
		t.Fatalf("Resolve() = %v, want %v", got, want)
	}
	for code, level := range want {
		if got[code] != level {
			t.Errorf("Resolve()[%s] = %v, want %v", code, got[code], level)
		}
	}
}

// TestResolve_Empty verifies Resolve returns nil for nil and empty override
// maps.
func TestResolve_Empty(t *testing.T) {
	t.Parallel()

	for _, in := range []map[string]string{nil, {}} {
		got, err := diagnostic.Resolve(in)
		if err != nil || got != nil {
			t.Errorf("Resolve(%v) = %v, %v; want nil, nil", in, got, err)
		}
	}
}

// TestResolve_Errors verifies Resolve rejects unknown codes, non-camelCase
// keys, OK, and invalid severities.
func TestResolve_Errors(t *testing.T) {
	t.Parallel()

	_, err := diagnostic.Resolve(map[string]string{"notACheck": "warn"})
	unknown, ok := errors.AsType[*diagnostic.UnknownCodeError](err)
	if !ok || unknown.Key != "notACheck" {
		t.Errorf("unknown key error = %v, want UnknownCodeError", err)
	}

	bad := []string{
		"secret_is_not_encrypted", "SECRET_IS_NOT_ENCRYPTED", "secret-is-not-encrypted",
	}
	for _, key := range bad {
		_, err = diagnostic.Resolve(map[string]string{key: "warn"})
		invalid, ok := errors.AsType[*diagnostic.InvalidKeyError](err)
		if !ok || invalid.Key != key {
			t.Errorf("Resolve(%q) error = %v, want InvalidKeyError", key, err)
		}
	}

	_, err = diagnostic.Resolve(map[string]string{"ok": "warn"})
	if _, ok := errors.AsType[*diagnostic.UnknownCodeError](err); !ok {
		t.Errorf("OK key error = %v, want UnknownCodeError", err)
	}

	for _, raw := range []string{"warning", "Error", "none", ""} {
		_, err = diagnostic.Resolve(map[string]string{"secretIsNotEncrypted": raw})
		invalid, ok := errors.AsType[*diagnostic.InvalidSeverityError](err)
		if !ok || invalid.Value != raw {
			t.Errorf("Resolve(%q) error = %v, want InvalidSeverityError", raw, err)
		}
	}
}
