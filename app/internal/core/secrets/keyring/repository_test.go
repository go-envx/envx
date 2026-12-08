package keyring_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	"github.com/go-envx/envx/v2/app/internal/core/secrets/keyring"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
	"github.com/go-envx/envx/v2/app/internal/lib/filex"
	"github.com/go-envx/envx/v2/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v2/app/internal/testutil"
)

var (
	createdCommentRe = regexp.MustCompile(
		`(?m)^# created at \d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} with public key `,
	)
	restoredCommentRe = regexp.MustCompile(
		`(?m)^# restored at \d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} ` +
			`after a failed rotation, public key `,
	)
)

// hostEnv returns a host lookup over process vars.
func hostEnv(vars map[string]string) *hostenv.Lookup {
	environ := make([]string, 0, len(vars))
	for name, value := range vars {
		environ = append(environ, name+"="+value)
	}
	return hostenv.From(environ)
}

// newRepository returns a keyring repository over a temp local env file seeded
// with content.
func newRepository(
	t *testing.T, content string, vars map[string]string,
) (repo *keyring.Repository, path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "envx.local.env")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	repo, err := keyring.New(path, hostEnv(vars))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return repo, path
}

// TestResolvePrecedence verifies the process environment beats the local env
// file, and that the file supplies OriginStore.
func TestResolvePrecedence(t *testing.T) {
	t.Parallel()
	const file = "# local keys\nENVX_PRIVATE_KEY_API=\"file-key\"\n"

	tests := []struct {
		name       string
		vars       map[string]string
		wantValue  string
		wantOrigin string
	}{
		{"file", nil, "file-key", secrets.OriginStore},
		{
			"process",
			map[string]string{"ENVX_PRIVATE_KEY_API": "process-key"},
			"process-key", "ENVX_PRIVATE_KEY_API",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo, _ := newRepository(t, file, tt.vars)
			key, err := repo.Resolve("Api", "")
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if key.Value != tt.wantValue || key.Origin != tt.wantOrigin {
				t.Errorf("Resolve = %+v, want %s from %s", key, tt.wantValue, tt.wantOrigin)
			}
		})
	}
}

// TestResolveUsesLastDefinedEntry verifies duplicate ENVX_PRIVATE_KEY_<GROUP>
// entries in the local env file resolve to the last definition.
func TestResolveUsesLastDefinedEntry(t *testing.T) {
	t.Parallel()
	const file = "ENVX_PRIVATE_KEY_API=\"old-key\"\nENVX_PRIVATE_KEY_API=\"new-key\"\n"

	repo, _ := newRepository(t, file, nil)
	key, err := repo.Resolve("api", "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if key.Value != "new-key" || key.Origin != secrets.OriginStore {
		t.Errorf("Resolve = %+v, want new-key from %s", key, secrets.OriginStore)
	}
}

// TestResolveFollowsHostEnvFile verifies a hostEnv-configured local env file
// (including ENVX_LOCAL_ENV) is used for both Resolve and Retain.
func TestResolveFollowsHostEnvFile(t *testing.T) {
	t.Parallel()

	outside := filepath.Join(t.TempDir(), "machine.env")
	lookup := hostenv.NewLookup(hostenv.Options{
		File:    filepath.Join(t.TempDir(), "ignored.env"),
		Environ: func() []string { return []string{"ENVX_LOCAL_ENV=" + outside} },
	})
	repo, err := keyring.New(filepath.Join(t.TempDir(), "fallback.env"), lookup)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Retain("api", crypt.Keypair{
		PublicKey: "age-pq1-public-key:pub", PrivateKey: "age-pq1-private-key:priv",
	}); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	if got := repo.Location(); got != outside {
		t.Errorf("Location = %q, want %q", got, outside)
	}
	key, err := repo.Resolve("api", "age-pq1-public-key:pub")
	if err != nil || key.Value != "age-pq1-private-key:priv" ||
		key.Origin != secrets.OriginStore {
		t.Errorf("Resolve = %+v, %v; want age-pq1-private-key:priv from store", key, err)
	}
}

