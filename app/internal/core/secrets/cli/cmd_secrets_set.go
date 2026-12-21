package cli

import (
	"fmt"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	workspacecli "github.com/go-envx/envx/v3/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata for "secrets set".
const (
	setUsage = "set <group> <key> [plaintext]"
	setShort = "Encrypt and store one secret value"
	setLong  = `
		Set adds or updates one secret in the workspace store. The plaintext is
		read from stdin, or from a hidden terminal prompt with a length confirmation
		when stdin is interactive. An optional plaintext argument is also supported
		for automation. Use --no-confirm to skip the interactive confirmation
		prompt.
	`
	setExample = `
		printf '%s' "$DB_PASSWORD" | envx secrets set production database_password
		envx secrets set shared service_token
	`
)

// newSecretsSetCommand builds the command that securely enters one secret value.
func newSecretsSetCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     setUsage,
		Short:   setShort,
		Long:    str.Dedent(setLong),
		Example: str.Dedent(setExample, 2),
		Args:    cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			group := args[0]
			key := args[1]
			var plaintext *string
			if len(args) == 3 {
				plaintext = &args[2]
			}

			configPath := workspacecli.ConfigPath(cmd)

			secretsService, err := f.NewSecretsService(configPath)
			if err != nil {
				return err
			}

			readSecret := func() (string, error) {
				if plaintext != nil {
					return *plaintext, nil
				}
				return newSecretPrompt(secretPromptParams{
					Stdin:     cmd.InOrStdin(),
					Stderr:    cmd.ErrOrStderr(),
					NoConfirm: noConfirmFlag.Value(cmd),
				}).readSecret()
			}

			result, err := secretsService.SetSecret(group, key, readSecret)
			if err != nil {
				return err
			}

			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			return outputSecretsSet(console, result)
		},
	}

	noConfirmFlag.Bind(cmd)

	return cmd
}

// outputSecretsSet reports the stored identity without printing the secret value.
func outputSecretsSet(
	console *printer.Printer,
	result secrets.SetSecretResult,
) error {
	return console.LogMessage(fmt.Sprintf(
		"Stored secret %q in group %q at:\n%s",
		result.Secret.Key,
		result.Secret.Group,
		str.QuotePath(result.Location),
	))
}
