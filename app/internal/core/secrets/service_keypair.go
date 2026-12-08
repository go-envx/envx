package secrets

import (
	"errors"
	"fmt"
	"time"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
)

// Private-key availability reported by KeypairMetadata.
const (
	PrivateKeyNotAvailable = "not_available"
	PrivateKeyValid        = "valid"
	PrivateKeyInvalid      = "invalid"
)

// KeypairMetadata reports public-key state without private-key material.
type KeypairMetadata struct {
	// Group is the lowercase group name.
	Group string
	// PublicKey is the group's stored public key.
	PublicKey string
	// PrivateKeyStatus is PrivateKeyValid, PrivateKeyInvalid, or
	// PrivateKeyNotAvailable.
	PrivateKeyStatus string
}

// GenerateKeypairResult reports a newly generated keypair.
type GenerateKeypairResult struct {
	// Keypair describes the newly committed public key.
	Keypair KeypairMetadata
	// PublicKeyLocation identifies the store holding the public key.
	PublicKeyLocation string
	// PrivateKeyLocation identifies where the private key was retained.
	PrivateKeyLocation string
	// Warnings report non-fatal conditions, such as a key source hiding the new
	// private key.
	Warnings []string
}

// GenerateKeypair creates a group identity using algorithm (or the workspace
// target cipher when empty), retaining the private key before committing the
// matching public key.
func (s *Service) GenerateKeypair(
	group, algorithm string,
) (GenerateKeypairResult, error) {
	at := time.Now()
	group, err := NormalizeGroup(group)
	if err != nil {
		return GenerateKeypairResult{}, err
	}
	override, err := s.keys.Override()
	if err != nil {
		return GenerateKeypairResult{}, err
	}
	cipher, err := s.cipherForAlgorithm(algorithm)
	if err != nil {
		return GenerateKeypairResult{}, err
	}
	snap, err := s.store.Read(group)
	if err != nil {
		return GenerateKeypairResult{}, err
	}
	if snap.Group.PublicKey != "" {
		return GenerateKeypairResult{}, fmt.Errorf(
			"group %q already has a public key: %w", group, ErrKeypairExists,
		)
	}
	pair, err := s.newKeypair(cipher, group)
	if err != nil {
		return GenerateKeypairResult{}, err
	}
	if err := s.keys.Retain(group, pair, at); err != nil {
		return GenerateKeypairResult{}, fmt.Errorf(
			"writing private key for group %q: %w", group, err,
		)
	}
	replacement := s.cloneGroup(snap, group)
	replacement.PublicKey = pair.PublicKey
	if err := s.store.Commit(snap, replacement); err != nil {
		return GenerateKeypairResult{}, fmt.Errorf(
			"private key for group %q was written, "+
				"but public key could not be committed: %w",
			group, err,
		)
	}
	result := GenerateKeypairResult{
		Keypair:            s.committedKeypair(group, pair.PublicKey),
		PublicKeyLocation:  s.store.Location(),
		PrivateKeyLocation: s.keys.Location(),
	}
	if override != "" {
		result.Warnings = []string{
			keysOverrideWarning(group, override, result.PrivateKeyLocation),
		}
	}
	return result, nil
}

// InspectKeypair reports a group's key status without exposing key material.
func (s *Service) InspectKeypair(group string) (KeypairMetadata, error) {
	group, err := NormalizeGroup(group)
	if err != nil {
		return KeypairMetadata{}, err
	}
	snap, err := s.store.Read(group)
	if err != nil {
		return KeypairMetadata{}, err
	}
	if snap.Group.PublicKey == "" {
		return KeypairMetadata{}, fmt.Errorf(
			"group %q has no public key: %w", group, ErrGroupNotFound,
		)
	}
	return s.inspect(group, snap.Group.PublicKey)
}

// inspect resolves and validates a group's private key against publicKey.
func (s *Service) inspect(group, publicKey string) (KeypairMetadata, error) {
	metadata := KeypairMetadata{
		Group:            group,
		PublicKey:        publicKey,
		PrivateKeyStatus: PrivateKeyNotAvailable,
	}
	key, err := s.keys.Resolve(group, publicKeyID(publicKey))
	if errors.Is(err, ErrKeyNotAvailable) {
		return metadata, nil
	}
	if errors.Is(err, ErrInvalidKey) {
		metadata.PrivateKeyStatus = PrivateKeyInvalid
		return metadata, nil
	}
	if err != nil {
		return KeypairMetadata{}, fmt.Errorf(
			"resolving private key for group %q: %w", group, err,
		)
	}
	cipher, ok := s.ciphers.ForPublicKey(publicKey)
	if !ok || key.Value == "" ||
		validateKeypair(
			cipher, crypt.Keypair{PublicKey: publicKey, PrivateKey: key.Value},
		) != nil {
		metadata.PrivateKeyStatus = PrivateKeyInvalid
		return metadata, nil
	}
	metadata.PrivateKeyStatus = PrivateKeyValid
	return metadata, nil
}

// newKeypair generates and validates a complete keypair using cipher.
func (s *Service) newKeypair(cipher Cipher, group string) (crypt.Keypair, error) {
	native, err := cipher.Keypair()
	if err != nil {
		return crypt.Keypair{}, fmt.Errorf(
			"generating keypair for group %q: %w", group, err,
		)
	}
	if native.PublicKey == "" || native.PrivateKey == "" {
		return crypt.Keypair{}, errors.New("cipher generated an incomplete keypair")
	}
	pair := encodeKeypair(cipher.Algorithm(), native)
	if err := validateKeypair(cipher, pair); err != nil {
		return crypt.Keypair{}, fmt.Errorf("generated keypair is invalid: %w", err)
	}
	return pair, nil
}

// committedKeypair describes a newly committed public key whose private key
// was just retained, so it is valid.
func (s *Service) committedKeypair(group, publicKey string) KeypairMetadata {
	return KeypairMetadata{
		Group:            group,
		PublicKey:        publicKey,
		PrivateKeyStatus: PrivateKeyValid,
	}
}
