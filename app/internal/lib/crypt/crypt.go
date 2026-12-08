package crypt

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrInvalidKey indicates malformed public or private key material.
	ErrInvalidKey = errors.New("invalid key material")

	// ErrDecrypt indicates ciphertext that could not be decrypted with the given
	// key, whether because the key does not match or the payload is corrupt.
	ErrDecrypt = errors.New("cannot decrypt ciphertext")
)

// keyIDLen is the number of hex characters in a key identifier.
const keyIDLen = 8

// Keypair represents an opaque public/private key pair produced by a cipher.
// PrivateKey is transient material and must not appear in status or mutation results.
type Keypair struct {
	// PublicKey is the key used to encrypt values.
	PublicKey string
	// PrivateKey is the key used to decrypt values.
	PrivateKey string
}

// KeyID returns the identifier shared by both halves of a keypair: the first 8
// hex characters of the SHA-256 of the native public key.
func KeyID(nativePublicKey string) string {
	sum := sha256.Sum256([]byte(nativePublicKey))
	return hex.EncodeToString(sum[:keyIDLen/2])
}

// WithKeyID formats an envx key as "<prefix><id>:<native key>".
func WithKeyID(prefix, id, nativeKey string) string {
	return prefix + id + ":" + nativeKey
}

// CutKeyID splits an envx key of the form "<prefix><id>:<native key>" and
// reports whether it has that shape.
func CutKeyID(key, prefix string) (id, nativeKey string, ok bool) {
	rest, found := strings.CutPrefix(key, prefix)
	if !found {
		return "", "", false
	}
	id, nativeKey, found = strings.Cut(rest, ":")
	return id, nativeKey, found && len(id) == keyIDLen
}

// CheckKeyID returns ErrInvalidKey unless id identifies nativePublicKey.
func CheckKeyID(id, nativePublicKey string) error {
	if want := KeyID(nativePublicKey); id != want {
		return fmt.Errorf(
			"%w: key identifier %q does not match its key material (want %q)",
			ErrInvalidKey, id, want,
		)
	}
	return nil
}
