package cli

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	agepkg "filippo.io/age"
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
			wantSubstr: "unsupported cipher algorithm",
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
	if len(lines) != 2 {
		t.Fatalf("output lines = %d (%q), want 2", len(lines), stdout)
	}
	var ok bool
	pub, ok = strings.CutPrefix(lines[0], "public key: ")
	if !ok || pub == "" {
		t.Fatalf("line 1 = %q, want 'public key: <key>'", lines[0])
	}
	priv, ok = strings.CutPrefix(lines[1], "private key: ")
	if !ok || priv == "" {
		t.Fatalf("line 2 = %q, want 'private key: <key>'", lines[1])
	}
	return pub, priv
}
