package cli

import (
	"path/filepath"

	"github.com/go-envx/envx/v3/app/internal/core/env"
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
	// Source is the winning source path or label.
	Source string `json:"source"`
	// SourceKind identifies the kind of winning source.
	SourceKind string `json:"sourceKind"`
	// SourceKey is the key name in the winning source.
	SourceKey string `json:"sourceKey"`
	// Shadowed lists source paths overridden by the winner.
	Shadowed []string `json:"shadowed,omitempty"`
	// Status is the resolution diagnostic for the entry.
	Status explainStatusJSON `json:"status"`
	// Resolved holds the decrypted plaintext when revealed and resolved.
	Resolved *string `json:"resolved,omitempty"`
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
	source := e.Origin.Winner.Path
	if !r.absolute {
		source = filepath.ToSlash(filex.RelativeTo(workspaceDir, source))
	}
	shadowed := make([]string, 0, len(e.Origin.Shadowed))
	for _, s := range e.Origin.Shadowed {
		path := s.Path
		if !r.absolute {
			path = filepath.ToSlash(filex.RelativeTo(workspaceDir, path))
		}
		shadowed = append(shadowed, path)
	}

	var resolved *string
	if val, ok := r.resolved(e); ok {
		resolved = &val
	}

	status := r.status(e)
	return explainEntryJSON{
		Key:        e.Key,
		Type:       e.Evaluation.Kind.String(),
		Internal:   e.Internal,
		Value:      e.Raw,
		Source:     source,
		SourceKind: e.Origin.Winner.Kind.String(),
		SourceKey:  e.Origin.Winner.Key,
		Shadowed:   shadowed,
		Status: explainStatusJSON{
			Severity: status.Level.DisplayString(),
			Code:     string(status.Code),
			Message:  status.Message,
		},
		Resolved: resolved,
	}
}
