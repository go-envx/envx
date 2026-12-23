package git

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// TestEnsureIgnoredRuleRejectsEmptyPath verifies empty and whitespace paths
// return an error.
func TestEnsureIgnoredRuleRejectsEmptyPath(t *testing.T) {
	t.Parallel()

	if err := EnsureIgnoredRule("", "cache.dat"); err == nil {
		t.Fatal("EnsureIgnoredRule() accepted an empty path")
	}
	if err := EnsureIgnoredRule("   ", "cache.dat"); err == nil {
		t.Fatal("EnsureIgnoredRule() accepted a whitespace path")
	}
}

// TestEnsureIgnoredRuleCreatesLocalRule verifies a sibling .gitignore entry is
// created and repeated calls are idempotent.
func TestEnsureIgnoredRuleCreatesLocalRule(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	targetPath := filepath.Join(dir, "build", "cache.dat")

	if err := EnsureIgnoredRule(targetPath, "cache.dat"); err != nil {
		t.Fatalf("EnsureIgnoredRule(): %v", err)
	}

	ignoreFile := filepath.Join(dir, "build", ".gitignore")
	data, err := os.ReadFile(ignoreFile) //nolint:gosec // path is test-local.
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	if !strings.Contains(string(data), "cache.dat\n") {
		t.Errorf(".gitignore = %q, want cache.dat rule", string(data))
	}

	// Calling again should be idempotent and not duplicate the entry.
	if err := EnsureIgnoredRule(targetPath, "cache.dat"); err != nil {
		t.Fatalf("EnsureIgnoredRule() second call: %v", err)
	}
	data2, err := os.ReadFile(ignoreFile) //nolint:gosec // path is test-local.
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	if !bytes.Equal(data2, data) {
		t.Errorf("second call modified .gitignore: %q vs %q", string(data2), string(data))
	}
}

// TestEnsureIgnoredRuleAppendsToExistingWithoutTrailingNewline verifies a
// missing trailing newline is inserted before appending and permissions stay
// intact.
func TestEnsureIgnoredRuleAppendsToExistingWithoutTrailingNewline(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ignoreFile := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(ignoreFile, []byte("existing.dat"), 0o600); err != nil {
		t.Fatalf("WriteFile(.gitignore): %v", err)
	}

	targetPath := filepath.Join(dir, "cache.dat")
	if err := EnsureIgnoredRule(targetPath, "cache.dat"); err != nil {
		t.Fatalf("EnsureIgnoredRule(): %v", err)
	}

	data, err := os.ReadFile(ignoreFile) //nolint:gosec // path is test-local.
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	expected := "existing.dat\ncache.dat\n"
	if string(data) != expected {
		t.Errorf(".gitignore = %q, want %q", string(data), expected)
	}

	testutil.AssertPerm(t, ignoreFile, 0o600)
}

// TestEnsureIgnoredRuleSkipsWhenAlreadyIgnoredWithSlash verifies an existing
// root-anchored rule prevents duplicate entries.
func TestEnsureIgnoredRuleSkipsWhenAlreadyIgnoredWithSlash(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ignoreFile := filepath.Join(dir, ".gitignore")
	initial := "/cache.dat\n"
	if err := os.WriteFile(ignoreFile, []byte(initial), 0o600); err != nil {
		t.Fatalf("WriteFile(.gitignore): %v", err)
	}

	targetPath := filepath.Join(dir, "cache.dat")
	if err := EnsureIgnoredRule(targetPath, "cache.dat"); err != nil {
		t.Fatalf("EnsureIgnoredRule(): %v", err)
	}

	data, err := os.ReadFile(ignoreFile) //nolint:gosec // path is test-local.
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	if string(data) != initial {
		t.Errorf(".gitignore modified: %q vs %q", string(data), initial)
	}
}

// TestEnsureIgnoredRuleSkipsWhenGitUnavailable verifies no .gitignore file is
// created when Git is not in PATH.
func TestEnsureIgnoredRuleSkipsWhenGitUnavailable(t *testing.T) {
	gitlessPath := t.TempDir()
	t.Setenv("PATH", gitlessPath)

	dir := t.TempDir()
	targetPath := filepath.Join(dir, "cache.dat")
	if err := EnsureIgnoredRule(targetPath, "cache.dat"); err != nil {
		t.Fatalf("EnsureIgnoredRule(): %v", err)
	}

	// Should not have created a .gitignore when git is missing.
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); !os.IsNotExist(err) {
		t.Error("expected .gitignore not to exist when git is unavailable")
	}
}

// TestHasIgnoreRule verifies exact and root-anchored matching of ignore rules.
func TestHasIgnoreRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		target  string
		want    bool
	}{
		{
			name:    "exact match",
			content: "# header\ncache.dat\n",
			target:  "cache.dat",
			want:    true,
		},
		{
			name:    "leading slash match",
			content: "/cache.dat\n",
			target:  "cache.dat",
			want:    true,
		},
		{
			name:    "no match",
			content: "other.dat\n",
			target:  "cache.dat",
			want:    false,
		},
		{
			name:    "substring is not match",
			content: "my-cache.dat\n",
			target:  "cache.dat",
			want:    false,
		},
		{
			name:    "empty content",
			content: "",
			target:  "cache.dat",
			want:    false,
		},
		{
			name:    "match with whitespace padding",
			content: "  cache.dat  \n",
			target:  "cache.dat",
			want:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := hasIgnoreRule(tt.content, tt.target)
			if got != tt.want {
				t.Errorf("hasIgnoreRule() = %v, want %v", got, tt.want)
			}
		})
	}
}
