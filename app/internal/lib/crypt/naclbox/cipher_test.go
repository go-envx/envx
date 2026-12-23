package naclbox_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"testing"

	boxpkg "golang.org/x/crypto/nacl/box"

	"github.com/go-envx/envx/v3/app/internal/lib/crypt"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/naclbox"
)

// TestNaClBoxAlgorithm verifies Algorithm returns the NaCl Box identifier.
func TestNaClBoxAlgorithm(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher
	if got := c.Algorithm(); got != naclbox.Algorithm {
		t.Fatalf("Algorithm() = %q, want %q", got, naclbox.Algorithm)
	}
}

// TestNaClBoxEncryptDecryptRoundTrip verifies key generation, validation,
// encryption, and decryption round-trip cleanly.
func TestNaClBoxEncryptDecryptRoundTrip(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher

	pair, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
	}
	keys := map[string]string{"public": pair.PublicKey, "private": pair.PrivateKey}
	for name, key := range keys {
		raw, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(raw) != 32 {
			t.Fatalf("%s key %q, want 32 bytes of standard base64", name, key)
		}
	}

	if err := c.ValidateKeypair(pair.PublicKey, pair.PrivateKey); err != nil {
		t.Fatalf("ValidateKeypair() error = %v", err)
	}

	plaintext := "hello sealed box"
	ciphertext, err := c.Encrypt(plaintext, pair.PublicKey)
	if err != nil {
		t.Fatalf("Encrypt() error = %v", err)
	}

	if bytes.Equal(ciphertext, []byte(plaintext)) {
		t.Fatal("ciphertext equals plaintext")
	}

	decrypted, err := c.Decrypt(ciphertext, pair.PrivateKey)
	if err != nil {
		t.Fatalf("Decrypt() error = %v", err)
	}

	if decrypted != plaintext {
		t.Fatalf("Decrypt() = %q, want %q", decrypted, plaintext)
	}
}

// TestNaClBoxPublicKey verifies PublicKey derives the public key from a private
// key and rejects invalid keys.
func TestNaClBoxPublicKey(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher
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
	if _, err := c.PublicKey("AQID"); !errors.Is(err, crypt.ErrInvalidKey) {
		t.Fatalf("PublicKey(short) error = %v, want ErrInvalidKey", err)
	}
}

// TestNaClBoxDecryptFromPrivateKeyOnly verifies Decrypt needs only the
// private key, deriving the public key itself.
func TestNaClBoxDecryptFromPrivateKeyOnly(t *testing.T) {
	t.Parallel()

	pub, priv, err := boxpkg.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("box.GenerateKey() error = %v", err)
	}
	sealed, err := boxpkg.SealAnonymous(nil, []byte("hello"), pub, rand.Reader)
	if err != nil {
		t.Fatalf("SealAnonymous() error = %v", err)
	}

	privateKey := base64.StdEncoding.EncodeToString(priv[:])
	got, err := naclbox.Cipher{}.Decrypt(sealed, privateKey)
	if err != nil {
		t.Fatalf("Decrypt() error = %v", err)
	}
	if got != "hello" {
		t.Fatalf("Decrypt() = %q, want %q", got, "hello")
	}
}

// TestNaClBoxRejectsWrongKey verifies Decrypt returns ErrDecrypt when given a
// non-matching private key.
func TestNaClBoxRejectsWrongKey(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher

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

// TestNaClBoxValidateKeypairErrors verifies ValidateKeypair rejects malformed,
// short, prefixed, and mismatched keys.
func TestNaClBoxValidateKeypairErrors(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher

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
		{"malformed public key base64", "???", pair.PrivateKey},
		{"short public key", "AQID", pair.PrivateKey},
		{"malformed private key base64", pair.PublicKey, "???"},
		{"short private key", pair.PublicKey, "AQID"},
		{
			"envx public key",
			"nacl-box-public-key:00000000:" + pair.PublicKey, pair.PrivateKey,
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

// TestNaClBoxEncryptDecryptInvalidKey verifies Encrypt and Decrypt return
// ErrInvalidKey for malformed keys.
func TestNaClBoxEncryptDecryptInvalidKey(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher

	if _, err := c.Encrypt("plaintext", "short"); !errors.Is(err, crypt.ErrInvalidKey) {
		t.Fatalf("Encrypt() error = %v, want ErrInvalidKey", err)
	}
	if _, err := c.Decrypt([]byte("data"), "short"); !errors.Is(err, crypt.ErrInvalidKey) {
		t.Fatalf("Decrypt() error = %v, want ErrInvalidKey", err)
	}
}
