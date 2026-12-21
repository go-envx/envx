package filex

import (
	"os"
	"path/filepath"
)

// Read cleans path and returns the contents of the file.
func Read(path string) ([]byte, error) {
	clean := filepath.Clean(path)
	//nolint:gosec // G304: callers pass config-derived paths, not raw user input
	return os.ReadFile(clean)
}
