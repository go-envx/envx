package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	agepkg "filippo.io/age"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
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
			name:       "invalid output format",
			args:       []string{"keypair", "new", "--cipher", "age-pq1", "-o", "yaml"},
			wantSubstr: `invalid output format "yaml" (want text, json, or env)`,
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

	pub, priv := parseKeypairNewOutput(t, stdout, "age-pq1")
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

	pub, priv := parseKeypairNewOutput(t, stdout, "nacl-box")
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

// assertNoWorkspaceSideEffects verifies that no config was read and nothing was
// written to the store or keyring.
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

// parseKeypairNewOutput validates the text layout of "keypair new" stdout and
// returns its public and private key lines.
func parseKeypairNewOutput(
	t *testing.T, stdout, algorithm string,
) (pub, priv string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(lines) != 8 {
		t.Fatalf("output lines = %d (%q), want 8", len(lines), stdout)
	}
	for i, want := range map[int]string{
		0: "cipher:",
		1: algorithm,
		2: "",
		3: "public key:",
		5: "",
		6: "private key:",
	} {
		if lines[i] != want {
			t.Fatalf("line %d = %q, want %q", i+1, lines[i], want)
		}
	}
	if lines[4] == "" || lines[7] == "" {
		t.Fatalf("keys missing from output %q", stdout)
	}
	return lines[4], lines[7]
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
		if err := outputKeypairNewText(console, "age-pq1", pair); err != nil {
			t.Fatalf("outputKeypairNewText() error = %v", err)
		}

		want := "\033[33mcipher:\033[0m\nage-pq1\n\n" +
			"\033[33mpublic key:\033[0m\npub-value\n\n" +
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
		if err := outputKeypairNewText(console, "age-pq1", pair); err != nil {
			t.Fatalf("outputKeypairNewText() error = %v", err)
		}

		want := "cipher:\nage-pq1\n\npublic key:\npub-value\n\n" +
			"private key:\npriv-value\n"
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

// TestKeypairNewCommandJSON verifies --output json emits the cipher and a
// usable native keypair with no styling.
func TestKeypairNewCommandJSON(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory()
	stdout, _, err := execute(
		t, factory, "", "keypair", "new", "--cipher", "age-pq1", "-o", "json",
	)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	assertNoWorkspaceSideEffects(t, factory)

	var got keypairNewJSON
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("Unmarshal(%q) error = %v", stdout, err)
	}
	if got.Cipher != "age-pq1" {
		t.Errorf("cipher = %q, want age-pq1", got.Cipher)
	}
	if _, err := agepkg.ParseHybridRecipient(got.PublicKey); err != nil {
		t.Errorf("ParseHybridRecipient() error = %v", err)
	}
	if _, err := agepkg.ParseHybridIdentity(got.PrivateKey); err != nil {
		t.Errorf("ParseHybridIdentity() error = %v", err)
	}
}

// TestKeypairNewCommandEnv verifies --output env emits quoted assignments that
// a dotenv parser reads back as the native keys.
func TestKeypairNewCommandEnv(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory()
	stdout, _, err := execute(
		t, factory, "", "keypair", "new", "--cipher", "nacl-box", "-o", "env",
	)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	assertNoWorkspaceSideEffects(t, factory)

	if lines := strings.Count(stdout, "\n"); lines != 2 {
		t.Fatalf("output lines = %d (%q), want 2", lines, stdout)
	}
	vars, err := hostenv.Parse(stdout)
	if err != nil {
		t.Fatalf("hostenv.Parse(%q) error = %v", stdout, err)
	}
	for _, name := range []string{"PUBLIC_KEY", "PRIVATE_KEY"} {
		raw, err := base64.StdEncoding.DecodeString(vars[name])
		if err != nil || len(raw) != 32 {
			t.Errorf("%s = %q, want 32-byte base64 key (%v)", name, vars[name], err)
		}
	}
}

// TestShellQuote verifies embedded single quotes survive shell quoting.
func TestShellQuote(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"abc+/=": `'abc+/='`,
		"it's":   `'it'\''s'`,
		"":       `''`,
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