// TestResolveFailures verifies missing keys are unavailable and malformed or
// empty sources are invalid.
func TestResolveFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		vars    map[string]string
		target  error
	}{
		{"missing file", "", nil, secrets.ErrKeyNotAvailable},
		{"missing group", "ENVX_PRIVATE_KEY_WEB=\"key\"\n", nil, secrets.ErrKeyNotAvailable},
		{"empty file", "\n", nil, secrets.ErrKeyNotAvailable},
		{
			"malformed file",
			"ENVX_PRIVATE_KEY_API=\"unterminated\n",
			nil,
			secrets.ErrInvalidKey,
		},
		{"empty file entry", "ENVX_PRIVATE_KEY_API=\n", nil, secrets.ErrInvalidKey},
		{
			"empty process var", "ENVX_PRIVATE_KEY_API=\"a\"\n",
			map[string]string{"ENVX_PRIVATE_KEY_API": ""},
			secrets.ErrInvalidKey,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo, _ := newRepository(t, tt.content, tt.vars)
			_, err := repo.Resolve("api", "pub")
			if !errors.Is(err, tt.target) {
				t.Errorf("Resolve error = %v, want %v", err, tt.target)
			}
		})
	}
}

// TestRetainPreservesExistingContentAndWritesComment verifies retaining a new
// key appends a creation comment and ENVX_PRIVATE_KEY_<GROUP> line while
// keeping existing variables and comments intact and owner-only permissions.
func TestRetainPreservesExistingContentAndWritesComment(t *testing.T) {
	t.Parallel()
	const initial = "# keep me\n" +
		"DEV_EMAIL=dev@example.com\n" +
		"ENVX_PRIVATE_KEY_API=\"old-key\"\n"
	repo, path := newRepository(t, initial, nil)

	if err := repo.Retain("api", crypt.Keypair{
		PublicKey:  "age-pq1-public-key:age1test",
		PrivateKey: "age-pq1-private-key:new-key",
	}); err != nil {
		t.Fatalf("Retain: %v", err)
	}

	data, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, line := range []string{
		"# keep me",
		"DEV_EMAIL=dev@example.com",
		`ENVX_PRIVATE_KEY_API="old-key"`,
		`ENVX_PRIVATE_KEY_API="age-pq1-private-key:new-key"`,
	} {
		if !strings.Contains(content, line+"\n") {
			t.Errorf("local env file missing %q:\n%s", line, content)
		}
	}
	if !createdCommentRe.MatchString(content) ||
		!strings.Contains(content, " with public key age-pq1-public-key:age1test\n") {
		t.Errorf("local env file missing creation comment:\n%s", content)
	}
	testutil.AssertPerm(t, path, 0o600)

	key, err := repo.Resolve("api", "age-pq1-public-key:age1test")
	if err != nil || key.Value != "age-pq1-private-key:new-key" ||
		key.Origin != secrets.OriginStore {
		t.Errorf("Resolve = %+v, %v; want age-pq1-private-key:new-key from store", key, err)
	}
}

// TestRetainIgnoresLocalEnvFile verifies the directory holds only the local env
// file and a .gitignore naming envx.local.*.
func TestRetainIgnoresLocalEnvFile(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "", nil)

	if err := repo.Retain("api", crypt.Keypair{
		PublicKey: "pub", PrivateKey: "key",
	}); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{".gitignore", filepath.Base(path)}; !slices.Equal(names, want) {
		t.Errorf("directory holds %v, want %v", names, want)
	}
	data, err := filex.Read(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "envx.local.*\n"; string(data) != want {
		t.Errorf(".gitignore = %q, want %q", data, want)
	}
}

