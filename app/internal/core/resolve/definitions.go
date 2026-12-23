package resolve

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/resolve/syntax"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// Pipeline resolves the projects of one workspace. Each operation reads fresh
// namespace data and opens its own value resolver.
type Pipeline struct {
	// root is the workspace root directory.
	root string
	// environments lists the declared environments in order.
	environments []string
	// projects maps declared project names to their definitions.
	projects map[string]workspace.Project
	// settings holds the workspace-level settings.
	settings workspace.Settings
	// schemes maps each supported secret-reference scheme to whether it is enabled.
	schemes map[string]bool
	// conflictLevel is the configured severity for NAMESPACE_KEY_CONFLICT.
	conflictLevel severity.Level
	// deps holds the adapters.
	deps Dependencies
}

// New privately copies the workspace configuration without performing I/O.
// Settings are validated when used, or all at once by [ValidateSettings].
func New(ws workspace.Workspace, deps Dependencies) (*Pipeline, error) {
	if deps.Namespaces == nil {
		return nil, errors.New("namespace reader is required")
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
	return &Pipeline{
		root:          ws.Root,
		environments:  slices.Clone(ws.Environments),
		projects:      projects,
		settings:      cloneSettings(ws.Settings),
		schemes:       ws.Secrets.Schemes(),
		conflictLevel: conflictLevel,
		deps:          deps,
	}, nil
}

// project selects a declared project; an empty name selects the only one.
func (p *Pipeline) project(name string) (string, workspace.Project, error) {
	if name == "" {
		if len(p.projects) == 1 {
			for only, project := range p.projects {
				return only, project, nil
			}
		}
		return "", workspace.Project{}, fmt.Errorf(
			"%w: no project selected (declared: %s)",
			ErrProjectNotFound, strings.Join(slices.Sorted(maps.Keys(p.projects)), ", "),
		)
	}
	project, ok := p.projects[name]
	if !ok {
		return "", workspace.Project{}, fmt.Errorf(
			"%w: project %q not found in manifest", ErrProjectNotFound, name,
		)
	}
	return name, project, nil
}

// Definitions are one project's merged variable definitions, before any
// environment is selected.
type Definitions struct {
	// pipeline is the workspace the project belongs to.
	pipeline *Pipeline
	// project is the selected project name.
	project string
	// overrides and projectSettings are the settings layers above the workspace.
	overrides, projectSettings workspace.Settings
	// byName holds each variable's definitions in include order; the last wins.
	byName map[string][]definition
}

// definition is one namespace file's definition of a variable.
type definition struct {
	// file is the namespace file's source path.
	file string
	// spec is the parsed definition.
	spec namespace.Spec
}

// OpenParams selects a project and how its namespaces are merged.
type OpenParams struct {
	// Project names the declared project; empty selects the only project.
	Project string
	// Overrides are setting overrides that win over the manifest.
	Overrides workspace.Settings
	// AllowConflicts opens the project despite key conflicts configured as
	// errors, leaving the caller to report them.
	AllowConflicts bool
}

// Open reads, parses, and merges a project's namespaces. A failure to read or
// parse a file is fatal, as is a key conflict configured as an error unless
// AllowConflicts is set.
func (p *Pipeline) Open(params OpenParams) (*Definitions, error) {
	name, selected, err := p.project(params.Project)
	if err != nil {
		return nil, err
	}
	d := &Definitions{
		pipeline:        p,
		project:         name,
		overrides:       params.Overrides,
		projectSettings: selected.Settings,
		byName:          make(map[string][]definition),
	}
	for _, include := range selected.IncludePaths {
		file, err := p.deps.Namespaces.Load(include)
		if err != nil {
			return nil, err
		}
		specs, err := namespace.Parse(file.Data, file.SourcePath, p.environments)
		if err != nil {
			return nil, err
		}
		for name := range specs {
			d.byName[name] = append(
				d.byName[name], definition{file: file.SourcePath, spec: specs[name]},
			)
		}
	}
	if !params.AllowConflicts {
		if err := d.checkConflicts(); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// Project returns the selected project, including when selected implicitly.
func (d *Definitions) Project() string {
	return d.project
}

// Specs returns the winning definition of every variable by name.
func (d *Definitions) Specs() map[string]namespace.Spec {
	specs := make(map[string]namespace.Spec, len(d.byName))
	for name, definitions := range d.byName {
		specs[name] = definitions[len(definitions)-1].spec
	}
	return specs
}

// SecretReferences lists the secret references, such as "secret://group/key", in
// every value that specs can resolve to, in name order.
func (d *Definitions) SecretReferences(specs map[string]namespace.Spec) []string {
	grammar := d.grammar()
	var references []string
	for _, name := range slices.Sorted(maps.Keys(specs)) {
		for _, value := range specs[name].Values() {
			references = append(references, grammar.Secrets(value.Text)...)
		}
	}
	return references
}

// grammar returns the reference syntax that the project's values use.
func (d *Definitions) grammar() syntax.Grammar {
	var enabled []string
	for scheme, ok := range d.pipeline.schemes {
		if ok {
			enabled = append(enabled, scheme)
		}
	}
	return syntax.New(enabled...)
}

// settings returns the project's effective settings.
func (d *Definitions) settings() settings {
	return newSettings(d.overrides, d.projectSettings, d.pipeline.settings)
}

// checkConflicts returns an error naming every variable that more than one
// namespace declares, or nil when conflicts are not configured as errors.
func (d *Definitions) checkConflicts() error {
	if d.pipeline.conflictLevel != severity.Error {
		return nil
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(d.byName)) {
		if detail := d.conflict(name); detail != "" {
			errs = append(errs, fmt.Errorf("%w: %s", ErrNamespaceKeyConflict, detail))
		}
	}
	return errors.Join(errs...)
}

// conflict describes every place name is declared, or returns "" when that is
// only one.
func (d *Definitions) conflict(name string) string {
	definitions := d.byName[name]
	if len(definitions) < 2 {
		return ""
	}
	places := make([]string, len(definitions))
	for i := range definitions {
		location := Location{
			YAMLKey: definitions[i].spec.RawKey,
			File:    displayPath(d.pipeline.root, definitions[i].file),
			Line:    definitions[i].spec.Line,
		}
		places[i] = location.String()
	}
	return strings.Join(places, " and ")
}
