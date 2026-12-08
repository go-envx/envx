package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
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

// TestKeypairRotateCommandMultipleGroups verifies multiple groups rotate in
// order and render separate blocks separated by a blank line.
func TestKeypairRotateCommandMultipleGroups(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory()
	svc := factory.service(t)
	if _, err := svc.GenerateKeypair("alpha", "age-pq1"); err != nil {
		t.Fatalf("GenerateKeypair(alpha): %v", err)
	}
	if _, err := svc.SetSecret("alpha", "k", func() (string, error) {
		return "v1", nil
	}); err != nil {
		t.Fatalf("SetSecret(alpha): %v", err)
	}
	if _, err := svc.GenerateKeypair("beta", "nacl-box"); err != nil {
		t.Fatalf("GenerateKeypair(beta): %v", err)
	}
	if _, err := svc.SetSecret("beta", "k", func() (string, error) {
		return "v2", nil
	}); err != nil {
		t.Fatalf("SetSecret(beta): %v", err)
	}

	beforeAlpha := factory.store.groups["alpha"].PublicKey
	beforeBeta := factory.store.groups["beta"].PublicKey

	stdout, stderr, err := execute(
		t, factory, "", "keypair", "rotate", "alpha", "beta",
	)
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	afterAlpha := factory.store.groups["alpha"].PublicKey
	afterBeta := factory.store.groups["beta"].PublicKey
	if afterAlpha == beforeAlpha || afterBeta == beforeBeta {
		t.Fatal("expected both public keys to rotate")
	}

	alphaIdx := strings.Index(stdout, `Rotated keypair for group "alpha"`)
	betaIdx := strings.Index(stdout, `Rotated keypair for group "beta"`)
	if alphaIdx == -1 || betaIdx == -1 || alphaIdx >= betaIdx {
		t.Fatalf("unexpected group order in stdout:\n%s", stdout)
	}
	if !strings.Contains(stdout, "\n\nRotated keypair for group \"beta\"") {
		t.Errorf("missing blank line between blocks in stdout:\n%s", stdout)
	}
	if !strings.Contains(stdout, "  cipher: nacl-box -> age-pq1\n") {
		t.Errorf("stdout missing cipher migration line:\n%s", stdout)
	}
}

// TestKeypairRotateCommandPartialFailure verifies healthy groups still rotate
// and print their blocks, followed by the failure summary and joined errors.
func TestKeypairRotateCommandPartialFailure(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory()
	svc := factory.service(t)
	for _, g := range []string{"alpha", "prod", "staging", "beta"} {
		if _, err := svc.GenerateKeypair(g, ""); err != nil {
			t.Fatalf("GenerateKeypair(%s): %v", g, err)
		}
		if _, err := svc.SetSecret(g, "k", func() (string, error) {
			return "v-" + g, nil
		}); err != nil {
			t.Fatalf("SetSecret(%s): %v", g, err)
		}
	}
	delete(factory.keys.byPublic, "prod")
	delete(factory.keys.byPublic, "staging")

	before := make(map[string]string, 4)
	for _, g := range []string{"alpha", "prod", "staging", "beta"} {
		before[g] = factory.store.groups[g].PublicKey
	}

	stdout, stderr, err := execute(
		t, factory, "", "keypair", "rotate", "alpha", "prod", "staging", "beta",
	)
	if err == nil {
		t.Fatal("Execute() succeeded, want error")
	}
	if factory.store.groups["alpha"].PublicKey == before["alpha"] ||
		factory.store.groups["beta"].PublicKey == before["beta"] {
		t.Error("healthy groups did not rotate")
	}
	if factory.store.groups["prod"].PublicKey != before["prod"] ||
		factory.store.groups["staging"].PublicKey != before["staging"] {
		t.Error("failed groups should stay on their previous public keys")
	}

	alphaIdx := strings.Index(stdout, `Rotated keypair for group "alpha"`)
	betaIdx := strings.Index(stdout, `Rotated keypair for group "beta"`)
	if alphaIdx == -1 || betaIdx == -1 || alphaIdx >= betaIdx {
		t.Fatalf("stdout missing alpha/beta blocks in order:\n%s", stdout)
	}
	wantSummary := "\nERROR: rotated 2 of 4 groups; failed: prod, staging\n"
	if !strings.HasPrefix(stderr, wantSummary) {
		t.Errorf("stderr = %q, want prefix %q", stderr, wantSummary)
	}
	for _, want := range []string{"prod:", "staging:"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want %q", err.Error(), want)
		}
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}
}

