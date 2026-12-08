package secrets_test

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	"github.com/go-envx/envx/v2/app/internal/core/secrets/keyring"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/naclbox"
	"github.com/go-envx/envx/v2/app/internal/lib/filex"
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

	res, err := f.service.RotateKeypair("api", "")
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
		name         string
		setup        func(*fixture)
		wantErr      string
		target       error
		wantRestores int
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
			target:       secrets.ErrConflict,
			wantRestores: 1,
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

			_, err := f.service.RotateKeypair("api", "")
			if err == nil {
				t.Fatal("RotateKeypair succeeded, want error")
			}
			if tt.target != nil && !errors.Is(err, tt.target) {
				t.Errorf("error = %v, want %v", err, tt.target)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
			if f.keys.restores != tt.wantRestores {
				t.Errorf("restores = %d, want %d", f.keys.restores, tt.wantRestores)
			}
			if tt.wantRestores == 0 && strings.Contains(err.Error(), "restored group") {
				t.Errorf("error = %q, must not claim restore", err.Error())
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

// TestRotateUsesTargetCipherByDefault verifies RotateKeypair with an empty
// algorithm uses the workspace target cipher, migrating or keeping as needed.
func TestRotateUsesTargetCipherByDefault(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		target        string
		from          secrets.Cipher
		wantPubPrefix string
		wantEnvPrefix string
	}{
		{
			name:          "nacl-box under age-pq1 target migrates to age-pq1",
			target:        age.Algorithm,
			from:          naclbox.Cipher{},
			wantPubPrefix: "age-pq1-public-key:",
			wantEnvPrefix: "encrypted-age-pq1:",
		},
		{
			name:          "age-pq1 under nacl-box target migrates to nacl-box",
			target:        naclbox.Algorithm,
			from:          age.Cipher{},
			wantPubPrefix: "nacl-box-public-key:",
			wantEnvPrefix: "encrypted-nacl-box:",
		},
		{
			name:          "nacl-box under nacl-box target stays nacl-box",
			target:        naclbox.Algorithm,
			from:          naclbox.Cipher{},
			wantPubPrefix: "nacl-box-public-key:",
			wantEnvPrefix: "encrypted-nacl-box:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newMultiCipherFixture(t, tt.target)
			oldPublic := f.seedGroup(t, "legacy", tt.from)
			f.set(t, "legacy", "A", "1")
			f.set(t, "legacy", "B", "2")
			oldPrivate := f.keys.byPublic["legacy"][oldPublic]

			res, err := f.service.RotateKeypair("legacy", "")
			if err != nil {
				t.Fatalf("RotateKeypair: %v", err)
			}
			if res.PreviousAlgorithm != tt.from.Algorithm() ||
				res.Algorithm != tt.target {
				t.Errorf(
					"algorithms = (%q -> %q), want (%q -> %q)",
					res.PreviousAlgorithm, res.Algorithm,
					tt.from.Algorithm(), tt.target,
				)
			}
			newPublic := res.Keypair.PublicKey
			if newPublic == oldPublic {
				t.Fatal("public key was not replaced")
			}
			if !strings.HasPrefix(newPublic, tt.wantPubPrefix) {
				t.Errorf(
					"rotated public key = %q, want prefix %q",
					newPublic, tt.wantPubPrefix,
				)
			}
			if f.keys.byPublic["legacy"][oldPublic] != oldPrivate {
				t.Error("old private key was not retained")
			}
			for key, plaintext := range map[string]string{"A": "1", "B": "2"} {
				if stored := f.stored("legacy", key); !strings.HasPrefix(
					stored, tt.wantEnvPrefix,
				) {
					t.Errorf(
						"stored %s = %q, want prefix %q",
						key, stored, tt.wantEnvPrefix,
					)
				}
				got, err := f.service.GetSecret("legacy", key)
				if err != nil || got.Value != plaintext {
					t.Errorf("GetSecret(%s) = %q, %v", key, got.Value, err)
				}
			}
		})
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
					Values:    map[string]string{"A": "encrypted-age-pq1:00000000:AAEC"},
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
					Values:    map[string]string{"A": "encrypted-age-pq1:00000000:AAEC"},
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
					Values:    map[string]string{"A": "encrypted-rot13:00000000:AAEC"},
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

			_, err := f.service.RotateKeypair("legacy", "")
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

// recordingKeys wraps a secrets.Keys to record Retained/Restored pairs and
// inject Resolve or Restore failures in rotation tests.
type recordingKeys struct {
	inner          secrets.Keys
	retained       []crypt.Keypair
	restored       []crypt.Keypair
	retainedAt     []time.Time
	restoredAt     []time.Time
	afterRetainErr error
	restoreErr     error
	onVerify       func() (secrets.PrivateKey, error)
	resolveCalls   int
	verifyOnCallN  int
}

func (k *recordingKeys) Location() string { return k.inner.Location() }

func (k *recordingKeys) Resolve(group, publicKey string) (secrets.PrivateKey, error) {
	k.resolveCalls++
	if k.onVerify != nil && k.resolveCalls == k.verifyOnCallN {
		return k.onVerify()
	}
	return k.inner.Resolve(group, publicKey)
}

func (k *recordingKeys) Retain(group string, pair crypt.Keypair, at time.Time) error {
	if err := k.inner.Retain(group, pair, at); err != nil {
		return err
	}
	k.retained = append(k.retained, pair)
	k.retainedAt = append(k.retainedAt, at)
	if k.afterRetainErr != nil {
		return k.afterRetainErr
	}
	return nil
}

func (k *recordingKeys) Restore(group string, pair crypt.Keypair, at time.Time) error {
	if k.restoreErr != nil {
		return k.restoreErr
	}
	if err := k.inner.Restore(group, pair, at); err != nil {
		return err
	}
	k.restored = append(k.restored, pair)
	k.restoredAt = append(k.restoredAt, at)
	return nil
}

// newKeyringRotationFixture builds a service backed by a real keyring file,
// a recordingKeys wrapper, and an in-memory store seeded with one secret.
func newKeyringRotationFixture(t *testing.T) (
	svc *secrets.Service,
	store *memStore,
	keys *recordingKeys,
	envPath string,
	oldPublic string,
) {
	t.Helper()
	envPath = filepath.Join(t.TempDir(), "envx.local.env")
	repo, err := keyring.New(envPath, nil)
	if err != nil {
		t.Fatalf("keyring.New: %v", err)
	}
	keys = &recordingKeys{inner: repo}
	store = newMemStore()
	ciphers, err := secrets.NewCiphers(age.Algorithm, age.Cipher{})
	if err != nil {
		t.Fatalf("NewCiphers: %v", err)
	}
	svc, err = secrets.New(store, keys, ciphers)
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	gen, err := svc.GenerateKeypair("api", "")
	if err != nil {
		t.Fatalf("GenerateKeypair: %v", err)
	}
	if _, err := svc.SetSecret("api", "A", plaintextOf("1")); err != nil {
		t.Fatalf("SetSecret: %v", err)
	}
	return svc, store, keys, envPath, gen.Keypair.PublicKey
}

// TestRotateRestoresOldKeyWhenCommitFailsWithoutWriting verifies that when
// Commit fails without replacing secrets.yaml, the old private key is appended
// back as active and the group remains decryptable.
func TestRotateRestoresOldKeyWhenCommitFailsWithoutWriting(t *testing.T) {
	t.Parallel()
	svc, store, keys, envPath, oldPublic := newKeyringRotationFixture(t)
	commitErr := errors.New("permission denied")
	store.commitErr = commitErr

	_, err := svc.RotateKeypair("api", "")
	if err == nil {
		t.Fatal("RotateKeypair succeeded, want error")
	}
	if len(keys.retainedAt) == 0 || len(keys.restoredAt) != 1 ||
		!keys.restoredAt[0].Equal(keys.retainedAt[len(keys.retainedAt)-1]) {
		t.Errorf(
			"restore time %v, want exactly the abandoned key's retain time (retained %v)",
			keys.restoredAt, keys.retainedAt,
		)
	}
	if !errors.Is(err, commitErr) {
		t.Errorf("error = %v, want wrapped %v", err, commitErr)
	}
	if !strings.Contains(err.Error(), "restored group") {
		t.Errorf("error = %q, want restore note", err.Error())
	}

	got, err := svc.GetSecret("api", "A")
	if err != nil || got.Value != "1" {
		t.Fatalf("GetSecret after failed commit = %q, %v; want 1", got.Value, err)
	}
	if store.groups["api"].PublicKey != oldPublic {
		t.Errorf("stored public key = %q, want %q", store.groups["api"].PublicKey, oldPublic)
	}

	raw, err := filex.Read(envPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	createdRe := regexp.MustCompile(
		`(?m)^# created at \d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\n` +
			`ENVX_PRIVATE_KEY_API=(\S+)$`,
	)
	restoredRe := regexp.MustCompile(
		`(?m)^# restored at \d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} ` +
			`after a failed rotation\nENVX_PRIVATE_KEY_API=(\S+)$`,
	)
	createdMatch := createdRe.FindStringSubmatch(content)
	restoredMatch := restoredRe.FindStringSubmatch(content)
	if len(createdMatch) < 2 || len(restoredMatch) < 2 {
		t.Fatalf("missing expected comments in:\n%s", content)
	}
	if restoredMatch[1] != createdMatch[1] {
		t.Errorf(
			"restored key = %q, want original key %q",
			restoredMatch[1], createdMatch[1],
		)
	}
}

// TestRotateWarnsWithoutRestoreWhenCommitLandsThenFails verifies that when
// Commit writes the replacement and then fails (for example on SyncDir),
// RotateKeypair keeps the new key active, does not restore, and warns.
func TestRotateWarnsWithoutRestoreWhenCommitLandsThenFails(t *testing.T) {
	t.Parallel()
	svc, store, keys, envPath, oldPublic := newKeyringRotationFixture(t)
	syncErr := errors.New("sync directory failed")
	store.afterCommit = func() error { return syncErr }

	res, err := svc.RotateKeypair("api", "")
	if err != nil {
		t.Fatalf("RotateKeypair: %v", err)
	}
	if res.Keypair.PublicKey == oldPublic {
		t.Error("public key was not updated")
	}
	if len(keys.restored) != 0 {
		t.Errorf("Restore called %d times, want 0", len(keys.restored))
	}
	for _, want := range []string{"may not be durable", syncErr.Error()} {
		if !strings.Contains(res.Warning, want) {
			t.Errorf("Warning = %q, want %q", res.Warning, want)
		}
	}

	raw, err := filex.Read(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "# restored at") {
		t.Errorf("unexpected restore entry in env file:\n%s", raw)
	}
	got, err := svc.GetSecret("api", "A")
	if err != nil || got.Value != "1" {
		t.Fatalf("GetSecret after landed commit = %q, %v; want 1", got.Value, err)
	}
}

// TestRotateDoesNotRestoreWhenVerifyOutcomeUncertain verifies that when
// post-Commit Read fails or sees an unexpected public key, no restore happens
// and the error names both public keys without leaking private keys.
func TestRotateDoesNotRestoreWhenVerifyOutcomeUncertain(t *testing.T) {
	t.Parallel()

	readErr := errors.New("disk read error")
	commitErr := errors.New("commit failed")

	tests := []struct {
		name         string
		setup        func(store *memStore)
		wantErrIs    []error
		wantSubstr   []string
		forbidSubstr []string
	}{
		{
			name: "re-read fails",
			setup: func(store *memStore) {
				store.beforeCommit = func() {
					store.readErr = readErr
				}
			},
			wantErrIs:  []error{commitErr, readErr},
			wantSubstr: []string{"whichever matches"},
		},
		{
			name: "stored key matches neither",
			setup: func(store *memStore) {
				store.beforeCommit = func() {
					g := store.groups["api"]
					g.PublicKey = "age-pq1-public-key:age1pq1someoneelse"
					store.groups["api"] = g
				}
			},
			wantErrIs: []error{commitErr},
			wantSubstr: []string{
				"changed concurrently",
				"age-pq1-public-key:age1pq1someoneelse",
				"neither local key",
			},
			forbidSubstr: []string{"whichever matches"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			svc, store, keys, envPath, oldPublic := newKeyringRotationFixture(t)
			store.commitErr = commitErr
			tt.setup(store)

			_, err := svc.RotateKeypair("api", "")
			if err == nil {
				t.Fatal("RotateKeypair succeeded, want error")
			}
			for _, target := range tt.wantErrIs {
				if !errors.Is(err, target) {
					t.Errorf("error = %v, want %v", err, target)
				}
			}
			if len(keys.restored) != 0 {
				t.Errorf("Restore called %d times, want 0", len(keys.restored))
			}
			raw, readFileErr := filex.Read(envPath)
			if readFileErr != nil {
				t.Fatal(readFileErr)
			}
			if strings.Contains(string(raw), "# restored at") {
				t.Errorf("unexpected restore entry in env file:\n%s", raw)
			}

			oldPair := keys.retained[0]
			newPair := keys.retained[1]
			wantAll := append([]string{oldPublic, newPair.PublicKey}, tt.wantSubstr...)
			for _, wantPub := range wantAll {
				if !strings.Contains(err.Error(), wantPub) {
					t.Errorf("error = %q, want %q", err.Error(), wantPub)
				}
			}
			for _, forbid := range tt.forbidSubstr {
				if strings.Contains(err.Error(), forbid) {
					t.Errorf("error = %q, must not contain %q", err.Error(), forbid)
				}
			}
			for _, secretPriv := range []string{oldPair.PrivateKey, newPair.PrivateKey} {
				if strings.Contains(err.Error(), secretPriv) {
					t.Errorf("error leaked private key material")
				}
			}
		})
	}
}

// TestRotateReportsManualRecoveryWhenRestoreFails verifies that when Restore
// fails after a failed Commit, both errors are joined and the message tells
// the developer how to restore the old key by hand.
func TestRotateReportsManualRecoveryWhenRestoreFails(t *testing.T) {
	t.Parallel()
	svc, store, keys, _, _ := newKeyringRotationFixture(t)
	commitErr := errors.New("commit failed")
	restoreErr := errors.New("read-only key file")
	store.commitErr = commitErr
	keys.restoreErr = restoreErr

	_, err := svc.RotateKeypair("api", "")
	if err == nil {
		t.Fatal("RotateKeypair succeeded, want error")
	}
	if !errors.Is(err, commitErr) {
		t.Errorf("error = %v, want %v", err, commitErr)
	}
	if !errors.Is(err, restoreErr) {
		t.Errorf("error = %v, want %v", err, restoreErr)
	}
	for _, want := range []string{
		keys.Location(),
		"in an earlier entry",
		"moved below the new entry by hand",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	}
	for _, pair := range keys.retained {
		if strings.Contains(err.Error(), pair.PrivateKey) {
			t.Errorf("error leaked private key material")
		}
	}
}

// TestRotateRestoresOldKeyWhenRetainFailsAfterWriting verifies that when
// Retain writes the new key and then returns an error (such as a failed Sync or
// Close), RotateKeypair restores the old key so the group remains decryptable.
func TestRotateRestoresOldKeyWhenRetainFailsAfterWriting(t *testing.T) {
	t.Parallel()
	svc, store, keys, envPath, oldPublic := newKeyringRotationFixture(t)
	syncErr := errors.New("sync failed")
	keys.afterRetainErr = syncErr

	_, err := svc.RotateKeypair("api", "")
	if err == nil {
		t.Fatal("RotateKeypair succeeded, want error")
	}
	if !errors.Is(err, syncErr) {
		t.Errorf("error = %v, want %v", err, syncErr)
	}
	if !strings.Contains(err.Error(), "restored group") {
		t.Errorf("error = %q, want restore note", err.Error())
	}
	if len(keys.restored) != 1 || keys.restored[0].PublicKey != oldPublic {
		t.Errorf("restored = %+v, want old key %q", keys.restored, oldPublic)
	}
	if store.groups["api"].PublicKey != oldPublic {
		t.Errorf("store public key changed to %q", store.groups["api"].PublicKey)
	}
	raw, readErr := filex.Read(envPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(raw), "# restored at ") {
		t.Errorf("env file missing restore comment:\n%s", raw)
	}
	got, getErr := svc.GetSecret("api", "A")
	if getErr != nil || got.Value != "1" {
		t.Fatalf("GetSecret after Retain sync failure = %q, %v", got.Value, getErr)
	}
}

// TestRotateRestoresOldKeyWhenPostRetainVerificationFails verifies that when
// post-Retain Resolve fails or sees a shadowed key, the old key is restored.
func TestRotateRestoresOldKeyWhenPostRetainVerificationFails(t *testing.T) {
	t.Parallel()

	verifyErr := errors.New("env parse failed")
	tests := []struct {
		name     string
		onVerify func() (secrets.PrivateKey, error)
		wantErr  string
	}{
		{
			name: "resolve fails",
			onVerify: func() (secrets.PrivateKey, error) {
				return secrets.PrivateKey{}, verifyErr
			},
			wantErr: verifyErr.Error(),
		},
		{
			name: "shadowing override appears",
			onVerify: func() (secrets.PrivateKey, error) {
				return secrets.PrivateKey{
					Value:  "age-pq1-private-key:shadow",
					Origin: "ENVX_PRIVATE_KEY_API",
				}, nil
			},
			wantErr: "ENVX_PRIVATE_KEY_API",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			svc, store, keys, envPath, oldPublic := newKeyringRotationFixture(t)
			// GenerateKeypair + SetSecret + initial Resolve in RotateKeypair:
			// verify call happens right after Retain on the next Resolve.
			keys.verifyOnCallN = keys.resolveCalls + 2
			keys.onVerify = tt.onVerify

			_, err := svc.RotateKeypair("api", "")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("RotateKeypair error = %v, want %q", err, tt.wantErr)
			}
			if len(keys.restored) != 1 || keys.restored[0].PublicKey != oldPublic {
				t.Errorf("restored = %+v, want old key %q", keys.restored, oldPublic)
			}
			if store.groups["api"].PublicKey != oldPublic {
				t.Errorf("store public key changed to %q", store.groups["api"].PublicKey)
			}
			raw, readErr := filex.Read(envPath)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !strings.Contains(string(raw), "# restored at ") {
				t.Errorf("env file missing restore comment:\n%s", raw)
			}
			got, getErr := svc.GetSecret("api", "A")
			if getErr != nil || got.Value != "1" {
				t.Fatalf("GetSecret after verification failure = %q, %v", got.Value, getErr)
			}
		})
	}
}

// TestRotateMigratesCipher verifies RotateKeypair honors an explicit cipher
// override (whether migrating to another algorithm or preserving a legacy
// algorithm despite a different workspace target).
func TestRotateMigratesCipher(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		target        string
		from          secrets.Cipher
		to            string
		wantPubPrefix string
		wantEnvPrefix string
	}{
		{
			name:          "nacl-box to age-pq1",
			target:        age.Algorithm,
			from:          naclbox.Cipher{},
			to:            age.Algorithm,
			wantPubPrefix: "age-pq1-public-key:",
			wantEnvPrefix: "encrypted-age-pq1:",
		},
		{
			name:          "age-pq1 to nacl-box",
			target:        age.Algorithm,
			from:          age.Cipher{},
			to:            naclbox.Algorithm,
			wantPubPrefix: "nacl-box-public-key:",
			wantEnvPrefix: "encrypted-nacl-box:",
		},
		{
			name:          "age-pq1 to age-pq1",
			target:        age.Algorithm,
			from:          age.Cipher{},
			to:            age.Algorithm,
			wantPubPrefix: "age-pq1-public-key:",
			wantEnvPrefix: "encrypted-age-pq1:",
		},
		{
			name:          "nacl-box to nacl-box under age-pq1 target",
			target:        age.Algorithm,
			from:          naclbox.Cipher{},
			to:            naclbox.Algorithm,
			wantPubPrefix: "nacl-box-public-key:",
			wantEnvPrefix: "encrypted-nacl-box:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newMultiCipherFixture(t, tt.target)
			oldPublic := f.seedGroup(t, "api", tt.from)
			f.set(t, "api", "A", "1")
			f.set(t, "api", "B", "2")
			oldPrivate := f.keys.byPublic["api"][oldPublic]

			res, err := f.service.RotateKeypair("api", tt.to)
			if err != nil {
				t.Fatalf("RotateKeypair(%q): %v", tt.to, err)
			}
			if res.PreviousAlgorithm != tt.from.Algorithm() ||
				res.Algorithm != tt.to {
				t.Errorf(
					"algorithms = (%q -> %q), want (%q -> %q)",
					res.PreviousAlgorithm, res.Algorithm,
					tt.from.Algorithm(), tt.to,
				)
			}
			newPublic := res.Keypair.PublicKey
			if newPublic == oldPublic {
				t.Fatal("public key was not replaced")
			}
			if !strings.HasPrefix(newPublic, tt.wantPubPrefix) {
				t.Errorf(
					"public key = %q, want prefix %q", newPublic, tt.wantPubPrefix,
				)
			}
			if f.keys.byPublic["api"][oldPublic] != oldPrivate {
				t.Error("old private key was not retained")
			}
			for key, plaintext := range map[string]string{"A": "1", "B": "2"} {
				stored := f.stored("api", key)
				if !strings.HasPrefix(stored, tt.wantEnvPrefix) {
					t.Errorf(
						"stored %s = %q, want prefix %q",
						key, stored, tt.wantEnvPrefix,
					)
				}
				got, err := f.service.GetSecret("api", key)
				if err != nil || got.Value != plaintext {
					t.Errorf(
						"GetSecret(%s) = %q, %v; want %q",
						key, got.Value, err, plaintext,
					)
				}
			}
		})
	}
}

