package secrets

import (
	"time"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
)

// Reader reads one group snapshot.
type Reader interface {
	Read(group string) (Snapshot, error)
}

// Store persists groups with revision-checked commits.
type Store interface {
	Reader
	Location() string
	List() ([]Snapshot, error)
	// Commit atomically replaces one group when expected is still current and
	// returns ErrConflict otherwise.
	Commit(expected Snapshot, replacement Group) error
}

// KeySource resolves a group's active private key (the file keyring ignores
// publicKey and returns the highest-priority or last-defined entry for group).
// Unavailable keys wrap ErrKeyNotAvailable; malformed key material wraps
// ErrInvalidKey.
type KeySource interface {
	Resolve(group, publicKey string) (PrivateKey, error)
}

// Keys resolves and durably retains private keys. at stamps the written entry;
// a rotation passes one at to both Retain and Restore so a restored entry
// carries the exact timestamp of the key it replaces.
type Keys interface {
	KeySource
	Location() string
	Retain(group string, pair crypt.Keypair, at time.Time) error
	Restore(group string, pair crypt.Keypair, at time.Time) error
}

// Decrypter decrypts native ciphertext for one algorithm.
type Decrypter interface {
	Algorithm() string
	Decrypt(ciphertext []byte, privateKey string) (string, error)
}

// Cipher is a complete cryptographic engine.
type Cipher interface {
	Decrypter
	OwnsPublicKey(publicKey string) bool
	Keypair() (crypt.Keypair, error)
	NativeKeypair() (crypt.Keypair, error)
	ValidateKeypair(publicKey, privateKey string) error
	Encrypt(plaintext, publicKey string) ([]byte, error)
}
