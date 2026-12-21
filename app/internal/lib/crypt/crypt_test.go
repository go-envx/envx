package crypt_test

import (
	"errors"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/lib/crypt"
)

// TestErrors verifies sentinel errors match their own identity.
func TestErrors(t *testing.T) {
	t.Parallel()

	if !errors.Is(crypt.ErrInvalidKey, crypt.ErrInvalidKey) {
		t.Errorf("expected ErrInvalidKey identity")
	}
	if !errors.Is(crypt.ErrDecrypt, crypt.ErrDecrypt) {
		t.Errorf("expected ErrDecrypt identity")
	}
}

// TestKeypair verifies Keypair stores its public and private key fields.
func TestKeypair(t *testing.T) {
	t.Parallel()

	pair := crypt.Keypair{
		PublicKey:  "pub",
		PrivateKey: "priv",
	}
	if pair.PublicKey != "pub" || pair.PrivateKey != "priv" {
		t.Errorf("unexpected keypair fields: %+v", pair)
	}
}
