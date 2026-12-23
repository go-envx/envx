package resolve

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/resolve/syntax"
	"github.com/go-envx/envx/v3/app/internal/lib/hostenv"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// DeclareParams selects an environment and how the host affects it.
type DeclareParams struct {
	// Environment selects a declared environment; empty applies the settings'
	// precedence, then the first declared environment.
	Environment string
	// IgnoreHostOverrides keeps host values from replacing or supplying declared
	// variables. References to undeclared host variables still resolve.
	IgnoreHostOverrides bool
	// SkipHost reads no host variables at all, for a caller that only compares
	// declared text. References to host variables then have no value.
	SkipHost bool
}

// Declared is one project environment as declared: every variable's winning
// source is known, and nothing has been decrypted or substituted.
type Declared struct {
	// definitions is the project being resolved.
	definitions *Definitions
	// environment is the selected environment.
	environment string
	// grammar is the reference syntax.
	grammar syntax.Grammar
	// host holds the host variables read for this operation.
	host map[string]hostenv.Var
	// byName indexes the declarations by name.
	byName map[string]*Declaration
	// sorted lists the declarations by exported key.
	sorted []*Declaration
}

// Declaration is one variable in the selected environment.
type Declaration struct {
	// Name is the normalized name that references use.
	Name string
	// Key is the exported name, with the prefix and suffix.
	Key string
	// Origin records the winning and shadowed sources.
	Origin Origin
	// Location is where the winning namespace declares the variable.
	Location Location
	// schema holds the variable's rules.
	schema namespace.Schema
	// text is the namespace's value, valid when declared.
	text string
	// declared reports whether the namespace sets a value.
	declared bool
	// host is the winning host value; nil when the namespace wins.
	host *hostenv.Var
	// conflict describes a reportable key conflict; empty when there is none.
	conflict string
}

// Present reports whether the variable has a value from any source.
func (d *Declaration) Present() bool {
	return d.declared || d.host != nil
}

// Internal reports whether the variable is marked $internal: true.
func (d *Declaration) Internal() bool {
	return d.schema.Internal
}

// Reportable reports whether the variable has a value or a problem that a
// listing must show.
func (d *Declaration) Reportable() bool {
	return d.Present() || d.schema.Required || d.conflict != ""
}

// Literal returns the winning value as declared, without resolving it.
func (d *Declaration) Literal() string {
	if d.host != nil {
		return d.host.Value
	}
	return d.text
}

// Declare selects an environment and chooses each variable's winning source.
func (d *Definitions) Declare(params DeclareParams) (*Declared, error) {
	environment, err := d.environment(params.Environment)
	if err != nil {
		return nil, err
	}
	effective := d.settings()
	if err := effective.validateAffixes(); err != nil {
		return nil, err
	}
	var host map[string]hostenv.Var
	if !params.SkipHost {
		if host, err = d.pipeline.deps.Host.All(); err != nil {
			return nil, err
		}
	}
	declared := &Declared{
		definitions: d,
		environment: environment,
		grammar:     d.grammar(),
		host:        host,
		byName:      make(map[string]*Declaration, len(d.byName)),
		sorted:      make([]*Declaration, 0, len(d.byName)),
	}
	for name := range d.byName {
		declaration := d.declaration(name, environment, effective)
		if value, ok := host[declaration.Key]; ok && !params.IgnoreHostOverrides {
			declaration.applyHost(value, effective.overload, d.pipeline.root)
		}
		declared.byName[name] = declaration
		declared.sorted = append(declared.sorted, declaration)
	}
	slices.SortFunc(declared.sorted, func(a, b *Declaration) int {
		return cmp.Compare(a.Key, b.Key)
	})
	return declared, nil
}

