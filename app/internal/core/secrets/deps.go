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

// KeySource resolves the private key whose keypair identifier is id, as an
// envelope or public key carries it; group only labels errors. Unavailable
// keys wrap ErrKeyNotAvailable; malformed key material wraps ErrInvalidKey.
type KeySource interface {
	Resolve(group, id string) (PrivateKey, error)
}

// Keys resolves and durably retains private keys. at stamps the written entry.
type Keys interface {
	KeySource
	Location() string
	Retain(group string, pair crypt.Keypair, at time.Time) error
	// Override describes the key source that replaces the local keys file, such
	// as "ENVX_PRIVATE_KEY in the process environment", or "" when none does.
	Override() (string, error)
}

// Cipher is a complete cryptographic engine operating on native keys; envx
// key encoding lives in codec_key.go.
type Cipher interface {
	Algorithm() string
	Keypair() (crypt.Keypair, error)
	PublicKey(privateKey string) (string, error)
	ValidateKeypair(publicKey, privateKey string) error
	Encrypt(plaintext, publicKey string) ([]byte, error)
	Decrypt(ciphertext []byte, privateKey string) (string, error)
}
