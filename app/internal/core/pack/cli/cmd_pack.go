package cli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/pack"
	workspacecli "github.com/go-envx/envx/v3/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata and help text for the pack command.
const (
	packUsage = "pack --out <dir>"
	packShort = "Generate an environment-scoped workspace bundle for deployment"
	packLong  = `
		Pack generates a minimal, deployable bundle of the workspace that runs
		through the ordinary envx pipeline. The bundle contains a manifest, one
		namespace file per project with all of its includes merged, and a secrets
		store holding only the values those files reference.

		Every file is generated, so comments and formatting are not carried over, and
		neither is anything the selected environments cannot use. Schema rules,
		$internal variables, {{VAR}} references, and secret references are kept,
		because they apply at runtime.

		The bundle excludes the local env and keys files — supply private keys at
		runtime through ENVX_PRIVATE_KEY — and (being run-only) every public key.
		Nothing is decrypted: secrets stay encrypted and decrypt at runtime exactly
		as they do for a normal run.

		-e/--env is repeatable and selects one or more environments (default: all
		declared), so a single bundle can serve several environments — the container
		picks one at start with 'envx run api --env production --config
		<dir>/envx.yaml'. --project narrows which projects are packed (default: all).

		Includes merge as they do at runtime, a later one replacing an earlier one's
		variable. Unless namespaceKeyConflict is relaxed in the manifest, a variable
		declared by two includes of one project fails the pack.

		The secrets store is shared by every packed project. For per-project secret
		isolation, run pack once per project into a separate output.

		An existing, non-empty --out directory is refused so a bundle never merges
		into stale files; pass --force to clear it and pack fresh.
	`
	packExample = `
		envx pack -e production --out ./dist
		envx pack -e staging -e production --out ./dist
		envx pack -e production -p api-core --out ./dist
	`
)

// NewPackCommand builds the "pack" command.
func NewPackCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     packUsage,
		Short:   packShort,
		Long:    str.Dedent(packLong),
		Example: str.Dedent(packExample, 2),
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			configPath := workspacecli.ConfigPath(cmd)
			environments := envFlag.Value(cmd)
			projects := projectFlag.Value(cmd)
			out := outFlag.Value(cmd)
			force := forceFlag.Value(cmd)

			packService, err := f.NewPackService(configPath)
			if err != nil {
				return err
			}

			result, err := packService.Pack(pack.PackParams{
				Environments: environments,
				Projects:     projects,
				OutDir:       out,
				Force:        force,
			})
			if err != nil {
				return err
			}

			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			return outputPack(console, result)
		},
	}

	outFlag.Bind(cmd)
	envFlag.Bind(cmd)
	projectFlag.Bind(cmd)
	forceFlag.Bind(cmd)
	_ = cmd.MarkFlagRequired(outFlag.Name)

	return cmd
}

// outputPack reports the destination, the included environments, and the
// generated files, followed by the command that runs a packed project.
func outputPack(console *printer.Printer, result pack.PackResult) error {
	lines := []string{
		fmt.Sprintf(
			"Packed %d files into %s for environments [%s]:",
			len(result.Files),
			result.OutDir,
			strings.Join(result.Environments, ", "),
		),
	}
	for _, f := range result.Files {
		lines = append(lines, "  "+f)
	}
	lines = append(lines,
		"",
		"Run one of the packed projects:",
		fmt.Sprintf(
			"  envx run %s --env %s --config %s -- <command>",
			firstOr(result.Projects, "<project>"),
			firstOr(result.Environments, "<env>"),
			filepath.Join(result.OutDir, result.ManifestFile),
		),
	)
	return console.LogMessage(strings.Join(lines, "\n"))
}

// firstOr returns the first element of values, or fallback when values is empty.
func firstOr(values []string, fallback string) string {
	if len(values) == 0 {
		return fallback
	}
	return values[0]
}
