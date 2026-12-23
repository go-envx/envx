package env

import (
	"maps"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/core/resolve"
)

// ExplainEntry is one winning variable with its provenance and evaluation.
type ExplainEntry = resolve.Variable

// Environment is a complete set of materialized values with provenance. The
// zero Environment is empty.
type Environment struct {
	// values holds the materialized variables.
	values map[string]string
	// origins records each variable's provenance.
	origins map[string]resolve.Origin
}

// newEnvironment returns an environment of host-only process variables.
func newEnvironment(hostOnly map[string]string) Environment {
	e := Environment{
		values:  hostOnly,
		origins: make(map[string]resolve.Origin, len(hostOnly)),
	}
	for key := range hostOnly {
		e.origins[key] = resolve.Origin{
			Winner: resolve.Source{Key: key, Kind: resolve.SourceProcess},
		}
	}
	return e
}

// set records one materialized variable.
func (e Environment) set(key, value string, origin resolve.Origin) {
	e.values[key] = value
	e.origins[key] = origin
}

// Get returns one materialized value and whether it exists.
func (e Environment) Get(key string) (string, bool) {
	v, ok := e.values[key]
	return v, ok
}

// All returns a copy of every materialized variable.
func (e Environment) All() map[string]string {
	out := make(map[string]string, len(e.values))
	maps.Copy(out, e.values)
	return out
}

// Origin returns a copy of one variable's provenance and whether it exists.
func (e Environment) Origin(key string) (resolve.Origin, bool) {
	o, ok := e.origins[key]
	o.Shadowed = slices.Clone(o.Shadowed)
	return o, ok
}
