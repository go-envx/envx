//go:build e2e

package e2e_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCreateMinimal scaffolds minimal and runs the commands Getting Started
// shows, so the guide and the template cannot drift apart silently.
func TestCreateMinimal(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "minimal")
	res := mustEnvx(t, nil, "create", "minimal", "--target-dir", dir)
	if !strings.Contains(res.stdout, "getting-started/#minimal") {
		t.Errorf("summary does not link to the guide:\n%s", res.stdout)
	}

	cfg := filepath.Join(dir, "envx.yaml")
	expectGet(t, cfg, "debug", "api", "LOG_LEVEL")
	mustEnvx(t, nil, "validate", "--config", cfg)
}

// TestCreateQuickStart scaffolds quick-start, follows the guide's secret step,
// and checks the values the guide promises.
func TestCreateQuickStart(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	gitInit := exec.CommandContext(t.Context(), "git", "init", "--quiet")
	gitInit.Dir = dir
	if out, err := gitInit.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	res := mustEnvx(t, nil, "create", "quick-start", "--target-dir", dir)
	if !strings.Contains(res.stdout, "getting-started/#quick-start") {
		t.Errorf("summary does not link to the guide:\n%s", res.stdout)
	}

	cfg := filepath.Join(dir, "envx.yaml")
	expectGet(t, cfg, "dev-only-insecure-secret", "web", "AUTH_SECRET")
	if res := envx(t, nil, "get", "--config", cfg, "web", "DATABASE_URL"); res.code == 0 {
		t.Errorf("web sees DATABASE_URL: %q", res.stdout)
	}
	// The prod entries reference secrets that do not exist yet.
	if res := envx(t, nil, "validate", "--config", cfg); res.code == 0 {
		t.Error("validate passed before the prod secrets were stored")
	}

	for _, args := range [][]string{
		{"keypair", "generate", "prod_api"},
		{"keypair", "generate", "prod_shared"},
		{
			"secrets", "set", "prod_api", "database_url",
			"postgres://app:pw@db.internal:5432/app",
		},
		{"secrets", "set", "prod_shared", "auth_secret", "auth-secret"},
	} {
		mustEnvx(t, nil, append(args, "--config", cfg)...)
	}
	expectGet(t, cfg, "postgres://app:pw@db.internal:5432/app",
		"api", "DATABASE_URL", "--env", "prod", "--reveal")
	mustEnvx(t, nil, "validate", "--config", cfg)

	check := exec.CommandContext(
		t.Context(), "git", "check-ignore", "-q", "envx.local.keys",
	)
	check.Dir = dir
	if err := check.Run(); err != nil {
		t.Errorf("envx.local.keys is not git-ignored: %v", err)
	}
}

// expectGet runs "envx get" against cfg and compares the trimmed output.
func expectGet(t *testing.T, cfg, want string, args ...string) {
	t.Helper()

	res := mustEnvx(t, nil, append([]string{"get", "--config", cfg}, args...)...)
	if got := strings.TrimSpace(res.stdout); got != want {
		t.Errorf("get %v = %q, want %q", args, got, want)
	}
}