// TestRetainIgnoresCustomFileByName verifies a file outside the envx.local.*
// pattern is ignored by its exact name.
func TestRetainIgnoresCustomFileByName(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "custom.env")
	repo, err := keyring.New(path, nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := repo.Retain("api", crypt.Keypair{
		PublicKey: "pub", PrivateKey: "key",
	}); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	data, err := filex.Read(filepath.Join(filepath.Dir(path), ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "custom.env\n"; string(data) != want {
		t.Errorf(".gitignore = %q, want %q", data, want)
	}
}

// TestRetainConcurrentKeepsEveryGroup verifies parallel Retain calls for
// distinct groups drop no key.
func TestRetainConcurrentKeepsEveryGroup(t *testing.T) {
	t.Parallel()
	repo, _ := newRepository(t, "", nil)

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Go(func() {
			errs <- repo.Retain(fmt.Sprintf("group_%d", i), crypt.Keypair{
				PublicKey:  fmt.Sprintf("pub-%d", i),
				PrivateKey: fmt.Sprintf("key-%d", i),
			})
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Retain: %v", err)
		}
	}
	for i := range workers {
		group := fmt.Sprintf("group_%d", i)
		key, err := repo.Resolve(group, fmt.Sprintf("pub-%d", i))
		want := fmt.Sprintf("key-%d", i)
		if err != nil || key.Value != want {
			t.Errorf("Resolve(%s) = %q, %v; want %q", group, key.Value, err, want)
		}
	}
}

// TestRetainAppendsAfterMissingNewline verifies an unterminated last line is
// kept intact.
func TestRetainAppendsAfterMissingNewline(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "DEV_EMAIL=dev@example.com", nil)

	if err := repo.Retain("api", crypt.Keypair{
		PublicKey: "pub", PrivateKey: "key",
	}); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	data, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "DEV_EMAIL=dev@example.com\n# created at ") ||
		!strings.HasSuffix(string(data), "ENVX_PRIVATE_KEY_API=\"key\"\n") {
		t.Errorf("local env file = %q", data)
	}
}

// TestRetainExistingActiveKeyIsNotRewritten verifies retaining the currently
// active key leaves the file byte-for-byte unchanged.
func TestRetainExistingActiveKeyIsNotRewritten(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "", nil)
	pair := crypt.Keypair{PublicKey: "pub", PrivateKey: "key"}
	if err := repo.Retain("api", pair); err != nil {
		t.Fatal(err)
	}
	before, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Retain("api", pair); err != nil {
		t.Fatal(err)
	}
	after, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("local env file changed:\n%q\n%q", before, after)
	}
}

// TestRetainTightensPermissions verifies an existing wider file ends up 0600.
func TestRetainTightensPermissions(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "DEV_EMAIL=dev@example.com\n", nil)
	//nolint:gosec // G302: deliberately loosened to verify Retain tightens it
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := repo.Retain("api", crypt.Keypair{
		PublicKey: "pub", PrivateKey: "key",
	}); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	testutil.AssertPerm(t, path, 0o600)
}

// TestRetainRejectsInvalidInput verifies invalid groups and keypairs are
// rejected before any file is written.
func TestRetainRejectsInvalidInput(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "", nil)

	tests := map[string]struct {
		group string
		pair  crypt.Keypair
	}{
		"invalid group":      {"a b", crypt.Keypair{PublicKey: "p", PrivateKey: "k"}},
		"hyphen group":       {"my-app", crypt.Keypair{PublicKey: "p", PrivateKey: "k"}},
		"missing public":     {"api", crypt.Keypair{PrivateKey: "k"}},
		"missing private":    {"api", crypt.Keypair{PublicKey: "p"}},
		"public line break":  {"api", crypt.Keypair{PublicKey: "a\nb", PrivateKey: "k"}},
		"private line break": {"api", crypt.Keypair{PublicKey: "p", PrivateKey: "a\nb"}},
	}
	for name, tt := range tests {
		if err := repo.Retain(tt.group, tt.pair); err == nil {
			t.Errorf("%s: Retain succeeded, want error", name)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("local env file written after rejected input: %v", err)
	}
}

