package keyring

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/atomicfile"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
	"github.com/go-envx/envx/v3/app/internal/lib/git"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
)

var _ secrets.Keys = (*Repository)(nil)

const (
	// KeysVar holds private keys in the local keys file format. Set in the host
	// environment (the process or the local env file), it replaces the local
	// keys file.
	KeysVar = "ENVX_PRIVATE_KEY"
	// FileVar overrides the local keys file path.
	FileVar = "ENVX_LOCAL_KEYS_PATH"

	// defaultFilename is the fallback local keys file name.
	defaultFilename = "envx.local.keys"
	// timestampLayout formats UTC creation timestamps in the keys file.
	timestampLayout = "2006-01-02 15:04:05"
)

// Repository resolves private keys from ENVX_PRIVATE_KEY or the local keys
// file, and retains new keys in that file. Both hold whitespace-separated envx
// private keys; lines starting with "#" are comments. A key is selected by the
// keypair identifier it carries, so a file may hold any number of keys for any
// number of groups.
type Repository struct {
	// mu serializes Retain calls so concurrent writes and .gitignore updates do
	// not race on the same files.
	mu sync.Mutex
	// path is the local keys file path when ENVX_LOCAL_KEYS_PATH is unset.
	path string
	// root is the workspace root; key files under it are always Git-ignored.
	root string
	// hostEnv serves ENVX_PRIVATE_KEY and ENVX_LOCAL_KEYS_PATH.
	hostEnv *hostenv.Lookup
}

// entry is one parsed private key.
type entry struct {
	// id is the keypair identifier parsed from the private key.
	id string
	// value is the raw private key string.
	value string
}

// New constructs a keyring repository for the workspace at root. An empty path
// uses "envx.local.keys"; a nil hostEnv means no environment overrides.
func New(path, root string, hostEnv *hostenv.Lookup) (*Repository, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = defaultFilename
	}
	return &Repository{path: path, root: root, hostEnv: hostEnv}, nil
}

// Location returns the local keys file path.
func (r *Repository) Location() string {
	if file, err := r.effectivePath(); err == nil {
		return file
	}
	return r.path
}

// Resolve returns the private key whose keypair identifier is id from
// ENVX_PRIVATE_KEY when the host environment sets it, and from the local keys
// file otherwise. The last matching key wins.
func (r *Repository) Resolve(group, id string) (secrets.PrivateKey, error) {
	keys, origin, source, err := r.load()
	if err != nil {
		return secrets.PrivateKey{}, err
	}
	for _, key := range slices.Backward(keys) {
		if id != "" && key.id == id {
			return secrets.PrivateKey{Value: key.value, Origin: origin}, nil
		}
	}
	return secrets.PrivateKey{}, fmt.Errorf(
		"%w for group %q: no key with id %q in %s",
		secrets.ErrKeyNotAvailable, group, id, source,
	)
}

// Retain durably appends a group's private key, under a comment stamped with
// at, to the local keys file without rewriting existing lines, then reads the
// file back to confirm the key is there. It writes even when ENVX_PRIVATE_KEY
// is set; see Override. A file under the workspace root or in a Git repository
// is Git-ignored before any key material is written; one elsewhere, such as a
// temporary file for scripted rotation, has nothing to protect it from. The
// file is kept owner-only.
func (r *Repository) Retain(group string, pair crypt.Keypair, at time.Time) error {
	name, err := secrets.NormalizeGroup(group)
	if err != nil {
		return err
	}
	if pair.PublicKey == "" || pair.PrivateKey == "" {
		return errors.New("keypair is incomplete")
	}
	if len(strings.Fields(pair.PrivateKey)) != 1 {
		return errors.New("private key contains whitespace")
	}
	if _, err := secrets.PrivateKeyID(pair.PrivateKey); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	path, err := r.effectivePath()
	if err != nil {
		return err
	}
	if r.needsIgnoreRule(path) {
		if err := git.EnsureIgnoredRule(path, ignoreRule(path)); err != nil {
			return err
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("creating directory for %s: %w", path, err)
	}

	data, err := filex.Read(path)
	created := errors.Is(err, os.ErrNotExist)
	if err != nil && !created {
		return fmt.Errorf("reading private keys %s: %w", path, err)
	}
	keys, err := parse(string(data), path)
	if err != nil {
		return err
	}
	retained := func(e entry) bool { return e.value == pair.PrivateKey }
	if slices.ContainsFunc(keys, retained) {
		return nil
	}

	text := fmt.Sprintf(
		"# %s created at %s\n%s\n", name, at.UTC().Format(timestampLayout), pair.PrivateKey,
	)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		text = "\n" + text
	}
	if err := appendPrivate(path, text, created); err != nil {
		return fmt.Errorf("writing private keys %s: %w", path, err)
	}
	data, err = filex.Read(path)
	if err != nil {
		return fmt.Errorf("reading private keys %s: %w", path, err)
	}
	if keys, err = parse(string(data), path); err != nil {
		return err
	}
	if !slices.ContainsFunc(keys, retained) {
		return fmt.Errorf("private key was not found in %s after writing", path)
	}
	return nil
}

