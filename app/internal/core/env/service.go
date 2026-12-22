package env

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/env/syntax"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// defaultDelimiter joins list items when no delimiter is configured.
const defaultDelimiter = ","

// prefixPattern and suffixPattern restrict affixes to those that keep every
// output key a portable environment variable name. Empty affixes are allowed.
var (
	prefixPattern = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)?$`)
	suffixPattern = regexp.MustCompile(`^[A-Za-z0-9_]*$`)
)

// Service runs environment workflows over a privately copied workspace
// configuration. Each operation reads fresh namespace data, reads the host
// variables, and opens its own resolver.
type Service struct {
	// root is the workspace root directory.
	root string
	// environments lists the declared environments in order.
	environments []string
	// projects maps declared project names to their definitions.
	projects map[string]workspace.Project
	// settings holds the workspace-level settings.
	settings workspace.Settings
	// conflictLevel is the configured severity for NAMESPACE_KEY_CONFLICT.
	conflictLevel severity.Level
	// grammar is the compiled workspace reference syntax.
	grammar *syntax.Grammar
	// deps holds the adapters.
	deps Dependencies
}

// operation is the resolved context of one workflow call.
type operation struct {
	// project is the selected project name.
	project string
	// environment is the selected environment.
	environment string
	// includes are the project's absolute include paths.
	includes []string
	// settings are the precedence-resolved settings.
	settings resolvedSettings
	// conflictLevel is the configured severity for NAMESPACE_KEY_CONFLICT.
	conflictLevel severity.Level
	// grammar is the reference syntax for the resolved pattern.
	grammar *syntax.Grammar
	// host holds the host variables read for this operation.
	host map[string]hostenv.Var
}

// resolvedSettings are the effective settings after precedence.
type resolvedSettings struct {
	// prefix is prepended to every key.
	prefix string
	// suffix is appended to every key.
	suffix string
	// delimiter joins list items.
	delimiter string
	// referencePattern is the reference syntax; empty is the default.
	referencePattern string
	// overload lets namespace values win over host values.
	overload bool
}

// validateAffixes rejects a prefix or suffix that would produce an invalid
// environment variable name.
func (r resolvedSettings) validateAffixes() error {
	if !prefixPattern.MatchString(r.prefix) {
		return fmt.Errorf(
			"%w: prefix %q (must start with a letter or underscore and contain only "+
				"letters, digits, and underscores)", ErrInvalidAffix, r.prefix,
		)
	}
	if !suffixPattern.MatchString(r.suffix) {
		return fmt.Errorf(
			"%w: suffix %q (must contain only letters, digits, and underscores)",
			ErrInvalidAffix, r.suffix,
		)
	}
	return nil
}

// New validates structural settings and privately copies the workspace
// configuration without performing I/O. Only EnvNamespaces is required.
func New(ws workspace.Workspace, deps Dependencies) (*Service, error) {
	if deps.EnvNamespaces == nil {
		return nil, errors.New("namespace reader is required")
	}
	grammar, err := compilePatterns(&ws)
	if err != nil {
		return nil, err
	}
	conflictLevel, err := diagnostic.ResolveLevel(
		ws.ValidateSeverities, diagnostic.NamespaceKeyConflict,
	)
	if err != nil {
		return nil, err
	}
	projects := make(map[string]workspace.Project, len(ws.Projects))
	for name, p := range ws.Projects {
		projects[name] = workspace.Project{
			Includes:     slices.Clone(p.Includes),
			IncludePaths: slices.Clone(p.IncludePaths),
			Settings:     cloneSettings(p.Settings),
		}
	}
	return &Service{
		root:          ws.Root,
		environments:  slices.Clone(ws.Environments),
		projects:      projects,
		settings:      cloneSettings(ws.Settings),
		conflictLevel: conflictLevel,
		grammar:       grammar,
		deps:          deps,
	}, nil
}

// ValidateSettings rejects a reference pattern or affix in ws that would fail
// every operation on a project, judging each project's effective settings
// without overrides. It performs no I/O.
func ValidateSettings(ws *workspace.Workspace) error {
	if _, err := compilePatterns(ws); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(ws.Projects)) {
		settings := resolveSettings(
			workspace.Settings{}, ws.Projects[name].Settings, ws.Settings,
		)
		if err := settings.validateAffixes(); err != nil {
			return fmt.Errorf("project %q: %w", name, err)
		}
	}
	return nil
}

// compilePatterns compiles every reference pattern ws declares and returns the
// workspace-level syntax.
func compilePatterns(ws *workspace.Workspace) (*syntax.Grammar, error) {
	grammar, err := syntax.Compile(deref(ws.Settings.ReferencePattern))
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(ws.Projects)) {
		pattern := deref(ws.Projects[name].Settings.ReferencePattern)
		if _, err := syntax.Compile(pattern); err != nil {
			return nil, fmt.Errorf("project %q: %w", name, err)
		}
	}
	return grammar, nil
}

// begin resolves the project, environment, settings, grammar, and host
// variables for an operation; an empty project selects the only declared one.
func (s *Service) begin(
	projectName string, options workspace.Settings,
) (operation, error) {
	name, project, err := s.project(projectName)
	if err != nil {
		return operation{}, err
	}
	environment, err := s.environment(options.Env, project.Settings.Env)
	if err != nil {
		return operation{}, err
	}
	settings := resolveSettings(options, project.Settings, s.settings)
	if err := settings.validateAffixes(); err != nil {
		return operation{}, err
	}
	grammar := s.grammar
	if settings.referencePattern != deref(s.settings.ReferencePattern) {
		if grammar, err = syntax.Compile(settings.referencePattern); err != nil {
			return operation{}, err
		}
	}
	host, err := s.deps.HostEnvLookup.All()
	if err != nil {
		return operation{}, err
	}
	return operation{
		project:       name,
		environment:   environment,
		includes:      project.IncludePaths,
		settings:      settings,
		conflictLevel: s.conflictLevel,
		grammar:       grammar,
		host:          host,
	}, nil
}

// load reads the operation's namespaces and merges one environment, applying
// host source selection; union adds host-only keys.
func (s *Service) load(op operation, union bool) (*mergedEnv, error) {
	namespaces, err := s.loadNamespaces(op.includes)
	if err != nil {
		return nil, err
	}
	merged := s.merge(namespaces, op)
	merged.applyHost(op, union)
	return merged, nil
}

// project selects a declared project; an empty name selects the only one.
func (s *Service) project(name string) (string, workspace.Project, error) {
	if name == "" {
		if len(s.projects) == 1 {
			for only, p := range s.projects {
				return only, p, nil
			}
		}
		return "", workspace.Project{}, fmt.Errorf(
			"%w: no project selected (declared: %s)",
			ErrProjectNotFound, strings.Join(slices.Sorted(maps.Keys(s.projects)), ", "),
		)
	}
	p, ok := s.projects[name]
	if !ok {
		return "", workspace.Project{}, fmt.Errorf(
			"%w: project %q not found in manifest", ErrProjectNotFound, name,
		)
	}
	return name, p, nil
}

// environment selects the first non-empty candidate, then the workspace
// setting, then the first declared environment, and verifies it is declared.
func (s *Service) environment(candidates ...*string) (string, error) {
	candidates = append(candidates, s.settings.Env)
	selected := firstString(nil, candidates...)
	if selected == "" && len(s.environments) > 0 {
		selected = s.environments[0]
	}
	if !slices.Contains(s.environments, selected) {
		return "", fmt.Errorf(
			"%w: %q (available: %v)", ErrEnvironmentNotDeclared, selected, s.environments,
		)
	}
	return selected, nil
}

// newValueResolver creates an operation-scoped resolver. A nil factory yields
// a nil resolver, which resolution treats as identity.
func (s *Service) newValueResolver(params ResolverParams) (ValueResolver, error) {
	if s.deps.NewValueResolver == nil {
		return nil, nil
	}
	return s.deps.NewValueResolver(params)
}

// resolveSettings applies precedence: overrides, project, then workspace.
func resolveSettings(
	overrides, project, global workspace.Settings,
) resolvedSettings {
	delimiter := firstString(overrides.Delimiter, project.Delimiter, global.Delimiter)
	if delimiter == "" {
		delimiter = defaultDelimiter
	}
	return resolvedSettings{
		prefix:    firstString(overrides.Prefix, project.Prefix, global.Prefix),
		suffix:    firstString(overrides.Suffix, project.Suffix, global.Suffix),
		delimiter: delimiter,
		referencePattern: firstString(
			overrides.ReferencePattern, project.ReferencePattern, global.ReferencePattern,
		),
		overload: firstBool(overrides.Overload, project.Overload, global.Overload),
	}
}

// firstString returns explicit when set, even if empty, then the first
// non-empty layer, then "".
func firstString(explicit *string, layers ...*string) string {
	if explicit != nil {
		return *explicit
	}
	for _, layer := range layers {
		if layer != nil && *layer != "" {
			return *layer
		}
	}
	return ""
}

// firstBool returns the first set value, then false.
func firstBool(layers ...*bool) bool {
	for _, layer := range layers {
		if layer != nil {
			return *layer
		}
	}
	return false
}

// deref returns the pointed-to string or "".
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// cloneSettings returns a deep copy of all pointer fields in in.
func cloneSettings(in workspace.Settings) workspace.Settings {
	return workspace.Settings{
		Delimiter:        clonePtr(in.Delimiter),
		Env:              clonePtr(in.Env),
		Overload:         clonePtr(in.Overload),
		Prefix:           clonePtr(in.Prefix),
		ReferencePattern: clonePtr(in.ReferencePattern),
		Suffix:           clonePtr(in.Suffix),
	}
}

// clonePtr copies the pointed-to value.
func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
