package age_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	agepkg "filippo.io/age"

	"github.com/go-envx/envx/v3/app/internal/lib/crypt"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/age"
)

// TestAgeAlgorithm verifies Algorithm returns the expected age-pq1 identifier.
func TestAgeAlgorithm(t *testing.T) {
	t.Parallel()

	if age.Algorithm != "age-pq1" {
		t.Fatalf("Algorithm = %q, want %q", age.Algorithm, "age-pq1")
	}
	var c age.Cipher
	if got := c.Algorithm(); got != "age-pq1" {
		t.Fatalf("Algorithm() = %q, want %q", got, "age-pq1")
	}
}

// TestAgeEncryptDecryptRoundTrip verifies key generation, validation,
// encryption, and decryption round-trip cleanly.
func TestAgeEncryptDecryptRoundTrip(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	pair, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
	}
	if !strings.HasPrefix(pair.PublicKey, "age1pq1") {
		t.Fatalf("PublicKey = %q, want native age1pq1... key", pair.PublicKey)
	}
	if !strings.HasPrefix(pair.PrivateKey, "AGE-SECRET-KEY-PQ-1") {
		t.Fatalf("PrivateKey = %q, want native AGE-SECRET-KEY-PQ-1... key", pair.PrivateKey)
	}

	if err := c.ValidateKeypair(pair.PublicKey, pair.PrivateKey); err != nil {
		t.Fatalf("ValidateKeypair() error = %v", err)
	}

	plaintext := "hello secret world"
	ciphertext, err := c.Encrypt(plaintext, pair.PublicKey)
	if err != nil {
		t.Fatalf("Encrypt() error = %v", err)
	}

	decrypted, err := c.Decrypt(ciphertext, pair.PrivateKey)
	if err != nil {
		t.Fatalf("Decrypt() error = %v", err)
	}

	if decrypted != plaintext {
		t.Fatalf("Decrypt() = %q, want %q", decrypted, plaintext)
	}
}

// TestAgePublicKey verifies PublicKey derives the recipient from a private key
// and rejects invalid keys.
func TestAgePublicKey(t *testing.T) {
	t.Parallel()

	var c age.Cipher
	pair, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
	}
	got, err := c.PublicKey(pair.PrivateKey)
	if err != nil {
		t.Fatalf("PublicKey() error = %v", err)
	}
	if got != pair.PublicKey {
		t.Fatalf("PublicKey() = %q, want %q", got, pair.PublicKey)
	}
	if _, err := c.PublicKey("invalid"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("PublicKey(invalid) error = %v, want ErrInvalidKey", err)
	}
}

// TestAgeRejectsWrongKey verifies Decrypt returns ErrDecrypt when given a
// non-matching private key.
func TestAgeRejectsWrongKey(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	first, err := c.Keypair()
	if err != nil {
		t.Fatalf("first Keypair() error = %v", err)
	}
	second, err := c.Keypair()
	if err != nil {
		t.Fatalf("second Keypair() error = %v", err)
	}

	ciphertext, err := c.Encrypt("secret", first.PublicKey)
	if err != nil {
		t.Fatalf("Encrypt() error = %v", err)
	}

	if _, err := c.Decrypt(ciphertext, second.PrivateKey); err == nil {
		t.Fatal("Decrypt() succeeded with wrong key")
	} else if !errors.Is(err, crypt.ErrDecrypt) {
		t.Fatalf("Decrypt() error = %v, want ErrDecrypt", err)
	}
}

// TestAgeReturnsNativeCiphertext verifies Encrypt returns binary age ciphertext
// rather than ASCII-armored output.
func TestAgeReturnsNativeCiphertext(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	pair, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
	}

	ciphertext, err := c.Encrypt("secret", pair.PublicKey)
	if err != nil {
		t.Fatalf("Encrypt() error = %v", err)
	}

	if bytes.HasPrefix(ciphertext, []byte("-----BEGIN AGE ENCRYPTED FILE-----")) {
		t.Fatalf("Encrypt() produced armored ciphertext: %s", ciphertext)
	}
}

// TestAgeValidateKeypairErrors verifies ValidateKeypair rejects malformed,
// prefixed, and mismatched keys.
func TestAgeValidateKeypairErrors(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	pair, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
	}
	other, err := c.Keypair()
	if err != nil {
		t.Fatalf("other Keypair() error = %v", err)
	}

	tests := []struct {
		name       string
		publicKey  string
		privateKey string
	}{
		{"corrupted public key", "age1pq1corrupted", pair.PrivateKey},
		{"corrupted private key", pair.PublicKey, "AGE-SECRET-KEY-PQ-1X"},
		{
			"envx public key",
			"age-pq1-public-key:00000000:" + pair.PublicKey, pair.PrivateKey,
		},
		{"mismatched keys", pair.PublicKey, other.PrivateKey},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := c.ValidateKeypair(tc.publicKey, tc.privateKey)
			if !errors.Is(err, crypt.ErrInvalidKey) {
				t.Fatalf("expected ErrInvalidKey, got %v", err)
			}
		})
	}
}

// TestAgeEncryptDecryptInvalidKey verifies Encrypt and Decrypt return
// ErrInvalidKey for malformed keys.
func TestAgeEncryptDecryptInvalidKey(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	if _, err := c.Encrypt("plaintext", "invalid-pub"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("Encrypt() error = %v, want ErrInvalidKey", err)
	}
	if _, err := c.Decrypt([]byte("data"), "invalid-priv"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("Decrypt() error = %v, want ErrInvalidKey", err)
	}
}

// TestAgeRejectsClassicX25519Keys verifies classic X25519 age keys are rejected
// by all cipher operations.
func TestAgeRejectsClassicX25519Keys(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	//nolint:staticcheck // SA1019: classic key needed to verify it is rejected
	classic, err := agepkg.GenerateX25519Identity()
	if err != nil {
		t.Fatalf("GenerateX25519Identity() error = %v", err)
	}
	classicPub, classicPriv := classic.Recipient().String(), classic.String()

	hybrid, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
	}

	if err := c.ValidateKeypair(classicPub, classicPriv); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("ValidateKeypair(classic, classic) = %v, want ErrInvalidKey", err)
	}
	if err := c.ValidateKeypair(classicPub, hybrid.PrivateKey); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("ValidateKeypair(classic, hybrid) = %v, want ErrInvalidKey", err)
	}
	if err := c.ValidateKeypair(hybrid.PublicKey, classicPriv); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("ValidateKeypair(hybrid, classic) = %v, want ErrInvalidKey", err)
	}
	if _, err := c.Encrypt("plaintext", classicPub); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("Encrypt(classic) error = %v, want ErrInvalidKey", err)
	}
	if _, err := c.Decrypt([]byte("data"), classicPriv); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("Decrypt(classic) error = %v, want ErrInvalidKey", err)
	}
	if _, err := c.PublicKey(classicPriv); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("PublicKey(classic) error = %v, want ErrInvalidKey", err)
	}
}