// Override describes ENVX_PRIVATE_KEY and where it is set when the host
// environment sets it, and returns "" otherwise.
func (r *Repository) Override() (string, error) {
	v, set, err := r.hostEnv.Get(KeysVar)
	switch {
	case err != nil || !set:
		return "", err
	case v.File == "":
		return KeysVar + " in the process environment", nil
	default:
		return KeysVar + " in " + v.File, nil
	}
}

// load returns the candidate keys, their origin, and the source they were read
// from for error messages.
func (r *Repository) load() (keys []entry, origin, source string, err error) {
	v, set, err := r.hostEnv.Get(KeysVar)
	if err != nil {
		return nil, "", "", err
	}
	if set {
		keys, err = parse(v.Value, KeysVar)
		return keys, KeysVar, KeysVar, err
	}
	path, err := r.effectivePath()
	if err != nil {
		return nil, "", "", err
	}
	data, err := filex.Read(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", "", fmt.Errorf("reading private keys %s: %w", path, err)
	}
	keys, err = parse(string(data), path)
	return keys, secrets.OriginStore, path, err
}

// parse splits content into private keys, skipping blank and "#" lines. Errors
// name the line but never echo key material.
func parse(content, source string) ([]entry, error) {
	var keys []entry
	for n, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for _, key := range strings.Fields(line) {
			id, err := secrets.PrivateKeyID(key)
			if err != nil {
				return nil, fmt.Errorf(
					"%w: %s line %d is not an envx private key",
					secrets.ErrInvalidKey, source, n+1,
				)
			}
			keys = append(keys, entry{id: id, value: key})
		}
	}
	return keys, nil
}

// effectivePath returns ENVX_LOCAL_KEYS_PATH, resolved against the working
// directory, when the host environment sets it non-empty, and r.path otherwise.
func (r *Repository) effectivePath() (string, error) {
	v, _, err := r.hostEnv.Get(FileVar)
	override := v.Value
	if err != nil || override == "" {
		return r.path, err
	}
	abs, err := filepath.Abs(override)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", FileVar, err)
	}
	return abs, nil
}

// needsIgnoreRule reports whether path is under the workspace root, which may
// become a repository later, or already inside a Git repository.
func (r *Repository) needsIgnoreRule(path string) bool {
	if r.root != "" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return true
		}
		// shortcut: paths are compared without resolving symlinks, so a keys file
		// reached through a link into a repository-less workspace is not matched;
		// resolve both sides if that layout turns up.
		rel, err := filepath.Rel(r.root, abs)
		if err == nil && rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return git.InRepository(path)
}

// ignoreRule returns the pattern covering all local files when the file matches
// it, and the exact file name otherwise.
func ignoreRule(path string) string {
	name := filepath.Base(path)
	if ok, _ := filepath.Match(workspace.LocalFilePattern, name); ok {
		return workspace.LocalFilePattern
	}
	return name
}

// appendPrivate appends text to path in a single write, leaving the file
// owner-only and flushed to disk.
func appendPrivate(path, text string, created bool) (err error) {
	//nolint:gosec // G304: path is the configured local keys file
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err := file.Chmod(0o600); err != nil {
		return err
	}
	if _, err := file.WriteString(text); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if created {
		return atomicfile.SyncDir(filepath.Dir(path))
	}
	return nil
}
