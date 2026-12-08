package secrets_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	"github.com/go-envx/envx/v2/app/internal/core/value"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/naclbox"
	"github.com/go-envx/envx/v2/app/internal/lib/severity"
)

// countingCipher records decrypt calls.
type countingCipher struct {
	// Cipher performs the real cryptographic operations.
	secrets.Cipher
	// calls counts Decrypt calls.
	calls int
}

// Decrypt counts the call and delegates.
func (d *countingCipher) Decrypt(
	ciphertext []byte, privateKey string,
) (string, error) {
	d.calls++
	return d.Cipher.Decrypt(ciphertext, privateKey)
}

// newResolver returns a resolver over the fixture with a counting cipher.
func newResolver(
	t *testing.T, f *fixture, reveal bool,
) (*secrets.Resolver, *countingCipher) {
	t.Helper()
	cipher := &countingCipher{Cipher: f.cipher}
	ciphers, err := secrets.NewCiphers(cipher.Algorithm(), cipher)
	if err != nil {
		t.Fatalf("NewCiphers: %v", err)
	}
	resolver, err := secrets.NewResolver(f.store, f.keys, ciphers, reveal)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	return resolver, cipher
}

// TestNewResolverRequiresDependencies verifies NewResolver rejects each missing
// dependency.
func TestNewResolverRequiresDependencies(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := secrets.NewResolver(nil, f.keys, f.ciphers, false); err == nil {
		t.Error("NewResolver without reader succeeded")
	}
	if _, err := secrets.NewResolver(f.store, nil, f.ciphers, false); err == nil {
		t.Error("NewResolver without keys succeeded")
	}
	if _, err := secrets.NewResolver(f.store, f.keys, nil, false); err == nil {
		t.Error("NewResolver without ciphers succeeded")
	}
	if _, err := secrets.NewResolver(
		f.store, f.keys, &secrets.Ciphers{}, false,
	); err == nil {
		t.Error("NewResolver with empty ciphers succeeded")
	}
}

