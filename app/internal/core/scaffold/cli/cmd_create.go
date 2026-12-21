package cli

import (
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/scaffold"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata and documentation links for "create".
const (
	// createUsage is the usage line for the create command.
	createUsage = "create <template>"
	// createShort is the short description for the create command.
	createShort = "Scaffold a ready-to-run envx workspace"
	// createLong is the detailed help text for the create command.
	createLong = `
		Create scaffolds a ready-to-run envx workspace to learn from or build on,
		without wiring up files by hand. Each template writes a self-contained set
		of envx.yaml, namespace, and overlay files into a target directory, then
		links to the Getting Started section that walks through it.
	`

	// gettingStartedURL is the guide URL; each template has a section whose
	// anchor is the template's name.
	gettingStartedURL = "https://go-envx.github.io/envx/guide/getting-started/#"
)

// templates lists the create subcommands in help order.
var templates = []templateSpec{
	{
		Name:  scaffold.QuickStartTemplate,
		Short: "Scaffold two projects and two environments",
		Long: `
			Scaffold two projects and two environments that share namespaces. The
			dev values work right away; the prod files reference secrets you store
			with envx keypair generate and envx secrets set.
		`,
	},
	{
		Name:  scaffold.MinimalTemplate,
		Short: "Scaffold the smallest workspace: one project, one environment",
		Long: `
			Scaffold one project with one environment and no secrets: the
			smallest setup that shows how envx resolves values.
		`,
	},
}

// NewCreateCommand builds the "create" command and its per-template subcommands.
func NewCreateCommand(factory Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   createUsage,
		Short: createShort,
		Long:  str.Dedent(createLong),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	for _, template := range templates {
		cmd.AddCommand(newTemplateCommand(factory, template))
	}
	return cmd
}

// newTemplateCommand builds one "create <template>" subcommand.
func newTemplateCommand(f Factory, template templateSpec) *cobra.Command {
	templateDirFlag := template.targetDirFlag()

	cmd := &cobra.Command{
		Use:   template.Name,
		Short: template.Short,
		Long:  str.Dedent(template.Long),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			targetDir := templateDirFlag.Value(cmd)

			scaffoldService, err := f.NewScaffoldService()
			if err != nil {
				return err
			}

			result, err := scaffoldService.Create(scaffold.CreateParams{
				Template:  template.Name,
				TargetDir: targetDir,
				Force:     forceFlag.Value(cmd),
			})
			if err != nil {
				return err
			}

			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			return outputCreate(
				console,
				template.Name,
				targetDir,
				result,
			)
		},
	}

	templateDirFlag.Bind(cmd)
	forceFlag.Bind(cmd)

	return cmd
}

// outputCreate writes a human summary of a completed scaffold through the
// shared printer.
func outputCreate(
	console *printer.Printer,
	template string,
	targetDir string,
	result scaffold.CreateResult,
) error {
	lines := []string{
		fmt.Sprintf(
			"Scaffolded %s into %s/ (%d files):",
			template,
			targetDir,
			len(result.Written),
		),
	}
	for _, f := range result.Written {
		lines = append(lines, "  "+f)
	}
	lines = append(lines,
		"",
		"Next steps: "+gettingStartedURL+template,
	)
	return console.LogMessage(strings.Join(lines, "\n"))
}
