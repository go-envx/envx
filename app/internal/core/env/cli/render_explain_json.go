package cli

import (
	"path/filepath"

	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
)

// explainResultJSON is the JSON representation of an explain result.
type explainResultJSON struct {
	// Summary aggregates the diagnostic counts for the explanation.
	Summary explainSummaryJSON `json:"summary"`
	// Entries lists the explained environment variables.
	Entries []explainEntryJSON `json:"entries"`
}

// explainSummaryJSON is the JSON representation of an explanation summary.
type explainSummaryJSON struct {
	// Severity is the overall diagnostic severity label.
	Severity string `json:"severity"`
	// Errors is the number of entries that failed to resolve.
	Errors int `json:"errors"`
	// Warnings is the number of entries that resolved with warnings.
	Warnings int `json:"warnings"`
}

// explainEntryJSON is the JSON representation of an explained entry.
type explainEntryJSON struct {
	// Key is the environment variable name.
	Key string `json:"key"`
	// Type is the classified value kind.
	Type string `json:"type"`
	// Internal reports whether the key is marked internal.
	Internal bool `json:"internal,omitempty"`
	// Value is the declared raw value.
	Value string `json:"value"`
	// Source is the winning source.
	Source explainSourceJSON `json:"source"`
	// Shadowed lists the sources overridden by the winner, oldest first.
	Shadowed []explainSourceJSON `json:"shadowed,omitempty"`
	// Status is the resolution diagnostic for the entry.
	Status explainStatusJSON `json:"status"`
	// Resolved holds the decrypted plaintext when revealed and resolved.
	Resolved *string `json:"resolved,omitempty"`
}

// explainSourceJSON is the JSON representation of a value source.
type explainSourceJSON struct {
	// Kind identifies the kind of source.
	Kind string `json:"kind"`
	// Path is the source file; omitted for a process variable.
	Path string `json:"path,omitempty"`
	// Key is the key name in the source.
	Key string `json:"key"`
	// Line is the line in a namespace file; omitted for a host value.
	Line int `json:"line,omitempty"`
}

// explainStatusJSON is the JSON representation of an entry resolution status.
type explainStatusJSON struct {
	// Severity is the diagnostic severity label.
	Severity string `json:"severity"`
	// Code is the diagnostic status code.
	Code string `json:"code"`
	// Message describes the diagnostic finding when present.
	Message string `json:"message,omitempty"`
}

// json writes the summary and entries as JSON.
func (r explainRenderer) json(result *env.ExplainResult) error {
	entries := make([]explainEntryJSON, 0, len(result.Entries))
	for i := range result.Entries {
		entries = append(entries, r.toEntryJSON(&result.Entries[i], result.WorkspaceDir))
	}

	return r.console.WriteJSON(explainResultJSON{
		Summary: explainSummaryJSON{
			Severity: result.Summary.Severity().DisplayString(),
			Errors:   result.Summary.Errors,
			Warnings: result.Summary.Warnings,
		},
		Entries: entries,
	})
}

// toEntryJSON converts an explained entry to its tagged JSON view.
func (r explainRenderer) toEntryJSON(
	e *env.ExplainEntry,
	workspaceDir string,
) explainEntryJSON {
	shadowed := make([]explainSourceJSON, 0, len(e.Origin.Shadowed))
	for _, s := range e.Origin.Shadowed {
		shadowed = append(shadowed, r.toSourceJSON(s, workspaceDir))
	}

	var resolved *string
	if val, ok := r.resolved(e); ok {
		resolved = &val
	}

	status := r.status(e)
	return explainEntryJSON{
		Key:      e.Key,
		Type:     e.Evaluation.Kind.String(),
		Internal: e.Internal,
		Value:    e.Raw,
		Source:   r.toSourceJSON(e.Origin.Winner, workspaceDir),
		Shadowed: shadowed,
		Status: explainStatusJSON{
			Severity: status.Level.DisplayString(),
			Code:     string(status.Code),
			Message:  status.Message,
		},
		Resolved: resolved,
	}
}

// toSourceJSON converts a value source to its tagged JSON view.
func (r explainRenderer) toSourceJSON(
	s resolve.Source,
	workspaceDir string,
) explainSourceJSON {
	path := s.Path
	if path != "" && !r.absolute {
		path = filepath.ToSlash(filex.RelativeTo(workspaceDir, path))
	}
	return explainSourceJSON{
		Kind: s.Kind.String(),
		Path: path,
		Key:  s.Key,
		Line: s.Line,
	}
}
