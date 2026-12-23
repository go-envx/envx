package filestore_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/core/namespace/filestore"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// writeFile writes content to dir/name.
func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

// TestLoad verifies loading a namespace file with or without the .yaml
// extension, empty files, and missing files.
func TestLoad(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	content := testutil.YAML(`
		host: localhost
		port: 5432
	`)
	path := writeFile(t, dir, "app.yaml", content)
	writeFile(t, dir, "empty.yaml", "")

	var repo filestore.Repository
	for _, include := range []string{filepath.Join(dir, "app"), path} {
		file, err := repo.Load(include)
		if err != nil {
			t.Fatalf("Load(%s): %v", include, err)
		}
		if file.SourcePath != path || string(file.Data) != content {
			t.Errorf("Load(%s) = %+v", include, file)
		}
	}

	empty, err := repo.Load(filepath.Join(dir, "empty"))
	if err != nil || len(empty.Data) != 0 {
		t.Errorf("Load(empty) = %+v, %v; want empty data", empty, err)
	}
	_, err = repo.Load(filepath.Join(dir, "missing"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing error = %v, want ErrNotExist", err)
	}
}
