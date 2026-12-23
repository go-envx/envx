package resolve

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/value"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
)

// SourceKind classifies where a value came from.
type SourceKind int

// Source kinds. The zero value is a namespace file.
const (
	SourceNamespace SourceKind = iota
	SourceLocalEnv
	SourceProcess
)

// String returns the kind's stable machine-readable name.
func (k SourceKind) String() string {
	switch k {
	case SourceLocalEnv:
		return "localEnv"
	case SourceProcess:
		return "process"
	default:
		return "namespace"
	}
}

// Source identifies one contribution to a value.
type Source struct {
	// Path is the namespace file or the local env file; empty for a process
	// variable.
	Path string
	// Key is the dotted file key, or the variable name for a host value.
	Key string
	// Line is the 1-based line in a namespace file; zero for a host value.
	Line int
	// Kind is where the value came from.
	Kind SourceKind
	// Unset reports that the namespace file declares the key without a value for
	// the active environment.
	Unset bool
}

// IsHost reports whether the value came from the host environment, whether the
// process or the local env file.
func (s Source) IsHost() bool {
	return s.Kind != SourceNamespace
}

// newHostSource returns the source of a host value read from file, which is
// empty for a process variable.
func newHostSource(key, file string) Source {
	if file == "" {
		return Source{Key: key, Kind: SourceProcess}
	}
	return Source{Path: file, Key: key, Kind: SourceLocalEnv}
}

// Origin records the winning source and every source it shadowed.
type Origin struct {
	// Winner is the source whose value survived the merge.
	Winner Source
	// Shadowed lists overridden sources, oldest first.
	Shadowed []Source
}

// Location points at the YAML that declares a variable, so a reader can find it
// by searching for the key as written.
type Location struct {
	// YAMLKey is the key as written in the namespace file.
	YAMLKey string
	// File is the namespace file, slash-separated and relative to the workspace
	// root when inside it.
	File string
	// Line is the 1-based line of the value in use, or of the key when it has
	// none.
	Line int
	// Exported is the exported name when a prefix or suffix changes it; empty
	// otherwise.
	Exported string
	// Host names the host value that replaces the YAML one; empty when none does.
	Host string
}

// Position returns the location as "file:line".
func (l Location) Position() string {
	return fmt.Sprintf("%s:%d", l.File, l.Line)
}

// String returns the YAML key followed by its position and anything that makes
// the variable look different outside the file.
func (l Location) String() string {
	notes := []string{l.Position()}
	switch {
	case l.Host != "":
		notes = append(notes, "set by "+l.Host)
	case l.Exported != "":
		notes = append(notes, "exported as "+l.Exported)
	}
	return fmt.Sprintf("%s (%s)", l.YAMLKey, strings.Join(notes, ", "))
}

// Variable is one variable with its provenance, evaluation, and problems.
type Variable struct {
	// Key is the exported name.
	Key string
	// Raw is the winning value as declared; empty for a host value.
	Raw string
	// Declared is the namespace's own value as declared, even when a host value
	// replaces it; empty when the namespace sets none.
	Declared string
	// SecretReferences lists the secret references in Declared, such as
	// "secret://group/key", in order.
	SecretReferences []string
	// Evaluation is the value's classification and most severe finding.
	Evaluation value.Evaluation
	// Findings lists every distinct finding.
	Findings []diagnostic.Finding
	// Err explains why the variable has no usable value; nil when it has one or
	// when masking leaves that unknown.
	Err error
	// Origin records the winning and shadowed sources.
	Origin Origin
	// Location is where the namespace declares the variable.
	Location Location
	// Secret reports whether the value derives from a secret, directly or
	// through substitution.
	Secret bool
	// Internal reports whether the variable is marked $internal: true.
	Internal bool
	// Absent reports whether the variable has no value in the active environment
	// and is included only to carry a diagnostic.
	Absent bool
}

// displayPath returns path slash-separated and relative to root when inside it.
func displayPath(root, path string) string {
	return filepath.ToSlash(filex.RelativeTo(root, path))
}
