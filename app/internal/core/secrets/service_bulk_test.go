package secrets_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/naclbox"
)

// TestEncryptIsIdempotentAndStagesAllGroups verifies Encrypt seals every
// plaintext value once and leaves existing envelopes alone.
func TestEncryptIsIdempotentAndStagesAllGroups(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.generate(t, "api")
	f.generate(t, "web")
	f.store.put(secrets.Group{
		Name:      "api",
		PublicKey: f.store.groups["api"].PublicKey,
		Values:    map[string]string{"A": "1", "B": "2"},
	})
	f.store.put(secrets.Group{
		Name:      "web",
		PublicKey: f.store.groups["web"].PublicKey,
		Values:    map[string]string{"C": "3"},
	})

	res, err := f.service.EncryptSecrets("", "")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if len(res.Secrets) != 3 {
		t.Errorf("Secrets = %v, want 3 references", res.Secrets)
	}

	res, err = f.service.EncryptSecrets("", "")
	if err != nil {
		t.Fatalf("second Encrypt: %v", err)
	}
	if len(res.Secrets) != 0 {
		t.Errorf("second Encrypt changed %v, want none", res.Secrets)
	}

	got, err := f.service.GetSecret("web", "C")
	if err != nil || got.Value != "3" {
		t.Errorf("Get after Encrypt = %q, %v", got.Value, err)
	}
}

// TestEncryptFailureCommitsNothing verifies a staging failure in any group
// prevents every commit.
func TestEncryptFailureCommitsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.generate(t, "api")
	f.store.put(secrets.Group{
		Name:      "api",
		PublicKey: f.store.groups["api"].PublicKey,
		Values:    map[string]string{"A": "1"},
	})
	f.store.put(secrets.Group{Name: "orphan", Values: map[string]string{"B": "2"}})
	commits := f.store.commits

	_, err := f.service.EncryptSecrets("", "")
	mustErrorIs(t, err, secrets.ErrGroupNotFound)
	if f.store.commits != commits {
		t.Errorf("committed %d groups after failure", f.store.commits-commits)
	}
}

// TestEncryptReportsCommittedGroupsOnFailure verifies a failed later commit
// still reports the groups already committed.
func TestEncryptReportsCommittedGroupsOnFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, group := range []string{"api", "web"} {
		f.generate(t, group)
		f.store.put(secrets.Group{
			Name:      group,
			PublicKey: f.store.groups[group].PublicKey,
			Values:    map[string]string{"K": "v"},
		})
	}
	commits := f.store.commits
	f.store.beforeCommit = func() {
		if f.store.commits > commits {
			f.store.revisions["web"]++
		}
	}

	res, err := f.service.EncryptSecrets("", "")
	mustErrorIs(t, err, secrets.ErrConflict)
	want := []secrets.Reference{{Group: "api", Key: "K"}}
	if !slices.Equal(res.Secrets, want) {
		t.Errorf("Secrets = %v, want %v", res.Secrets, want)
	}
}

// TestDecryptReportsUnavailableGroups verifies groups without a private key are
// skipped and reported while other groups decrypt.
func TestDecryptReportsUnavailableGroups(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.generate(t, "api")
	f.generate(t, "web")
	f.set(t, "api", "A", "1")
	f.set(t, "web", "B", "2")
	f.set(t, "web", "C", "3")
	delete(f.keys.byPublic, "web")

	res, err := f.service.DecryptSecrets("", "")
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	want := []secrets.Reference{{Group: "api", Key: "A"}}
	if !slices.Equal(res.Secrets, want) {
		t.Errorf("Secrets = %v, want %v", res.Secrets, want)
	}
	if !slices.Equal(res.UnavailableGroups, []string{"web"}) {
		t.Errorf("UnavailableGroups = %v, want [web]", res.UnavailableGroups)
	}
	if got := f.stored("api", "A"); got != "1" {
		t.Errorf("decrypted value = %q, want 1", got)
	}
}

