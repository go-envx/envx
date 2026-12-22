package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/env"
	"github.com/go-envx/envx/v3/app/internal/core/resolve"
	workspacecli "github.com/go-envx/envx/v3/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
	"github.com/go-envx/envx/v3/app/internal/lib/stdio"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata for the run command.
const (
	runUsage = "run [project] -- <command> [args...]"
	runShort = "Run a command with the merged environment for a project"
	runLong  = `
		Run executes a command with environment variables loaded from the
		project's namespace chain. Variables are merged in declaration order with
		later values winning.

		By default existing OS environment variables take precedence over file
		values; use --overload to let file values win instead.

		By default an unresolved value aborts the run; use --ignore-errors to warn
		on each unresolved value, omit it from the child environment, and start the
		process anyway.

		The run prints nothing of its own by default; use --verbose to list each
		injected variable and the source it came from on stderr before the process
		starts. Values are never shown, and variables that only the OS environment
		defines are not listed.

		The target environment is determined by the --env flag, the ENVX_ENV env
		var, a manifest env setting, or defaults to the first environment declared
		in envx.yaml. The project may be omitted when the manifest declares exactly
		one.
	`
	runExample = `
		envx run api-service -- npm start
		envx run -- npm start
		envx run api-service --env=production -- node server.js
		envx run api-service --overload -- ./run.sh
		envx run api-service --ignore-errors -- ./run.sh
		envx run api-service --verbose -- npm start
	`
)

// NewRunCommand builds the "run" command.
func NewRunCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     runUsage,
		Short:   runShort,
		Long:    str.Dedent(runLong),
		Example: str.Dedent(runExample, 2),
		Args: func(cmd *cobra.Command, args []string) error {
			dash := cmd.ArgsLenAtDash()
			switch {
			case dash < 0:
				return errors.New("missing '--' separator before the command to run")
			case dash > 1:
				return fmt.Errorf("run accepts at most one project before '--', got %d", dash)
			case len(args) == dash:
				return errors.New("no command specified after '--'")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Args validation guarantees at most one project before "--"; when
			// omitted, project stays empty so the service selects the sole declared
			// project.
			var project string
			execArgs := args
			if cmd.ArgsLenAtDash() == 1 {
				project, execArgs = args[0], args[1:]
			}

			configPath := workspacecli.ConfigPath(cmd)
			ignoreErrors := ignoreErrorsFlag.Value(cmd)
			verbose := verboseFlag.Value(cmd)
			settings := workspacecli.Settings(cmd)

			envService, err := f.NewEnvService(configPath)
			if err != nil {
				return err
			}

			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			params := env.RunParams{
				Project: project,
				Args:    execArgs,
				Streams: stdio.Streams{
					In:     cmd.InOrStdin(),
					Out:    cmd.OutOrStdout(),
					ErrOut: cmd.ErrOrStderr(),
				},
				OnWarning: func(warning diagnostic.Finding) error {
					return outputRunWarning(console, warning)
				},
				IgnoreErrors: ignoreErrors,
				Options:      settings,
			}
			if verbose {
				params.OnInject = func(injection env.Injection) error {
					return outputInjection(cmd.ErrOrStderr(), injection)
				}
			}

			// Run returns a non-zero or signal-terminated child exit as an
			// *exitcode.Error to preserve the child exit status.
			return envService.Run(params)
		},
	}

	ignoreErrorsFlag.Bind(cmd)
	verboseFlag.Bind(cmd)
	workspacecli.BindSettings(cmd)

	return cmd
}

// outputRunWarning prints one downgraded resolution failure as a warning.
func outputRunWarning(console *printer.Printer, warning diagnostic.Finding) error {
	return console.LogWarning(warning.Message)
}

// outputInjection lists each injected variable and its source on w, which is
// standard error so the child's standard output stays clean.
func outputInjection(w io.Writer, injection env.Injection) error {
	console := printer.New(printer.Options{Out: w, Err: w})
	if err := console.LogMessage(fmt.Sprintf(
		"envx: %s (%s), %s",
		injection.Project,
		injection.Environment,
		str.Pluralize(len(injection.Variables), "variable", "variables"),
	)); err != nil {
		return err
	}
	rows := make([][]printer.Cell, 0, len(injection.Variables))
	for _, variable := range injection.Variables {
		rows = append(rows, []printer.Cell{
			{Text: "  " + variable.Key},
			{Text: originLabel(variable.Origin, injection.WorkspaceDir)},
		})
	}
	return console.WriteTable(printer.Table{Rows: rows})
}

// originLabel names the winning source and every source whose value it replaced.
func originLabel(origin resolve.Origin, workspaceDir string) string {
	label := sourceLabel(origin.Winner, workspaceDir, false)
	var replaced []string
	for _, source := range origin.Shadowed {
		if !source.Unset {
			replaced = append(replaced, sourceLabel(source, workspaceDir, false))
		}
	}
	if len(replaced) > 0 {
		label += " overrides " + strings.Join(replaced, ", ")
	}
	return label
}
