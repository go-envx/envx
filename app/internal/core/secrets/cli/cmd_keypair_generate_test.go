package cli

import (
	"strings"
	"testing"
)

// TestKeypairGenerateCommand verifies the new keypair is retained and reported
// without its private key.
func TestKeypairGenerateCommand(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory()
	stdout, _, err := execute(t, factory, "", "keypair", "generate", "staging")
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}
	retained := factory.keys.byPublic["staging"]
	if len(retained) != 1 {
		t.Fatalf("retained keys = %d, want 1", len(retained))
	}
	for public, private := range retained {
		if !strings.HasPrefix(public, "age-pq1-public-key:") {
			t.Errorf("public key = %q, want age-pq1 prefix", public)
		}
		for _, want := range []string{
			`Generated keypair for group "staging":`,
			"public key: " + public,
			"secrets store: mem://secrets",
			"private key file: mem://keys",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout = %q, want %q", stdout, want)
			}
		}
		if strings.Contains(stdout, private) {
			t.Error("stdout leaked the private key")
		}
	}
}

// TestKeypairGenerateCommandCipherFlag verifies --cipher overrides the default
// algorithm, empty --cipher falls back to the target default, and unsupported
// algorithms fail without side effects.
func TestKeypairGenerateCommandCipherFlag(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		args       []string
		wantPrefix string
	}{
		{
			name: "explicit nacl-box",
			args: []string{
				"keypair", "generate", "staging", "--cipher", "nacl-box",
			},
			wantPrefix: "nacl-box-public-key:",
		},
		{
			name: "empty cipher uses default",
			args: []string{
				"keypair", "generate", "staging", "--cipher", "",
			},
			wantPrefix: "age-pq1-public-key:",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			factory := newFakeFactory()
			stdout, _, err := execute(t, factory, "", tc.args...)
			if err != nil {
				t.Fatalf("Execute(): %v", err)
			}
			retained := factory.keys.byPublic["staging"]
			if len(retained) != 1 {
				t.Fatalf("retained keys = %d, want 1", len(retained))
			}
			for public, private := range retained {
				if !strings.HasPrefix(public, tc.wantPrefix) {
					t.Errorf(
						"public key = %q, want prefix %q",
						public, tc.wantPrefix,
					)
				}
				if !strings.Contains(stdout, "public key: "+public) {
					t.Errorf("stdout = %q, want public key %q", stdout, public)
				}
				if strings.Contains(stdout, private) {
					t.Error("stdout leaked the private key")
				}
			}
		})
	}

	t.Run("unsupported cipher", func(t *testing.T) {
		t.Parallel()

		factory := newFakeFactory()
		stdout, _, err := execute(
			t, factory, "", "keypair", "generate", "staging", "--cipher", "rot13",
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
		if len(factory.store.groups) != 0 {
			t.Errorf("store groups = %d, want 0", len(factory.store.groups))
		}
		if len(factory.keys.byPublic) != 0 {
			t.Errorf("retained keys = %d, want 0", len(factory.keys.byPublic))
		}
	})
}
