package app

import (
	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/external"
	namespaceStore "github.com/go-envx/envx/v3/app/internal/core/namespace/filestore"
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	"github.com/go-envx/envx/v3/app/internal/core/secrets/keyring"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/lib/process"
)

// valueResolverFactory builds operation-scoped value resolvers.
type valueResolverFactory struct {
	// hostEnv serves private-key overrides and provider credentials.
	hostEnv *hostenv.Lookup
	// secretsReader reads the workspace secrets store.
	secretsReader secrets.Reader
	// localKeysPath locates the machine-local private keys file.
	localKeysPath string
	// workspaceRoot is the workspace root directory.
	workspaceRoot string
	// ciphers provides the target cipher and supported cryptographic engines.
	ciphers *secrets.Ciphers
	// providers declares the enabled external providers.
	providers workspace.ProvidersConfig
}

// newValueResolver builds a resolver whose keyring and external providers read
// overrides and credentials from the shared host lookup.
func (f valueResolverFactory) newValueResolver(
	params resolve.ResolverParams,
) (resolve.ValueResolver, error) {
	keys, err := keyring.New(f.localKeysPath, f.workspaceRoot, f.hostEnv)
	if err != nil {
		return nil, err
	}
	storeResolver, err := secrets.NewResolver(
		f.secretsReader, keys, f.ciphers, params.Reveal,
	)
	if err != nil {
		return nil, err
	}
	resolver, err := external.NewResolver(external.ResolverParams{
		Next:      storeResolver,
		Reveal:    params.Reveal,
		Providers: newProviders(f.providers, f.hostEnv),
	})
	if err != nil {
		return nil, err
	}
	return resolver, nil
}

// NewEnvService assembles the environment service for the workspace at configPath.
func (f Factory) NewEnvService(configPath string) (*env.Service, error) {
	o, err := f.loadWorkspaceOptions(configPath)
	if err != nil {
		return nil, err
	}
	return envService(o)
}

// envService wires the environment service over the shared host lookup.
func envService(o workspaceOptions) (*env.Service, error) {
	ciphers, err := newCiphers(o.workspace.Secrets.Cipher)
	if err != nil {
		return nil, err
	}
	store, err := newSecretsStore(&o.workspace)
	if err != nil {
		return nil, err
	}
	factory := valueResolverFactory{
		hostEnv:       o.hostEnv,
		secretsReader: store,
		localKeysPath: o.workspace.LocalKeysPath,
		workspaceRoot: o.workspace.Root,
		ciphers:       ciphers,
		providers:     o.workspace.Secrets.Providers,
	}
	return env.New(o.workspace, env.Dependencies{
		EnvNamespaces:    namespaceStore.Repository{},
		HostEnvLookup:    o.hostEnv,
		NewValueResolver: factory.newValueResolver,
		ProcessRunner:    process.Run,
	})
}
