package secrets

import "strings"

// StoredSecret reports a stored value's encoding without the value itself.
type StoredSecret struct {
	// Reference identifies the stored value.
	Reference Reference
	// Encrypted reports whether the value claims the envelope format.
	Encrypted bool
	// AlgorithmUnsupported reports a well-formed envelope whose algorithm is
	// unsupported or disagrees with its group's public key.
	AlgorithmUnsupported bool
	// KeypairMismatch reports a supported envelope whose keypair identifier
	// differs from its group's public key.
	KeypairMismatch bool
	// AlgorithmMismatch reports a supported envelope whose algorithm differs
	// from the configured target cipher.
	AlgorithmMismatch bool
}

// StoredPublicKey reports a group's stored public-key algorithm status.
type StoredPublicKey struct {
	// Group is the lowercase group name.
	Group string
	// AlgorithmUnsupported reports a public key with no recognized cipher prefix.
	AlgorithmUnsupported bool
	// AlgorithmMismatch reports a supported public key from a non-target cipher.
	AlgorithmMismatch bool
}

// AuditScope selects audit sections; the zero scope selects all of them.
type AuditScope struct {
	// Secrets reports each stored value's encoding.
	Secrets bool
	// PublicKeys reports algorithm status for groups with a public key.
	PublicKeys bool
	// Keypairs reports private-key status for groups with a public key.
	Keypairs bool
	// MissingPublicKeys reports groups that store values without a public key.
	MissingPublicKeys bool
}

// normalized expands the zero scope to every section.
func (s AuditScope) normalized() AuditScope {
	if s == (AuditScope{}) {
		return AuditScope{
			Secrets:           true,
			PublicKeys:        true,
			Keypairs:          true,
			MissingPublicKeys: true,
		}
	}
	return s
}

// Audit is a store health report containing no secret values or private keys.
type Audit struct {
	// Secrets lists stored values in group order, then key order.
	Secrets []StoredSecret
	// PublicKeys lists the algorithm status of each group with a public key.
	PublicKeys []StoredPublicKey
	// Keypairs lists the key status of each group with a public key.
	Keypairs []KeypairMetadata
	// GroupsMissingPublicKey lists groups that store values without a public key.
	GroupsMissingPublicKey []string
}

// Audit reports store health for the selected sections without decrypting.
// Only the Keypairs section resolves private keys.
func (s *Service) Audit(scope AuditScope) (Audit, error) {
	scope = scope.normalized()
	snaps, err := s.store.List()
	if err != nil {
		return Audit{}, err
	}
	audit := Audit{
		Secrets:                []StoredSecret{},
		PublicKeys:             []StoredPublicKey{},
		Keypairs:               []KeypairMetadata{},
		GroupsMissingPublicKey: []string{},
	}
	for _, snap := range snaps {
		group := strings.ToLower(snap.Group.Name)
		if scope.Secrets {
			for _, key := range s.sortedKeys(snap.Group.Values) {
				audit.Secrets = append(audit.Secrets, s.storedSecret(
					Reference{Group: group, Key: key},
					snap.Group.Values[key],
					snap.Group.PublicKey,
				))
			}
		}
		if scope.PublicKeys && snap.Group.PublicKey != "" {
			audit.PublicKeys = append(
				audit.PublicKeys,
				s.storedPublicKey(group, snap.Group.PublicKey),
			)
		}
		if scope.Keypairs && snap.Group.PublicKey != "" {
			metadata, err := s.inspect(group, snap.Group.PublicKey)
			if err != nil {
				return Audit{}, err
			}
			audit.Keypairs = append(audit.Keypairs, metadata)
		}
		if scope.MissingPublicKeys && snap.Group.PublicKey == "" &&
			len(snap.Group.Values) > 0 {
			audit.GroupsMissingPublicKey = append(audit.GroupsMissingPublicKey, group)
		}
	}
	return audit, nil
}

// storedSecret classifies one stored value against supported ciphers, its
// group's public key, and the configured target cipher.
func (s *Service) storedSecret(
	ref Reference, stored, publicKey string,
) StoredSecret {
	entry := StoredSecret{Reference: ref, Encrypted: isEnvelope(stored)}
	if !entry.Encrypted {
		return entry
	}
	env, err := decodeEnvelope(stored)
	if err != nil {
		return entry
	}
	if _, ok := s.ciphers.ForAlgorithm(env.algorithm); !ok {
		entry.AlgorithmUnsupported = true
		return entry
	}
	if groupCipher, ok := s.ciphers.ForPublicKey(publicKey); ok {
		if !env.sealedBy(groupCipher.Algorithm()) {
			entry.AlgorithmUnsupported = true
			return entry
		}
		entry.KeypairMismatch = !env.sealedFor(publicKey)
	}
	entry.AlgorithmMismatch = !env.sealedBy(s.ciphers.Target().Algorithm())
	return entry
}

// storedPublicKey classifies one group's stored public key against supported
// ciphers and the configured target cipher.
func (s *Service) storedPublicKey(group, publicKey string) StoredPublicKey {
	entry := StoredPublicKey{Group: group}
	cipher, ok := s.ciphers.ForPublicKey(publicKey)
	if !ok {
		entry.AlgorithmUnsupported = true
		return entry
	}
	entry.AlgorithmMismatch = cipher.Algorithm() != s.ciphers.Target().Algorithm()
	return entry
}