// TestRotateRejectsUnknownAlgorithm verifies an unknown target algorithm fails
// before anything is read from or written to the store or keyring.
func TestRotateRejectsUnknownAlgorithm(t *testing.T) {
	t.Parallel()
	f := newMultiCipherFixture(t, age.Algorithm)
	oldPublic := f.generate(t, "api")
	f.set(t, "api", "A", "1")
	before := f.store.groups["api"]
	commitsBefore := f.store.commits
	keysBefore := len(f.keys.byPublic["api"])

	_, err := f.service.RotateKeypair("api", "rot13")
	if err == nil {
		t.Fatal("RotateKeypair(rot13) succeeded, want error")
	}
	for _, want := range []string{
		`unsupported cipher algorithm: "rot13"`,
		"age-pq1, nacl-box",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	}
	after := f.store.groups["api"]
	if after.PublicKey != oldPublic || !mapsEqual(after.Values, before.Values) {
		t.Error("store changed after unknown algorithm error")
	}
	if f.store.commits != commitsBefore {
		t.Errorf("commits = %d, want %d", f.store.commits, commitsBefore)
	}
	if len(f.keys.byPublic["api"]) != keysBefore {
		t.Errorf(
			"retained keys = %d, want %d", len(f.keys.byPublic["api"]), keysBefore,
		)
	}
	if f.keys.restores != 0 {
		t.Errorf("restores = %d, want 0", f.keys.restores)
	}
}

