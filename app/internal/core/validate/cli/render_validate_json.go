package cli

import (
	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/validate"
)

// validateFindingJSON is the JSON representation of a validation finding.
type validateFindingJSON struct {
	// Severity is the display severity level of the finding.
	Severity string `json:"severity"`
	// Project is the project name, if the finding is scoped to a project.
	Project string `json:"project,omitempty"`
	// Environment is the environment name, if the finding is scoped to one.
	Environment string `json:"environment,omitempty"`
	// Key is the variable, secret, group, or provider identifier.
	Key string `json:"key"`
	// YAMLKey is the variable's key as written in its namespace file.
	YAMLKey string `json:"yamlKey,omitempty"`
	// Source is the "file:line" that declares the variable.
	Source string `json:"source,omitempty"`
	// Code is the diagnostic code for the finding.
	Code string `json:"code"`
	// Message describes the finding.
	Message string `json:"message,omitempty"`
}

// validateSummaryJSON is the JSON representation of the aggregate verdict.
type validateSummaryJSON struct {
	// Failed reports whether validation failed.
	Failed bool `json:"failed"`
	// Errors is the count of error-level findings.
	Errors int `json:"errors"`
	// Warnings is the count of warning-level findings.
	Warnings int `json:"warnings"`
}

// validateReportJSON is the JSON envelope pairing the summary with findings.
type validateReportJSON struct {
	// Summary holds the aggregate pass/fail counts.
	Summary validateSummaryJSON `json:"summary"`
	// Findings lists all reported findings.
	Findings []validateFindingJSON `json:"findings"`
}

// json writes the summary and findings as a JSON object.
func (r validateRenderer) json(report validate.Report) error {
	return r.console.WriteJSON(validateReportJSON{
		Summary: validateSummaryJSON{
			Failed:   report.Failed,
			Errors:   report.Errors,
			Warnings: report.Warnings,
		},
		Findings: r.toFindingsJSON(report.Findings),
	})
}

// toFindingsJSON converts findings to their tagged JSON view.
func (r validateRenderer) toFindingsJSON(
	in []diagnostic.Finding,
) []validateFindingJSON {
	out := make([]validateFindingJSON, 0, len(in))
	for i := range in {
		f := &in[i]
		out = append(out, validateFindingJSON{
			Severity:    f.Level.DisplayString(),
			Project:     f.Project,
			Environment: f.Environment,
			Key:         f.Key,
			YAMLKey:     f.YAMLKey,
			Source:      f.Source,
			Code:        string(f.Code),
			Message:     f.Message,
		})
	}
	return out
}
