package age_test

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"

	agepkg "filippo.io/age"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/age"
)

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

func TestAgeOwnsPublicKey(t *testing.T) {
	t.Parallel()

	var c age.Cipher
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
		{name: "prefixed", publicKey: "age-pq1-public-key:age1pq1example", want: true},
		{name: "empty", publicKey: "", want: false},
		{name: "naclbox", publicKey: "nacl-box-public-key:abc", want: false},
		{name: "legacy age", publicKey: "age-public-key:age1example", want: false},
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

func TestAgeEncryptDecryptRoundTrip(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	pair, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
	}
	pub := regexp.MustCompile(`^age-pq1-public-key:([0-9a-f]{8}):(age1pq1\S+)$`).
		FindStringSubmatch(pair.PublicKey)
	if pub == nil {
		t.Fatalf("PublicKey = %q, want age-pq1-public-key:<id>:age1pq1...", pair.PublicKey)
	}
	if want := crypt.KeyID(pub[2]); pub[1] != want {
		t.Fatalf("public key id = %q, want %q", pub[1], want)
	}
	if !strings.HasPrefix(
		pair.PrivateKey, "age-pq1-private-key:"+pub[1]+":AGE-SECRET-KEY-PQ-1",
	) {
		t.Fatalf(
			"PrivateKey = %q, want age-pq1-private-key:%s:AGE-SECRET-KEY-PQ-1...",
			pair.PrivateKey, pub[1],
		)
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

func TestAgeNativeKeypairRoundTrip(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	pair, err := c.NativeKeypair()
	if err != nil {
		t.Fatalf("NativeKeypair() error = %v", err)
	}
	if !strings.HasPrefix(pair.PublicKey, "age1pq1") ||
		strings.HasPrefix(pair.PublicKey, "age-pq1-public-key:") {
		t.Fatalf("PublicKey = %q, want native age1pq1... key", pair.PublicKey)
	}
	if !strings.HasPrefix(pair.PrivateKey, "AGE-SECRET-KEY-PQ-1") ||
		strings.HasPrefix(pair.PrivateKey, "age-pq1-private-key:") {
		t.Fatalf(
			"PrivateKey = %q, want native AGE-SECRET-KEY-PQ-1... key",
			pair.PrivateKey,
		)
	}

	recipient, err := agepkg.ParseHybridRecipient(pair.PublicKey)
	if err != nil {
		t.Fatalf("ParseHybridRecipient() error = %v", err)
	}
	identity, err := agepkg.ParseHybridIdentity(pair.PrivateKey)
	if err != nil {
		t.Fatalf("ParseHybridIdentity() error = %v", err)
	}

	plaintext := "hello native age world"
	var buf bytes.Buffer
	w, err := agepkg.Encrypt(&buf, recipient)
	if err != nil {
		t.Fatalf("age.Encrypt() error = %v", err)
	}
	if _, err := io.WriteString(w, plaintext); err != nil {
		t.Fatalf("WriteString() error = %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	r, err := agepkg.Decrypt(&buf, identity)
	if err != nil {
		t.Fatalf("age.Decrypt() error = %v", err)
	}
	decrypted, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if string(decrypted) != plaintext {
		t.Fatalf("Decrypt() = %q, want %q", string(decrypted), plaintext)
	}
}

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
		{
			name:       "missing public prefix",
			publicKey:  "invalid-pub",
			privateKey: pair.PrivateKey,
		},
		{
			name:       "corrupted public key",
			publicKey:  "age-pq1-public-key:corrupted",
			privateKey: pair.PrivateKey,
		},
		{
			name:       "missing private prefix",
			publicKey:  pair.PublicKey,
			privateKey: "invalid-priv",
		},
		{
			name:       "corrupted private key",
			publicKey:  pair.PublicKey,
			privateKey: "age-pq1-private-key:corrupted",
		},
		{
			name:       "mismatched keys",
			publicKey:  pair.PublicKey,
			privateKey: other.PrivateKey,
		},
		{
			name:       "missing key id",
			publicKey:  strings.Replace(pair.PublicKey, ":", "", 1),
			privateKey: pair.PrivateKey,
		},
		{
			name:       "tampered public key id",
			publicKey:  retag(pair.PublicKey, "00000000"),
			privateKey: pair.PrivateKey,
		},
		{
			name:       "tampered private key id",
			publicKey:  pair.PublicKey,
			privateKey: retag(pair.PrivateKey, "00000000"),
		},
		{
			name:       "private key carrying another keypair's id",
			publicKey:  other.PublicKey,
			privateKey: retag(pair.PrivateKey, keyID(other.PublicKey)),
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

func TestAgeEncryptInvalidKey(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	if _, err := c.Encrypt("plaintext", "invalid-pub"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}

	if _, err := c.Encrypt("plaintext", "age-pq1-public-key:corrupt"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}
}

func TestAgeDecryptInvalidKey(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	if _, err := c.Decrypt([]byte("data"), "invalid-priv"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}

	if _, err := c.Decrypt([]byte("data"), "age-pq1-private-key:corrupt"); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}
}

func TestAgeRejectsClassicX25519Keys(t *testing.T) {
	t.Parallel()

	var c age.Cipher

	classic, err := agepkg.GenerateX25519Identity()
	if err != nil {
		t.Fatalf("GenerateX25519Identity() error = %v", err)
	}
	classicID := crypt.KeyID(classic.Recipient().String())
	classicPub := crypt.WithKeyID(
		"age-pq1-public-key:", classicID, classic.Recipient().String(),
	)
	classicPriv := crypt.WithKeyID("age-pq1-private-key:", classicID, classic.String())

	hybrid, err := c.Keypair()
	if err != nil {
		t.Fatalf("Keypair() error = %v", err)
	}

	if err := c.ValidateKeypair(classicPub, classicPriv); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("ValidateKeypair(classic, classic) error = %v, want ErrInvalidKey", err)
	}
	if err := c.ValidateKeypair(classicPub, hybrid.PrivateKey); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("ValidateKeypair(classic, hybrid) error = %v, want ErrInvalidKey", err)
	}
	if err := c.ValidateKeypair(hybrid.PublicKey, classicPriv); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("ValidateKeypair(hybrid, classic) error = %v, want ErrInvalidKey", err)
	}
	if _, err := c.Encrypt("plaintext", classicPub); !errors.Is(err, crypt.ErrInvalidKey) {
		t.Fatalf("Encrypt(classic) error = %v, want ErrInvalidKey", err)
	}
	if _, err := c.Decrypt([]byte("data"), classicPriv); !errors.Is(
		err, crypt.ErrInvalidKey,
	) {
		t.Fatalf("Decrypt(classic) error = %v, want ErrInvalidKey", err)
	}
}

// keyID returns the identifier embedded in an envx key.
func keyID(key string) string {
	_, rest, _ := strings.Cut(key, ":")
	id, _, _ := strings.Cut(rest, ":")
	return id
}

// retag replaces the identifier embedded in an envx key.
func retag(key, id string) string {
	return strings.Replace(key, ":"+keyID(key)+":", ":"+id+":", 1)
}
