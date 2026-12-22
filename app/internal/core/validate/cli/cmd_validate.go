package cli

import (
	"errors"
	"fmt"

	"github.com/go-envx/envx/v3/app/internal/core/validate"
	workspacecli "github.com/go-envx/envx/v3/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// errValidationFailed indicates that the validation report failed.
var errValidationFailed = errors.New("validation failed")

// Command metadata and help text for the validate command.
const (
	validateUsage = "validate"
	validateShort = "Check every project and environment for resolution and store problems"
	validateLong  = `
		Validate resolves every project against every declared environment and
		reports the problems a workspace-wide gate should catch before deploy. Its
		checks fall into three groups by what they read, which is also their cost:

		  secrets_store    offline, instant; reads only envx.secrets.yaml and the keys file
		                   (unencrypted value, algorithm mismatch, unused value, missing
		                   public key, invalid private key, unavailable private key)
		  secrets_provider offline; checks that each external provider the merge
		                   references is declared and usable (CLI or credentials present)
		  env_resolution   merges each project and environment (dangling or undecryptable
		                   reference, invalid reference, variable-substitution cycle,
		                   undefined variable, malformed or unresolved external reference,
		                   missing required variable, invalid variable value, and a key
		                   declared in multiple included namespaces)

		By default every check runs. Passing any per-check flag runs only the named
		checks and skips the cost of the rest, so a pre-commit hook can select just
		the offline store checks and pay for no environment merge. Each per-check
		flag is named identically to its severity key in the envx.yaml validate
		block, so --secret-is-not-encrypted selects the check configured by
		validate.secret_is_not_encrypted; severity itself is set only in envx.yaml,
		never on the command line.

		It never materializes plaintext (every reference is diagnosed through the
		masked dry-run path) and it never aborts on a single failure: every problem
		is collected and reported together. Errors always fail the command; --strict
		additionally fails it on warnings. Use --output=json for machine-readable
		output.
	`
	validateExample = `
		envx validate
		envx validate --strict
		envx validate --output=json

		# a pre-commit hook: run only offline store checks, no environment merge
		envx validate --secret-is-not-encrypted --public-key-is-missing
	`
)

// NewValidateCommand builds the "validate" command.
func NewValidateCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     validateUsage,
		Short:   validateShort,
		Long:    str.Dedent(validateLong),
		Example: str.Dedent(validateExample, 2),
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			configPath := workspacecli.ConfigPath(cmd)
			strict := strictFlag.Value(cmd)
			output := outputFlag.Value(cmd)
			settings := workspacecli.Settings(cmd)

			validateService, err := f.NewValidateService(configPath)
			if err != nil {
				return err
			}

			report, err := validateService.Validate(validate.ValidateParams{
				Strict:   strict,
				Selected: selectedChecks(cmd),
				Options:  settings,
			})
			if err != nil {
				return err
			}

			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			if err := outputValidate(console, report, output); err != nil {
				return err
			}

			if report.Failed {
				return errValidationFailed
			}
			return nil
		},
	}

	outputFlag.Bind(cmd)
	strictFlag.Bind(cmd)
	// Exclude --env (validate checks every declared environment) and --overload
	// (validate ignores host overrides so workspace checks are host-independent).
	workspacecli.BindSettings(cmd, "env", "overload")
	bindSelectionFlags(cmd)

	return cmd
}

// validateRenderer renders a validate.Report to the console.
type validateRenderer struct {
	// console writes rendered output and banners.
	console *printer.Printer
}

// outputValidate renders report in table or JSON format, returning an error
// for unrecognized formats.
func outputValidate(
	console *printer.Printer,
	report validate.Report,
	format string,
) error {
	render := validateRenderer{
		console: console,
	}

	switch format {
	case "", "table":
		return render.table(report)
	case "json":
		return render.json(report)
	default:
		return fmt.Errorf("invalid output format %q (want table or json)", format)
	}
}
