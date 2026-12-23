package app

import (
	"github.com/go-envx/envx/v3/app/internal/core/external"
	"github.com/go-envx/envx/v3/app/internal/core/external/bitwarden"
	"github.com/go-envx/envx/v3/app/internal/core/external/onepassword"
	"github.com/go-envx/envx/v3/app/internal/core/external/passwordstate"
	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	secretsStore "github.com/go-envx/envx/v3/app/internal/core/secrets/filestore"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	workspaceStore "github.com/go-envx/envx/v3/app/internal/core/workspace/filestore"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v3/app/internal/lib/crypt/naclbox"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
)

// localEnvPathVar overrides the workspace's local env file path.
const localEnvPathVar = "ENVX_LOCAL_ENV_PATH"

// Factory assembles feature services on demand. The zero value reads the
// process environment.
type Factory struct {
	// Environ returns the host environment as KEY=value entries; nil uses
	// os.Environ.
	Environ func() []string
}

// workspaceOptions pairs a loaded workspace with its host environment lookup.
type workspaceOptions struct {
	// workspace is the loaded workspace manifest.
	workspace workspace.Workspace
	// hostEnv resolves variables from the process environment and local env file.
	hostEnv *hostenv.Lookup
}

// loadWorkspaceOptions loads the workspace at configPath and pairs it with the
// process environment layered over its local env file.
func (f Factory) loadWorkspaceOptions(configPath string) (workspaceOptions, error) {
	ws, err := loadWorkspace(configPath)
	if err != nil {
		return workspaceOptions{}, err
	}
	he := hostenv.NewLookup(hostenv.Options{
		File:    ws.LocalEnvPath,
		FileVar: localEnvPathVar,
		Environ: f.Environ,
	})
	return workspaceOptions{
		workspace: ws,
		hostEnv:   he,
	}, nil
}

// loadWorkspace loads the manifest at configPath, discovering it from the
// working directory when empty.
func loadWorkspace(configPath string) (workspace.Workspace, error) {
	repository, err := workspaceStore.New(
		workspaceStore.Params{Path: configPath},
	)
	if err != nil {
		return workspace.Workspace{}, err
	}
	ws, err := repository.Load()
	if err != nil {
		return workspace.Workspace{}, err
	}
	return *ws, nil
}

// newCiphers registers every supported cryptographic engine and selects the
// configured algorithm as the target cipher for new keypairs.
func newCiphers(algorithm string) (*secrets.Ciphers, error) {
	return secrets.NewCiphers(algorithm, age.Cipher{}, naclbox.Cipher{})
}

// NewCiphers returns the supported cryptographic engines with algorithm as the
// target cipher.
func (Factory) NewCiphers(algorithm string) (*secrets.Ciphers, error) {
	return newCiphers(algorithm)
}

// newProviders registers an adapter for each declared provider.
func newProviders(
	configs workspace.ProvidersConfig, hostEnv *hostenv.Lookup,
) []external.Registration {
	var registrations []external.Registration
	if config := configs.OnePassword; config != nil {
		registrations = append(registrations, external.Registration{
			Provider: onepassword.New(hostEnv, onepassword.Options{}),
			Timeout:  config.Timeout,
		})
	}
	if config := configs.Bitwarden; config != nil {
		registrations = append(registrations, external.Registration{
			Provider: bitwarden.New(hostEnv, bitwarden.Options{
				Projects: config.Projects,
			}),
			Timeout: config.Timeout,
		})
	}
	if config := configs.Passwordstate; config != nil {
		registrations = append(registrations, external.Registration{
			Provider: passwordstate.New(hostEnv, passwordstate.Options{
				URL:     config.URL,
				ListIDs: config.ListIDs,
				Field:   config.Field,
			}),
			Timeout: config.Timeout,
		})
	}
	return registrations
}

// newSecretsStore constructs the workspace secrets document adapter.
func newSecretsStore(ws *workspace.Workspace) (*secretsStore.Repository, error) {
	return secretsStore.New(
		ws.Secrets.SecretsPath,
		secretsStore.Options{Indent: ws.Indent},
	)
}
