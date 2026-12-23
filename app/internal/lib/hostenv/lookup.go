package hostenv

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/joho/godotenv"
)

// Options configures a Lookup.
type Options struct {
	// File is an optional dotenv file; empty reads none.
	File string
	// FileVar optionally names a process variable whose non-empty value
	// replaces File, resolved against the working directory. Only the process
	// environment is consulted, since the variable locates the file.
	FileVar string
	// Environ returns the process environment as KEY=value entries; nil uses
	// os.Environ.
	Environ func() []string
}

// Var is one host variable and where it came from.
type Var struct {
	// Value is the variable's raw string value.
	Value string
	// File is the dotenv file that supplied the value; empty for the process
	// environment.
	File string
}

// loaded is the cached result of reading the process environment and local env
// file.
type loaded struct {
	// vars holds the merged host variables keyed by name.
	vars map[string]Var
	// file is the resolved dotenv file path, or empty when none is configured.
	file string
}

// Lookup serves host variables from the process environment and an optional
// variables file. The process environment wins. It reads both once, on first use,
// and is safe for concurrent use. A nil *Lookup is empty.
type Lookup struct {
	// load lazily reads and caches the environment and dotenv file once.
	load func() (loaded, error)
}

// NewLookup returns a Lookup that defers all reads to its first use.
func NewLookup(opts Options) *Lookup {
	return &Lookup{load: sync.OnceValues(func() (loaded, error) {
		return read(opts)
	})}
}

// From returns a Lookup backed by the provided KEY=value entries.
func From(environ []string) *Lookup {
	return NewLookup(Options{Environ: func() []string { return environ }})
}

// File returns the effective local env file path after applying Options.FileVar,
// or an empty string when no file is configured.
func (l *Lookup) File() (string, error) {
	if l == nil {
		return "", nil
	}
	res, err := l.load()
	if err != nil {
		return "", err
	}
	return res.file, nil
}

// Get returns the named variable and whether it is present. An empty value is
// present.
func (l *Lookup) Get(name string) (Var, bool, error) {
	if l == nil {
		return Var{}, false, nil
	}
	res, err := l.load()
	if err != nil {
		return Var{}, false, err
	}
	v, ok := res.vars[name]
	return v, ok, nil
}

// All returns a copy of every variable.
func (l *Lookup) All() (map[string]Var, error) {
	if l == nil {
		return map[string]Var{}, nil
	}
	res, err := l.load()
	if err != nil {
		return nil, err
	}
	return maps.Clone(res.vars), nil
}

// Values returns every variable's value by name.
func (l *Lookup) Values() (map[string]string, error) {
	vars, err := l.All()
	if err != nil {
		return nil, err
	}
	values := make(map[string]string, len(vars))
	for name, v := range vars {
		values[name] = v.Value
	}
	return values, nil
}

// read merges the file under the process environment.
func read(opts Options) (loaded, error) {
	environ := os.Environ
	if opts.Environ != nil {
		environ = opts.Environ
	}
	vars := make(map[string]Var)
	process := make(map[string]string)
	for _, entry := range environ() {
		if name, value, found := strings.Cut(entry, "="); found {
			process[name] = value
		}
	}
	file := opts.File
	if override := process[opts.FileVar]; opts.FileVar != "" && override != "" {
		abs, err := filepath.Abs(override)
		if err != nil {
			return loaded{}, fmt.Errorf("resolving %s: %w", opts.FileVar, err)
		}
		file = abs
	}
	if file != "" {
		fileVars, err := ReadFile(file)
		if err != nil {
			return loaded{}, err
		}
		for name, value := range fileVars {
			vars[name] = Var{Value: value, File: file}
		}
	}
	for name, value := range process {
		vars[name] = Var{Value: value}
	}
	return loaded{vars: vars, file: file}, nil
}

// Parse decodes dotenv content into a map of variable names to values.
func Parse(content string) (map[string]string, error) {
	return godotenv.Unmarshal(content)
}

// ReadFile parses a dotenv file; a missing file returns a nil map and no error.
func ReadFile(path string) (map[string]string, error) {
	//nolint:gosec // the path is the configured local env file
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	values, err := Parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return values, nil
}
