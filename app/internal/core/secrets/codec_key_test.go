package secrets

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/naclbox"
)

// TestKeypairID pins the identifier format: the first 8 hex characters of SHA-256.
func TestKeypairID(t *testing.T) {
	t.Parallel()
	if got := keypairID("abc"); got != "ba7816bf" {
		t.Fatalf("keypairID(abc) = %q, want ba7816bf", got)
	}
}

// TestKeyCodec verifies the envx key format round-trips through each cipher
// and rejects malformed, tampered, and foreign keys.
func TestKeyCodec(t *testing.T) {
	t.Parallel()

	for _, cipher := range []Cipher{age.Cipher{}, naclbox.Cipher{}} {
		alg := cipher.Algorithm()
		t.Run(alg, func(t *testing.T) {
			t.Parallel()

			native, err := cipher.Keypair()
			if err != nil {
				t.Fatalf("Keypair: %v", err)
			}
			other, err := cipher.Keypair()
			if err != nil {
				t.Fatalf("other Keypair: %v", err)
			}
			pair := encodeKeypair(alg, native)
			otherPair := encodeKeypair(alg, other)
			id := keypairID(native.PublicKey)

			want := crypt.Keypair{
				PublicKey:  alg + "-public-key:" + id + ":" + native.PublicKey,
				PrivateKey: alg + "-private-key:" + id + ":" + native.PrivateKey,
			}
			if pair != want {
				t.Fatalf("encodeKeypair = %+v, want %+v", pair, want)
			}

			gotAlg, gotID, gotNative, err := decodePublicKey(pair.PublicKey)
			if err != nil || gotAlg != alg || gotID != id || gotNative != native.PublicKey {
				t.Fatalf("decodePublicKey = (%q, %q, %q, %v)", gotAlg, gotID, gotNative, err)
			}
			gotAlg, gotID, gotNative, err = decodePrivateKey(pair.PrivateKey)
			if err != nil || gotAlg != alg || gotID != id || gotNative != native.PrivateKey {
				t.Fatalf("decodePrivateKey = (%q, %q, %q, %v)", gotAlg, gotID, gotNative, err)
			}
			if err := validateKeypair(cipher, pair); err != nil {
				t.Fatalf("validateKeypair: %v", err)
			}
			// A private key must name the algorithm of the envelope it opens.
			foreign := encodeKeypair("rot13", native)
			if _, err := nativePrivateKey(cipher, foreign.PrivateKey); !errors.Is(
				err, crypt.ErrInvalidKey,
			) {
				t.Fatalf("nativePrivateKey(foreign) = %v, want ErrInvalidKey", err)
			}

			corrupt := encodeKeypair(alg, crypt.Keypair{PublicKey: "corrupt"})
			tests := []struct {
				name, pub, priv string
			}{
				{"missing public prefix", native.PublicKey, pair.PrivateKey},
				{"missing private prefix", pair.PublicKey, native.PrivateKey},
				{"swapped halves", pair.PrivateKey, pair.PublicKey},
				{
					"missing key id",
					strings.Replace(pair.PublicKey, id+":", "", 1), pair.PrivateKey,
				},
				{
					"tampered public key id",
					retag(pair.PublicKey, id, "00000000"), pair.PrivateKey,
				},
				{
					"tampered private key id",
					pair.PublicKey, retag(pair.PrivateKey, id, "00000000"),
				},
				{
					"private key carrying another keypair's id",
					otherPair.PublicKey, retag(pair.PrivateKey, id, keypairID(other.PublicKey)),
				},
				{"mismatched keys", pair.PublicKey, otherPair.PrivateKey},
				{"foreign algorithm", foreign.PublicKey, foreign.PrivateKey},
				{"corrupted native public key", corrupt.PublicKey, pair.PrivateKey},
			}
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					err := validateKeypair(
						cipher, crypt.Keypair{PublicKey: tc.pub, PrivateKey: tc.priv},
					)
					if !errors.Is(err, crypt.ErrInvalidKey) {
						t.Fatalf("validateKeypair = %v, want ErrInvalidKey", err)
					}
				})
			}
		})
	}
}

// TestDecodeKeyHyphenatedAlgorithm verifies algorithm names with hyphens are
// cut on the key-kind marker, not the first hyphen.
func TestDecodeKeyHyphenatedAlgorithm(t *testing.T) {
	t.Parallel()

	alg, id, native, err := decodeKey("a-b-c-public-key:0123abcd:x:y", publicKind)
	if err != nil || alg != "a-b-c" || id != "0123abcd" || native != "x:y" {
		t.Fatalf("decodeKey = (%q, %q, %q, %v)", alg, id, native, err)
	}
	for _, key := range []string{
		"", "-public-key:0123abcd:x", "age-pq1-public-key:0123abcd:",
		"age-pq1-public-key:0123:x", "bad alg-public-key:0123abcd:x",
		"age-pq1-private-key:0123abcd:x",
	} {
		if _, _, _, err := decodeKey(key, publicKind); !errors.Is(err, crypt.ErrInvalidKey) {
			t.Errorf("decodeKey(%q) error = %v, want ErrInvalidKey", key, err)
		}
	}
}

// retag replaces the identifier embedded in an envx key.
func retag(key, id, replacement string) string {
	return strings.Replace(key, ":"+id+":", ":"+replacement+":", 1)
}
