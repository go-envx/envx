package env

import (
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/lib/process"
)

// Executor runs a child process.
type Executor func(process.Command) error

// Dependencies are the adapters a Service uses. Only EnvNamespaces is required;
// the others are optional.
type Dependencies struct {
	// EnvNamespaces loads namespace files.
	EnvNamespaces resolve.NamespaceReader
	// HostEnvLookup serves host variables; nil is empty.
	HostEnvLookup *hostenv.Lookup
	// NewValueResolver creates an operation-scoped resolver; nil leaves secret
	// references unresolved.
	NewValueResolver func(params resolve.ResolverParams) (resolve.ValueResolver, error)
	// ProcessRunner executes child processes.
	ProcessRunner Executor
}