// TestKeypairRotateCommandAllFailedMultipleGroups verifies that when every
// requested group fails, stdout stays empty and stderr omits a leading blank.
func TestKeypairRotateCommandAllFailedMultipleGroups(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory()
	svc := factory.service(t)
	for _, g := range []string{"prod", "staging"} {
		if _, err := svc.GenerateKeypair(g, ""); err != nil {
			t.Fatalf("GenerateKeypair(%s): %v", g, err)
		}
	}
	delete(factory.keys.byPublic, "prod")
	delete(factory.keys.byPublic, "staging")

	stdout, stderr, err := execute(
		t, factory, "", "keypair", "rotate", "prod", "staging",
	)
	if err == nil {
		t.Fatal("Execute() succeeded, want error")
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}
	wantSummary := "ERROR: rotated 0 of 2 groups; failed: prod, staging\n"
	if !strings.HasPrefix(stderr, wantSummary) {
		t.Errorf("stderr = %q, want prefix %q", stderr, wantSummary)
	}
}

// TestKeypairRotateCommandArgValidation verifies rotate rejects missing
// targets and rejects combining --all with positional group arguments.
func TestKeypairRotateCommandArgValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "neither groups nor --all",
			args:    []string{"keypair", "rotate"},
			wantErr: "specify at least one group or pass --all",
		},
		{
			name:    "--all combined with group",
			args:    []string{"keypair", "rotate", "--all", "production"},
			wantErr: "cannot combine --all with group arguments",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			factory := seededFactory(t)
			before := factory.store.groups["production"].PublicKey

			stdout, _, err := execute(t, factory, "", tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tt.wantErr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
			if got := factory.store.groups["production"].PublicKey; got != before {
				t.Errorf("public key changed from %q to %q", before, got)
			}
		})
	}
}