// TestRotateCrossCipherRestorePreservesOldKey verifies that when a
// cross-cipher rotation fails at Commit, the old cipher's private key is
// restored and the group stays decryptable.
func TestRotateCrossCipherRestorePreservesOldKey(t *testing.T) {
	t.Parallel()
	envPath := filepath.Join(t.TempDir(), "envx.local.env")
	repo, err := keyring.New(envPath, nil)
	if err != nil {
		t.Fatalf("keyring.New: %v", err)
	}
	store := newMemStore()
	ciphers, err := secrets.NewCiphers(
		age.Algorithm, age.Cipher{}, naclbox.Cipher{},
	)
	if err != nil {
		t.Fatalf("NewCiphers: %v", err)
	}
	svc, err := secrets.New(store, repo, ciphers)
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	if _, err := svc.GenerateKeypair("api", age.Algorithm); err != nil {
		t.Fatalf("GenerateKeypair: %v", err)
	}
	if _, err := svc.SetSecret("api", "A", plaintextOf("1")); err != nil {
		t.Fatalf("SetSecret: %v", err)
	}

	commitErr := errors.New("permission denied")
	store.commitErr = commitErr
	_, err = svc.RotateKeypair("api", naclbox.Algorithm)
	if !errors.Is(err, commitErr) {
		t.Fatalf("error = %v, want wrapped %v", err, commitErr)
	}
	if !strings.Contains(err.Error(), "restored group") {
		t.Errorf("error = %q, want restore note", err.Error())
	}

	got, err := svc.GetSecret("api", "A")
	if err != nil || got.Value != "1" {
		t.Fatalf("GetSecret after failed cross-cipher commit = %q, %v", got.Value, err)
	}
	raw, err := filex.Read(envPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	createdRe := regexp.MustCompile(
		`(?m)^# created at \d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\n` +
			`ENVX_PRIVATE_KEY_API=(\S+)$`,
	)
	restoredRe := regexp.MustCompile(
		`(?m)^# restored at \d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} ` +
			`after a failed rotation\nENVX_PRIVATE_KEY_API=(\S+)$`,
	)
	createdMatch := createdRe.FindStringSubmatch(content)
	restoredMatch := restoredRe.FindStringSubmatch(content)
	if len(createdMatch) < 2 || len(restoredMatch) < 2 {
		t.Fatalf("missing expected comments in:\n%s", content)
	}
	if restoredMatch[1] != createdMatch[1] {
		t.Errorf(
			"restored key = %q, want original key %q",
			restoredMatch[1], createdMatch[1],
		)
	}
}

// TestRotateKeypairsAllSucceed verifies RotateKeypairs rotates multiple groups
// in order and applies an explicit cipher override to every group.
func TestRotateKeypairsAllSucceed(t *testing.T) {
	t.Parallel()
	f := newMultiCipherFixture(t, age.Algorithm)
	groups := []string{"alpha", "beta", "gamma"}
	oldPubs := make(map[string]string, len(groups))
	for _, g := range groups {
		oldPubs[g] = f.generate(t, g)
		f.set(t, g, "SECRET", "val-"+g)
	}

	res, err := f.service.RotateKeypairs(groups, naclbox.Algorithm)
	if err != nil {
		t.Fatalf("RotateKeypairs: %v", err)
	}
	if len(res.Failed) != 0 {
		t.Errorf("Failed = %v, want empty", res.Failed)
	}
	if len(res.Rotated) != len(groups) {
		t.Fatalf("len(Rotated) = %d, want %d", len(res.Rotated), len(groups))
	}
	for i, g := range groups {
		if res.Rotated[i].Keypair.Group != g {
			t.Errorf(
				"Rotated[%d].Group = %q, want %q", i, res.Rotated[i].Keypair.Group, g,
			)
		}
		if res.Rotated[i].Keypair.PublicKey == oldPubs[g] {
			t.Errorf("group %q public key was not replaced", g)
		}
		if res.Rotated[i].Algorithm != naclbox.Algorithm {
			t.Errorf(
				"group %q Algorithm = %q, want %q",
				g, res.Rotated[i].Algorithm, naclbox.Algorithm,
			)
		}
		got, err := f.service.GetSecret(g, "SECRET")
		if err != nil || got.Value != "val-"+g {
			t.Errorf("GetSecret(%s/SECRET) = %q, %v", g, got.Value, err)
		}
	}
}

// TestRotateKeypairsContinuesPastFailures verifies missing keys, shadowed keys,
// and plaintext values fail only their own groups while healthy groups rotate.
func TestRotateKeypairsContinuesPastFailures(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	healthy := []string{"first", "last"}
	oldPubs := make(map[string]string)
	for _, g := range append(slices.Clone(healthy), "missing", "shadowed", "plain") {
		oldPubs[g] = f.generate(t, g)
		f.set(t, g, "K", "v-"+g)
	}
	delete(f.keys.byPublic, "missing")
	f.keys.overrides["shadowed"] = secrets.PrivateKey{
		Value:  f.keys.byPublic["shadowed"][oldPubs["shadowed"]],
		Origin: "ENVX_PRIVATE_KEY_SHADOWED",
	}
	plainGroup := f.store.groups["plain"]
	plainGroup.Values["RAW"] = "plaintext"
	f.store.put(plainGroup)

	input := []string{"first", "missing", "shadowed", "plain", "last"}
	res, err := f.service.RotateKeypairs(input, "")
	if err == nil {
		t.Fatal("RotateKeypairs succeeded, want error")
	}
	if len(res.Rotated) != 2 ||
		res.Rotated[0].Keypair.Group != "first" ||
		res.Rotated[1].Keypair.Group != "last" {
		t.Fatalf("rotated groups = %+v, want [first, last]", res.Rotated)
	}
	wantFailed := []string{"missing", "shadowed", "plain"}
	if !slices.Equal(res.Failed, wantFailed) {
		t.Errorf("Failed = %v, want %v", res.Failed, wantFailed)
	}
	for _, g := range healthy {
		if f.store.groups[g].PublicKey == oldPubs[g] {
			t.Errorf("healthy group %q was not rotated", g)
		}
		got, getErr := f.service.GetSecret(g, "K")
		if getErr != nil || got.Value != "v-"+g {
			t.Errorf("GetSecret(%s/K) = %q, %v", g, got.Value, getErr)
		}
	}
	for _, g := range wantFailed {
		if f.store.groups[g].PublicKey != oldPubs[g] {
			t.Errorf("failed group %q public key changed", g)
		}
	}
	for _, want := range []string{"missing:", "shadowed:", "plain:"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	}
}

// TestRotateKeypairsCommitFailureRestoresOnlyFailedGroup verifies a Commit
// failure on one group restores only that group's old key while others rotate.
func TestRotateKeypairsCommitFailureRestoresOnlyFailedGroup(t *testing.T) {
	t.Parallel()
	envPath := filepath.Join(t.TempDir(), "envx.local.env")
	repo, err := keyring.New(envPath, nil)
	if err != nil {
		t.Fatalf("keyring.New: %v", err)
	}
	store := newMemStore()
	ciphers, err := secrets.NewCiphers(age.Algorithm, age.Cipher{})
	if err != nil {
		t.Fatalf("NewCiphers: %v", err)
	}
	svc, err := secrets.New(store, repo, ciphers)
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}

	oldPubs := make(map[string]string, 3)
	for _, g := range []string{"alpha", "broken", "beta"} {
		gen, genErr := svc.GenerateKeypair(g, "")
		if genErr != nil {
			t.Fatalf("GenerateKeypair(%s): %v", g, genErr)
		}
		oldPubs[g] = gen.Keypair.PublicKey
		if _, setErr := svc.SetSecret(g, "A", plaintextOf("v-"+g)); setErr != nil {
			t.Fatalf("SetSecret(%s): %v", g, setErr)
		}
	}

	store.commitErrFor = map[string]error{"broken": secrets.ErrConflict}
	res, rotErr := svc.RotateKeypairs([]string{"alpha", "broken", "beta"}, "")
	if !errors.Is(rotErr, secrets.ErrConflict) {
		t.Fatalf("error = %v, want %v", rotErr, secrets.ErrConflict)
	}
	if len(res.Rotated) != 2 ||
		res.Rotated[0].Keypair.Group != "alpha" ||
		res.Rotated[1].Keypair.Group != "beta" {
		t.Fatalf("rotated = %+v, want [alpha, beta]", res.Rotated)
	}
	if !slices.Equal(res.Failed, []string{"broken"}) {
		t.Errorf("Failed = %v, want [broken]", res.Failed)
	}
	if store.groups["broken"].PublicKey != oldPubs["broken"] {
		t.Errorf("broken public key changed after failed commit")
	}
	for _, g := range []string{"alpha", "beta"} {
		if store.groups[g].PublicKey == oldPubs[g] {
			t.Errorf("group %q public key was not rotated", g)
		}
	}
	for _, g := range []string{"alpha", "broken", "beta"} {
		got, getErr := svc.GetSecret(g, "A")
		if getErr != nil || got.Value != "v-"+g {
			t.Errorf("GetSecret(%s/A) = %q, %v", g, got.Value, getErr)
		}
	}
	raw, readErr := filex.Read(envPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Count(string(raw), "# restored at ") != 1 {
		t.Errorf("expected 1 restore entry in env file:\n%s", raw)
	}
}

// TestRotateKeypairsDeduplicatesAndNormalizes verifies duplicate or mixed-case
// group names normalize to lowercase and rotate only once in first-seen order.
func TestRotateKeypairsDeduplicatesAndNormalizes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.generate(t, "api")
	f.generate(t, "shared")
	commitsBefore := f.store.commits

	res, err := f.service.RotateKeypairs(
		[]string{"API", "shared", "api", "Shared"}, "",
	)
	if err != nil {
		t.Fatalf("RotateKeypairs: %v", err)
	}
	if len(res.Failed) != 0 {
		t.Errorf("Failed = %v, want empty", res.Failed)
	}
	if len(res.Rotated) != 2 {
		t.Fatalf("len(Rotated) = %d, want 2", len(res.Rotated))
	}
	if res.Rotated[0].Keypair.Group != "api" ||
		res.Rotated[1].Keypair.Group != "shared" {
		t.Errorf("groups = [%s, %s], want [api, shared]",
			res.Rotated[0].Keypair.Group, res.Rotated[1].Keypair.Group)
	}
	if f.store.commits-commitsBefore != 2 {
		t.Errorf("commits = %d, want 2", f.store.commits-commitsBefore)
	}
}

