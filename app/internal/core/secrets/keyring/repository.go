package keyring

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	"github.com/go-envx/envx/v2/app/internal/core/workspace"
	"github.com/go-envx/envx/v2/app/internal/lib/atomicfile"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
	"github.com/go-envx/envx/v2/app/internal/lib/filex"
	"github.com/go-envx/envx/v2/app/internal/lib/git"
	"github.com/go-envx/envx/v2/app/internal/lib/hostenv"
)

var _ secrets.Keys = (*Repository)(nil)

const (
	// EnvPrefix prefixes group-specific private-key variables.
	EnvPrefix = "ENVX_PRIVATE_KEY"

	defaultFilename     = "envx.local.env"
	timestampLayout     = "2006-01-02 15:04:05"
	publicKeyPreviewLen = 8
)

// Repository resolves private keys from the process environment and the local
// env file, and retains new keys in that file.
type Repository struct {
	// mu serializes Retain and Restore calls so concurrent writes and .gitignore
	// updates do not race on the same files.
	mu sync.Mutex
	// path is the fallback local env file path when hostEnv supplies none.
	path string
	// hostEnv serves process-environment overrides and the effective local env
	// file path.
	hostEnv *hostenv.Lookup
}

// New constructs a keyring repository. An empty path uses "envx.local.env"; a
// nil hostEnv means no environment overrides.
func New(path string, hostEnv *hostenv.Lookup) (*Repository, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = defaultFilename
	}
	return &Repository{path: path, hostEnv: hostEnv}, nil
}

// Location returns the local env file path.
func (r *Repository) Location() string {
	if file, err := r.effectivePath(); err == nil && file != "" {
		return file
	}
	return r.path
}

// Resolve returns a group's private key from ENVX_PRIVATE_KEY_<GROUP> in the
// process environment, falling back to the local env file.
func (r *Repository) Resolve(group, _ string) (secrets.PrivateKey, error) {
	name, err := secrets.NormalizeGroup(group)
	if err != nil {
		return secrets.PrivateKey{}, err
	}
	specific := EnvPrefix + "_" + strings.ToUpper(name)

	override, ok, err := r.hostEnv.Get(specific)
	if err != nil {
		return secrets.PrivateKey{}, err
	}
	if ok && override.File == "" {
		if strings.TrimSpace(override.Value) == "" {
			return secrets.PrivateKey{}, fmt.Errorf(
				"%w: environment variable %s is empty", secrets.ErrInvalidKey, specific,
			)
		}
		return secrets.PrivateKey{Value: override.Value, Origin: specific}, nil
	}

	path, err := r.effectivePath()
	if err != nil {
		return secrets.PrivateKey{}, err
	}
	data, err := filex.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return secrets.PrivateKey{}, unavailable(group)
	}
	if err != nil {
		return secrets.PrivateKey{}, fmt.Errorf(
			"reading private keys %s: %w", path, err,
		)
	}
	vars, err := hostenv.Parse(string(data))
	if err != nil {
		return secrets.PrivateKey{}, fmt.Errorf(
			"%w: %s: %w", secrets.ErrInvalidKey, path, err,
		)
	}
	value, ok := vars[specific]
	if !ok {
		return secrets.PrivateKey{}, unavailable(group)
	}
	if strings.TrimSpace(value) == "" {
		return secrets.PrivateKey{}, fmt.Errorf(
			"%w: %s in %s is empty", secrets.ErrInvalidKey, specific, path,
		)
	}
	return secrets.PrivateKey{Value: value, Origin: secrets.OriginStore}, nil
}

// Retain durably appends a group's ENVX_PRIVATE_KEY_<GROUP> entry and creation
// comment to the local env file without rewriting existing lines. The file is
// Git-ignored before any key material is written and is kept owner-only.
func (r *Repository) Retain(group string, pair crypt.Keypair) error {
	comment := fmt.Sprintf(
		"# created at %s with public key %s",
		time.Now().UTC().Format(timestampLayout),
		truncatePublicKey(pair),
	)
	return r.appendKey(group, pair, comment)
}

// Restore durably appends a group's previous ENVX_PRIVATE_KEY_<GROUP> entry
// and restoration comment to the local env file so it becomes the active key
// again without rewriting existing lines.
func (r *Repository) Restore(group string, pair crypt.Keypair) error {
	comment := fmt.Sprintf(
		"# restored at %s after a failed rotation, public key %s",
		time.Now().UTC().Format(timestampLayout),
		truncatePublicKey(pair),
	)
	return r.appendKey(group, pair, comment)
}

// appendKey validates inputs, ensures the local env file is Git-ignored, and
// appends comment and ENVX_PRIVATE_KEY_<GROUP> unless the key is already active.
func (r *Repository) appendKey(group string, pair crypt.Keypair, comment string) error {
	name, err := secrets.NormalizeGroup(group)
	if err != nil {
		return err
	}
	if pair.PublicKey == "" || pair.PrivateKey == "" {
		return errors.New("keypair is incomplete")
	}
	if strings.ContainsAny(pair.PublicKey, "\r\n") {
		return errors.New("public key contains a line break")
	}
	if strings.ContainsAny(pair.PrivateKey, "\r\n") {
		return errors.New("private key contains a line break")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	path, err := r.effectivePath()
	if err != nil {
		return err
	}
	if err := git.EnsureIgnoredRule(path, ignoreRule(path)); err != nil {
		return err
	}

	data, err := filex.Read(path)
	created := errors.Is(err, os.ErrNotExist)
	if err != nil && !created {
		return fmt.Errorf("reading private keys %s: %w", path, err)
	}
	specific := EnvPrefix + "_" + strings.ToUpper(name)
	if !created {
		vars, err := hostenv.Parse(string(data))
		if err != nil {
			return fmt.Errorf("%w: %s: %w", secrets.ErrInvalidKey, path, err)
		}
		if vars[specific] == pair.PrivateKey {
			return nil
		}
	}

	entry := fmt.Sprintf("%s\n%s=%q\n", comment, specific, pair.PrivateKey)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		entry = "\n" + entry
	}
	if err := appendPrivate(path, entry, created); err != nil {
		return fmt.Errorf("writing private keys %s: %w", path, err)
	}
	return nil
}

// effectivePath returns the host lookup's local env file when configured,
// falling back to r.path.
func (r *Repository) effectivePath() (string, error) {
	if r.hostEnv != nil {
		file, err := r.hostEnv.File()
		if err != nil {
			return "", err
		}
		if file != "" {
			return file, nil
		}
	}
	return r.path, nil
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
	//nolint:gosec // G304: path is the configured local env file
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

// unavailable reports a group with no private key in any source.
func unavailable(group string) error {
	return fmt.Errorf("%w for group %q", secrets.ErrKeyNotAvailable, group)
}

// truncatePublicKey formats a public key for the creation comment as its
// prefix plus up to 8 characters (with "..." when truncated).
func truncatePublicKey(pair crypt.Keypair) string {
	prefix := pair.PublicKeyPrefix
	if prefix == "" {
		if idx := strings.IndexByte(pair.PublicKey, ':'); idx >= 0 {
			prefix = pair.PublicKey[:idx+1]
		}
	}
	rest, ok := strings.CutPrefix(pair.PublicKey, prefix)
	if !ok {
		prefix = ""
		rest = pair.PublicKey
	}
	runes := []rune(rest)
	if len(runes) <= publicKeyPreviewLen {
		return prefix + rest
	}
	return prefix + string(runes[:publicKeyPreviewLen]) + "..."
}