// TestKeypairRotateCommandAll verifies --all rotates every keyed group in
// alphabetical order, skips keyless groups, and respects --cipher.
func TestKeypairRotateCommandAll(t *testing.T) {
	t.Parallel()

	t.Run("default cipher migrates mixed groups and skips keyless", func(t *testing.T) {
		t.Parallel()
		factory := newFakeFactory()
		svc := factory.service(t)
		if _, err := svc.GenerateKeypair("legacy", "nacl-box"); err != nil {
			t.Fatalf("GenerateKeypair(legacy): %v", err)
		}
		if _, err := svc.SetSecret("legacy", "k", func() (string, error) {
			return "v-legacy", nil
		}); err != nil {
			t.Fatalf("SetSecret(legacy): %v", err)
		}
		if _, err := svc.GenerateKeypair("alpha", "age-pq1"); err != nil {
			t.Fatalf("GenerateKeypair(alpha): %v", err)
		}
		if _, err := svc.SetSecret("alpha", "k", func() (string, error) {
			return "v-alpha", nil
		}); err != nil {
			t.Fatalf("SetSecret(alpha): %v", err)
		}
		factory.store.groups["plain"] = secrets.Group{
			Name:   "plain",
			Values: map[string]string{"RAW": "value"},
		}

		stdout, stderr, err := execute(t, factory, "", "keypair", "rotate", "--all")
		if err != nil {
			t.Fatalf("Execute(): %v", err)
		}
		if stderr != "" {
			t.Errorf("stderr = %q, want empty", stderr)
		}
		if strings.Contains(stdout, `"plain"`) {
			t.Errorf("keyless group appeared in stdout:\n%s", stdout)
		}

		alphaIdx := strings.Index(stdout, `Rotated keypair for group "alpha"`)
		legacyIdx := strings.Index(stdout, `Rotated keypair for group "legacy"`)
		if alphaIdx == -1 || legacyIdx == -1 || alphaIdx >= legacyIdx {
			t.Fatalf("unexpected group order in stdout:\n%s", stdout)
		}
		if strings.Count(stdout, "cipher:") != 1 ||
			!strings.Contains(stdout, "  cipher: nacl-box -> age-pq1\n") {
			t.Errorf("expected single cipher transition line in stdout:\n%s", stdout)
		}
	})

	t.Run("explicit --cipher applies to all rotated groups", func(t *testing.T) {
		t.Parallel()
		factory := newFakeFactory()
		svc := factory.service(t)
		for _, g := range []string{"alpha", "beta"} {
			if _, err := svc.GenerateKeypair(g, "age-pq1"); err != nil {
				t.Fatalf("GenerateKeypair(%s): %v", g, err)
			}
			if _, err := svc.SetSecret(g, "k", func() (string, error) {
				return "v-" + g, nil
			}); err != nil {
				t.Fatalf("SetSecret(%s): %v", g, err)
			}
		}

		stdout, stderr, err := execute(
			t, factory, "", "keypair", "rotate", "--all", "--cipher", "nacl-box",
		)
		if err != nil {
			t.Fatalf("Execute(): %v", err)
		}
		if stderr != "" {
			t.Errorf("stderr = %q, want empty", stderr)
		}
		for _, g := range []string{"alpha", "beta"} {
			if !strings.HasPrefix(
				factory.store.groups[g].PublicKey, "nacl-box-public-key:",
			) {
				t.Errorf("%s public key = %q, want nacl-box", g, factory.store.groups[g].PublicKey)
			}
		}
		if strings.Count(stdout, "  cipher: age-pq1 -> nacl-box\n") != 2 {
			t.Errorf("expected 2 cipher transition lines in stdout:\n%s", stdout)
		}
	})

	t.Run("partial failure with --all", func(t *testing.T) {
		t.Parallel()
		factory := newFakeFactory()
		svc := factory.service(t)
		for _, g := range []string{"alpha", "prod", "staging"} {
			if _, err := svc.GenerateKeypair(g, ""); err != nil {
				t.Fatalf("GenerateKeypair(%s): %v", g, err)
			}
		}
		delete(factory.keys.byPublic, "prod")
		beforeProd := factory.store.groups["prod"].PublicKey

		stdout, stderr, err := execute(t, factory, "", "keypair", "rotate", "--all")
		if err == nil {
			t.Fatal("Execute() succeeded, want error")
		}
		if factory.store.groups["prod"].PublicKey != beforeProd {
			t.Error("prod public key changed despite missing private key")
		}
		if !strings.Contains(stdout, `Rotated keypair for group "alpha"`) ||
			!strings.Contains(stdout, `Rotated keypair for group "staging"`) {
			t.Errorf("stdout missing healthy blocks:\n%s", stdout)
		}
		wantSummary := "\nERROR: rotated 2 of 3 groups; failed: prod\n"
		if !strings.HasPrefix(stderr, wantSummary) {
			t.Errorf("stderr = %q, want prefix %q", stderr, wantSummary)
		}
	})

	t.Run("empty or keyless store prints plain notice", func(t *testing.T) {
		t.Parallel()
		factory := newFakeFactory()
		factory.store.groups["plain"] = secrets.Group{
			Name:   "plain",
			Values: map[string]string{"RAW": "value"},
		}

		stdout, stderr, err := execute(t, factory, "", "keypair", "rotate", "--all")
		if err != nil {
			t.Fatalf("Execute(): %v", err)
		}
		if stdout != "No keypairs to rotate.\n" {
			t.Errorf("stdout = %q, want %q", stdout, "No keypairs to rotate.\n")
		}
		if stderr != "" {
			t.Errorf("stderr = %q, want empty", stderr)
		}
	})
}
