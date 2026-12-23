package cli

import (
	"fmt"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/validate"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
)

// table writes an aligned table of findings led by a severity banner. A clean
// report prints a single confirmation line instead of an empty table.
func (r validateRenderer) table(report validate.Report) error {
	if len(report.Findings) == 0 {
		return r.console.LogMessage("no validation problems found")
	}

	if err := r.banner(report); err != nil {
		return err
	}

	headers := []string{"SEVERITY", "SCOPE", "KEY", "SOURCE", "STATUS", "MESSAGE"}
	rows := make([][]printer.Cell, 0, len(report.Findings))
	for i := range report.Findings {
		f := &report.Findings[i]
		rows = append(rows, []printer.Cell{
			{Text: f.Level.DisplayString(), Severity: f.Level},
			{Text: r.scope(*f)},
			{Text: r.key(*f)},
			{Text: f.Source},
			{Text: string(f.Code), Severity: f.Level},
			{Text: f.Message},
		})
	}
	table := printer.Table{Headers: headers, Rows: rows}
	if err := r.console.WriteTable(table); err != nil {
		return err
	}

	// When the report fails, the process boundary prints a terse "validation
	// failed" verdict on standard error after this renders. A trailing blank on
	// standard error sets that verdict apart from the table without adding a blank
	// line to the table data on standard output.
	if report.Failed {
		return r.console.LogBlank()
	}
	return nil
}

// scope renders a finding's scope as "project/environment" for resolution
// findings, or "secrets" for store-level findings.
func (r validateRenderer) scope(f diagnostic.Finding) string {
	if f.Project == "" && f.Environment == "" {
		return "secrets"
	}
	return f.Project + "/" + f.Environment
}

// key renders the key a reader can search for: a variable's YAML key, followed
// by its exported name when a prefix or suffix makes them differ.
func (r validateRenderer) key(f diagnostic.Finding) string {
	if f.YAMLKey == "" {
		return f.Key
	}
	if namespace.Name(f.YAMLKey) == f.Key {
		return f.YAMLKey
	}
	return fmt.Sprintf("%s (%s)", f.YAMLKey, f.Key)
}

// banner writes leading severity lines to standard error summarizing the counts,
// so stdout carries only the table. A trailing blank line separates the banner
// from the table that follows.
func (r validateRenderer) banner(report validate.Report) error {
	if report.Errors == 0 && report.Warnings == 0 {
		return nil
	}
	if report.Errors > 0 {
		if err := r.console.LogError(
			fmt.Sprintf("%d error(s) found", report.Errors),
		); err != nil {
			return err
		}
	}
	if report.Warnings > 0 {
		if err := r.console.LogWarning(
			fmt.Sprintf("%d warning(s) found", report.Warnings),
		); err != nil {
			return err
		}
	}
	return r.console.LogBlank()
}