// TestRotateKeypairsRejectsInvalidInputWithoutWrites verifies an unknown cipher
// or invalid group name fails before any group is rotated or written.
func TestRotateKeypairsRejectsInvalidInputWithoutWrites(t *testing.T) {
	t.Parallel()

	t.Run("unknown cipher fails once without writes", func(t *testing.T) {
		t.Parallel()
		f := newMultiCipherFixture(t, age.Algorithm)
		pubA := f.generate(t, "alpha")
		pubB := f.generate(t, "beta")
		commitsBefore := f.store.commits

		res, err := f.service.RotateKeypairs([]string{"alpha", "beta"}, "rot13")
		if err == nil {
			t.Fatal("RotateKeypairs succeeded, want error")
		}
		if len(res.Rotated) != 0 || len(res.Failed) != 0 {
			t.Errorf("res = %+v, want empty", res)
		}
		if count := strings.Count(
			err.Error(), `unsupported cipher algorithm: "rot13"`,
		); count != 1 {
			t.Errorf("expected 1 cipher error, got %d in %q", count, err.Error())
		}
		if f.store.commits != commitsBefore {
			t.Errorf("commits changed: %d -> %d", commitsBefore, f.store.commits)
		}
		if f.store.groups["alpha"].PublicKey != pubA ||
			f.store.groups["beta"].PublicKey != pubB {
			t.Error("store public keys changed")
		}
	})

	t.Run("invalid group name fails before any rotation", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		pubA := f.generate(t, "alpha")
		commitsBefore := f.store.commits

		res, err := f.service.RotateKeypairs([]string{"alpha", "bad-name"}, "")
		if err == nil {
			t.Fatal("RotateKeypairs succeeded, want error")
		}
		if len(res.Rotated) != 0 || len(res.Failed) != 0 {
			t.Errorf("res = %+v, want empty", res)
		}
		if !strings.Contains(err.Error(), `invalid secret group "bad-name"`) {
			t.Errorf("error = %q, want invalid group error", err.Error())
		}
		if f.store.commits != commitsBefore {
			t.Errorf("commits changed: %d -> %d", commitsBefore, f.store.commits)
		}
		if f.store.groups["alpha"].PublicKey != pubA {
			t.Error("alpha public key changed")
		}
	})
}

