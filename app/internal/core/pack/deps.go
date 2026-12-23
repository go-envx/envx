package pack

import (
	"io"

	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
)

// SecretStore reads raw stored secret groups and serializes a selection of
// them, never decrypting values.
type SecretStore interface {
	// Read returns one group; a missing group yields Exists false.
	Read(group string) (secrets.Snapshot, error)
	// Export serializes groups as a run-only store without public keys.
	Export(out io.Writer, groups []secrets.Group) error
}

// Dependencies are the adapters a Service calls; all are required.
type Dependencies struct {
	// Namespaces loads namespace files. It is the reader the environment service
	// uses, so a bundle is built from exactly the files a run would read.
	Namespaces resolve.NamespaceReader
	// EncodeManifest serializes the bundle's workspace without file locations.
	EncodeManifest func(ws *workspace.Workspace) ([]byte, error)
	// Secrets reads the workspace store and exports the bundle store.
	Secrets SecretStore
}
