//go:build e2e

package e2e_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// commandResult is what one command reports for a variable.
type commandResult struct {
	// value is the resolved value; empty when failed.
	value string
	// failed reports that the command rejected the variable.
	failed bool
	// reason is the text that explains a failure.
	reason string
}

// resolveEverywhere resolves KEY through every command that reveals values.
func resolveEverywhere(t *testing.T, cfg string) map[string]commandResult {
	t.Helper()
	results := make(map[string]commandResult)
	record := func(command string, res result) {
		results[command] = commandResult{
			value: strings.TrimRight(res.stdout, "\r\n"), failed: res.code != 0,
			reason: res.stderr,
		}
	}
	child := helper(t, "printenv", "KEY")
	run := append([]string{"run", "--config", cfg, "app", "--"}, child...)
	record("run", envx(t, nil, run...))
	record("get", envx(t, nil, "get", "--config", cfg, "app", "KEY", "--reveal"))

	emitted := envx(t, nil, "emit", "--config", cfg, "app", "--target", "json")
	values := make(map[string]string)
	if emitted.code == 0 {
		if err := json.Unmarshal([]byte(emitted.stdout), &values); err != nil {
			t.Fatalf("emit output is not valid JSON: %v\n%s", err, emitted.stdout)
		}
	}
	results["emit"] = commandResult{
		value: values["KEY"], failed: emitted.code != 0, reason: emitted.stderr,
	}

	// Explain reports a failure in its output and still exits 0.
	explained := mustEnvx(
		t, nil, "explain", "--config", cfg, "app", "KEY", "--reveal", "--output", "json",
	)
	var report struct {
		Entries []struct {
			Resolved *string `json:"resolved"`
			Status   struct {
				Message string `json:"message"`
			} `json:"status"`
		} `json:"entries"`
	}
	if err := json.Unmarshal([]byte(explained.stdout), &report); err != nil ||
		len(report.Entries) != 1 {
		t.Fatalf("explain output = %s (%v), want one entry", explained.stdout, err)
	}
	entry := report.Entries[0]
	results["explain"] = commandResult{
		failed: entry.Resolved == nil, reason: entry.Status.Message,
	}
	if entry.Resolved != nil {
		results["explain"] = commandResult{value: *entry.Resolved}
	}
	return results
}

// TestCommandsAgree verifies run, get, emit, and explain resolve a variable to
// the same value or all reject it for the same reason, including when a
// decrypted secret looks like a template.
func TestCommandsAgree(t *testing.T) {
	t.Parallel()
	//nolint:gosec // Fixtures, not credentials.
	tests := []struct {
		name string
		// yaml is the project's namespace.
		yaml string
		// secret replaces the plaintext of secret://app/api_key when set.
		secret string
		// want is the value every command reports.
		want string
		// wantErr is the reason every command gives; empty expects want.
		wantErr string
	}{
		{
			name:   "secret naming a variable is literal",
			yaml:   "host: localhost\nkey: ${secret://app/api_key}\n",
			secret: "a-${HOST}", want: "a-${HOST}",
		},
		{
			name: "secret naming no variable is literal",
			yaml: "key: ${secret://app/api_key}\n", secret: "p${zz}q", want: "p${zz}q",
		},
		{
			name: "escaped reference in a secret is literal",
			yaml: "key: ${secret://app/api_key}\n", secret: `p\${zz}q`, want: `p\${zz}q`,
		},
		{
			name:   "secret stays literal once composed",
			yaml:   "pw: ${secret://app/api_key}\nkey: \"x-${PW}\"\n",
			secret: "p${PW}q", want: "x-p${PW}q",
		},
		{
			name: "typed secret is checked as stored",
			yaml: testutil.YAML(`
				base: 5432
				key:
				  $type: port
				  $default: ${secret://app/api_key}
			`),
			secret: "${BASE}", wantErr: "must be a valid port",
		},
		{
			name: "composed value is checked after substitution",
			yaml: testutil.YAML(`
				base: 5432
				key:
				  $type: port
				  $default: "${BASE}"
			`),
			want: "5432",
		},
		{
			name: "invalid dependency fails its dependents",
			yaml: testutil.YAML(`
				base:
				  $internal: true
				  $type: port
				  $default: 70000
				key: "localhost:${BASE}"
			`),
			wantErr: "must be a valid port",
		},
		{
			name:    "dangling secret fails its dependents",
			yaml:    "pw: ${secret://app/missing}\nkey: \"x-${PW}\"\n",
			wantErr: `secret "missing" not found`,
		},
		{
			name:    "undeclared provider is rejected",
			yaml:    "key: ${op://vault/item/field}\n",
			wantErr: `the "op" provider is not declared`,
		},
		{
			name:    "undeclared provider fails its dependents",
			yaml:    "pw: ${bws://token}\nkey: \"x-${PW}\"\n",
			wantErr: `the "bws" provider is not declared`,
		},
		{
			name:    "unknown provider is rejected",
			yaml:    "key: ${op1://vault/item/field}\n",
			wantErr: `unknown secret provider "op1"`,
		},
		{
			name: "escaped provider reference is literal",
			yaml: `key: \${op://vault/item/field}` + "\n",
			want: "${op://vault/item/field}",
		},
		{
			name:   "bare secret resolves as a whole value",
			yaml:   "key: secret://app/api_key\n",
			secret: "p${HOST}", want: "p${HOST}",
		},
		{
			name: "escaped bare secret is literal",
			yaml: `key: \secret://app/api_key` + "\n", want: "secret://app/api_key",
		},
		{
			name: "bare reference to an undeclared provider is literal",
			yaml: "key: op://vault/item/field\n", want: "op://vault/item/field",
		},
		{
			name:   "secret inside other text",
			yaml:   "host: db\nkey: pg://u:${secret://app/api_key}@${HOST}\n",
			secret: "p${HOST}", want: "pg://u:p${HOST}@db",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg, _ := secretWorkspace(t)
			if tt.secret != "" {
				mustEnvx(
					t, nil, "secrets", "set", "app", "api_key", tt.secret, "--config", cfg,
				)
			}
			writeFile(t, filepath.Join(filepath.Dir(cfg), "env", "app.yaml"), tt.yaml)

			for command, got := range resolveEverywhere(t, cfg) {
				switch {
				case tt.wantErr == "":
					if got.failed || got.value != tt.want {
						t.Errorf("%s = %+v, want %q", command, got, tt.want)
					}
				case !got.failed || !strings.Contains(got.reason, tt.wantErr):
					t.Errorf("%s = %+v, want a failure with %q", command, got, tt.wantErr)
				}
			}
		})
	}
}
