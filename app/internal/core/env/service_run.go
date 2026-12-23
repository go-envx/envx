package env

import (
	"errors"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/process"
	"github.com/go-envx/envx/v3/app/internal/lib/stdio"
)

// RunParams selects the environment and the child command.
type RunParams struct {
	// Project names the declared project; empty selects the only project.
	Project string
	// Args is the command followed by its arguments.
	Args []string
	// Streams are the child's standard streams; nil streams are EOF or discard.
	Streams stdio.Streams
	// IgnoreErrors downgrades per-key failures to warnings.
	IgnoreErrors bool
	// OnWarning presents each downgraded failure before the child starts; an
	// error aborts the run. Nil discards warnings.
	OnWarning func(diagnostic.Finding) error
	// OnInject presents the injected variables after any warnings and before the
	// child starts; an error aborts the run. Nil skips the report.
	OnInject func(Injection) error
	// Options are setting overrides that win over the manifest.
	Options workspace.Settings
}

// Injection describes the declared variables passed to a child. It carries no
// values, so presenting it cannot expose a secret.
type Injection struct {
	// Project is the selected project, including when selected implicitly.
	Project string
	// Environment is the selected environment.
	Environment string
	// WorkspaceDir is the workspace root that source paths are relative to.
	WorkspaceDir string
	// Variables lists the declared variables sorted by key, excluding variables
	// that only the host defines.
	Variables []InjectedVariable
}

// InjectedVariable is one declared variable passed to a child.
type InjectedVariable struct {
	// Key is the variable name the child receives.
	Key string
	// Origin records the winning and shadowed sources.
	Origin resolve.Origin
}

// Run materializes the environment and executes the command with exactly that
// environment. The child's exit status is returned by the executor.
func (s *Service) Run(params RunParams) error {
	if s.runner == nil {
		return errors.New("executor is required")
	}
	if len(params.Args) == 0 {
		return process.ErrNoCommand
	}
	result, err := s.Materialize(MaterializeParams{
		Project:      params.Project,
		IgnoreErrors: params.IgnoreErrors,
		Options:      params.Options,
	})
	if err != nil {
		return err
	}
	if params.OnWarning != nil {
		for i := range result.Warnings {
			if err := params.OnWarning(result.Warnings[i]); err != nil {
				return err
			}
		}
	}
	if params.OnInject != nil {
		if err := params.OnInject(s.injection(&result)); err != nil {
			return err
		}
	}
	return s.runner(process.Command{
		Args:    slices.Clone(params.Args),
		Env:     result.Environment.All(),
		Streams: params.Streams.Normalized(),
	})
}

// injection describes the declared variables in result.
func (s *Service) injection(result *MaterializeResult) Injection {
	variables := make([]InjectedVariable, 0, len(result.Declared))
	for _, key := range result.Declared {
		origin, _ := result.Environment.Origin(key)
		variables = append(variables, InjectedVariable{Key: key, Origin: origin})
	}
	return Injection{
		Project:      result.Project,
		Environment:  result.EnvironmentName,
		WorkspaceDir: s.root,
		Variables:    variables,
	}
}
