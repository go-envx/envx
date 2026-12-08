package secrets_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/naclbox"
)

// TestGenerateKeypair verifies generation retains the private key, reports
// locations, and refuses to replace an existing identity.
func TestGenerateKeypair(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	res, err := f.service.GenerateKeypair("API", "")
	if err != nil {
		t.Fatalf("GenerateKeypair: %v", err)
	}
	if res.Keypair.Group != "api" ||
		res.Keypair.PrivateKeyStatus != secrets.PrivateKeyValid {
		t.Errorf("Keypair = %+v", res.Keypair)
	}
	if res.PublicKeyLocation != "mem://secrets" || res.PrivateKeyLocation != "mem://keys" {
		t.Errorf("locations = %q, %q", res.PublicKeyLocation, res.PrivateKeyLocation)
	}
	if _, ok := f.keys.byPublic["api"][res.Keypair.PublicKey]; !ok {
		t.Error("private key was not retained under its public key")
	}
	if len(res.Warnings) != 0 {
		t.Errorf("Warnings = %q, want none", res.Warnings)
	}

	_, err = f.service.GenerateKeypair("api", "")
	mustErrorIs(t, err, secrets.ErrKeypairExists)
}

// TestGenerateKeypairWarnsWhenKeysOverridden verifies generation still retains
// and commits when a key source replaces the keys file, and warns about it.
func TestGenerateKeypairWarnsWhenKeysOverridden(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.keys.override = "ENVX_PRIVATE_KEY in the process environment"

	res, err := f.service.GenerateKeypair("api", "")
	if err != nil {
		t.Fatalf("GenerateKeypair: %v", err)
	}
	if f.store.groups["api"].PublicKey != res.Keypair.PublicKey {
		t.Error("public key was not committed")
	}
	if _, ok := f.keys.byPublic["api"][res.Keypair.PublicKey]; !ok {
		t.Error("private key was not retained")
	}
	if len(res.Warnings) != 1 ||
		!strings.Contains(res.Warnings[0], `group "api"`) ||
		!strings.Contains(res.Warnings[0], f.keys.override) {
		t.Errorf("Warnings = %q, want one naming the group and override", res.Warnings)
	}
}

// TestGenerateKeypairRetainFailureCommitsNothing verifies no public key is
// committed when the private key cannot be retained.
func TestGenerateKeypairRetainFailureCommitsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.keys.retainErr = errors.New("disk full")

	if _, err := f.service.GenerateKeypair("api", ""); err == nil {
		t.Fatal("GenerateKeypair succeeded, want error")
	}
	if f.store.commits != 0 {
		t.Errorf("committed public key after retention failure")
	}
}

// TestInspectKeypair verifies valid, mismatched, and missing private keys map
// to their statuses.
func TestInspectKeypair(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	publicKey := f.generate(t, "api")
	other := f.generate(t, "other")

	meta, err := f.service.InspectKeypair("api")
	if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyValid {
		t.Errorf("valid key: %+v, %v", meta, err)
	}

	f.keys.byPublic["api"][publicKey] = f.keys.byPublic["other"][other]
	meta, err = f.service.InspectKeypair("api")
	if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyInvalid {
		t.Errorf("mismatched key: %+v, %v", meta, err)
	}

	delete(f.keys.byPublic, "api")
	meta, err = f.service.InspectKeypair("api")
	if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyNotAvailable {
		t.Errorf("missing key: %+v, %v", meta, err)
	}

	f.keys.resolveErr = fmt.Errorf("%w: empty override", secrets.ErrInvalidKey)
	meta, err = f.service.InspectKeypair("api")
	if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyInvalid {
		t.Errorf("malformed key: %+v, %v", meta, err)
	}

	f.keys.resolveErr = errors.New("keyring unreadable")
	if _, err = f.service.InspectKeypair("api"); err == nil {
		t.Error("unreadable keyring: InspectKeypair succeeded, want error")
	}
	f.keys.resolveErr = nil

	_, err = f.service.InspectKeypair("missing")
	mustErrorIs(t, err, secrets.ErrGroupNotFound)
}

