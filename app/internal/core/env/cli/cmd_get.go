package cli

import (
	"fmt"
	"io"

	"github.com/go-envx/envx/v3/app/internal/core/env"
	workspacecli "github.com/go-envx/envx/v3/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata for the get command.
const (
	getUsage = "get <project> <key>"
	getShort = "Get the value of an environment variable for a project"
	getLong  = `
		Get resolves the merged environment for a project and prints the value
		of the specified key. The key is matched case-insensitively (uppercased).

		The target environment is determined by the --env flag, the ENVX_ENV env
		var, a manifest env setting, or defaults to the first environment declared
		in envx.yaml.

		Values are printed as declared by default, so a secret appears as its
		reference, such as "secret://group/key". Pass --reveal to substitute
		variables and print plaintext secrets.
	`
	getExample = `
		envx get api-service DATABASE_HOST
		envx get api-service database_host --env=production
		envx get api-service DATABASE_PASSWORD --reveal
	`
)

// NewGetCommand builds the "get" command.
func NewGetCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     getUsage,
		Short:   getShort,
		Long:    str.Dedent(getLong),
		Example: str.Dedent(getExample, 2),
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			project := args[0]
			key := args[1]

			configPath := workspacecli.ConfigPath(cmd)
			reveal := revealFlag.Value(cmd)
			settings := workspacecli.Settings(cmd)

			envService, err := f.NewEnvService(configPath)
			if err != nil {
				return err
			}

			result, err := envService.Get(env.GetParams{
				Project: project,
				Key:     key,
				Reveal:  reveal,
				Options: settings,
			})
			if err != nil {
				return err
			}

			return outputGet(cmd.OutOrStdout(), result.Value)
		},
	}

	revealFlag.Bind(cmd)
	workspacecli.BindSettings(cmd)

	return cmd
}

// outputGet writes value followed by a newline to w.
func outputGet(w io.Writer, value string) error {
	_, err := fmt.Fprintln(w, value)
	return err
}
