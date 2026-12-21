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
	"time"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/core/secrets/keyring"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/testutil"
)

// createdCommentRe matches a Retain creation timestamp comment for group "api".
var createdCommentRe = regexp.MustCompile(
	`(?m)^# api created at \d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$`,
)

// privateKey returns a well-formed envx private key for an 8-character id.
func privateKey(id string) string {
	return "age-pq1-private-key:" + id + ":native-" + id
}

// pair returns a keypair whose private key carries id.
func pair(id string) crypt.Keypair {
	return crypt.Keypair{
		PublicKey:  "age-pq1-public-key:" + id + ":public-" + id,
		PrivateKey: privateKey(id),
	}
}

// hostEnv returns a host lookup over process vars.
func hostEnv(vars map[string]string) *hostenv.Lookup {
	environ := make([]string, 0, len(vars))
	for name, value := range vars {
		environ = append(environ, name+"="+value)
	}
	return hostenv.From(environ)
}

// newRepository returns a keyring repository over a temp local keys file
// seeded with content.
func newRepository(
	t *testing.T, content string, vars map[string]string,
) (repo *keyring.Repository, path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "envx.local.keys")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	repo, err := keyring.New(path, filepath.Dir(path), hostEnv(vars))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return repo, path
}

// TestResolveMatchesByKeypairID verifies keys separated by any whitespace,
// around comments and blank lines, are selected by the id they carry, and that
// the last of several keys with one id wins.
func TestResolveMatchesByKeypairID(t *testing.T) {
	t.Parallel()
	file := "# api\n" + privateKey("aaaaaaaa") + "\n\n" +
		"  # web and worker\r\n" +
		privateKey("bbbbbbbb") + " \t" + privateKey("cccccccc") + "\n" +
		"age-pq1-private-key:aaaaaaaa:replacement\n"
	repo, _ := newRepository(t, file, nil)

	for id, want := range map[string]string{
		"aaaaaaaa": "age-pq1-private-key:aaaaaaaa:replacement",
		"bbbbbbbb": privateKey("bbbbbbbb"),
		"cccccccc": privateKey("cccccccc"),
	} {
		key, err := repo.Resolve("any", id)
		if err != nil || key.Value != want || key.Origin != secrets.OriginStore {
			t.Errorf("Resolve(%s) = %+v, %v; want %q from store", id, key, err, want)
		}
	}
}

// TestResolveProcessVarReplacesFile verifies ENVX_PRIVATE_KEY in the process
// environment is the only source when set.
func TestResolveProcessVarReplacesFile(t *testing.T) {
	t.Parallel()
	repo, _ := newRepository(t, privateKey("aaaaaaaa")+"\n", map[string]string{
		keyring.KeysVar: "# ci\n" + privateKey("bbbbbbbb") + " " + privateKey("cccccccc"),
	})

	key, err := repo.Resolve("api", "cccccccc")
	if err != nil || key.Value != privateKey("cccccccc") || key.Origin != keyring.KeysVar {
		t.Errorf("Resolve = %+v, %v; want key from %s", key, err, keyring.KeysVar)
	}
	_, err = repo.Resolve("api", "aaaaaaaa")
	if !errors.Is(err, secrets.ErrKeyNotAvailable) {
		t.Errorf("Resolve(file key) error = %v, want %v", err, secrets.ErrKeyNotAvailable)
	}
}

// TestOverrideProcessVar verifies Override describes a process ENVX_PRIVATE_KEY
// and is empty when it is unset.
func TestOverrideProcessVar(t *testing.T) {
	t.Parallel()
	for vars, want := range map[string]string{
		"":                     "",
		privateKey("aaaaaaaa"): keyring.KeysVar + " in the process environment",
	} {
		env := map[string]string{}
		if vars != "" {
			env[keyring.KeysVar] = vars
		}
		repo, _ := newRepository(t, "", env)
		if got, err := repo.Override(); err != nil || got != want {
			t.Errorf("Override = %q, %v; want %q", got, err, want)
		}
	}
}

