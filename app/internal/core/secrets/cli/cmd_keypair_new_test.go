package cli

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	agepkg "filippo.io/age"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
	"github.com/go-envx/envx/v2/app/internal/lib/printer"
)

// TestKeypairNewCommandErrors verifies flag, argument, cipher, and factory error
// handling for "keypair new".
func TestKeypairNewCommandErrors(t *testing.T) {
	t.Parallel()

	factoryErr := errors.New("cipher factory failure")

	tests := []struct {
		name       string
		args       []string
		factoryErr error
		wantErr    error
		wantSubstr string
	}{
		{
			name:       "missing cipher flag",
			args:       []string{"keypair", "new"},
			wantSubstr: "cipher",
		},
		{
			name:       "unexpected positional arg",
			args:       []string{"keypair", "new", "--cipher", "age-pq1", "extra"},
			wantSubstr: "unknown command",
		},
		{
			name:       "unsupported cipher",
			args:       []string{"keypair", "new", "--cipher", "rot13"},
			wantSubstr: `unsupported cipher algorithm: "rot13" (supported: age-pq1, nacl-box)`,
		},
		{
			name:       "factory error",
			args:       []string{"keypair", "new", "--cipher", "age-pq1"},
			factoryErr: factoryErr,
			wantErr:    factoryErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			factory := newFakeFactory()
			factory.err = tc.factoryErr
			stdout, _, err := execute(t, factory, "", tc.args...)
			if err == nil {
				t.Fatal("Execute() succeeded, want error")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantSubstr != "" && !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
		})
	}
}

// TestKeypairNewCommandAge verifies "keypair new --cipher age-pq1" prints native
// age keys without reading config or writing to store/keys.
func TestKeypairNewCommandAge(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory()
	stdout, _, err := execute(t, factory, "", "keypair", "new", "--cipher", "age-pq1")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	assertNoWorkspaceSideEffects(t, factory)

	pub, priv := parseKeypairNewOutput(t, stdout)
	if !strings.HasPrefix(pub, "age1pq1") ||
		strings.HasPrefix(pub, "age-pq1-public-key:") {
		t.Fatalf("public key = %q, want native age1pq1... key", pub)
	}
	if !strings.HasPrefix(priv, "AGE-SECRET-KEY-PQ-1") ||
		strings.HasPrefix(priv, "age-pq1-private-key:") {
		t.Fatalf("private key = %q, want native AGE-SECRET-KEY-PQ-1... key", priv)
	}
	if _, err := agepkg.ParseHybridRecipient(pub); err != nil {
		t.Fatalf("ParseHybridRecipient() error = %v", err)
	}
	if _, err := agepkg.ParseHybridIdentity(priv); err != nil {
		t.Fatalf("ParseHybridIdentity() error = %v", err)
	}
}

// TestKeypairNewCommandNaClBox verifies "keypair new --cipher nacl-box" prints
// 32-byte padded base64 keys without reading config or writing to store/keys.
func TestKeypairNewCommandNaClBox(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory()
	stdout, _, err := execute(t, factory, "", "keypair", "new", "--cipher", "nacl-box")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	assertNoWorkspaceSideEffects(t, factory)

	pub, priv := parseKeypairNewOutput(t, stdout)
	if strings.HasPrefix(pub, "nacl-box-public-key:") {
		t.Fatalf("public key = %q, want native key without prefix", pub)
	}
	if strings.HasPrefix(priv, "nacl-box-private-key:") {
		t.Fatalf("private key = %q, want native key without prefix", priv)
	}

	pubBytes, err := base64.StdEncoding.DecodeString(pub)
	if err != nil {
		t.Fatalf("DecodeString(public) error = %v", err)
	}
	if len(pubBytes) != 32 {
		t.Fatalf("len(pubBytes) = %d, want 32", len(pubBytes))
	}

	privBytes, err := base64.StdEncoding.DecodeString(priv)
	if err != nil {
		t.Fatalf("DecodeString(private) error = %v", err)
	}
	if len(privBytes) != 32 {
		t.Fatalf("len(privBytes) = %d, want 32", len(privBytes))
	}
}

func assertNoWorkspaceSideEffects(t *testing.T, factory *fakeFactory) {
	t.Helper()
	if factory.configPath != "" {
		t.Errorf("configPath = %q, want empty", factory.configPath)
	}
	if len(factory.store.groups) != 0 {
		t.Errorf("store groups = %d, want 0", len(factory.store.groups))
	}
	if len(factory.keys.byPublic) != 0 {
		t.Errorf("retained keys = %d, want 0", len(factory.keys.byPublic))
	}
}

func parseKeypairNewOutput(t *testing.T, stdout string) (pub, priv string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("output lines = %d (%q), want 5", len(lines), stdout)
	}
	if lines[0] != "public key:" {
		t.Fatalf("line 1 = %q, want %q", lines[0], "public key:")
	}
	if lines[1] == "" {
		t.Fatal("line 2 is empty, want public key")
	}
	if lines[2] != "" {
		t.Fatalf("line 3 = %q, want blank separator line", lines[2])
	}
	if lines[3] != "private key:" {
		t.Fatalf("line 4 = %q, want %q", lines[3], "private key:")
	}
	if lines[4] == "" {
		t.Fatal("line 5 is empty, want private key")
	}
	return lines[1], lines[4]
}

// TestOutputKeypairNewStyling verifies labels are colored when styling is
// enabled and plain when disabled, while key values stay unstyled.
func TestOutputKeypairNewStyling(t *testing.T) {
	t.Parallel()

	pair := crypt.Keypair{
		PublicKey:  "pub-value",
		PrivateKey: "priv-value",
	}

	t.Run("color enabled", func(t *testing.T) {
		t.Parallel()

		var out, errBuf bytes.Buffer
		enabled := true
		console := printer.New(printer.Options{
			Out:   &out,
			Err:   &errBuf,
			Color: &enabled,
		})
		if err := outputKeypairNew(console, pair); err != nil {
			t.Fatalf("outputKeypairNew() error = %v", err)
		}

		want := "\033[36mpublic key:\033[0m\npub-value\n\n" +
			"\033[33mprivate key:\033[0m\npriv-value\n"
		if got := out.String(); got != want {
			t.Errorf("out = %q, want %q", got, want)
		}
		if errBuf.Len() != 0 {
			t.Errorf("err = %q, want empty", errBuf.String())
		}
	})

	t.Run("color disabled", func(t *testing.T) {
		t.Parallel()

		var out, errBuf bytes.Buffer
		console := printer.NewPlain(&out, &errBuf)
		if err := outputKeypairNew(console, pair); err != nil {
			t.Fatalf("outputKeypairNew() error = %v", err)
		}

		want := "public key:\npub-value\n\nprivate key:\npriv-value\n"
		if got := out.String(); got != want {
			t.Errorf("out = %q, want %q", got, want)
		}
		if strings.Contains(out.String(), "\033") {
			t.Error("plain output contained ANSI escape codes")
		}
		if errBuf.Len() != 0 {
			t.Errorf("err = %q, want empty", errBuf.String())
		}
	})
}