// TestResolverResolve verifies passthrough, escaping, masking, revealing, and
// malformed references.
func TestResolverResolve(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.generate(t, "api")
	f.set(t, "api", "TOKEN", "s3cr3t")

	tests := []struct {
		name    string
		raw     string
		reveal  bool
		want    string
		wantErr bool
	}{
		{"plain value", "postgres://db", true, "postgres://db", false},
		{"escaped literal", `\secret://api/TOKEN`, true, "secret://api/TOKEN", false},
		{"masked", "secret://API/TOKEN", false, "secret://api/TOKEN", false},
		{"masked dangling", "secret://api/MISSING", false, "secret://api/MISSING", false},
		{"revealed", "secret://API/TOKEN", true, "s3cr3t", false},
		{"revealed dangling", "secret://api/MISSING", true, "", true},
		{"malformed", "secret://api", false, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver, _ := newResolver(t, f, tt.reveal)
			got, err := resolver.Resolve(tt.raw, "dev")
			if (err != nil) != tt.wantErr {
				t.Fatalf("Resolve error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("Resolve = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestResolverMaskingNeverReadsStore verifies masked resolution succeeds even
// when the store cannot be read.
func TestResolverMaskingNeverReadsStore(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.store.readErr = errors.New("store unavailable")
	resolver, _ := newResolver(t, f, false)

	got, err := resolver.Resolve("secret://api/TOKEN", "")
	if err != nil || got != "secret://api/TOKEN" {
		t.Errorf("Resolve = %q, %v", got, err)
	}
}

// TestResolverEvaluate verifies each record problem maps to its diagnostic
// code and default severity.
func TestResolverEvaluate(t *testing.T) {
	t.Parallel()
	f := newFixture(t, secrets.Group{
		Name: "legacy",
		Values: map[string]string{
			"PLAIN": "value",
			"OTHER": "encrypted-naclbox:00000000:AA",
		},
	})
	f.generate(t, "api")
	f.generate(t, "nokey")
	f.set(t, "api", "TOKEN", "s3cr3t")
	f.set(t, "nokey", "TOKEN", "v")
	delete(f.keys.byPublic, "nokey")

	tests := []struct {
		name  string
		raw   string
		code  diagnostic.Code
		level severity.Level
	}{
		{"config", "plain", "", severity.None},
		{"invalid", "secret://api", diagnostic.InvalidSecretReference, severity.Error},
		{"missing", "secret://api/NONE", diagnostic.SecretReferenceNotFound, severity.Error},
		{
			"plaintext", "secret://legacy/PLAIN",
			diagnostic.SecretIsNotEncrypted, severity.Error,
		},
		{
			"algorithm", "secret://legacy/OTHER",
			diagnostic.AlgorithmUnsupported, severity.Error,
		},
		{
			"no key", "secret://nokey/TOKEN",
			diagnostic.PrivateKeyIsUnavailable, severity.Warn,
		},
		{"ok", "secret://api/TOKEN", "", severity.None},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver, _ := newResolver(t, f, false)
			eval := resolver.Evaluate(tt.raw, "")
			if eval.Diagnostic.Code != tt.code || eval.Diagnostic.Level != tt.level {
				t.Errorf("Diagnostic = %+v, want %s/%s", eval.Diagnostic, tt.code, tt.level)
			}
		})
	}
}

// TestResolverEvaluateMasksWithoutDecrypting verifies masked evaluation never
// decrypts while revealed evaluation returns plaintext.
func TestResolverEvaluateMasksWithoutDecrypting(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.generate(t, "api")
	f.set(t, "api", "TOKEN", "s3cr3t")

	masked, decrypter := newResolver(t, f, false)
	eval := masked.Evaluate("secret://api/TOKEN", "")
	want := value.Evaluation{Kind: value.Secret, Value: "secret://api/TOKEN"}
	if eval != want {
		t.Errorf("masked Evaluate = %+v, want %+v", eval, want)
	}
	if decrypter.calls != 0 {
		t.Errorf("masked Evaluate decrypted %d times", decrypter.calls)
	}

	revealing, _ := newResolver(t, f, true)
	eval = revealing.Evaluate("secret://api/TOKEN", "")
	want = value.Evaluation{Kind: value.Secret, Value: "s3cr3t", Resolved: true}
	if eval != want {
		t.Errorf("revealed Evaluate = %+v, want %+v", eval, want)
	}
}

// TestResolverEvaluateWrongKey verifies a key that cannot decrypt reports an
// invalid private key.
func TestResolverEvaluateWrongKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	publicKey := f.generate(t, "api")
	other := f.generate(t, "other")
	f.set(t, "api", "TOKEN", "s3cr3t")
	f.keys.byPublic["api"][publicKey] = f.keys.byPublic["other"][other]

	resolver, _ := newResolver(t, f, true)
	eval := resolver.Evaluate("secret://api/TOKEN", "")
	if eval.Diagnostic.Code != diagnostic.PrivateKeyIsInvalid || eval.Resolved {
		t.Errorf("Evaluate = %+v, want PRIVATE_KEY_IS_INVALID", eval)
	}
}

// TestResolverDispatchesByEnvelopeAndGroupCipher verifies Resolve and Evaluate
// decrypt non-target cipher envelopes, avoid decrypting when masked, and report
// malformed, unsupported, and public-key-mismatched envelopes.
func TestResolverDispatchesByEnvelopeAndGroupCipher(t *testing.T) {
	t.Parallel()
	f := newMultiCipherFixture(t, age.Algorithm)
	naclPub := f.seedGroup(t, "legacy", naclbox.Cipher{})
	f.set(t, "legacy", "TOKEN", "nacl-secret")

	ageCount := &countingCipher{Cipher: age.Cipher{}}
	naclCount := &countingCipher{Cipher: naclbox.Cipher{}}
	ciphers, err := secrets.NewCiphers(age.Algorithm, ageCount, naclCount)
	if err != nil {
		t.Fatalf("NewCiphers: %v", err)
	}

	masked, err := secrets.NewResolver(f.store, f.keys, ciphers, false)
	if err != nil {
		t.Fatalf("NewResolver(masked): %v", err)
	}
	eval := masked.Evaluate("secret://legacy/TOKEN", "")
	if eval != (value.Evaluation{Kind: value.Secret, Value: "secret://legacy/TOKEN"}) {
		t.Errorf("masked Evaluate = %+v", eval)
	}
	if ageCount.calls != 0 || naclCount.calls != 0 {
		t.Errorf(
			"masked Evaluate decrypted age=%d nacl=%d, want 0",
			ageCount.calls, naclCount.calls,
		)
	}

	revealing, err := secrets.NewResolver(f.store, f.keys, ciphers, true)
	if err != nil {
		t.Fatalf("NewResolver(revealing): %v", err)
	}
	got, err := revealing.Resolve("secret://legacy/TOKEN", "")
	if err != nil || got != "nacl-secret" {
		t.Errorf("Resolve = %q, %v; want nacl-secret", got, err)
	}
	eval = revealing.Evaluate("secret://legacy/TOKEN", "")
	want := value.Evaluation{Kind: value.Secret, Value: "nacl-secret", Resolved: true}
	if eval != want {
		t.Errorf("revealed Evaluate = %+v, want %+v", eval, want)
	}

	f.store.put(secrets.Group{
		Name:      "legacy",
		PublicKey: naclPub,
		Values: map[string]string{
			"MALFORMED":   "encrypted-nacl-box:",
			"UNSUPPORTED": "encrypted-rot13:00000000:AAEC",
			"MISMATCH":    "encrypted-age-pq1:00000000:AAEC",
		},
	})
	f.store.put(secrets.Group{
		Name:      "badpub",
		PublicKey: "rot13-public-key:abc",
		Values:    map[string]string{"TOKEN": "encrypted-age-pq1:00000000:AAEC"},
	})

	cases := []struct {
		raw      string
		wantCode diagnostic.Code
		wantErr  string
	}{
		{
			raw:      "secret://legacy/MALFORMED",
			wantCode: diagnostic.SecretIsNotEncrypted,
			wantErr:  "malformed ciphertext envelope",
		},
		{
			raw:      "secret://legacy/UNSUPPORTED",
			wantCode: diagnostic.AlgorithmUnsupported,
			wantErr:  `unsupported algorithm "rot13"`,
		},
		{
			raw:      "secret://legacy/MISMATCH",
			wantCode: diagnostic.AlgorithmUnsupported,
			wantErr:  "group's public key uses",
		},
		{
			raw:      "secret://badpub/TOKEN",
			wantCode: diagnostic.AlgorithmUnsupported,
			wantErr:  "unsupported public key",
		},
	}

	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			t.Parallel()
			res, err := secrets.NewResolver(f.store, f.keys, ciphers, true)
			if err != nil {
				t.Fatalf("NewResolver: %v", err)
			}
			if _, err := res.Resolve(tc.raw, ""); err == nil ||
				!strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Resolve(%q) error = %v, want %q", tc.raw, err, tc.wantErr)
			}
			eval := res.Evaluate(tc.raw, "")
			if eval.Diagnostic.Code != tc.wantCode {
				t.Errorf(
					"Evaluate(%q) diagnostic = %+v, want %s",
					tc.raw, eval.Diagnostic, tc.wantCode,
				)
			}
		})
	}
}
