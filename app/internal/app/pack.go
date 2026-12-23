package app

import (
	namespaceStore "github.com/go-envx/envx/v3/app/internal/core/namespace/filestore"
	"github.com/go-envx/envx/v3/app/internal/core/pack"
	workspaceStore "github.com/go-envx/envx/v3/app/internal/core/workspace/filestore"
)

// NewPackService assembles the pack service for the workspace at configPath. Packing
// carries ciphertext unchanged, so no cipher or private keys are wired.
func (Factory) NewPackService(configPath string) (*pack.Service, error) {
	ws, err := loadWorkspace(configPath)
	if err != nil {
		return nil, err
	}
	secretsStore, err := newSecretsStore(&ws)
	if err != nil {
		return nil, err
	}
	return pack.New(ws, pack.Dependencies{
		Namespaces:     namespaceStore.Repository{},
		EncodeManifest: workspaceStore.Encode,
		Secrets:        secretsStore,
	})
}
