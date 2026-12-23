package secrets_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/naclbox"
)

// stubCipher is a minimal Cipher implementation for configuration tests.
type stubCipher struct {
	// algorithm is the identifier returned by Algorithm.
	algorithm string
}

// Algorithm returns the configured algorithm identifier.
func (s stubCipher) Algorithm() string { return s.algorithm }

// Keypair returns an empty keypair.
func (stubCipher) Keypair() (crypt.Keypair, error) { return crypt.Keypair{}, nil }

// PublicKey returns an empty public key.
func (stubCipher) PublicKey(string) (string, error) { return "", nil }

// ValidateKeypair accepts any keypair.
func (stubCipher) ValidateKeypair(string, string) error { return nil }

// Encrypt returns nil ciphertext.
func (stubCipher) Encrypt(string, string) ([]byte, error) { return nil, nil }

// Decrypt returns an empty plaintext.
func (stubCipher) Decrypt([]byte, string) (string, error) { return "", nil }

// TestNewCiphers verifies target selection, algorithm lookup, and public-key
// ownership lookup across all supported ciphers.
func TestNewCiphers(t *testing.T) {
	t.Parallel()

	agePub := "age-pq1-public-key:00000000:age1pq1x"
	naclPub := "nacl-box-public-key:00000000:AAAA"

	for _, target := range []string{age.Algorithm, naclbox.Algorithm} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			reg, err := secrets.NewCiphers(target, age.Cipher{}, naclbox.Cipher{})
			if err != nil {
				t.Fatalf("NewCiphers(%q): %v", target, err)
			}
			if got := reg.Target().Algorithm(); got != target {
				t.Errorf("Target().Algorithm() = %q, want %q", got, target)
			}

			for _, alg := range []string{age.Algorithm, naclbox.Algorithm} {
				got, ok := reg.ForAlgorithm(alg)
				if !ok || got.Algorithm() != alg {
					t.Errorf("ForAlgorithm(%q) = (%v, %v), want %q", alg, got, ok, alg)
				}
			}
			if got, ok := reg.ForAlgorithm("rot13"); ok || got != nil {
				t.Errorf("ForAlgorithm(rot13) = (%v, %v), want (nil, false)", got, ok)
			}

			if got, ok := reg.ForPublicKey(agePub); !ok ||
				got.Algorithm() != age.Algorithm {
				t.Errorf(
					"ForPublicKey(age) = (%v, %v), want %q",
					got, ok, age.Algorithm,
				)
			}
			if got, ok := reg.ForPublicKey(naclPub); !ok ||
				got.Algorithm() != naclbox.Algorithm {
				t.Errorf(
					"ForPublicKey(naclbox) = (%v, %v), want %q",
					got, ok, naclbox.Algorithm,
				)
			}
			if got, ok := reg.ForPublicKey(""); ok || got != nil {
				t.Errorf("ForPublicKey(\"\") = (%v, %v), want (nil, false)", got, ok)
			}
			if got, ok := reg.ForPublicKey("unknown-public-key:abc"); ok || got != nil {
				t.Errorf(
					"ForPublicKey(unknown) = (%v, %v), want (nil, false)", got, ok,
				)
			}
		})
	}
}

// TestNewCiphersRejectsInvalidConfiguration verifies NewCiphers rejects empty,
// nil, malformed, duplicate, or unsupported configurations.
func TestNewCiphersRejectsInvalidConfiguration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		target    string
		supported []secrets.Cipher
	}{
		{
			name:      "no supported ciphers",
			target:    age.Algorithm,
			supported: nil,
		},
		{
			name:      "nil cipher",
			target:    age.Algorithm,
			supported: []secrets.Cipher{age.Cipher{}, nil},
		},
		{
			name:      "empty algorithm",
			target:    age.Algorithm,
			supported: []secrets.Cipher{stubCipher{algorithm: ""}},
		},
		{
			name:      "whitespace algorithm",
			target:    "bad alg",
			supported: []secrets.Cipher{stubCipher{algorithm: "bad alg"}},
		},
		{
			name:      "colon algorithm",
			target:    "bad:alg",
			supported: []secrets.Cipher{stubCipher{algorithm: "bad:alg"}},
		},
		{
			name:      "duplicate algorithm",
			target:    age.Algorithm,
			supported: []secrets.Cipher{age.Cipher{}, age.Cipher{}},
		},
		{
			name:      "unsupported target",
			target:    "rot13",
			supported: []secrets.Cipher{age.Cipher{}, naclbox.Cipher{}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := secrets.NewCiphers(tc.target, tc.supported...); err == nil {
				t.Errorf(
					"NewCiphers(%q, %v) succeeded, want error",
					tc.target, tc.supported,
				)
			}
		})
	}
}

// TestNilCiphers verifies nil *Ciphers receivers behave safely.
func TestNilCiphers(t *testing.T) {
	t.Parallel()

	var reg *secrets.Ciphers
	if got := reg.Target(); got != nil {
		t.Errorf("Target() = %v, want nil", got)
	}
	if got := reg.Algorithms(); got != nil {
		t.Errorf("Algorithms() = %v, want nil", got)
	}
	if got, ok := reg.ForAlgorithm(age.Algorithm); ok || got != nil {
		t.Errorf("ForAlgorithm() = (%v, %v), want (nil, false)", got, ok)
	}
	got, ok := reg.ForPublicKey("age-pq1-public-key:00000000:age1pq1x")
	if ok || got != nil {
		t.Errorf("ForPublicKey() = (%v, %v), want (nil, false)", got, ok)
	}
}

// TestCiphersAlgorithms verifies registration order and defensive copying.
func TestCiphersAlgorithms(t *testing.T) {
	t.Parallel()

	reg, err := secrets.NewCiphers(
		age.Algorithm, age.Cipher{}, naclbox.Cipher{},
	)
	if err != nil {
		t.Fatalf("NewCiphers: %v", err)
	}
	want := []string{age.Algorithm, naclbox.Algorithm}
	got := reg.Algorithms()
	if !slices.Equal(got, want) {
		t.Fatalf("Algorithms() = %v, want %v", got, want)
	}

	got[0] = "mutated"
	if after := reg.Algorithms(); !slices.Equal(after, want) {
		t.Errorf("Algorithms() after mutation = %v, want %v", after, want)
	}

	reversed, err := secrets.NewCiphers(
		age.Algorithm, naclbox.Cipher{}, age.Cipher{},
	)
	if err != nil {
		t.Fatalf("NewCiphers reversed: %v", err)
	}
	wantReversed := []string{naclbox.Algorithm, age.Algorithm}
	if gotRev := reversed.Algorithms(); !slices.Equal(gotRev, wantReversed) {
		t.Errorf("Algorithms() reversed = %v, want %v", gotRev, wantReversed)
	}
}

// TestNewCiphersUnsupportedErrorListsSupported verifies an unsupported target
// error names the requested algorithm and lists the supported ones.
func TestNewCiphersUnsupportedErrorListsSupported(t *testing.T) {
	t.Parallel()

	_, err := secrets.NewCiphers("rot13", age.Cipher{}, naclbox.Cipher{})
	if err == nil {
		t.Fatal("NewCiphers(rot13) succeeded, want error")
	}
	for _, want := range []string{
		`unsupported cipher algorithm: "rot13"`,
		"(supported: age-pq1, nacl-box)",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want substring %q", err.Error(), want)
		}
	}
}