// TestRotateAllKeypairsSortedAndSkipsKeyless verifies RotateAllKeypairs
// rotates every group with a public key in ascending normalized name order and
// silently skips groups without a public key.
func TestRotateAllKeypairsSortedAndSkipsKeyless(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	oldPubs := make(map[string]string, 3)
	for _, g := range []string{"zebra", "alpha", "beta"} {
		oldPubs[g] = f.generate(t, g)
		f.set(t, g, "SECRET", "val-"+g)
	}
	// Preserve mixed-case name and return groups unsorted from List to verify
	// RotateAllKeypairs sorts by normalized lowercase name.
	zebra := f.store.groups["zebra"]
	zebra.Name = "Zebra"
	f.store.groups["zebra"] = zebra
	f.store.put(secrets.Group{
		Name:   "no_key",
		Values: map[string]string{"PLAIN": "raw"},
	})
	f.store.listOrder = []string{"zebra", "no_key", "beta", "alpha"}

	res, err := f.service.RotateAllKeypairs("")
	if err != nil {
		t.Fatalf("RotateAllKeypairs: %v", err)
	}
	if len(res.Failed) != 0 {
		t.Errorf("Failed = %v, want empty", res.Failed)
	}
	wantOrder := []string{"alpha", "beta", "zebra"}
	if len(res.Rotated) != len(wantOrder) {
		t.Fatalf("len(Rotated) = %d, want %d", len(res.Rotated), len(wantOrder))
	}
	for i, g := range wantOrder {
		if res.Rotated[i].Keypair.Group != g {
			t.Errorf(
				"Rotated[%d].Group = %q, want %q", i, res.Rotated[i].Keypair.Group, g,
			)
		}
		if res.Rotated[i].Keypair.PublicKey == oldPubs[g] {
			t.Errorf("group %q public key was not replaced", g)
		}
		got, getErr := f.service.GetSecret(g, "SECRET")
		if getErr != nil || got.Value != "val-"+g {
			t.Errorf("GetSecret(%s/SECRET) = %q, %v", g, got.Value, getErr)
		}
	}
	noKey := f.store.groups["no_key"]
	if noKey.PublicKey != "" || noKey.Values["PLAIN"] != "raw" {
		t.Errorf("keyless group changed: %+v", noKey)
	}
}

