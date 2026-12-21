package atomicfile_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-envx/envx/v3/app/internal/lib/atomicfile"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// TestWriteCreates verifies Write creates a new file with 0644 permissions.
func TestWriteCreates(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "out.yaml")
	want := []byte("key: value\n")

	if err := atomicfile.Write(target, want); err != nil {
		t.Fatalf("Write: %v", err)
	}

	//nolint:gosec // test reads back temp target
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("reading back: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("contents = %q, want %q", got, want)
	}

	testutil.AssertPerm(t, target, 0o644)
}

// TestWriteOverwritesPreservingPermissions verifies Write preserves an existing
// file's permissions and leaves no temporary files behind.
func TestWriteOverwritesPreservingPermissions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "out.yaml")

	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o640); err != nil { //nolint:gosec // test mode
		t.Fatal(err)
	}

	if err := atomicfile.Write(target, []byte("new")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	//nolint:gosec // test reads back temp target
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new" {
		t.Errorf("contents = %q, want %q", got, "new")
	}

	testutil.AssertPerm(t, target, 0o640)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("expected 1 file, found %d (temp leak?)", len(entries))
	}
}

// TestWritePrivateCreates verifies WritePrivate creates a file with 0600 permissions.
func TestWritePrivateCreates(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "secure.dat")

	if err := atomicfile.WritePrivate(target, []byte("private")); err != nil {
		t.Fatalf("WritePrivate: %v", err)
	}

	testutil.AssertPerm(t, target, 0o600)
}

// TestWritePrivateOverwrites verifies WritePrivate replaces an existing file
// with 0600 permissions.
func TestWritePrivateOverwrites(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "secure.dat")

	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o644); err != nil { //nolint:gosec // test mode
		t.Fatal(err)
	}

	if err := atomicfile.WritePrivate(target, []byte("new")); err != nil {
		t.Fatalf("WritePrivate: %v", err)
	}

	testutil.AssertPerm(t, target, 0o600)
}

// TestWriteAtomicAliases verifies WriteAtomic and WriteAtomicPrivate match the
// permissions of Write and WritePrivate.
func TestWriteAtomicAliases(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "alias.dat")

	if err := atomicfile.WriteAtomic(target, []byte("public")); err != nil {
		t.Fatalf("WriteAtomic: %v", err)
	}
	testutil.AssertPerm(t, target, 0o644)

	privateTarget := filepath.Join(dir, "private_alias.dat")
	if err := atomicfile.WriteAtomicPrivate(privateTarget, []byte("priv")); err != nil {
		t.Fatalf("WriteAtomicPrivate: %v", err)
	}
	testutil.AssertPerm(t, privateTarget, 0o600)
}
