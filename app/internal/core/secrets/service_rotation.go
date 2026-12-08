package secrets

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
)

// RotateKeypairResult reports a rotated keypair and the values re-encrypted
// under it.
type RotateKeypairResult struct {
	// Keypair describes the newly committed public key.
	Keypair KeypairMetadata
	// PreviousAlgorithm is the cipher algorithm the group used before rotation.
	PreviousAlgorithm string
	// Algorithm is the cipher algorithm the group uses after rotation.
	Algorithm string
	// PublicKeyLocation identifies the store holding the public key.
	PublicKeyLocation string
	// PrivateKeyLocation identifies where the private key was retained.
	PrivateKeyLocation string
	// Secrets lists the references re-encrypted under the new public key.
	Secrets []Reference
	// Warning reports a non-fatal condition after the commit landed (for
	// example, a failed directory sync).
	Warning string
}

// RotateKeypairsResult reports the outcome of rotating one or more groups.
type RotateKeypairsResult struct {
	// Rotated lists the groups that rotated, in the order they ran.
	Rotated []RotateKeypairResult
	// Failed lists the normalized names of groups that failed to rotate, in the
	// order they ran.
	Failed []string
}

// RotateKeypairs rotates each group in turn, continuing past failures. Every
// local env file entry it writes shares the timestamp of this call. It returns
// the rotated groups, the names of any groups that failed, and an error joining
// every failure.
func (s *Service) RotateKeypairs(
	groups []string, algorithm string,
) (RotateKeypairsResult, error) {
	at := time.Now()
	normalized := make([]string, 0, len(groups))
	seen := make(map[string]struct{}, len(groups))
	for _, raw := range groups {
		group, err := NormalizeGroup(raw)
		if err != nil {
			return RotateKeypairsResult{}, err
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		normalized = append(normalized, group)
	}
	if _, err := s.cipherForAlgorithm(algorithm); err != nil {
		return RotateKeypairsResult{}, err
	}

	rotated := make([]RotateKeypairResult, 0, len(normalized))
	var failed []string
	var errs []error
	for _, group := range normalized {
		result, err := s.rotateKeypair(group, algorithm, at)
		if err != nil {
			failed = append(failed, group)
			errs = append(errs, fmt.Errorf("%s: %w", group, err))
			continue
		}
		rotated = append(rotated, result)
	}
	return RotateKeypairsResult{Rotated: rotated, Failed: failed}, errors.Join(errs...)
}

// RotateAllKeypairs rotates every group in the store that has a public key,
// in ascending normalized name order, continuing past failures. Groups without
// a public key are skipped. It returns the rotated groups, the names of any
// groups that failed, and an error joining every failure.
func (s *Service) RotateAllKeypairs(
	algorithm string,
) (RotateKeypairsResult, error) {
	snaps, err := s.store.List()
	if err != nil {
		return RotateKeypairsResult{}, err
	}
	groups := make([]string, 0, len(snaps))
	for i := range snaps {
		if snaps[i].Group.PublicKey == "" {
			continue
		}
		groups = append(groups, strings.ToLower(snaps[i].Group.Name))
	}
	slices.Sort(groups)
	return s.RotateKeypairs(groups, algorithm)
}

// RotateKeypair replaces a group's identity and re-encrypts all of its values.
// Existing values are decrypted with the group's current cipher and
// re-encrypted under algorithm (or the workspace's configured target cipher
// when algorithm is empty). The new private key is retained, and verified not
// to be shadowed, before the new public key and ciphertext are committed
// together. The old private key is left in place, and restored as active if
// verification or commit fails without landing the new public key.
func (s *Service) RotateKeypair(
	group, algorithm string,
) (RotateKeypairResult, error) {
	return s.rotateKeypair(group, algorithm, time.Now())
}

// rotateKeypair implements RotateKeypair, stamping every local env file entry
// it writes with at, the time the calling service method was invoked.
func (s *Service) rotateKeypair(
	group, algorithm string, at time.Time,
) (RotateKeypairResult, error) {
	group, err := NormalizeGroup(group)
	if err != nil {
		return RotateKeypairResult{}, err
	}
	newCipher, err := s.cipherForAlgorithm(algorithm)
	if err != nil {
		return RotateKeypairResult{}, err
	}
	snap, err := s.store.Read(group)
	if err != nil {
		return RotateKeypairResult{}, err
	}
	if snap.Group.PublicKey == "" {
		return RotateKeypairResult{}, s.noPublicKey(group)
	}
	oldCipher, err := s.cipherForPublicKey(group, snap.Group.PublicKey)
	if err != nil {
		return RotateKeypairResult{}, err
	}
	oldKey, err := s.keys.Resolve(group, snap.Group.PublicKey)
	if errors.Is(err, ErrKeyNotAvailable) {
		return RotateKeypairResult{}, fmt.Errorf(
			"cannot rotate group %q: its private key is not available", group,
		)
	}
	if err != nil {
		return RotateKeypairResult{}, fmt.Errorf(
			"resolving private key for group %q: %w", group, err,
		)
	}
	if oldKey.Origin != OriginStore {
		return RotateKeypairResult{}, s.rotationShadowed(group, oldKey.Origin)
	}
	plaintexts, err := s.decryptForRotation(
		group, snap.Group.PublicKey, snap.Group.Values, oldKey.Value,
	)
	if err != nil {
		return RotateKeypairResult{}, err
	}

	pair, err := s.newKeypair(newCipher, group)
	if err != nil {
		return RotateKeypairResult{}, err
	}
	old := crypt.Keypair{PublicKey: snap.Group.PublicKey, PrivateKey: oldKey.Value}
	replacement := Group{
		Name:      snap.Group.Name,
		PublicKey: pair.PublicKey,
		Values:    make(map[string]string, len(plaintexts)),
	}
	refs := make([]Reference, 0, len(plaintexts))
	for _, key := range s.sortedKeys(plaintexts) {
		ref := Reference{Group: group, Key: key}
		sealed, err := s.seal(newCipher, ref, plaintexts[key], pair.PublicKey)
		if err != nil {
			return RotateKeypairResult{}, err
		}
		replacement.Values[key] = sealed
		refs = append(refs, ref)
	}

	if err := s.retainForRotation(group, pair, old, at); err != nil {
		return RotateKeypairResult{}, err
	}
	result := RotateKeypairResult{
		Keypair:            s.committedKeypair(group, pair.PublicKey),
		PreviousAlgorithm:  oldCipher.Algorithm(),
		Algorithm:          newCipher.Algorithm(),
		PublicKeyLocation:  s.store.Location(),
		PrivateKeyLocation: s.keys.Location(),
		Secrets:            refs,
	}
	if err := s.store.Commit(snap, replacement); err != nil {
		return s.handleCommitFailure(group, pair, old, at, result, err)
	}
	return result, nil
}

// decryptForRotation decrypts every value in a group, requiring each to be
// encrypted and compatible with publicKey.
func (s *Service) decryptForRotation(
	group, publicKey string, values map[string]string, privateKey string,
) (map[string]string, error) {
	plaintexts := make(map[string]string, len(values))
	for _, key := range s.sortedKeys(values) {
		ref := Reference{Group: group, Key: key}
		if !isEnvelope(values[key]) {
			return nil, fmt.Errorf(
				"secret %q in group %q is not encrypted; "+
					"encrypt the group before rotating",
				key, group,
			)
		}
		plaintext, err := s.open(ref, values[key], publicKey, privateKey)
		if err != nil {
			return nil, err
		}
		plaintexts[key] = plaintext
	}
	return plaintexts, nil
}

// retainForRotation retains the new private key and verifies it is active,
// restoring old if verification fails or another source shadows the new key.
func (s *Service) retainForRotation(
	group string, pair, old crypt.Keypair, at time.Time,
) error {
	if err := s.keys.Retain(group, pair, at); err != nil {
		retainErr := fmt.Errorf("writing private key for group %q: %w", group, err)
		// If Retain failed after writing (e.g. Sync/Close), the new key may
		// already be active; restore old unless old is still untouched.
		resolved, resolveErr := s.keys.Resolve(group, old.PublicKey)
		if resolveErr == nil && resolved.Value == old.PrivateKey {
			return retainErr
		}
		return s.restoreAfterFailure(group, old, at, retainErr)
	}
	resolved, err := s.keys.Resolve(group, pair.PublicKey)
	if err != nil {
		cause := fmt.Errorf("verifying private key for group %q: %w", group, err)
		return s.restoreAfterFailure(group, old, at, cause)
	}
	if resolved.Value != pair.PrivateKey {
		return s.restoreAfterFailure(
			group, old, at, s.rotationShadowed(group, resolved.Origin),
		)
	}
	return nil
}

// handleCommitFailure inspects the store after Commit returns an error to decide
// whether the rotation landed on disk or the previous private key should be
// restored.
func (s *Service) handleCommitFailure(
	group string,
	pair, old crypt.Keypair,
	at time.Time,
	result RotateKeypairResult,
	commitErr error,
) (RotateKeypairResult, error) {
	commitWrapped := fmt.Errorf(
		"committing rotated keypair for group %q: %w", group, commitErr,
	)
	current, readErr := s.store.Read(group)

	switch {
	case readErr == nil && current.Group.PublicKey == pair.PublicKey:
		result.Warning = fmt.Sprintf(
			"keypair rotation committed to %s, "+
				"but the write may not be durable: %v",
			s.store.Location(), commitErr,
		)
		return result, nil
	case readErr == nil && current.Group.PublicKey == old.PublicKey:
		return RotateKeypairResult{}, s.restoreAfterFailure(
			group, old, at, commitWrapped,
		)
	case readErr != nil:
		return RotateKeypairResult{}, errors.Join(
			commitWrapped,
			fmt.Errorf(
				"re-reading %s to verify rotation outcome: %w; "+
					"both keys (%s and %s) are in %s; the correct one is "+
					"whichever matches the public key in %s",
				s.store.Location(), readErr, old.PublicKey, pair.PublicKey,
				s.keys.Location(), s.store.Location(),
			),
		)
	default:
		return RotateKeypairResult{}, fmt.Errorf(
			"%w; %s changed concurrently (now holds public key %q) and neither "+
				"local key (%s or %s) matches it; both local keys were left "+
				"untouched in %s",
			commitWrapped, s.store.Location(), current.Group.PublicKey,
			old.PublicKey, pair.PublicKey, s.keys.Location(),
		)
	}
}

// restoreAfterFailure restores the old private key as active after a failed
// rotation step, or joins manual-recovery instructions onto cause if Restore
// itself fails.
func (s *Service) restoreAfterFailure(
	group string, old crypt.Keypair, at time.Time, cause error,
) error {
	if err := s.keys.Restore(group, old, at); err != nil {
		return errors.Join(
			cause,
			fmt.Errorf(
				"restoring previous private key: %w; the old private key is "+
					"still in %s (in an earlier entry) and must "+
					"be moved below the new entry by hand",
				err, s.keys.Location(),
			),
		)
	}
	return fmt.Errorf(
		"%w (restored group %q to its previous private key)", cause, group,
	)
}

// rotationShadowed reports a key source that would hide a rotated private key.
func (s *Service) rotationShadowed(group, origin string) error {
	return fmt.Errorf(
		"cannot rotate group %q: its private key resolves from %s, which "+
			"has higher lookup priority and would shadow the new key",
		group, origin,
	)
}
