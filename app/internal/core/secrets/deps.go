package secrets

import (
	"time"

	"github.com/go-envx/envx/v3/app/internal/lib/crypt"
)

// Reader reads one group snapshot.
type Reader interface {
	// Read returns the current snapshot for group.
	Read(group string) (Snapshot, error)
}

// Store persists groups with revision-checked commits.
type Store interface {
	Reader
	// Location returns the store's backing path or identifier.
	Location() string
	// List returns snapshots for all stored groups.
	List() ([]Snapshot, error)
	// Commit atomically replaces one group when expected is still current and
	// returns ErrConflict otherwise.
	Commit(expected Snapshot, replacement Group) error
}

// KeySource resolves the private key whose keypair identifier is id, as an
// envelope or public key carries it; group only labels errors. Unavailable
// keys wrap ErrKeyNotAvailable; malformed key material wraps ErrInvalidKey.
type KeySource interface {
	// Resolve returns the private key matching id for group.
	Resolve(group, id string) (PrivateKey, error)
}

// Keys resolves and durably retains private keys.
type Keys interface {
	KeySource
	// Location returns the keyring's backing path or identifier.
	Location() string
	// Retain durably stores pair for group, stamped with at.
	Retain(group string, pair crypt.Keypair, at time.Time) error
	// Override describes the key source that replaces the local keys file, such
	// as "ENVX_PRIVATE_KEY in the process environment", or "" when none does.
	Override() (string, error)
}

// Cipher is a complete cryptographic engine operating on native keys; envx
// key encoding lives in codec_key.go.
type Cipher interface {
	// Algorithm returns the cipher's canonical algorithm identifier.
	Algorithm() string
	// Keypair generates a new native public and private keypair.
	Keypair() (crypt.Keypair, error)
	// PublicKey derives the native public key from privateKey.
	PublicKey(privateKey string) (string, error)
	// ValidateKeypair verifies that publicKey and privateKey form a valid pair.
	ValidateKeypair(publicKey, privateKey string) error
	// Encrypt seals plaintext for publicKey and returns native ciphertext.
	Encrypt(plaintext, publicKey string) ([]byte, error)
	// Decrypt opens ciphertext with privateKey and returns the plaintext.
	Decrypt(ciphertext []byte, privateKey string) (string, error)
}
