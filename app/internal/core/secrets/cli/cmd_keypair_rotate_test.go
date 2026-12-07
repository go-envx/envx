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