// TestGenerateKeypairUsesTarget verifies GenerateKeypair uses the configured
// target cipher.
func TestGenerateKeypairUsesTarget(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		target     string
		wantPrefix string
	}{
		{age.Algorithm, "age-pq1-public-key:"},
		{naclbox.Algorithm, "nacl-box-public-key:"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			t.Parallel()
			f := newMultiCipherFixture(t, tc.target)
			res, err := f.service.GenerateKeypair("api", "")
			if err != nil {
				t.Fatalf("GenerateKeypair: %v", err)
			}
			if !strings.HasPrefix(res.Keypair.PublicKey, tc.wantPrefix) {
				t.Errorf(
					"PublicKey = %q, want prefix %q",
					res.Keypair.PublicKey, tc.wantPrefix,
				)
			}
		})
	}
}

// TestInspectKeypairUsesGroupCipher verifies InspectKeypair validates groups
// using their public key's cipher regardless of target, and reports an
// unsupported public key, which carries no keypair id, as not available.
func TestInspectKeypairUsesGroupCipher(t *testing.T) {
	t.Parallel()
	f := newMultiCipherFixture(t, age.Algorithm)
	naclPub := f.seedGroup(t, "legacy", naclbox.Cipher{})
	otherPub := f.seedGroup(t, "other", naclbox.Cipher{})

	meta, err := f.service.InspectKeypair("legacy")
	if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyValid {
		t.Errorf("valid nacl-box key: %+v, %v", meta, err)
	}

	f.keys.byPublic["legacy"][naclPub] = f.keys.byPublic["other"][otherPub]
	meta, err = f.service.InspectKeypair("legacy")
	if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyInvalid {
		t.Errorf("mismatched nacl-box key: %+v, %v", meta, err)
	}

	delete(f.keys.byPublic, "legacy")
	meta, err = f.service.InspectKeypair("legacy")
	if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyNotAvailable {
		t.Errorf("missing nacl-box key: %+v, %v", meta, err)
	}

	unsupportedPub := "rot13-public-key:abc"
	f.store.put(secrets.Group{Name: "unsupported", PublicKey: unsupportedPub})
	meta, err = f.service.InspectKeypair("unsupported")
	if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyNotAvailable {
		t.Errorf("unsupported key: %+v, %v", meta, err)
	}
}

// TestGenerateKeypairAlgorithmOverride verifies GenerateKeypair honors an
// explicit algorithm override and rejects unsupported algorithms without writing
// to the store or keyring.
func TestGenerateKeypairAlgorithmOverride(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		target     string
		algorithm  string
		wantPrefix string
	}{
		{
			name:       "target age overridden to nacl-box",
			target:     age.Algorithm,
			algorithm:  naclbox.Algorithm,
			wantPrefix: "nacl-box-public-key:",
		},
		{
			name:       "target nacl-box overridden to age-pq1",
			target:     naclbox.Algorithm,
			algorithm:  age.Algorithm,
			wantPrefix: "age-pq1-public-key:",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := newMultiCipherFixture(t, tc.target)
			res, err := f.service.GenerateKeypair("api", tc.algorithm)
			if err != nil {
				t.Fatalf("GenerateKeypair(%q): %v", tc.algorithm, err)
			}
			if !strings.HasPrefix(res.Keypair.PublicKey, tc.wantPrefix) {
				t.Errorf(
					"PublicKey = %q, want prefix %q",
					res.Keypair.PublicKey, tc.wantPrefix,
				)
			}
			meta, err := f.service.InspectKeypair("api")
			if err != nil || meta.PrivateKeyStatus != secrets.PrivateKeyValid {
				t.Errorf("InspectKeypair = %+v, %v", meta, err)
			}
		})
	}

	t.Run("unsupported algorithm", func(t *testing.T) {
		t.Parallel()

		f := newMultiCipherFixture(t, age.Algorithm)
		_, err := f.service.GenerateKeypair("api", "rot13")
		if err == nil {
			t.Fatal("GenerateKeypair(rot13) succeeded, want error")
		}
		for _, want := range []string{
			`unsupported cipher algorithm: "rot13"`,
			"age-pq1, nacl-box",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, want substring %q", err.Error(), want)
			}
		}
		if f.store.commits != 0 {
			t.Errorf("store commits = %d, want 0", f.store.commits)
		}
		if len(f.keys.byPublic) != 0 {
			t.Errorf("retained keys = %d, want 0", len(f.keys.byPublic))
		}
	})
}
