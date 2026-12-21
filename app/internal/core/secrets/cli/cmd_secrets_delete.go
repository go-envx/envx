package cli

import (
	"fmt"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	workspacecli "github.com/go-envx/envx/v3/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata for "secrets delete".
const (
	deleteUsage = "delete <group> <key>"
	deleteShort = "Remove one stored secret value"
	deleteLong  = `
		Delete removes one secret from the workspace store. The group's public key
		and its remaining values are preserved, so deleting a value never tears
		down the group identity. Deleting a value that does not exist is an error.
	`
	deleteExample = `
		envx secrets delete production database_password
		envx secrets delete shared service_token
	`
)

// newSecretsDeleteCommand builds the command that removes one stored secret value.
func newSecretsDeleteCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     deleteUsage,
		Short:   deleteShort,
		Long:    str.Dedent(deleteLong),
		Example: str.Dedent(deleteExample, 2),
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			group := args[0]
			key := args[1]
			configPath := workspacecli.ConfigPath(cmd)

			secretsService, err := f.NewSecretsService(configPath)
			if err != nil {
				return err
			}

			result, err := secretsService.DeleteSecret(group, key)
			if err != nil {
				return err
			}

			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			return outputSecretsDelete(console, result)
		},
	}

	return cmd
}

// outputSecretsDelete reports the removed identity and the updated store location.
func outputSecretsDelete(
	console *printer.Printer,
	result secrets.DeleteSecretResult,
) error {
	return console.LogMessage(fmt.Sprintf(
		"Deleted secret %q from group %q in:\n%s",
		result.Secret.Key,
		result.Secret.Group,
		str.QuotePath(result.Location),
	))
}
