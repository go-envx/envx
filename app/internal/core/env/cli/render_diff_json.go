package cli

import (
	"github.com/go-envx/envx/v3/app/internal/core/env"
)

// diffResultJSON is the JSON representation of a diff result.
type diffResultJSON struct {
	// Added lists keys present only in the second environment.
	Added []diffChangesJSON `json:"added,omitempty"`
	// Removed lists keys present only in the first environment.
	Removed []diffChangesJSON `json:"removed,omitempty"`
	// Changed lists keys whose declared values differ between environments.
	Changed []diffChangesJSON `json:"changed,omitempty"`
}

// diffChangesJSON is the JSON representation of a single key change.
type diffChangesJSON struct {
	// Key is the environment variable name.
	Key string `json:"key"`
	// EnvA is the declared value in the first environment.
	EnvA string `json:"env_a,omitempty"`
	// EnvB is the declared value in the second environment.
	EnvB string `json:"env_b,omitempty"`
}

// json writes the diff as an indented JSON object.
func (r diffRenderer) json(res *env.DiffResult) error {
	return r.console.WriteJSON(diffResultJSON{
		Added:   r.toDiffChangesJSON(res.Added),
		Removed: r.toDiffChangesJSON(res.Removed),
		Changed: r.toDiffChangesJSON(res.Changed),
	})
}

// toDiffChangesJSON converts env changes to their tagged JSON view.
func (r diffRenderer) toDiffChangesJSON(in []env.Change) []diffChangesJSON {
	out := make([]diffChangesJSON, 0, len(in))
	for _, c := range in {
		out = append(out, diffChangesJSON{
			Key:  c.Key,
			EnvA: c.Before,
			EnvB: c.After,
		})
	}
	return out
}
