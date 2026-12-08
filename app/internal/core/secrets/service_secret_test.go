package secrets_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/naclbox"
)

// TestSetGetRoundTrip verifies Set stores an age-pq1 envelope under the
// normalized group and Get decrypts it back.
func TestSetGetRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.generate(t, "API")

	res, err := f.service.SetSecret("API", "TOKEN", plaintextOf("s3cr3t"))
	if err != nil {
		t.Fatalf("Set: %v", err)
	}
	want := secrets.Reference{Group: "api", Key: "TOKEN"}
	if res.Secret != want || res.Location != "mem://secrets" {
		t.Errorf("Set result = %+v", res)
	}
	stored := f.stored("api", "TOKEN")
	if !strings.HasPrefix(stored, "encrypted-age-pq1:") {
		t.Errorf("stored value = %q, want age-pq1 envelope", stored)
	}

	got, err := f.service.GetSecret("api", "TOKEN")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Value != "s3cr3t" {
		t.Errorf("Get value = %q, want s3cr3t", got.Value)
	}
}

// TestSetRejectsInvalidInput verifies Set rejects missing keypairs, empty
// plaintext, and malformed names.
func TestSetRejectsInvalidInput(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.generate(t, "api")

	tests := []struct {
		name      string
		group     string
		key       string
		plaintext string
		target    error
	}{
		{"missing public key", "web", "K", "v", secrets.ErrGroupNotFound},
		{"empty plaintext", "api", "K", "", nil},
		{"invalid group", "a b", "K", "v", nil},
		{"invalid key", "api", "a/b", "v", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.service.SetSecret(tt.group, tt.key, plaintextOf(tt.plaintext))
			if err == nil {
				t.Fatal("Set succeeded, want error")
			}
			if tt.target != nil && !errors.Is(err, tt.target) {
				t.Errorf("error = %v, want %v", err, tt.target)
			}
		})
	}
}

// TestSetReadsPlaintextAfterValidation verifies the plaintext source is not
// called when the reference is invalid or the group has no public key.
func TestSetReadsPlaintextAfterValidation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	called := false
	source := func() (string, error) {
		called = true
		return "v", nil
	}
	if _, err := f.service.SetSecret("a b", "K", source); err == nil {
		t.Error("Set with invalid group succeeded")
	}
	_, err := f.service.SetSecret("web", "K", source)
	mustErrorIs(t, err, secrets.ErrGroupNotFound)
	if called {
		t.Error("plaintext source was called before validation passed")
	}
}

// TestGetFailures verifies Get reports missing and unencrypted values without
// resolving a private key.
func TestGetFailures(t *testing.T) {
	t.Parallel()
	f := newFixture(t, secrets.Group{
		Name:   "legacy",
		Values: map[string]string{"PLAIN": "value"},
	})
	f.generate(t, "api")

	_, err := f.service.GetSecret("api", "MISSING")
	mustErrorIs(t, err, secrets.ErrSecretNotFound)

	_, err = f.service.GetSecret("legacy", "PLAIN")
	if err == nil || !strings.Contains(err.Error(), "not encrypted") {
		t.Errorf("Get plaintext error = %v, want not encrypted", err)
	}
	if f.keys.resolves != 0 {
		t.Errorf("resolved private keys %d times, want 0", f.keys.resolves)
	}
}

// TestDeleteKeepsPublicKey verifies Delete removes only the value and rejects
// a second delete.
func TestDeleteKeepsPublicKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	publicKey := f.generate(t, "api")
	f.set(t, "api", "TOKEN", "v")

	if _, err := f.service.DeleteSecret("api", "TOKEN"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	group := f.store.groups["api"]
	if len(group.Values) != 0 || group.PublicKey != publicKey {
		t.Errorf("group after delete = %+v", group)
	}

	_, err := f.service.DeleteSecret("api", "TOKEN")
	mustErrorIs(t, err, secrets.ErrSecretNotFound)
}

