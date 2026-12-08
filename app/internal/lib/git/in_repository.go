package git

import (
	"os"
	"path/filepath"
)

// InRepository reports whether path is inside a Git work tree, by looking for
// a .git entry in its directory or any parent. It reads only the file system,
// so it works without Git installed and for repositories Git refuses to read
// (for example, one owned by another user).
func InRepository(path string) bool {
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return false
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}
