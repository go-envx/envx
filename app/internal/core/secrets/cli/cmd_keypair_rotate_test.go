package cli

import (
	"errors"
	"strings"
	"testing"
)

// TestKeypairRotateCommand verifies the group is re-keyed and the summary
// reports the re-encrypted count and new public key.
func TestKeypairRotateCommand(t *testing.T) {
	t.Parallel()

	factory := seededFactory(t)
	before := factory.store.groups["production"].PublicKey
	stdout, _, err := execute(t, factory, "", "keypair", "rotate", "production")
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}
	after := factory.store.groups["production"].PublicKey
	if after == before {
		t.Error("public key was not rotated")
	}
	for _, want := range []string{
		`Rotated keypair for group "production" and re-encrypted 1 secret:`,
		"public key: " + after,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q, want %q", stdout, want)
		}
	}
	if strings.Contains(stdout, "cipher:") {
		t.Errorf("stdout = %q, must not show cipher line without change", stdout)
	}
}

// TestKeypairRotateCommandPrintsDurabilityWarning verifies a post-commit sync
// failure succeeds, prints the rotated block to stdout, and logs a warning to
// stderr.
func TestKeypairRotateCommandPrintsDurabilityWarning(t *testing.T) {
	t.Parallel()

	factory := seededFactory(t)
	factory.store.afterCommit = func() error {
		return errors.New("sync directory failed")
	}

	stdout, stderr, err := execute(t, factory, "", "keypair", "rotate", "production")
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}
	after := factory.store.groups["production"].PublicKey
	if !strings.Contains(stdout, "public key: "+after) {
		t.Errorf("stdout = %q, want rotated block with %q", stdout, after)
	}
	for _, want := range []string{"WARNING:", "sync directory failed"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}
}

// TestKeypairRotateCommandCipherFlag verifies --cipher migrates a group's
// cipher and prints the transition line only when the algorithm changed, and
// rejects unknown algorithms without side effects.
func TestKeypairRotateCommandCipherFlag(t *testing.T) {
	t.Parallel()

	t.Run("age-pq1 to nacl-box", func(t *testing.T) {
		t.Parallel()
		factory := seededFactory(t)
		stdout, _, err := execute(
			t, factory, "", "keypair", "rotate", "production", "--cipher", "nacl-box",
		)
		if err != nil {
			t.Fatalf("Execute(): %v", err)
		}
		after := factory.store.groups["production"].PublicKey
		if !strings.HasPrefix(after, "nacl-box-public-key:") {
			t.Errorf("public key = %q, want nacl-box prefix", after)
		}
		stored := factory.stored("production", "api_key")
		if !strings.HasPrefix(stored, "encrypted-nacl-box:") {
			t.Errorf("stored api_key = %q, want nacl-box envelope", stored)
		}
		for _, want := range []string{
			"  cipher: age-pq1 -> nacl-box\n",
			"  public key: " + after,
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout = %q, want %q", stdout, want)
			}
		}
		if priv := factory.keys.byPublic["production"][after]; strings.Contains(
			stdout, priv,
		) {
			t.Error("stdout leaked the private key")
		}
	})

	t.Run("nacl-box to age-pq1", func(t *testing.T) {
		t.Parallel()
		factory := newFakeFactory()
		svc := factory.service(t)
		if _, err := svc.GenerateKeypair("legacy", "nacl-box"); err != nil {
			t.Fatalf("GenerateKeypair(): %v", err)
		}
		if _, err := svc.SetSecret("legacy", "api_key", func() (string, error) {
			return "s3cret", nil
		}); err != nil {
			t.Fatalf("SetSecret(): %v", err)
		}

		stdout, _, err := execute(
			t, factory, "", "keypair", "rotate", "legacy", "--cipher", "age-pq1",
		)
		if err != nil {
			t.Fatalf("Execute(): %v", err)
		}
		after := factory.store.groups["legacy"].PublicKey
		if !strings.HasPrefix(after, "age-pq1-public-key:") {
			t.Errorf("public key = %q, want age-pq1 prefix", after)
		}
		stored := factory.stored("legacy", "api_key")
		if !strings.HasPrefix(stored, "encrypted-age-pq1:") {
			t.Errorf("stored api_key = %q, want age-pq1 envelope", stored)
		}
		if !strings.Contains(stdout, "  cipher: nacl-box -> age-pq1\n") {
			t.Errorf("stdout = %q, want cipher transition", stdout)
		}
	})

	t.Run("same algorithm omits cipher line", func(t *testing.T) {
		t.Parallel()
		factory := seededFactory(t)
		before := factory.store.groups["production"].PublicKey
		stdout, _, err := execute(
			t, factory, "", "keypair", "rotate", "production", "--cipher", "age-pq1",
		)
		if err != nil {
			t.Fatalf("Execute(): %v", err)
		}
		after := factory.store.groups["production"].PublicKey
		if after == before {
			t.Error("public key was not rotated")
		}
		if strings.Contains(stdout, "cipher:") {
			t.Errorf("stdout = %q, must not show cipher line without change", stdout)
		}
	})

	t.Run("omitted cipher migrates to workspace target", func(t *testing.T) {
		t.Parallel()
		factory := newFakeFactory()
		svc := factory.service(t)
		if _, err := svc.GenerateKeypair("legacy", "nacl-box"); err != nil {
			t.Fatalf("GenerateKeypair(): %v", err)
		}
		if _, err := svc.SetSecret("legacy", "api_key", func() (string, error) {
			return "s3cret", nil
		}); err != nil {
			t.Fatalf("SetSecret(): %v", err)
		}

		stdout, _, err := execute(
			t, factory, "", "keypair", "rotate", "legacy",
		)
		if err != nil {
			t.Fatalf("Execute(): %v", err)
		}
		after := factory.store.groups["legacy"].PublicKey
		if !strings.HasPrefix(after, "age-pq1-public-key:") {
			t.Errorf("public key = %q, want age-pq1 prefix", after)
		}
		stored := factory.stored("legacy", "api_key")
		if !strings.HasPrefix(stored, "encrypted-age-pq1:") {
			t.Errorf("stored api_key = %q, want age-pq1 envelope", stored)
		}
		if !strings.Contains(stdout, "  cipher: nacl-box -> age-pq1\n") {
			t.Errorf("stdout = %q, want cipher transition", stdout)
		}
	})

	t.Run("unsupported cipher", func(t *testing.T) {
		t.Parallel()
		factory := seededFactory(t)
		beforePub := factory.store.groups["production"].PublicKey
		beforeVal := factory.stored("production", "api_key")
		beforeKeys := len(factory.keys.byPublic["production"])

		stdout, _, err := execute(
			t, factory, "", "keypair", "rotate", "production", "--cipher", "rot13",
		)
		if err == nil {
			t.Fatal("Execute() succeeded, want error")
		}
		for _, want := range []string{
			`unsupported cipher algorithm: "rot13"`,
			"age-pq1, nacl-box",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, want substring %q", err.Error(), want)
			}
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want empty", stdout)
		}
		if got := factory.store.groups["production"].PublicKey; got != beforePub {
			t.Errorf("public key changed to %q", got)
		}
		if got := factory.stored("production", "api_key"); got != beforeVal {
			t.Errorf("stored secret changed to %q", got)
		}
		if got := len(factory.keys.byPublic["production"]); got != beforeKeys {
			t.Errorf("retained keys = %d, want %d", got, beforeKeys)
		}
	})
}
