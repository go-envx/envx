package cli

import (
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/secrets"
	workspacecli "github.com/go-envx/envx/v3/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata for "secrets encrypt".
const (
	encryptUsage = "encrypt"
	encryptShort = "Encrypt plaintext values in the store"
	encryptLong  = `
		Encrypt re-encrypts plaintext values in the workspace store in place using
		each group's public key. Values that are already encrypted are left
		untouched, so the command is safe to run repeatedly. Use --group and --key
		to narrow the operation; by default every plaintext value is encrypted. A
		--group or --key that matches no stored value is an error.
	`
	encryptExample = `
		envx secrets encrypt
		envx secrets encrypt --group production
		envx secrets encrypt --group shared --key service_token
	`
)

// newSecretsEncryptCommand builds the command that encrypts plaintext store
// values in place.
func newSecretsEncryptCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     encryptUsage,
		Short:   encryptShort,
		Long:    str.Dedent(encryptLong),
		Example: str.Dedent(encryptExample, 2),
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			configPath := workspacecli.ConfigPath(cmd)
			group := groupFlag.Value(cmd)
			key := keyFlag.Value(cmd)
			verbose := verboseFlag.Value(cmd)

			secretsService, err := f.NewSecretsService(configPath)
			if err != nil {
				return err
			}

			result, err := secretsService.EncryptSecrets(group, key)
			if err != nil {
				return err
			}

			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			return outputSecretsEncrypt(console, result, verbose)
		},
	}

	groupFlag.Bind(cmd)
	keyFlag.Bind(cmd)
	verboseFlag.Bind(cmd)

	return cmd
}

// outputSecretsEncrypt reports how many values were encrypted and where, never
// a secret value. It lists each changed identity only when verbose is set, and
// reports plainly when nothing needed encrypting.
func outputSecretsEncrypt(
	console *printer.Printer,
	result secrets.EncryptSecretsResult,
	verbose bool,
) error {
	switch {
	case len(result.Secrets) > 0:
		var b strings.Builder
		fmt.Fprintf(
			&b,
			"Encrypted %s in:\n%s",
			str.Pluralize(len(result.Secrets), "secret", "secrets"),
			str.QuotePath(result.Location),
		)
		if verbose {
			for _, secret := range result.Secrets {
				fmt.Fprintf(&b, "\n  %s/%s", secret.Group, secret.Key)
			}
		}
		return console.LogMessage(b.String())
	default:
		return console.LogMessage("No plaintext values to encrypt.")
	}
}
