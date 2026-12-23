package cli

import (
	"fmt"
	"io"

	workspacecli "github.com/go-envx/envx/v3/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata for "secrets get".
const (
	getUsage = "get <group> <key>"
	getShort = "Decrypt and print one stored secret"
	getLong  = `
		Get decrypts one secret from the workspace store and prints its plaintext
		to stdout. It requires an available private key for the group and fails
		when no key is available.
	`
	getExample = `
		envx secrets get production database_password
		DB_PASSWORD=$(envx secrets get production database_password)
	`
)

// newSecretsGetCommand builds the command that decrypts and prints one secret value.
func newSecretsGetCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     getUsage,
		Short:   getShort,
		Long:    str.Dedent(getLong),
		Example: str.Dedent(getExample, 2),
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			group := args[0]
			key := args[1]
			configPath := workspacecli.ConfigPath(cmd)

			secretsService, err := f.NewSecretsService(configPath)
			if err != nil {
				return err
			}

			result, err := secretsService.GetSecret(group, key)
			if err != nil {
				return err
			}

			return outputSecretsGet(cmd.OutOrStdout(), result.Value)
		},
	}

	return cmd
}

// outputSecretsGet writes the decrypted plaintext followed by a newline.
func outputSecretsGet(w io.Writer, value string) error {
	_, err := fmt.Fprintln(w, value)
	return err
}