// TestRotateAllKeypairsMigratesMixedCiphers verifies RotateAllKeypairs moves
// every group to secrets.cipher when algorithm is empty, and honors an explicit
// algorithm override across all groups.
func TestRotateAllKeypairsMigratesMixedCiphers(t *testing.T) {
	t.Parallel()

	t.Run("empty algorithm moves mixed ciphers to secrets.cipher", func(t *testing.T) {
		t.Parallel()
		f := newMultiCipherFixture(t, age.Algorithm)
		f.seedGroup(t, "legacy", naclbox.Cipher{})
		f.set(t, "legacy", "A", "1")
		f.seedGroup(t, "modern", age.Cipher{})
		f.set(t, "modern", "A", "2")

		res, err := f.service.RotateAllKeypairs("")
		if err != nil {
			t.Fatalf("RotateAllKeypairs: %v", err)
		}
		if len(res.Failed) != 0 || len(res.Rotated) != 2 {
			t.Fatalf("res = %+v, want 2 rotated and 0 failed", res)
		}
		if res.Rotated[0].Keypair.Group != "legacy" ||
			res.Rotated[0].PreviousAlgorithm != naclbox.Algorithm ||
			res.Rotated[0].Algorithm != age.Algorithm {
			t.Errorf("legacy result = %+v", res.Rotated[0])
		}
		if res.Rotated[1].Keypair.Group != "modern" ||
			res.Rotated[1].PreviousAlgorithm != age.Algorithm ||
			res.Rotated[1].Algorithm != age.Algorithm {
			t.Errorf("modern result = %+v", res.Rotated[1])
		}
		for _, g := range []string{"legacy", "modern"} {
			if !strings.HasPrefix(
				f.store.groups[g].PublicKey, "age-pq1-public-key:",
			) {
				t.Errorf("%s public key = %q, want age-pq1", g, f.store.groups[g].PublicKey)
			}
			if !strings.HasPrefix(f.stored(g, "A"), "encrypted-age-pq1:") {
				t.Errorf("%s stored A = %q, want age-pq1 envelope", g, f.stored(g, "A"))
			}
		}
		if got, err := f.service.GetSecret("legacy", "A"); err != nil || got.Value != "1" {
			t.Errorf("GetSecret(legacy/A) = %q, %v", got.Value, err)
		}
		if got, err := f.service.GetSecret("modern", "A"); err != nil || got.Value != "2" {
			t.Errorf("GetSecret(modern/A) = %q, %v", got.Value, err)
		}
	})

	t.Run("explicit cipher moves all groups to target algorithm", func(t *testing.T) {
		t.Parallel()
		f := newMultiCipherFixture(t, age.Algorithm)
		f.seedGroup(t, "alpha", age.Cipher{})
		f.set(t, "alpha", "A", "1")
		f.seedGroup(t, "beta", naclbox.Cipher{})
		f.set(t, "beta", "A", "2")

		res, err := f.service.RotateAllKeypairs(naclbox.Algorithm)
		if err != nil {
			t.Fatalf("RotateAllKeypairs(%s): %v", naclbox.Algorithm, err)
		}
		if len(res.Failed) != 0 || len(res.Rotated) != 2 {
			t.Fatalf("res = %+v, want 2 rotated and 0 failed", res)
		}
		for _, g := range []string{"alpha", "beta"} {
			if !strings.HasPrefix(
				f.store.groups[g].PublicKey, "nacl-box-public-key:",
			) {
				t.Errorf("%s public key = %q, want nacl-box", g, f.store.groups[g].PublicKey)
			}
			if !strings.HasPrefix(f.stored(g, "A"), "encrypted-nacl-box:") {
				t.Errorf("%s stored A = %q, want nacl-box envelope", g, f.stored(g, "A"))
			}
		}
	})
}