// localEnvRepository returns a repository over dir whose host environment is
// the given local env file content layered under environ.
func localEnvRepository(
	t *testing.T, dir, content string, environ ...string,
) *keyring.Repository {
	t.Helper()
	localEnv := filepath.Join(dir, "envx.local.env")
	if err := os.WriteFile(localEnv, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	lookup := hostenv.NewLookup(hostenv.Options{
		File: localEnv, Environ: func() []string { return environ },
	})
	repo, err := keyring.New(filepath.Join(dir, "envx.local.keys"), dir, lookup)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

// TestLocalEnvFileKeyReplacesKeysFile verifies ENVX_PRIVATE_KEY in the local
// env file replaces the local keys file, that the process value wins over it,
// and that Retain still writes to the keys file while Override names the env
// file.
func TestLocalEnvFileKeyReplacesKeysFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	keysFile := filepath.Join(dir, "envx.local.keys")
	fileKey := []byte(privateKey("aaaaaaaa") + "\n")
	if err := os.WriteFile(keysFile, fileKey, 0o600); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf("%s=%q\n", keyring.KeysVar, privateKey("bbbbbbbb"))
	repo := localEnvRepository(t, dir, content)

	key, err := repo.Resolve("api", "bbbbbbbb")
	if err != nil || key.Value != privateKey("bbbbbbbb") || key.Origin != keyring.KeysVar {
		t.Errorf("Resolve = %+v, %v; want key from local env file", key, err)
	}
	_, err = repo.Resolve("api", "aaaaaaaa")
	if !errors.Is(err, secrets.ErrKeyNotAvailable) {
		t.Errorf("Resolve(file key) error = %v, want %v", err, secrets.ErrKeyNotAvailable)
	}
	if err := repo.Retain("api", pair("cccccccc"), time.Now()); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	data, err := filex.Read(keysFile)
	if err != nil || !strings.Contains(string(data), privateKey("cccccccc")) {
		t.Errorf("keys file = %q, %v; want the retained key", data, err)
	}
	_, err = repo.Resolve("api", "cccccccc")
	if !errors.Is(err, secrets.ErrKeyNotAvailable) {
		t.Errorf("Resolve(retained key) error = %v, want the override to win", err)
	}
	override, err := repo.Override()
	want := keyring.KeysVar + " in " + filepath.Join(dir, "envx.local.env")
	if err != nil || override != want {
		t.Errorf("Override = %q, %v; want %q", override, err, want)
	}

	process := localEnvRepository(
		t, t.TempDir(), content, keyring.KeysVar+"="+privateKey("cccccccc"),
	)
	if _, err := process.Resolve("api", "cccccccc"); err != nil {
		t.Errorf("Resolve(process key) error = %v, want process value to win", err)
	}
}

// TestLocalEnvFileSelectsKeysFile verifies ENVX_LOCAL_KEYS_PATH in the local env
// file redirects the local keys file.
func TestLocalEnvFileSelectsKeysFile(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "machine.keys")
	repo := localEnvRepository(t, t.TempDir(), keyring.FileVar+"="+outside+"\n")

	if err := repo.Retain("api", pair("aaaaaaaa"), time.Now()); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	if got := repo.Location(); got != outside {
		t.Errorf("Location = %q, want %q", got, outside)
	}
}

// TestLocalKeysVarSelectsFile verifies ENVX_LOCAL_KEYS_PATH redirects both Resolve
// and Retain.
func TestLocalKeysVarSelectsFile(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "machine.keys")
	repo, _ := newRepository(t, "", map[string]string{keyring.FileVar: outside})

	if err := repo.Retain("api", pair("aaaaaaaa"), time.Now()); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	if got := repo.Location(); got != outside {
		t.Errorf("Location = %q, want %q", got, outside)
	}
	key, err := repo.Resolve("api", "aaaaaaaa")
	if err != nil || key.Value != privateKey("aaaaaaaa") {
		t.Errorf("Resolve = %+v, %v; want retained key", key, err)
	}
}

