package secrets

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
)

// envelopePrefix marks an algorithm-tagged ciphertext.
const envelopePrefix = "encrypted-"

// errInvalidEnvelope marks a value with the envelope prefix but a broken shape.
var errInvalidEnvelope = errors.New(
	"invalid ciphertext envelope (want " + envelopePrefix + "{algorithm}:{id}:{payload})",
)

// envelope is a decoded algorithm-tagged ciphertext.
type envelope struct {
	// algorithm names the cipher that sealed payload.
	algorithm string
	// keypairID identifies the keypair whose public key sealed payload.
	keypairID string
	// payload is the native ciphertext.
	payload []byte
}

// encode renders the envelope in its stored form.
func (e envelope) encode() (string, error) {
	if err := validateAlgorithm(e.algorithm); err != nil {
		return "", err
	}
	if len(e.keypairID) != keypairIDLength {
		return "", fmt.Errorf("invalid ciphertext keypair identifier %q", e.keypairID)
	}
	if len(e.payload) == 0 {
		return "", errors.New("ciphertext payload is empty")
	}
	encoded := base64.RawURLEncoding.EncodeToString(e.payload)
	return envelopePrefix + e.algorithm + ":" + e.keypairID + ":" + encoded, nil
}

// sealedBy reports whether the envelope was produced by the named cipher.
func (e envelope) sealedBy(algorithm string) bool {
	return e.algorithm == algorithm
}

// sealedFor reports whether the envelope names the keypair of an envx
// publicKey.
func (e envelope) sealedFor(publicKey string) bool {
	_, id, _, err := decodeKey(publicKey, publicKind)
	return err == nil && e.keypairID == id
}

// ValidateEnvelope rejects a value that carries the envelope prefix but is not
// a well-formed envelope. Values without the prefix are not envelopes and pass.
func ValidateEnvelope(stored string) error {
	if !isEnvelope(stored) {
		return nil
	}
	_, err := decodeEnvelope(stored)
	return err
}

// isEnvelope reports whether a stored value claims the ciphertext format.
func isEnvelope(stored string) bool {
	return strings.HasPrefix(stored, envelopePrefix)
}

// decodeEnvelope parses a stored value. It accepts only the canonical
// three-part, unpadded base64url format.
func decodeEnvelope(stored string) (envelope, error) {
	parts := strings.Split(stored, ":")
	if len(parts) != 3 || len(parts[1]) != keypairIDLength {
		return envelope{}, errInvalidEnvelope
	}
	algorithm, found := strings.CutPrefix(parts[0], envelopePrefix)
	if !found {
		return envelope{}, errInvalidEnvelope
	}
	if err := validateAlgorithm(algorithm); err != nil {
		return envelope{}, err
	}
	if parts[2] == "" {
		return envelope{}, errors.New("ciphertext payload is empty")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return envelope{}, fmt.Errorf("decode ciphertext payload: %w", err)
	}
	if len(payload) == 0 {
		return envelope{}, errors.New("ciphertext payload is empty")
	}
	return envelope{algorithm: algorithm, keypairID: parts[1], payload: payload}, nil
}

// openedEnvelope pairs a validated ciphertext payload with its resolved
// decrypter.
type openedEnvelope struct {
	// ref identifies the secret being decrypted.
	ref Reference
	// decrypter is the cipher registered for the envelope's algorithm.
	decrypter Cipher
	// keypairID identifies the keypair that sealed payload.
	keypairID string
	// payload is the decoded native ciphertext.
	payload []byte
}

// decrypt decrypts the opened payload with an envx privateKey of the
// envelope's algorithm and wraps failures with ref.
func (o openedEnvelope) decrypt(privateKey string) (string, error) {
	native, err := nativePrivateKey(o.decrypter, privateKey)
	if err != nil {
		return "", fmt.Errorf(
			"decrypting secret %q in group %q: %w", o.ref.Key, o.ref.Group, err,
		)
	}
	plaintext, err := o.decrypter.Decrypt(o.payload, native)
	if err != nil {
		return "", fmt.Errorf(
			"decrypting secret %q in group %q: %w", o.ref.Key, o.ref.Group, err,
		)
	}
	return plaintext, nil
}

