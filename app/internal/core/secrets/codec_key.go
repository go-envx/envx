package secrets

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
)

// keypairIDLength is the number of hex characters in a keypair identifier.
const keypairIDLength = 8

// Key kinds marking each half of an envx key.
const (
	publicKind  = "public"
	privateKind = "private"
)

// keypairID returns the identifier shared by both halves of a keypair: the
// first 8 hex characters of the SHA-256 of the native public key.
func keypairID(nativePublicKey string) string {
	sum := sha256.Sum256([]byte(nativePublicKey))
	return hex.EncodeToString(sum[:keypairIDLength/2])
}

// encodeKeypair renders native keys as
// "{algorithm}-{public|private}-key:{id}:{native}".
func encodeKeypair(algorithm string, native crypt.Keypair) crypt.Keypair {
	id := keypairID(native.PublicKey)
	return crypt.Keypair{
		PublicKey:  algorithm + "-" + publicKind + "-key:" + id + ":" + native.PublicKey,
		PrivateKey: algorithm + "-" + privateKind + "-key:" + id + ":" + native.PrivateKey,
	}
}

// PrivateKeyID returns the keypair identifier an envx private key carries,
// without checking it against the key material.
func PrivateKeyID(key string) (string, error) {
	_, id, _, err := decodePrivateKey(key)
	return id, err
}

// publicKeyID returns the keypair identifier of an envx public key, or an
// empty string when the key is malformed.
func publicKeyID(publicKey string) string {
	_, id, _, err := decodeKey(publicKey, publicKind)
	if err != nil {
		return ""
	}
	return id
}

// decodePublicKey splits an envx public key and checks its identifier.
func decodePublicKey(key string) (algorithm, id, native string, err error) {
	algorithm, id, native, err = decodeKey(key, publicKind)
	if err != nil {
		return "", "", "", err
	}
	if err := checkKeypairID(id, native); err != nil {
		return "", "", "", err
	}
	return algorithm, id, native, nil
}

// decodePrivateKey splits an envx private key. Its identifier can only be
// checked by the owning cipher; see nativePrivateKey.
func decodePrivateKey(key string) (algorithm, id, native string, err error) {
	return decodeKey(key, privateKind)
}

// decodeKey splits "{algorithm}-{kind}-key:{id}:{native}". It cuts on the
// kind marker because algorithm names may contain hyphens.
func decodeKey(key, kind string) (algorithm, id, native string, err error) {
	invalid := fmt.Errorf(
		"%w: not an envx %s key (want {algorithm}-%s-key:{id}:{key})",
		crypt.ErrInvalidKey, kind, kind,
	)
	algorithm, rest, found := strings.Cut(key, "-"+kind+"-key:")
	if !found || validateAlgorithm(algorithm) != nil {
		return "", "", "", invalid
	}
	id, native, found = strings.Cut(rest, ":")
	if !found || len(id) != keypairIDLength || native == "" {
		return "", "", "", invalid
	}
	return algorithm, id, native, nil
}

// checkKeypairID returns ErrInvalidKey unless id identifies nativePublicKey.
func checkKeypairID(id, nativePublicKey string) error {
	if want := keypairID(nativePublicKey); id != want {
		return fmt.Errorf(
			"%w: keypair identifier %q does not match its key material (want %q)",
			crypt.ErrInvalidKey, id, want,
		)
	}
	return nil
}

// checkKeyAlgorithm returns ErrInvalidKey unless a key's algorithm is cipher's.
func checkKeyAlgorithm(cipher Cipher, algorithm, kind string) error {
	if algorithm != cipher.Algorithm() {
		return fmt.Errorf(
			"%w: %s %s key cannot be used with %s",
			crypt.ErrInvalidKey, algorithm, kind, cipher.Algorithm(),
		)
	}
	return nil
}

// nativePublicKey decodes an envx public key for cipher.
func nativePublicKey(cipher Cipher, key string) (string, error) {
	algorithm, _, native, err := decodePublicKey(key)
	if err != nil {
		return "", err
	}
	if err := checkKeyAlgorithm(cipher, algorithm, publicKind); err != nil {
		return "", err
	}
	return native, nil
}

// nativePrivateKey decodes an envx private key for cipher and checks its
// identifier against the public key the cipher derives from it.
func nativePrivateKey(cipher Cipher, key string) (string, error) {
	algorithm, id, native, err := decodePrivateKey(key)
	if err != nil {
		return "", err
	}
	if err := checkKeyAlgorithm(cipher, algorithm, privateKind); err != nil {
		return "", err
	}
	public, err := cipher.PublicKey(native)
	if err != nil {
		return "", err
	}
	if err := checkKeypairID(id, public); err != nil {
		return "", err
	}
	return native, nil
}

// validateKeypair checks that envx keys are well formed for cipher and that
// their native keys form one keypair.
func validateKeypair(cipher Cipher, pair crypt.Keypair) error {
	public, err := nativePublicKey(cipher, pair.PublicKey)
	if err != nil {
		return err
	}
	private, err := nativePrivateKey(cipher, pair.PrivateKey)
	if err != nil {
		return err
	}
	return cipher.ValidateKeypair(public, private)
}
