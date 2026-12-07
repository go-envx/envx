package secrets_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/naclbox"
)

// TestRotateReencryptsAndRetainsOldKey verifies rotation replaces the public
// key, re-encrypts every value, and keeps the old private key.
func TestRotateReencryptsAndRetainsOldKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	oldPublic := f.generate(t, "api")
	f.set(t, "api", "A", "1")
	f.set(t, "api", "B", "2")
	oldPrivate := f.keys.byPublic["api"][oldPublic]

	res, err := f.service.RotateKeypair("api")
	if err != nil {
		t.Fatalf("RotateKeypair: %v", err)
	}
	newPublic := res.Keypair.PublicKey
	if newPublic == oldPublic || f.store.groups["api"].PublicKey != newPublic {
		t.Errorf("public key not replaced")
	}
	want := []secrets.Reference{{Group: "api", Key: "A"}, {Group: "api", Key: "B"}}
	if !slices.Equal(res.Secrets, want) {
		t.Errorf("Secrets = %v, want %v", res.Secrets, want)
	}
	if f.keys.byPublic["api"][oldPublic] != oldPrivate {
		t.Error("old private key was not retained")
	}
	for key, plaintext := range map[string]string{"A": "1", "B": "2"} {
		got, err := f.service.GetSecret("api", key)
		if err != nil || got.Value != plaintext {
			t.Errorf("Get %s after rotation = %q, %v", key, got.Value, err)
		}
	}
}

// TestRotateFailuresLeaveStoreUnchanged verifies each rotation failure leaves
// the old public key and ciphertext in place.
func TestRotateFailuresLeaveStoreUnchanged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		setup   func(*fixture)
		wantErr string
		target  error
	}{
		{
			name:    "missing private key",
			setup:   func(f *fixture) { delete(f.keys.byPublic, "api") },
			wantErr: "not available",
		},
		{
			name: "plaintext value",
			setup: func(f *fixture) {
				group := f.store.groups["api"]
				group.Values["PLAIN"] = "value"
				f.store.put(group)
			},
			wantErr: "not encrypted",
		},
		{
			name: "shadowing override",
			setup: func(f *fixture) {
				group := f.store.groups["api"]
				f.keys.overrides["api"] = secrets.PrivateKey{
					Value:  f.keys.byPublic["api"][group.PublicKey],
					Origin: "ENVX_PRIVATE_KEY_API",
				}
			},
			wantErr: "ENVX_PRIVATE_KEY_API",
		},
		{
			name: "retention failure",
			setup: func(f *fixture) {
				f.keys.retainErr = errors.New("disk full")
			},
			wantErr: "disk full",
		},
		{
			name: "concurrent change",
			setup: func(f *fixture) {
				f.store.beforeCommit = func() {
					f.store.revisions["api"]++
				}
			},
			target: secrets.ErrConflict,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			oldPublic := f.generate(t, "api")
			f.set(t, "api", "A", "1")
			tt.setup(f)
			before := f.store.groups["api"]

			_, err := f.service.RotateKeypair("api")
			if err == nil {
				t.Fatal("RotateKeypair succeeded, want error")
			}
			if tt.target != nil && !errors.Is(err, tt.target) {
				t.Errorf("error = %v, want %v", err, tt.target)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
			after := f.store.groups["api"]
			if after.PublicKey != oldPublic || after.Values["A"] != before.Values["A"] {
				t.Error("store changed after failed rotation")
			}
			if tt.name == "shadowing override" && len(f.keys.byPublic["api"]) != 1 {
				t.Error("retained a new key despite a shadowing override")
			}
		})
	}
}

// TestRotatePreservesGroupCipher verifies RotateKeypair keeps the group's
// current cipher even when the workspace target cipher is different.
func TestRotatePreservesGroupCipher(t *testing.T) {
	t.Parallel()
	f := newMultiCipherFixture(t, age.Algorithm)
	oldPublic := f.seedGroup(t, "legacy", naclbox.Cipher{})
	f.set(t, "legacy", "A", "1")
	f.set(t, "legacy", "B", "2")
	oldPrivate := f.keys.byPublic["legacy"][oldPublic]

	res, err := f.service.RotateKeypair("legacy")
	if err != nil {
		t.Fatalf("RotateKeypair: %v", err)
	}
	newPublic := res.Keypair.PublicKey
	if newPublic == oldPublic {
		t.Fatal("public key was not replaced")
	}
	if !strings.HasPrefix(newPublic, "nacl-box-public-key:") {
		t.Errorf("rotated public key = %q, want nacl-box prefix", newPublic)
	}
	if f.keys.byPublic["legacy"][oldPublic] != oldPrivate {
		t.Error("old private key was not retained")
	}
	for key, plaintext := range map[string]string{"A": "1", "B": "2"} {
		if stored := f.stored("legacy", key); !strings.HasPrefix(
			stored, "encrypted-nacl-box:",
		) {
			t.Errorf("stored %s = %q, want nacl-box envelope", key, stored)
		}
		got, err := f.service.GetSecret("legacy", key)
		if err != nil || got.Value != plaintext {
			t.Errorf("GetSecret(%s) = %q, %v", key, got.Value, err)
		}
	}
}

// TestRotateRejectsUnsupportedOrMismatchedCipher verifies RotateKeypair fails
// cleanly without changing the store or retaining keys when the group's public
// key or any stored envelope has an unsupported or mismatched algorithm.
func TestRotateRejectsUnsupportedOrMismatchedCipher(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		setup   func(*testing.T, *fixture)
		wantErr string
	}{
		{
			name: "unsupported public key",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				f.store.put(secrets.Group{
					Name:      "legacy",
					PublicKey: "rot13-public-key:abc",
					Values:    map[string]string{"A": "encrypted-age-pq1:AAEC"},
				})
			},
			wantErr: "unsupported public key",
		},
		{
			name: "envelope disagrees with group public key",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				pub := f.seedGroup(t, "legacy", naclbox.Cipher{})
				f.store.put(secrets.Group{
					Name:      "legacy",
					PublicKey: pub,
					Values:    map[string]string{"A": "encrypted-age-pq1:AAEC"},
				})
			},
			wantErr: "group's public key uses",
		},
		{
			name: "unsupported envelope algorithm",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				pub := f.seedGroup(t, "legacy", naclbox.Cipher{})
				f.store.put(secrets.Group{
					Name:      "legacy",
					PublicKey: pub,
					Values:    map[string]string{"A": "encrypted-rot13:AAEC"},
				})
			},
			wantErr: `unsupported algorithm "rot13"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newMultiCipherFixture(t, age.Algorithm)
			tt.setup(t, f)
			before := f.store.groups["legacy"]
			beforeKeys := len(f.keys.byPublic["legacy"])

			_, err := f.service.RotateKeypair("legacy")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("RotateKeypair error = %v, want %q", err, tt.wantErr)
			}
			after := f.store.groups["legacy"]
			if after.PublicKey != before.PublicKey ||
				!mapsEqual(after.Values, before.Values) {
				t.Error("store changed after failed rotation")
			}
			if len(f.keys.byPublic["legacy"]) != beforeKeys {
				t.Error("retained new key after failed rotation")
			}
		})
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