// envelopeError describes a stored value that cannot be opened, pairing the
// secret reference with a diagnostic code, detail message, and optional cause.
type envelopeError struct {
	// ref identifies the secret whose value could not be opened.
	ref Reference
	// code classifies the envelope failure.
	code diagnostic.Code
	// message describes why the stored value could not be opened.
	message string
	// cause holds the underlying error, if any.
	cause error
}

// Error formats the reference, diagnostic message, and underlying cause.
func (e *envelopeError) Error() string {
	base := fmt.Sprintf(
		"secret %q in group %q: %s", e.ref.Key, e.ref.Group, e.message,
	)
	if e.cause != nil {
		return base + ": " + e.cause.Error()
	}
	return base
}

// Unwrap returns the underlying cause, if any.
func (e *envelopeError) Unwrap() error {
	return e.cause
}

// openEnvelope decodes a stored value, resolves the registered decrypter for
// its algorithm, verifies consistency with publicKey when present, and
// describes failures for ref.
func (c *Ciphers) openEnvelope(
	ref Reference, stored, publicKey string,
) (openedEnvelope, error) {
	if !isEnvelope(stored) {
		return openedEnvelope{}, &envelopeError{
			ref:     ref,
			code:    diagnostic.SecretIsNotEncrypted,
			message: "the stored value is not encrypted",
			cause:   errInvalidEnvelope,
		}
	}
	env, err := decodeEnvelope(stored)
	if err != nil {
		return openedEnvelope{}, &envelopeError{
			ref:     ref,
			code:    diagnostic.SecretIsNotEncrypted,
			message: "the stored value has a malformed ciphertext envelope",
			cause:   err,
		}
	}
	decrypter, ok := c.ForAlgorithm(env.algorithm)
	if !ok {
		return openedEnvelope{}, &envelopeError{
			ref:     ref,
			code:    diagnostic.AlgorithmUnsupported,
			message: fmt.Sprintf("stored with unsupported algorithm %q", env.algorithm),
		}
	}
	if publicKey != "" {
		groupCipher, ok := c.ForPublicKey(publicKey)
		if !ok {
			return openedEnvelope{}, &envelopeError{
				ref:     ref,
				code:    diagnostic.AlgorithmUnsupported,
				message: "the group has an unsupported public key",
			}
		}
		if !env.sealedBy(groupCipher.Algorithm()) {
			return openedEnvelope{}, &envelopeError{
				ref:  ref,
				code: diagnostic.AlgorithmUnsupported,
				message: fmt.Sprintf(
					"stored with %q, but the group's public key uses %q",
					env.algorithm, groupCipher.Algorithm(),
				),
			}
		}
		if !env.sealedFor(publicKey) {
			return openedEnvelope{}, &envelopeError{
				ref:  ref,
				code: diagnostic.SecretKeypairMismatch,
				message: fmt.Sprintf(
					"encrypted for key %q, not the group's public key", env.keypairID,
				),
			}
		}
	}
	return openedEnvelope{
		ref:       ref,
		decrypter: decrypter,
		keypairID: env.keypairID,
		payload:   env.payload,
	}, nil
}

// validateAlgorithm ensures an algorithm identifier cannot change the envelope
// grammar or introduce whitespace into a stored scalar.
func validateAlgorithm(algorithm string) error {
	if algorithm == "" {
		return errors.New("ciphertext algorithm is empty")
	}
	if strings.IndexFunc(algorithm, unicode.IsSpace) >= 0 ||
		strings.Contains(algorithm, ":") {
		return fmt.Errorf("invalid ciphertext algorithm %q", algorithm)
	}
	return nil
}
