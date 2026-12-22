package env

import (
	"fmt"
	"strings"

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
	op, err := s.begin(params.Project, params.Options)
	if err != nil {
		return ExplainResult{}, err
	}
	var merged *mergedEnv
	if params.IgnoreHostOverrides {
		namespaces, err := s.loadNamespaces(op.includes)
		if err != nil {
			return ExplainResult{}, err
		}
		merged = s.merge(namespaces, op)
	} else {
		merged, err = s.load(op, false)
		if err != nil {
			return ExplainResult{}, err
		}
	}

	includeConflicts := op.conflictLevel != severity.None
	keys := merged.activeKeys(op)
	if params.Key != "" {
		canonical, ok := merged.findByOutputKey(params.Key, op)
		if !ok || (!merged.present[canonical] && !merged.specs[canonical].Schema.Required &&
			(!includeConflicts || merged.conflicts[canonical] == "")) {
			return ExplainResult{}, fmt.Errorf(
				"%w: %q", ErrKeyNotFound, strings.ToUpper(params.Key),
			)
		}
		keys = []string{canonical}
	}

	resolver, err := s.newValueResolver(ResolverParams{
		Reveal: params.Reveal,
	})
	if err != nil {
		return ExplainResult{}, err
	}
	entries := newEvaluator(merged, resolver, op, params.Reveal).entries(keys)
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
		Project:      op.project,
		WorkspaceDir: s.root,
		Entries:      entries,
		Summary:      summary,
	}, nil
}
