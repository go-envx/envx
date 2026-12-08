// Package age implements age encryption with hybrid post-quantum
// (ML-KEM-768 + X25519) identities.
package age

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	agepkg "filippo.io/age"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
)

// Algorithm identifies the age-pq1 encryption algorithm.
const Algorithm = "age-pq1"

const (
	publicKeyPrefix  = "age-pq1-public-key:"
	privateKeyPrefix = "age-pq1-private-key:"
)

// Cipher implements cryptographic operations with age hybrid post-quantum
// (ML-KEM-768 + X25519) identities and native age ciphertext bytes. The zero
// value is usable.
type Cipher struct{}

// Algorithm identifies the envelope algorithm produced by the age cipher.
func (Cipher) Algorithm() string {
	return Algorithm
}

// OwnsPublicKey reports whether publicKey carries the age-pq1 public-key prefix.
func (Cipher) OwnsPublicKey(publicKey string) bool {
	return strings.HasPrefix(publicKey, publicKeyPrefix)
}

// NativeKeypair creates an age hybrid post-quantum (ML-KEM-768 + X25519)
// identity and returns its native age key forms without envx prefixes.
func (Cipher) NativeKeypair() (crypt.Keypair, error) {
	identity, err := agepkg.GenerateHybridIdentity()
	if err != nil {
		return crypt.Keypair{}, fmt.Errorf("generate age-pq1 keypair: %w", err)
	}

	return crypt.Keypair{
		PublicKey:  identity.Recipient().String(),
		PrivateKey: identity.String(),
	}, nil
}

// Keypair creates an age hybrid post-quantum (ML-KEM-768 + X25519) identity
// and returns its textual key forms, each carrying the keypair's identifier.
func (c Cipher) Keypair() (crypt.Keypair, error) {
	native, err := c.NativeKeypair()
	if err != nil {
		return crypt.Keypair{}, err
	}

	id := crypt.KeyID(native.PublicKey)
	return crypt.Keypair{
		PublicKey:  crypt.WithKeyID(publicKeyPrefix, id, native.PublicKey),
		PrivateKey: crypt.WithKeyID(privateKeyPrefix, id, native.PrivateKey),
	}, nil
}

// ValidateKeypair checks that both age keys are valid and represent one identity.
func (Cipher) ValidateKeypair(publicKey, privateKey string) error {
	recipient, err := parseRecipient(publicKey)
	if err != nil {
		return err
	}
	identity, err := parseIdentity(privateKey)
	if err != nil {
		return err
	}
	if recipient.String() != identity.Recipient().String() {
		return fmt.Errorf(
			"%w: age-pq1 public and private keys do not match", crypt.ErrInvalidKey,
		)
	}
	return nil
}

// Encrypt encrypts plaintext for an age hybrid post-quantum (ML-KEM-768 + X25519)
// recipient and returns native age ciphertext bytes.
func (Cipher) Encrypt(plaintext, publicKey string) ([]byte, error) {
	recipient, err := parseRecipient(publicKey)
	if err != nil {
		return nil, err
	}

	var ciphertext bytes.Buffer
	encryptedWriter, err := agepkg.Encrypt(&ciphertext, recipient)
	if err != nil {
		return nil, fmt.Errorf("create age ciphertext: %w", err)
	}

	if _, err := io.WriteString(encryptedWriter, plaintext); err != nil {
		_ = encryptedWriter.Close()
		return nil, fmt.Errorf("write age ciphertext: %w", err)
	}
	if err := encryptedWriter.Close(); err != nil {
		return nil, fmt.Errorf("close age ciphertext: %w", err)
	}

	return append([]byte(nil), ciphertext.Bytes()...), nil
}

// Decrypt decrypts native age ciphertext bytes with an age hybrid post-quantum
// (ML-KEM-768 + X25519) identity.
func (Cipher) Decrypt(ciphertext []byte, privateKey string) (string, error) {
	identity, err := parseIdentity(privateKey)
	if err != nil {
		return "", err
	}

	decryptedReader, err := agepkg.Decrypt(bytes.NewReader(ciphertext), identity)
	if err != nil {
		return "", fmt.Errorf("%w: %w", crypt.ErrDecrypt, err)
	}

	plaintext, err := io.ReadAll(decryptedReader)
	if err != nil {
		return "", fmt.Errorf("%w: read age plaintext: %w", crypt.ErrDecrypt, err)
	}
	return string(plaintext), nil
}

// parseRecipient parses an envx age-pq1 public key and checks its identifier.
func parseRecipient(publicKey string) (*agepkg.HybridRecipient, error) {
	id, native, ok := crypt.CutKeyID(publicKey, publicKeyPrefix)
	if !ok {
		return nil, fmt.Errorf("%w: not an age-pq1 public key", crypt.ErrInvalidKey)
	}
	recipient, err := agepkg.ParseHybridRecipient(native)
	if err != nil {
		return nil, fmt.Errorf("%w: parse age-pq1 public key: %w", crypt.ErrInvalidKey, err)
	}
	if err := crypt.CheckKeyID(id, recipient.String()); err != nil {
		return nil, err
	}
	return recipient, nil
}

// parseIdentity parses an envx age-pq1 private key and checks its identifier.
func parseIdentity(privateKey string) (*agepkg.HybridIdentity, error) {
	id, native, ok := crypt.CutKeyID(privateKey, privateKeyPrefix)
	if !ok {
		return nil, fmt.Errorf("%w: not an age-pq1 private key", crypt.ErrInvalidKey)
	}
	identity, err := agepkg.ParseHybridIdentity(native)
	if err != nil {
		return nil, fmt.Errorf("%w: parse age-pq1 private key: %w", crypt.ErrInvalidKey, err)
	}
	if err := crypt.CheckKeyID(id, identity.Recipient().String()); err != nil {
		return nil, err
	}
	return identity, nil
}
