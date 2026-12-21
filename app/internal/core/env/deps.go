package env

import (
	"github.com/go-envx/envx/v2/app/internal/core/value"
	"github.com/go-envx/envx/v2/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v2/app/internal/lib/process"
)

// NamespaceFile holds the raw bytes and source path of one namespace file.
type NamespaceFile struct {
	// Data is the raw YAML content of the namespace file.
	Data []byte
	// SourcePath is the file the data was read from.
	SourcePath string
}

// NamespaceReader loads single-file namespace definitions.
type NamespaceReader interface {
	// Load reads <include>.yaml for an include path.
	Load(includePath string) (NamespaceFile, error)
}

// ValueResolver dereferences and diagnoses one winning scalar value, returning
// unrecognized values unchanged.
type ValueResolver interface {
	// Resolve materializes raw under the resolver's reveal policy.
	Resolve(raw, environment string) (string, error)
	// Evaluate classifies and diagnoses raw without returning an error.
	Evaluate(raw, environment string) value.Evaluation
}

// ResolverParams configures one operation-scoped value resolver.
type ResolverParams struct {
	// Reveal decrypts or fetches values instead of masking them.
	Reveal bool
}

// Executor runs a child process.
type Executor func(process.Command) error

// Dependencies are the adapters a Service uses. Only EnvNamespaces is required;
// the others are required only by the operations that use them.
type Dependencies struct {
	// EnvNamespaces loads namespace files.
	EnvNamespaces NamespaceReader
	// HostEnvLookup serves host variables; nil is empty.
	HostEnvLookup *hostenv.Lookup
	// NewValueResolver creates an operation-scoped resolver; nil is identity
	// resolution.
	NewValueResolver func(params ResolverParams) (ValueResolver, error)
	// ProcessRunner runs child processes; required by Run.
	ProcessRunner Executor
}