// TestResolveFailures verifies absent keys are unavailable and malformed
// sources are invalid without echoing key material.
func TestResolveFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		vars    map[string]string
		target  error
	}{
		{"missing file", "", nil, secrets.ErrKeyNotAvailable},
		{"comments only", "# nothing yet\n\n", nil, secrets.ErrKeyNotAvailable},
		{"other id", privateKey("bbbbbbbb") + "\n", nil, secrets.ErrKeyNotAvailable},
		{
			"empty process var", privateKey("aaaaaaaa") + "\n",
			map[string]string{keyring.KeysVar: ""},
			secrets.ErrKeyNotAvailable,
		},
		{"not a key", "# ok\nsecret-material\n", nil, secrets.ErrInvalidKey},
		{
			"old variable format", "ENVX_PRIVATE_KEY_API=\"secret-material\"\n",
			nil, secrets.ErrInvalidKey,
		},
		{
			"malformed process var", "",
			map[string]string{keyring.KeysVar: "secret-material"},
			secrets.ErrInvalidKey,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo, _ := newRepository(t, tt.content, tt.vars)
			_, err := repo.Resolve("api", "aaaaaaaa")
			if !errors.Is(err, tt.target) {
				t.Errorf("Resolve error = %v, want %v", err, tt.target)
			}
			if err != nil && strings.Contains(err.Error(), "secret-material") {
				t.Errorf("Resolve error leaked key material: %v", err)
			}
		})
	}
}

// TestRetainPreservesExistingContentAndWritesComment verifies retaining a new
// key appends a creation comment and the key while keeping existing lines
// intact and owner-only permissions.
func TestRetainPreservesExistingContentAndWritesComment(t *testing.T) {
	t.Parallel()
	initial := "# keep me\n" + privateKey("aaaaaaaa") + "\n"
	repo, path := newRepository(t, initial, nil)

	if err := repo.Retain("API", pair("bbbbbbbb"), time.Now()); err != nil {
		t.Fatalf("Retain: %v", err)
	}

	data, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.HasPrefix(content, initial) {
		t.Errorf("existing content changed:\n%s", content)
	}
	if !strings.HasSuffix(content, "\n"+privateKey("bbbbbbbb")+"\n") {
		t.Errorf("new key not appended:\n%s", content)
	}
	if !createdCommentRe.MatchString(content) {
		t.Errorf("missing creation comment:\n%s", content)
	}
	testutil.AssertPerm(t, path, 0o600)

	for _, id := range []string{"aaaaaaaa", "bbbbbbbb"} {
		if _, err := repo.Resolve("api", id); err != nil {
			t.Errorf("Resolve(%s): %v", id, err)
		}
	}
}

// TestRetainIgnoresLocalKeysFile verifies the directory holds only the keys
// file and a .gitignore naming envx.local.*.
func TestRetainIgnoresLocalKeysFile(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "", nil)

	if err := repo.Retain("api", pair("aaaaaaaa"), time.Now()); err != nil {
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

// TestRetainIgnoresOnlyWorkspaceOrRepositoryFiles verifies ENVX_LOCAL_KEYS_PATH
// outside the workspace gets a .gitignore only when it is in a repository, and
// that the key is written either way.
func TestRetainIgnoresOnlyWorkspaceOrRepositoryFiles(t *testing.T) {
	t.Parallel()
	for name, inRepo := range map[string]bool{"temp dir": false, "repository": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if inRepo {
				if err := os.Mkdir(filepath.Join(dir, ".git"), 0o750); err != nil {
					t.Fatal(err)
				}
			}
			outside := filepath.Join(dir, "nested", "keys")
			repo, _ := newRepository(t, "", map[string]string{keyring.FileVar: outside})

			if err := repo.Retain("api", pair("aaaaaaaa"), time.Now()); err != nil {
				t.Fatalf("Retain: %v", err)
			}
			if _, err := repo.Resolve("api", "aaaaaaaa"); err != nil {
				t.Errorf("Resolve: %v", err)
			}
			_, err := os.Stat(filepath.Join(dir, "nested", ".gitignore"))
			if got := err == nil; got != inRepo {
				t.Errorf(".gitignore written = %v, want %v", got, inRepo)
			}
		})
	}
}