// TestSetGetDispatchesByGroupCipher verifies SetSecret encrypts using the
// group's public key cipher and GetSecret decrypts using the envelope cipher,
// even when neither matches the configured target cipher.
func TestSetGetDispatchesByGroupCipher(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		target     string
		group      secrets.Cipher
		wantPrefix string
	}{
		{
			name:       "nacl-box group under age-pq1 target",
			target:     age.Algorithm,
			group:      naclbox.Cipher{},
			wantPrefix: "encrypted-nacl-box:",
		},
		{
			name:       "age-pq1 group under nacl-box target",
			target:     naclbox.Algorithm,
			group:      age.Cipher{},
			wantPrefix: "encrypted-age-pq1:",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMultiCipherFixture(t, tc.target)
			f.seedGroup(t, "legacy", tc.group)

			if _, err := f.service.SetSecret(
				"legacy", "TOKEN", plaintextOf("s3cr3t"),
			); err != nil {
				t.Fatalf("SetSecret: %v", err)
			}
			stored := f.stored("legacy", "TOKEN")
			if !strings.HasPrefix(stored, tc.wantPrefix) {
				t.Errorf("stored = %q, want prefix %q", stored, tc.wantPrefix)
			}
			got, err := f.service.GetSecret("legacy", "TOKEN")
			if err != nil {
				t.Fatalf("GetSecret: %v", err)
			}
			if got.Value != "s3cr3t" {
				t.Errorf("GetSecret = %q, want s3cr3t", got.Value)
			}
		})
	}
}

// TestSetRejectsUnsupportedPublicKeyBeforePlaintext verifies SetSecret does
// not invoke the plaintext callback when the group's public key is unsupported.
func TestSetRejectsUnsupportedPublicKeyBeforePlaintext(t *testing.T) {
	t.Parallel()
	f := newMultiCipherFixture(t, age.Algorithm, secrets.Group{
		Name:      "unknown",
		PublicKey: "rot13-public-key:abc",
	})
	called := false
	_, err := f.service.SetSecret("unknown", "TOKEN", func() (string, error) {
		called = true
		return "secret", nil
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported public key") {
		t.Errorf("SetSecret error = %v, want unsupported public key", err)
	}
	if called {
		t.Error("plaintext source was called for unsupported public key")
	}
}

// TestGetRejectsBadAlgorithmWithoutResolvingKeys verifies GetSecret rejects
// malformed, unsupported, and mismatched envelopes before resolving keys.
func TestGetRejectsBadAlgorithmWithoutResolvingKeys(t *testing.T) {
	t.Parallel()
	f := newMultiCipherFixture(t, age.Algorithm)
	agePub := f.seedGroup(t, "agegrp", age.Cipher{})
	f.store.put(secrets.Group{
		Name:      "agegrp",
		PublicKey: agePub,
		Values: map[string]string{
			"MALFORMED":   "encrypted-age-pq1:",
			"UNSUPPORTED": "encrypted-rot13:00000000:AAEC",
			"MISMATCH":    "encrypted-nacl-box:00000000:AAEC",
		},
	})
	f.store.put(secrets.Group{
		Name:      "badpub",
		PublicKey: "rot13-public-key:abc",
		Values:    map[string]string{"TOKEN": "encrypted-age-pq1:00000000:AAEC"},
	})

	tests := []struct {
		group   string
		key     string
		wantErr string
	}{
		{"agegrp", "MALFORMED", "malformed ciphertext envelope"},
		{"agegrp", "UNSUPPORTED", `unsupported algorithm "rot13"`},
		{"agegrp", "MISMATCH", "group's public key uses"},
		{"badpub", "TOKEN", "unsupported public key"},
	}
	for _, tt := range tests {
		_, err := f.service.GetSecret(tt.group, tt.key)
		if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf(
				"GetSecret(%s, %s) error = %v, want %q",
				tt.group, tt.key, err, tt.wantErr,
			)
		}
	}
	if f.keys.resolves != 0 {
		t.Errorf("resolved private keys %d times, want 0", f.keys.resolves)
	}
}