// TestRetainTruncatesPublicKeyInComment verifies the creation comment truncates
// public keys to PublicKeyPrefix + 8 characters with "...", omitting "..." when
// 8 or fewer characters follow the prefix, and falls back to ":" when
// PublicKeyPrefix is empty.
func TestRetainTruncatesPublicKeyInComment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		pair crypt.Keypair
		want string
	}{
		{
			name: "age-pq1 hybrid key truncated",
			pair: crypt.Keypair{
				PublicKey:       "age-pq1-public-key:age1pq1abcdefgh1234567890",
				PublicKeyPrefix: "age-pq1-public-key:age1pq1",
				PrivateKey:      "age-pq1-private-key:AGE-SECRET-KEY-PQ-1TEST",
			},
			want: "age-pq1-public-key:age1pq1abcdefgh...",
		},
		{
			name: "nacl-box key truncated",
			pair: crypt.Keypair{
				PublicKey:       "nacl-box-public-key:1234567890abcdef",
				PublicKeyPrefix: "nacl-box-public-key:",
				PrivateKey:      "nacl-box-private-key:priv",
			},
			want: "nacl-box-public-key:12345678...",
		},
		{
			name: "exact 8 chars after prefix omits ellipsis",
			pair: crypt.Keypair{
				PublicKey:       "nacl-box-public-key:12345678",
				PublicKeyPrefix: "nacl-box-public-key:",
				PrivateKey:      "nacl-box-private-key:priv",
			},
			want: "nacl-box-public-key:12345678",
		},
		{
			name: "empty prefix falls back to colon",
			pair: crypt.Keypair{
				PublicKey:  "custom-prefix:abcdefghijkl",
				PrivateKey: "priv",
			},
			want: "custom-prefix:abcdefgh...",
		},
		{
			name: "empty prefix without colon truncates from start",
			pair: crypt.Keypair{
				PublicKey:  "1234567890",
				PrivateKey: "priv",
			},
			want: "12345678...",
		},
		{
			name: "short key without colon omits ellipsis",
			pair: crypt.Keypair{
				PublicKey:  "short",
				PrivateKey: "priv",
			},
			want: "short",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo, path := newRepository(t, "", nil)
			if err := repo.Retain("api", tt.pair); err != nil {
				t.Fatalf("Retain: %v", err)
			}
			data, err := filex.Read(path)
			if err != nil {
				t.Fatal(err)
			}
			content := string(data)
			if !createdCommentRe.MatchString(content) ||
				!strings.Contains(content, " with public key "+tt.want+"\n") {
				t.Errorf("local env file comment = %q, want public key %q", content, tt.want)
			}
		})
	}
}

// TestRestoreAppendsOldKeyWithMatchingPreview verifies Restore appends the old
// key with a "# restored at" comment matching the original preview and makes
// it the active resolved key while keeping earlier entries intact.
func TestRestoreAppendsOldKeyWithMatchingPreview(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "", nil)

	oldPair := crypt.Keypair{
		PublicKey:       "age-pq1-public-key:age1pq1oldkey123456789",
		PublicKeyPrefix: "age-pq1-public-key:age1pq1",
		PrivateKey:      "age-pq1-private-key:old-secret",
	}
	newPair := crypt.Keypair{
		PublicKey:       "age-pq1-public-key:age1pq1newkey123456789",
		PublicKeyPrefix: "age-pq1-public-key:age1pq1",
		PrivateKey:      "age-pq1-private-key:new-secret",
	}
	if err := repo.Retain("api", oldPair); err != nil {
		t.Fatalf("Retain(old): %v", err)
	}
	if err := repo.Retain("api", newPair); err != nil {
		t.Fatalf("Retain(new): %v", err)
	}
	if err := repo.Restore("api", oldPair); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	data, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	wantPreview := "age-pq1-public-key:age1pq1oldkey12..."
	if !createdCommentRe.MatchString(content) ||
		!strings.Contains(content, " with public key "+wantPreview+"\n") {
		t.Errorf("missing creation preview %q in:\n%s", wantPreview, content)
	}
	if !restoredCommentRe.MatchString(content) ||
		!strings.Contains(
			content, " after a failed rotation, public key "+wantPreview+"\n",
		) {
		t.Errorf("missing restoration preview %q in:\n%s", wantPreview, content)
	}
	wantNewLine := `ENVX_PRIVATE_KEY_API="age-pq1-private-key:new-secret"`
	if !strings.Contains(content, wantNewLine) {
		t.Errorf("new key entry should remain in file:\n%s", content)
	}
	testutil.AssertPerm(t, path, 0o600)

	got, err := repo.Resolve("api", oldPair.PublicKey)
	if err != nil || got.Value != oldPair.PrivateKey || got.Origin != secrets.OriginStore {
		t.Errorf(
			"Resolve after Restore = %+v, %v; want %q from store",
			got, err, oldPair.PrivateKey,
		)
	}
}

// TestRestoreExistingActiveKeyIsNotRewritten verifies Restore of the already
// active key leaves the local env file byte-for-byte unchanged.
func TestRestoreExistingActiveKeyIsNotRewritten(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "", nil)
	pair := crypt.Keypair{PublicKey: "pub", PrivateKey: "key"}
	if err := repo.Retain("api", pair); err != nil {
		t.Fatal(err)
	}
	before, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Restore("api", pair); err != nil {
		t.Fatal(err)
	}
	after, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("local env file changed:\n%q\n%q", before, after)
	}
}