// TestRotateAllKeypairsUnavailableKeyFailsOnlyThatGroup verifies a group whose
// private key is unavailable fails while the rest of the store still rotates.
func TestRotateAllKeypairsUnavailableKeyFailsOnlyThatGroup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	oldPubs := make(map[string]string, 3)
	for _, g := range []string{"alpha", "prod", "staging"} {
		oldPubs[g] = f.generate(t, g)
		f.set(t, g, "K", "v-"+g)
	}
	delete(f.keys.byPublic, "prod")

	res, err := f.service.RotateAllKeypairs("")
	if err == nil {
		t.Fatal("RotateAllKeypairs succeeded, want error")
	}
	if len(res.Rotated) != 2 ||
		res.Rotated[0].Keypair.Group != "alpha" ||
		res.Rotated[1].Keypair.Group != "staging" {
		t.Fatalf("Rotated = %+v, want [alpha, staging]", res.Rotated)
	}
	if !slices.Equal(res.Failed, []string{"prod"}) {
		t.Errorf("Failed = %v, want [prod]", res.Failed)
	}
	if f.store.groups["prod"].PublicKey != oldPubs["prod"] {
		t.Errorf("prod public key changed despite unavailable private key")
	}
	for _, want := range []string{"prod:", "not available"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	}
	for _, g := range []string{"alpha", "staging"} {
		if f.store.groups[g].PublicKey == oldPubs[g] {
			t.Errorf("group %q public key was not rotated", g)
		}
		got, getErr := f.service.GetSecret(g, "K")
		if getErr != nil || got.Value != "v-"+g {
			t.Errorf("GetSecret(%s/K) = %q, %v", g, got.Value, getErr)
		}
	}
}