// TestRetainIgnoresCustomFileByName verifies a file outside the envx.local.*
// pattern is ignored by its exact name.
func TestRetainIgnoresCustomFileByName(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "custom.keys")
	repo, err := keyring.New(path, filepath.Dir(path), nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := repo.Retain("api", pair("aaaaaaaa"), time.Now()); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	data, err := filex.Read(filepath.Join(filepath.Dir(path), ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "custom.keys\n"; string(data) != want {
		t.Errorf(".gitignore = %q, want %q", data, want)
	}
}

// TestRetainConcurrentKeepsEveryKey verifies parallel Retain calls drop no key.
func TestRetainConcurrentKeepsEveryKey(t *testing.T) {
	t.Parallel()
	repo, _ := newRepository(t, "", nil)

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Go(func() {
			id := fmt.Sprintf("%08d", i)
			errs <- repo.Retain("group_"+id, pair(id), time.Now())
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
		id := fmt.Sprintf("%08d", i)
		key, err := repo.Resolve("any", id)
		if err != nil || key.Value != privateKey(id) {
			t.Errorf("Resolve(%s) = %q, %v", id, key.Value, err)
		}
	}
}

// TestRetainAppendsAfterMissingNewline verifies an unterminated last line is
// kept intact.
func TestRetainAppendsAfterMissingNewline(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, privateKey("aaaaaaaa"), nil)

	if err := repo.Retain("api", pair("bbbbbbbb"), time.Now()); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	data, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), privateKey("aaaaaaaa")+"\n# api created at ") {
		t.Errorf("keys file = %q", data)
	}
}

// TestRetainExistingKeyIsNotRewritten verifies retaining a key the file already
// holds leaves it byte-for-byte unchanged.
func TestRetainExistingKeyIsNotRewritten(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "", nil)
	if err := repo.Retain("api", pair("aaaaaaaa"), time.Now()); err != nil {
		t.Fatal(err)
	}
	before, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Retain("api", pair("aaaaaaaa"), time.Now()); err != nil {
		t.Fatal(err)
	}
	after, err := filex.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("keys file changed:\n%q\n%q", before, after)
	}
}

// TestRetainTightensPermissions verifies an existing wider file ends up 0600.
func TestRetainTightensPermissions(t *testing.T) {
	t.Parallel()
	repo, path := newRepository(t, "# keys\n", nil)
	//nolint:gosec // G302: deliberately loosened to verify Retain tightens it
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := repo.Retain("api", pair("aaaaaaaa"), time.Now()); err != nil {
		t.Fatalf("Retain: %v", err)
	}
	testutil.AssertPerm(t, path, 0o600)
}

// TestRetainRejectsWithoutWriting verifies invalid input and a malformed
// existing file are rejected before any key is written.
func TestRetainRejectsWithoutWriting(t *testing.T) {
	t.Parallel()

	valid := pair("aaaaaaaa")
	tests := map[string]struct {
		group   string
		pair    crypt.Keypair
		content string
	}{
		"invalid group": {group: "a b", pair: valid},
		"hyphen group":  {group: "my-app", pair: valid},
		"missing public": {
			group: "api", pair: crypt.Keypair{PrivateKey: valid.PrivateKey},
		},
		"missing private": {
			group: "api", pair: crypt.Keypair{PublicKey: valid.PublicKey},
		},
		"private whitespace": {
			group: "api",
			pair:  crypt.Keypair{PublicKey: "p", PrivateKey: valid.PrivateKey + " x"},
		},
		"not an envx key": {
			group: "api", pair: crypt.Keypair{PublicKey: "p", PrivateKey: "raw"},
		},
		"malformed file": {group: "api", pair: valid, content: "raw\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo, path := newRepository(t, tt.content, nil)
			if err := repo.Retain(tt.group, tt.pair, time.Now()); err == nil {
				t.Fatal("Retain succeeded, want error")
			}
			data, _ := filex.Read(path)
			if string(data) != tt.content {
				t.Errorf("keys file = %q, want %q", data, tt.content)
			}
		})
	}
}
