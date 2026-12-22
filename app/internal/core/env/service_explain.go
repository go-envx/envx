package env

import (
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// ExplainParams selects keys to diagnose and the reveal policy.
type ExplainParams struct {
	// Project names the declared project; empty selects the only project.
	Project string
	// Key selects one case-insensitive key; empty selects every key.
	Key string
	// Reveal retains materialized plaintext in evaluations.
	Reveal bool
	// IgnoreHostOverrides evaluates declared namespace definitions without
	// letting ambient host variables override or supply namespace keys, while
	// still allowing pure host references (such as {{ HOME }}) to resolve.
	IgnoreHostOverrides bool
	// Options are setting overrides that win over the manifest.
	Options workspace.Settings
}

// ExplainResult is a sorted diagnostic view of the selected winners.
type ExplainResult struct {
	// Project is the explained project, including when selected implicitly.
	Project string
	// WorkspaceDir is the workspace root that source paths are relative to.
	WorkspaceDir string
	// Entries holds one entry per selected key, sorted by key.
	Entries []ExplainEntry
	// Summary counts the entries by severity.
	Summary ExplanationSummary
}

// ExplanationSummary counts explained entries that failed or warned.
type ExplanationSummary struct {
	// Errors is the number of entries at error severity.
	Errors int
	// Warnings is the number of entries at warning severity.
	Warnings int
}

// Severity returns the worst severity the summary counts.
func (s ExplanationSummary) Severity() severity.Level {
	switch {
	case s.Errors > 0:
		return severity.Error
	case s.Warnings > 0:
		return severity.Warn
	default:
		return severity.OK
	}
}

// Explain diagnoses the selected winners without aborting on a per-key
// failure. Namespace, YAML, and schema-definition failures remain fatal.
// Host-only keys are not enumerated.
func (s *Service) Explain(params ExplainParams) (ExplainResult, error) {
	definitions, err := s.pipeline.Open(resolve.OpenParams{
		Project:        params.Project,
		Overrides:      params.Options,
		AllowConflicts: true,
	})
	if err != nil {
		return ExplainResult{}, err
	}
	declared, err := definitions.Declare(resolve.DeclareParams{
		IgnoreHostOverrides: params.IgnoreHostOverrides,
	})
	if err != nil {
		return ExplainResult{}, err
	}

	selected := declared.All()
	if params.Key != "" {
		declaration, ok := declared.Find(params.Key)
		if !ok || !declaration.Reportable() {
			return ExplainResult{}, fmt.Errorf(
				"%w: %q", ErrKeyNotFound, strings.ToUpper(params.Key),
			)
		}
		selected = []*resolve.Declaration{declaration}
	}

	resolved, err := declared.Resolve(params.Reveal)
	if err != nil {
		return ExplainResult{}, err
	}
	entries := make([]ExplainEntry, 0, len(selected))
	for _, declaration := range selected {
		if declaration.Reportable() {
			entries = append(entries, resolved.Variable(declaration))
		}
	}
	var summary ExplanationSummary
	for i := range entries {
		switch entries[i].Evaluation.Diagnostic.Level {
		case severity.Error:
			summary.Errors++
		case severity.Warn:
			summary.Warnings++
		default:
		}
	}
	return ExplainResult{
		Project:      declared.Project(),
		WorkspaceDir: s.root,
		Entries:      entries,
		Summary:      summary,
	}, nil
}
