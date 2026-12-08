package secrets

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Service manages stored secrets and keypair lifecycle.
type Service struct {
	// store persists groups and their public keys.
	store Store
	// keys resolves and retains private keys.
	keys Keys
	// ciphers provides the target cipher and supported cryptographic engines.
	ciphers *Ciphers
}

// New constructs a secrets service. All dependencies are required.
func New(store Store, keys Keys, ciphers *Ciphers) (*Service, error) {
	if store == nil {
		return nil, errors.New("secrets store is required")
	}
	if keys == nil {
		return nil, errors.New("private keys are required")
	}
	if ciphers == nil || ciphers.Target() == nil {
		return nil, errors.New("ciphers are required")
	}
	return &Service{store: store, keys: keys, ciphers: ciphers}, nil
}

// cipherForPublicKey returns the registered cipher that owns publicKey.
func (s *Service) cipherForPublicKey(group, publicKey string) (Cipher, error) {
	cipher, ok := s.ciphers.ForPublicKey(publicKey)
	if !ok {
		return nil, fmt.Errorf("group %q has an unsupported public key", group)
	}
	return cipher, nil
}

// cipherForAlgorithm returns the registered cipher for algorithm, or the
// target cipher when algorithm is empty.
func (s *Service) cipherForAlgorithm(algorithm string) (Cipher, error) {
	if algorithm == "" {
		return s.ciphers.Target(), nil
	}
	cipher, ok := s.ciphers.ForAlgorithm(algorithm)
	if !ok {
		return nil, unsupportedAlgorithmError(algorithm, s.ciphers.Algorithms())
	}
	return cipher, nil
}

// seal encrypts plaintext under publicKey using cipher and wraps it in an
// envelope.
func (s *Service) seal(
	cipher Cipher, ref Reference, plaintext, publicKey string,
) (string, error) {
	nativeKey, err := nativePublicKey(cipher, publicKey)
	if err != nil {
		return "", fmt.Errorf(
			"encrypting secret %q in group %q: %w", ref.Key, ref.Group, err,
		)
	}
	native, err := cipher.Encrypt(plaintext, nativeKey)
	if err != nil {
		return "", fmt.Errorf(
			"encrypting secret %q in group %q: %w", ref.Key, ref.Group, err,
		)
	}
	sealed, err := envelope{
		algorithm: cipher.Algorithm(),
		keypairID: keypairID(nativeKey),
		payload:   native,
	}.encode()
	if err != nil {
		return "", fmt.Errorf(
			"encoding secret %q in group %q: %w", ref.Key, ref.Group, err,
		)
	}
	return sealed, nil
}

// open decodes and decrypts one stored envelope.
func (s *Service) open(
	ref Reference, stored, publicKey, privateKey string,
) (string, error) {
	opened, err := s.ciphers.openEnvelope(ref, stored, publicKey)
	if err != nil {
		return "", err
	}
	return opened.decrypt(privateKey)
}

// cloneGroup copies a snapshot's group so it can be edited as a replacement,
// naming a new group when the snapshot does not exist.
func (s *Service) cloneGroup(snap Snapshot, name string) Group {
	group := Group{
		Name:      snap.Group.Name,
		PublicKey: snap.Group.PublicKey,
		Values:    maps.Clone(snap.Group.Values),
	}
	if group.Name == "" {
		group.Name = name
	}
	if group.Values == nil {
		group.Values = make(map[string]string)
	}
	return group
}

// sortedKeys returns a group's value keys in ascending order.
func (s *Service) sortedKeys(values map[string]string) []string {
	return slices.Sorted(maps.Keys(values))
}

// noPublicKey reports a group that needs a keypair before storing secrets.
func (s *Service) noPublicKey(group string) error {
	return fmt.Errorf(
		"group %q has no public key; run 'envx keypair generate %s' first: %w",
		group, group, ErrGroupNotFound,
	)
}