// TestRotateAllKeypairsEmptyAndErrors verifies empty/keyless stores succeed
// with zero rotations, and invalid algorithms or store List failures fail early.
func TestRotateAllKeypairsEmptyAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("empty store", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		res, err := f.service.RotateAllKeypairs("")
		if err != nil {
			t.Fatalf("RotateAllKeypairs: %v", err)
		}
		if len(res.Rotated) != 0 || len(res.Failed) != 0 {
			t.Errorf("res = %+v, want empty", res)
		}
	})

	t.Run("only keyless groups", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.store.put(secrets.Group{
			Name:   "plain",
			Values: map[string]string{"A": "1"},
		})
		res, err := f.service.RotateAllKeypairs("")
		if err != nil {
			t.Fatalf("RotateAllKeypairs: %v", err)
		}
		if len(res.Rotated) != 0 || len(res.Failed) != 0 {
			t.Errorf("res = %+v, want empty", res)
		}
		if f.store.commits != 0 {
			t.Errorf("commits = %d, want 0", f.store.commits)
		}
	})

	t.Run("unknown cipher on empty store", func(t *testing.T) {
		t.Parallel()
		f := newMultiCipherFixture(t, age.Algorithm)
		res, err := f.service.RotateAllKeypairs("rot13")
		if err == nil || !strings.Contains(
			err.Error(), `unsupported cipher algorithm: "rot13"`,
		) {
			t.Fatalf("err = %v, want unsupported cipher error", err)
		}
		if len(res.Rotated) != 0 || len(res.Failed) != 0 {
			t.Errorf("res = %+v, want empty", res)
		}
	})

	t.Run("store list error", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		f.generate(t, "alpha")
		listErr := errors.New("store unreadable")
		f.store.listErr = listErr
		commitsBefore := f.store.commits

		res, err := f.service.RotateAllKeypairs("")
		if !errors.Is(err, listErr) {
			t.Fatalf("err = %v, want %v", err, listErr)
		}
		if len(res.Rotated) != 0 || len(res.Failed) != 0 {
			t.Errorf("res = %+v, want empty", res)
		}
		if f.store.commits != commitsBefore {
			t.Errorf("commits changed: %d -> %d", commitsBefore, f.store.commits)
		}
	})
}

// TestRotateKeypairsStampsEveryGroupWithOneTime verifies every entry written by
// one RotateKeypairs call carries the same timestamp, so a multi-group rotation
// is identifiable as a single run in the local env file.
func TestRotateKeypairsStampsEveryGroupWithOneTime(t *testing.T) {
	t.Parallel()
	keys := &recordingKeys{inner: newMemKeys()}
	ciphers, err := secrets.NewCiphers(age.Algorithm, age.Cipher{})
	if err != nil {
		t.Fatalf("NewCiphers: %v", err)
	}
	svc, err := secrets.New(newMemStore(), keys, ciphers)
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	groups := []string{"alpha", "beta", "gamma"}
	for _, g := range groups {
		if _, err := svc.GenerateKeypair(g, ""); err != nil {
			t.Fatalf("GenerateKeypair(%s): %v", g, err)
		}
	}
	keys.retainedAt = nil

	if _, err := svc.RotateKeypairs(groups, ""); err != nil {
		t.Fatalf("RotateKeypairs: %v", err)
	}
	if len(keys.retainedAt) != len(groups) {
		t.Fatalf("retained %d entries, want %d", len(keys.retainedAt), len(groups))
	}
	for i, at := range keys.retainedAt {
		if !at.Equal(keys.retainedAt[0]) {
			t.Errorf("entry %d stamped %v, want %v", i, at, keys.retainedAt[0])
		}
	}
}
