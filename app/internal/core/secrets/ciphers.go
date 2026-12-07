package secrets

import (
	"errors"
	"fmt"
	"strings"
)

// Ciphers holds the workspace's supported cryptographic engines alongside the
// configured target cipher used for new keypairs.
type Ciphers struct {
	target      Cipher
	ordered     []Cipher
	byAlgorithm map[string]Cipher
}

// NewCiphers builds a cipher registry from supported ciphers and selects the
// target algorithm.
func NewCiphers(target string, supported ...Cipher) (*Ciphers, error) {
	if len(supported) == 0 {
		return nil, errors.New("at least one cipher is required")
	}

	ordered := make([]Cipher, 0, len(supported))
	byAlgorithm := make(map[string]Cipher, len(supported))
	for _, c := range supported {
		if c == nil {
			return nil, errors.New("cipher is required")
		}
		alg := c.Algorithm()
		if err := validateAlgorithm(alg); err != nil {
			return nil, err
		}
		if _, dup := byAlgorithm[alg]; dup {
			return nil, fmt.Errorf("duplicate cipher algorithm: %q", alg)
		}
		byAlgorithm[alg] = c
		ordered = append(ordered, c)
	}

	reg := &Ciphers{
		ordered:     ordered,
		byAlgorithm: byAlgorithm,
	}
	selected, ok := byAlgorithm[target]
	if !ok {
		return nil, unsupportedAlgorithmError(target, reg.Algorithms())
	}
	reg.target = selected
	return reg, nil
}

// Algorithms returns the registered cipher algorithms in registration order.
func (c *Ciphers) Algorithms() []string {
	if c == nil || len(c.ordered) == 0 {
		return nil
	}
	algorithms := make([]string, len(c.ordered))
	for i, cipher := range c.ordered {
		algorithms[i] = cipher.Algorithm()
	}
	return algorithms
}

func unsupportedAlgorithmError(algorithm string, supported []string) error {
	return fmt.Errorf(
		"unsupported cipher algorithm: %q (supported: %s)",
		algorithm,
		strings.Join(supported, ", "),
	)
}

// Target returns the configured or default cipher for new keypairs.
func (c *Ciphers) Target() Cipher {
	if c == nil {
		return nil
	}
	return c.target
}

// ForAlgorithm returns the registered cipher for algorithm, if supported.
func (c *Ciphers) ForAlgorithm(algorithm string) (Cipher, bool) {
	if c == nil {
		return nil, false
	}
	cipher, ok := c.byAlgorithm[algorithm]
	return cipher, ok
}

// ForPublicKey returns the registered cipher that owns publicKey, if any.
func (c *Ciphers) ForPublicKey(publicKey string) (Cipher, bool) {
	if c == nil || publicKey == "" {
		return nil, false
	}
	for _, cipher := range c.ordered {
		if cipher.OwnsPublicKey(publicKey) {
			return cipher, true
		}
	}
	return nil, false
}
