// Package naclbox implements NaCl sealed-box encryption using Curve25519.
package naclbox

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"golang.org/x/crypto/curve25519"
	boxpkg "golang.org/x/crypto/nacl/box"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
)

// Algorithm identifies the NaCl Box encryption algorithm.
const Algorithm = "nacl-box"

const keySize = 32

// Cipher implements cryptographic operations with anonymous NaCl sealed boxes.
// Native keys are 32-byte Curve25519 keys in standard padded base64. The zero
// value is usable.
type Cipher struct{}

// Algorithm identifies the envelope algorithm produced by the NaCl Box cipher.
func (Cipher) Algorithm() string {
	return Algorithm
}

// Keypair creates a Curve25519 keypair and returns the 32-byte public and
// 32-byte private keys in standard padded base64.
func (Cipher) Keypair() (crypt.Keypair, error) {
	pub, priv, err := boxpkg.GenerateKey(rand.Reader)
	if err != nil {
		return crypt.Keypair{}, fmt.Errorf("generate NaCl Box keypair: %w", err)
	}

	return crypt.Keypair{
		PublicKey:  base64.StdEncoding.EncodeToString(pub[:]),
		PrivateKey: base64.StdEncoding.EncodeToString(priv[:]),
	}, nil
}

// PublicKey derives the native public key from a native private key.
func (Cipher) PublicKey(privateKey string) (string, error) {
	_, pub, err := decodePrivateKey(privateKey)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(pub[:]), nil
}

// ValidateKeypair checks that both NaCl Box keys are valid and correspond.
func (Cipher) ValidateKeypair(publicKey, privateKey string) error {
	pub, err := decodeKey(publicKey, "public")
	if err != nil {
		return err
	}
	_, derived, err := decodePrivateKey(privateKey)
	if err != nil {
		return err
	}
	if !bytes.Equal(pub[:], derived[:]) {
		return fmt.Errorf(
			"%w: NaCl Box public and private keys do not match",
			crypt.ErrInvalidKey,
		)
	}
	return nil
}

// Encrypt encrypts plaintext for a NaCl Box recipient and returns native sealed
// box bytes.
func (Cipher) Encrypt(plaintext, publicKey string) ([]byte, error) {
	recipient, err := decodeKey(publicKey, "public")
	if err != nil {
		return nil, err
	}

	ciphertext, err := boxpkg.SealAnonymous(
		nil, []byte(plaintext), recipient, rand.Reader,
	)
	if err != nil {
		return nil, fmt.Errorf("encrypt with NaCl Box: %w", err)
	}
	return ciphertext, nil
}

// Decrypt decrypts native NaCl sealed-box bytes with a native private key.
func (Cipher) Decrypt(ciphertext []byte, privateKey string) (string, error) {
	priv, pub, err := decodePrivateKey(privateKey)
	if err != nil {
		return "", err
	}

	plaintext, ok := boxpkg.OpenAnonymous(nil, ciphertext, pub, priv)
	if !ok {
		return "", fmt.Errorf(
			"%w: NaCl Box authentication failed", crypt.ErrDecrypt,
		)
	}
	return string(plaintext), nil
}

// decodePrivateKey decodes a native private key and derives its public key.
func decodePrivateKey(privateKey string) (priv, pub *[keySize]byte, err error) {
	priv, err = decodeKey(privateKey, "private")
	if err != nil {
		return nil, nil, err
	}
	derived, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		return nil, nil, fmt.Errorf(
			"%w: derive NaCl Box public key: %w", crypt.ErrInvalidKey, err,
		)
	}
	pub = new([keySize]byte)
	copy(pub[:], derived)
	return priv, pub, nil
}

// decodeKey decodes a native standard-base64 key of exactly keySize bytes.
func decodeKey(key, kind string) (*[keySize]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != keySize {
		return nil, fmt.Errorf(
			"%w: malformed NaCl Box %s key", crypt.ErrInvalidKey, kind,
		)
	}
	out := new([keySize]byte)
	copy(out[:], raw)
	return out, nil
}
