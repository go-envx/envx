package naclbox_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"

	boxpkg "golang.org/x/crypto/nacl/box"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/naclbox"
)

func TestNaClBoxAlgorithm(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher
	if got := c.Algorithm(); got != naclbox.Algorithm {
		t.Fatalf("Algorithm() = %q, want %q", got, naclbox.Algorithm)
	}
}

func TestNaClBoxOwnsPublicKey(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher
	pair, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
	}

	tests := []struct {
		name      string
		publicKey string
		want      bool
	}{
		{name: "generated", publicKey: pair.PublicKey, want: true},
		{name: "prefixed", publicKey: "nacl-box-public-key:example", want: true},
		{name: "empty", publicKey: "", want: false},
		{name: "age-pq1", publicKey: "age-pq1-public-key:age1pq1example", want: false},
		{name: "private key", publicKey: pair.PrivateKey, want: false},
		{name: "invalid", publicKey: "invalid", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := c.OwnsPublicKey(tc.publicKey); got != tc.want {
				t.Errorf("OwnsPublicKey(%q) = %v, want %v", tc.publicKey, got, tc.want)
			}
		})
	}
}

func TestNaClBoxEncryptDecryptRoundTrip(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher

	pair, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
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

func TestNaClBoxNativeKeypairRoundTrip(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher

	pair, err := c.NativeKeypair()
	if err != nil {
		t.Fatalf("NativeKeypair() error = %v", err)
	}
	if strings.HasPrefix(pair.PublicKey, "nacl-box-public-key:") {
		t.Fatalf("PublicKey = %q, want native key without prefix", pair.PublicKey)
	}
	if strings.HasPrefix(pair.PrivateKey, "nacl-box-private-key:") {
		t.Fatalf("PrivateKey = %q, want native key without prefix", pair.PrivateKey)
	}
	if !strings.HasSuffix(pair.PublicKey, "=") ||
		!strings.HasSuffix(pair.PrivateKey, "=") {
		t.Fatalf(
			"keys (%q, %q) want standard padded base64",
			pair.PublicKey, pair.PrivateKey,
		)
	}

	pubBytes, err := base64.StdEncoding.DecodeString(pair.PublicKey)
	if err != nil {
		t.Fatalf("DecodeString(PublicKey) error = %v", err)
	}
	if len(pubBytes) != 32 {
		t.Fatalf("len(pubBytes) = %d, want 32", len(pubBytes))
	}

	privBytes, err := base64.StdEncoding.DecodeString(pair.PrivateKey)
	if err != nil {
		t.Fatalf("DecodeString(PrivateKey) error = %v", err)
	}
	if len(privBytes) != 32 {
		t.Fatalf("len(privBytes) = %d, want 32", len(privBytes))
	}

	var recipientPub, recipientPriv [32]byte
	copy(recipientPub[:], pubBytes)
	copy(recipientPriv[:], privBytes)

	senderPub, senderPriv, err := boxpkg.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("box.GenerateKey() error = %v", err)
	}

	var nonce [24]byte
	if _, err := io.ReadFull(rand.Reader, nonce[:]); err != nil {
		t.Fatalf("io.ReadFull(nonce) error = %v", err)
	}

	plaintext := "hello native box"
	sealed := boxpkg.Seal(
		nil, []byte(plaintext), &nonce, &recipientPub, senderPriv,
	)
	opened, ok := boxpkg.Open(nil, sealed, &nonce, senderPub, &recipientPriv)
	if !ok {
		t.Fatal("box.Open() returned false")
	}
	if string(opened) != plaintext {
		t.Fatalf("box.Open() = %q, want %q", string(opened), plaintext)
	}
}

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
		{
			name:       "missing public prefix",
			publicKey:  "invalid-pub",
			privateKey: pair.PrivateKey,
		},
		{
			name:       "malformed public key base64",
			publicKey:  "nacl-box-public-key:???",
			privateKey: pair.PrivateKey,
		},
		{
			name:       "short public key",
			publicKey:  "nacl-box-public-key:AQID",
			privateKey: pair.PrivateKey,
		},
		{
			name:       "missing private prefix",
			publicKey:  pair.PublicKey,
			privateKey: "invalid-priv",
		},
		{
			name:       "malformed private key base64",
			publicKey:  pair.PublicKey,
			privateKey: "nacl-box-private-key:???",
		},
		{
			name:       "short private key",
			publicKey:  pair.PublicKey,
			privateKey: "nacl-box-private-key:AQID",
		},
		{
			name:       "mismatched keys",
			publicKey:  pair.PublicKey,
			privateKey: other.PrivateKey,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := c.ValidateKeypair(tc.publicKey, tc.privateKey)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !errors.Is(err, crypt.ErrInvalidKey) {
				t.Fatalf("expected ErrInvalidKey, got %v", err)
			}
		})
	}
}

func TestNaClBoxEncryptInvalidKey(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher

	if _, err := c.Encrypt("plaintext", "invalid-pub"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}

	if _, err := c.Encrypt("plaintext", "nacl-box-public-key:short"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}
}

func TestNaClBoxDecryptInvalidKey(t *testing.T) {
	t.Parallel()

	var c naclbox.Cipher

	if _, err := c.Decrypt([]byte("data"), "invalid-priv"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}

	if _, err := c.Decrypt([]byte("data"), "nacl-box-private-key:short"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}
}
