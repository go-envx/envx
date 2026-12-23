package secrets_test

import (
	"errors"
	"testing"
	"time"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/naclbox"
)

// fixture bundles a service with its fakes.
type fixture struct {
	// store is the in-memory store behind service.
	store *memStore
	// keys is the in-memory keyring behind service.
	keys *memKeys
	// cipher is the real age engine.
	cipher age.Cipher
	// ciphers is the registry wrapping cipher.
	ciphers *secrets.Ciphers
	// service is the service under test.
	service *secrets.Service
}

// newFixture returns a service over fresh fakes and the age cipher.
func newFixture(t *testing.T, groups ...secrets.Group) *fixture {
	t.Helper()
	return newCipherFixture(t, age.Algorithm, []secrets.Cipher{age.Cipher{}}, groups...)
}

// newMultiCipherFixture returns a service wired with both age-pq1 and nacl-box
// ciphers and the requested target algorithm.
func newMultiCipherFixture(
	t *testing.T, target string, groups ...secrets.Group,
) *fixture {
	t.Helper()
	return newCipherFixture(
		t, target, []secrets.Cipher{age.Cipher{}, naclbox.Cipher{}}, groups...,
	)
}

// newCipherFixture returns a service wired with target and supported ciphers.
func newCipherFixture(
	t *testing.T,
	target string,
	supported []secrets.Cipher,
	groups ...secrets.Group,
) *fixture {
	t.Helper()
	f := &fixture{store: newMemStore(groups...), keys: newMemKeys()}
	ciphers, err := secrets.NewCiphers(target, supported...)
	if err != nil {
		t.Fatalf("NewCiphers: %v", err)
	}
	f.ciphers = ciphers
	service, err := secrets.New(f.store, f.keys, f.ciphers)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	f.service = service
	return f
}

// generate creates a keypair for group through the service.
func (f *fixture) generate(t *testing.T, group string) string {
	t.Helper()
	res, err := f.service.GenerateKeypair(group, "")
	if err != nil {
		t.Fatalf("GenerateKeypair(%q): %v", group, err)
	}
	return res.Keypair.PublicKey
}

// seedGroup creates a group keypair directly using cipher and retains its
// private key in the fake keyring.
func (f *fixture) seedGroup(
	t *testing.T, group string, cipher secrets.Cipher,
) string {
	t.Helper()
	native, err := cipher.Keypair()
	if err != nil {
		t.Fatalf("Keypair(%s): %v", cipher.Algorithm(), err)
	}
	pair := secrets.EncodeKeypair(cipher.Algorithm(), native)
	if err := f.keys.Retain(group, pair, time.Now()); err != nil {
		t.Fatalf("Retain(%s): %v", group, err)
	}
	f.store.put(secrets.Group{Name: group, PublicKey: pair.PublicKey})
	return pair.PublicKey
}

// set stores plaintext through the service.
func (f *fixture) set(t *testing.T, group, key, plaintext string) {
	t.Helper()
	if _, err := f.service.SetSecret(group, key, plaintextOf(plaintext)); err != nil {
		t.Fatalf("SetSecret(%s/%s): %v", group, key, err)
	}
}

// plaintextOf returns a plaintext source yielding value.
func plaintextOf(value string) func() (string, error) {
	return func() (string, error) { return value, nil }
}

// stored returns the raw stored value.
func (f *fixture) stored(group, key string) string {
	return f.store.groups[group].Values[key]
}

// mustErrorIs fails the test unless err wraps target.
func mustErrorIs(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("error = %v, want %v", err, target)
	}
}

// TestNewRequiresDependencies verifies New rejects each missing dependency.
func TestNewRequiresDependencies(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := secrets.New(nil, f.keys, f.ciphers); err == nil {
		t.Error("New without store succeeded")
	}
	if _, err := secrets.New(f.store, nil, f.ciphers); err == nil {
		t.Error("New without keys succeeded")
	}
	if _, err := secrets.New(f.store, f.keys, nil); err == nil {
		t.Error("New without ciphers succeeded")
	}
	if _, err := secrets.New(f.store, f.keys, &secrets.Ciphers{}); err == nil {
		t.Error("New with empty ciphers succeeded")
	}
}