// TestSelection verifies selection validation and that explicit selections
// must match a stored value.
func TestSelection(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.generate(t, "api")
	f.set(t, "api", "A", "1")

	tests := []struct {
		name    string
		group   string
		key     string
		wantErr string
	}{
		{"key without group", "", "A", "requires a group"},
		{"unknown group", "web", "", "no secrets found"},
		{"unknown key", "api", "Z", `no secret "Z"`},
		{"matching key", "API", "A", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.service.EncryptSecrets(tt.group, tt.key)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Encrypt: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// TestEncryptDecryptMixedCipherGroups verifies EncryptSecrets and
// DecryptSecrets handle groups with different ciphers in the same store.
func TestEncryptDecryptMixedCipherGroups(t *testing.T) {
	t.Parallel()
	f := newMultiCipherFixture(t, age.Algorithm)
	agePub := f.seedGroup(t, "api", age.Cipher{})
	naclPub := f.seedGroup(t, "legacy", naclbox.Cipher{})
	f.store.put(secrets.Group{
		Name:      "api",
		PublicKey: agePub,
		Values:    map[string]string{"A": "one"},
	})
	f.store.put(secrets.Group{
		Name:      "legacy",
		PublicKey: naclPub,
		Values:    map[string]string{"B": "two"},
	})

	encRes, err := f.service.EncryptSecrets("", "")
	if err != nil {
		t.Fatalf("EncryptSecrets: %v", err)
	}
	if len(encRes.Secrets) != 2 {
		t.Fatalf("encrypted %d secrets, want 2", len(encRes.Secrets))
	}
	if !strings.HasPrefix(f.stored("api", "A"), "encrypted-age-pq1:") {
		t.Errorf("api/A = %q, want age-pq1 envelope", f.stored("api", "A"))
	}
	if !strings.HasPrefix(f.stored("legacy", "B"), "encrypted-nacl-box:") {
		t.Errorf("legacy/B = %q, want nacl-box envelope", f.stored("legacy", "B"))
	}

	decRes, err := f.service.DecryptSecrets("", "")
	if err != nil {
		t.Fatalf("DecryptSecrets: %v", err)
	}
	if len(decRes.Secrets) != 2 {
		t.Fatalf("decrypted %d secrets, want 2", len(decRes.Secrets))
	}
	if got := f.stored("api", "A"); got != "one" {
		t.Errorf("api/A = %q, want one", got)
	}
	if got := f.stored("legacy", "B"); got != "two" {
		t.Errorf("legacy/B = %q, want two", got)
	}
}

// TestBulkFailsWithoutCommitsOnUnsupportedOrMismatchedCipher verifies
// EncryptSecrets and DecryptSecrets reject unsupported keys and mismatched
// envelopes before committing any group.
func TestBulkFailsWithoutCommitsOnUnsupportedOrMismatchedCipher(t *testing.T) {
	t.Parallel()

	t.Run("encrypt unsupported public key", func(t *testing.T) {
		t.Parallel()
		f := newMultiCipherFixture(t, age.Algorithm)
		agePub := f.seedGroup(t, "api", age.Cipher{})
		f.store.put(secrets.Group{
			Name:      "api",
			PublicKey: agePub,
			Values:    map[string]string{"A": "one"},
		})
		f.store.put(secrets.Group{
			Name:      "bad",
			PublicKey: "rot13-public-key:abc",
			Values:    map[string]string{"B": "two"},
		})
		commits := f.store.commits

		_, err := f.service.EncryptSecrets("", "")
		if err == nil || !strings.Contains(err.Error(), "unsupported public key") {
			t.Errorf("EncryptSecrets error = %v, want unsupported public key", err)
		}
		if f.store.commits != commits {
			t.Errorf("committed %d groups after failure", f.store.commits-commits)
		}
	})

	t.Run("decrypt mismatched envelope", func(t *testing.T) {
		t.Parallel()
		f := newMultiCipherFixture(t, age.Algorithm)
		f.seedGroup(t, "api", age.Cipher{})
		f.set(t, "api", "A", "one")
		naclPub := f.seedGroup(t, "legacy", naclbox.Cipher{})
		f.store.put(secrets.Group{
			Name:      "legacy",
			PublicKey: naclPub,
			Values:    map[string]string{"B": "encrypted-age-pq1:00000000:AAEC"},
		})
		commits := f.store.commits

		_, err := f.service.DecryptSecrets("", "")
		if err == nil || !strings.Contains(err.Error(), "group's public key uses") {
			t.Errorf("DecryptSecrets error = %v, want key mismatch", err)
		}
		if f.store.commits != commits {
			t.Errorf("committed %d groups after failure", f.store.commits-commits)
		}
	})
}
