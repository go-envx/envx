package env

import (
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
)

// Service runs environment workflows over a privately copied workspace
// configuration. Each operation reads fresh namespace data, reads the host
// variables, and opens its own resolver.
type Service struct {
	// root is the workspace root directory.
	root string
	// pipeline resolves the workspace's projects.
	pipeline *resolve.Pipeline
	// runner executes child processes; nil when unavailable.
	runner Executor
}

// New validates structural settings and privately copies the workspace
// configuration without performing I/O. Only EnvNamespaces is required.
func New(ws workspace.Workspace, deps Dependencies) (*Service, error) {
	pipeline, err := resolve.New(ws, resolve.Dependencies{
		Namespaces:       deps.EnvNamespaces,
		Host:             deps.HostEnvLookup,
		NewValueResolver: deps.NewValueResolver,
	})
	if err != nil {
		return nil, err
	}
	if err := resolve.ValidatePatterns(&ws); err != nil {
		return nil, err
	}
	return &Service{root: ws.Root, pipeline: pipeline, runner: deps.ProcessRunner}, nil
}

// declare reads a project's environment.
func (s *Service) declare(
	project string, options workspace.Settings,
) (*resolve.Declared, error) {
	definitions, err := s.pipeline.Open(resolve.OpenParams{
		Project: project, Overrides: options,
	})
	if err != nil {
		return nil, err
	}
	return definitions.Declare(resolve.DeclareParams{})
}