// environment selects explicit, then the first non-empty setting, then the
// first declared environment, and verifies it is declared.
func (d *Definitions) environment(explicit string) (string, error) {
	environments := d.pipeline.environments
	selected := cmp.Or(explicit, firstString(
		nil, d.overrides.Env, d.projectSettings.Env, d.pipeline.settings.Env,
	))
	if selected == "" && len(environments) > 0 {
		selected = environments[0]
	}
	if !slices.Contains(environments, selected) {
		return "", fmt.Errorf(
			"%w: %q (available: %v)", ErrEnvironmentNotDeclared, selected, environments,
		)
	}
	return selected, nil
}

// declaration returns name's winning definition in environment, before any host
// value applies.
func (d *Definitions) declaration(
	name, environment string, effective settings,
) *Declaration {
	definitions := d.byName[name]
	winner := &definitions[len(definitions)-1]
	value, _, set := winner.spec.ResolveForEnv(environment)

	sources := make([]Source, len(definitions))
	for i := range definitions {
		v, key, set := definitions[i].spec.ResolveForEnv(environment)
		sources[i] = Source{
			Path: definitions[i].file, Key: key, Line: v.Line, Unset: !set,
		}
	}
	out := &Declaration{
		Name: name,
		Key:  effective.export(name),
		Origin: Origin{
			Winner:   sources[len(sources)-1],
			Shadowed: sources[:len(sources)-1],
		},
		Location: Location{
			YAMLKey: winner.spec.RawKey,
			File:    displayPath(d.pipeline.root, winner.file),
			Line:    value.Line,
		},
		schema:   winner.spec.Schema,
		text:     value.Text,
		declared: set,
	}
	if out.Key != name {
		out.Location.Exported = out.Key
	}
	if d.pipeline.conflictLevel != severity.None {
		out.conflict = d.conflict(name)
	}
	return out
}

// applyHost records a host value for the variable. It wins unless overload is
// set and the namespace has a value.
func (d *Declaration) applyHost(value hostenv.Var, overload bool, root string) {
	source := newHostSource(d.Key, value.File)
	if d.declared && overload {
		d.Origin.Shadowed = append(slices.Clone(d.Origin.Shadowed), source)
		return
	}
	d.host = &value
	d.Origin = Origin{
		Winner:   source,
		Shadowed: append(slices.Clone(d.Origin.Shadowed), d.Origin.Winner),
	}
	place := "the process environment"
	if value.File != "" {
		place = displayPath(root, value.File)
	}
	d.Location.Host = d.Key + " in " + place
}

// Project returns the selected project, including when selected implicitly.
func (d *Declared) Project() string {
	return d.definitions.project
}

// Environment returns the selected environment.
func (d *Declared) Environment() string {
	return d.environment
}

// All lists every declared variable sorted by exported key.
func (d *Declared) All() []*Declaration {
	return slices.Clone(d.sorted)
}

// Find returns the variable exported as key, matched case-insensitively.
func (d *Declared) Find(key string) (*Declaration, bool) {
	key = strings.ToUpper(key)
	for _, declaration := range d.sorted {
		if declaration.Key == key {
			return declaration, true
		}
	}
	return nil, false
}

// HostOnly returns the process variables that no namespace declares. Local env
// file entries are excluded, since only references may use them.
func (d *Declared) HostOnly() map[string]string {
	out := make(map[string]string, len(d.host))
	for key, value := range d.host {
		if value.File == "" {
			out[key] = value.Value
		}
	}
	for _, declaration := range d.sorted {
		delete(out, declaration.Key)
	}
	return out
}

// HostFallback returns the host value under the variable's exported key, and
// the origin it has as the winner, for a caller that must do without the
// declared value.
func (d *Declared) HostFallback(
	declaration *Declaration,
) (text string, origin Origin, ok bool) {
	value, ok := d.host[declaration.Key]
	if !ok {
		return "", Origin{}, false
	}
	origin = declaration.Origin
	if origin.Winner.IsHost() {
		return value.Value, origin, true
	}
	shadowed := slices.DeleteFunc(slices.Clone(origin.Shadowed), Source.IsHost)
	return value.Value, Origin{
		Winner:   newHostSource(declaration.Key, value.File),
		Shadowed: append(shadowed, origin.Winner),
	}, true
}
