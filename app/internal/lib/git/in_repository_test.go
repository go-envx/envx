package git

import (
	"os"
	"path/filepath"
	"testing"
)

// TestInRepository verifies a .git directory or file in any parent marks a
// path as inside a repository, and that a path with none is outside.
func TestInRepository(t *testing.T) {
	t.Parallel()

	outside := t.TempDir()
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	worktree := t.TempDir()
	gitFile := filepath.Join(worktree, ".git")
	if err := os.WriteFile(gitFile, []byte("gitdir: elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]bool{
		filepath.Join(outside, "keys"):                false,
		filepath.Join(repo, "keys"):                   true,
		filepath.Join(repo, "missing", "nested", "k"): true,
		filepath.Join(worktree, "keys"):               true,
	} {
		if got := InRepository(path); got != want {
			t.Errorf("InRepository(%q) = %v, want %v", path, got, want)
		}
	}
}
