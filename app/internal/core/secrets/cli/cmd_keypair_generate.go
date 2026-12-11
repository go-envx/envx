package cli

import (
	"fmt"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	workspacecli "github.com/go-envx/envx/v2/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v2/app/internal/lib/printer"
	"github.com/go-envx/envx/v2/app/internal/lib/str"
	"github.com/spf13/cobra"
)

const (
	generateUsage = "generate <group>"
	generateShort = "Generate a missing secret-group keypair"
	generateLong  = `
		Generate a keypair for GROUP using the workspace's configured
		secrets.cipher by default, or the algorithm selected with --cipher.
		Writes the public key to envx.secrets.yaml and the private key to the
		configured local keys file; if ENVX_PRIVATE_KEY is set, the new key is
		still written there and a warning reminds you to add it wherever
		ENVX_PRIVATE_KEY comes from. Existing groups are rejected; use
		'envx keypair rotate' to replace an existing keypair. Private-key
		material is never printed.
	`
	generateExample = `
		envx keypair generate production
		envx keypair generate production --cipher nacl-box
		envx keypair generate shared
	`
)

// newKeypairGenerateCommand builds the keypair generation command.
func newKeypairGenerateCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     generateUsage,
		Short:   generateShort,
		Long:    str.Dedent(generateLong),
		Example: str.Dedent(generateExample, 2),
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Extract command-line argument and flags.
			group := args[0]
			algorithm := cipherFlag.Value(cmd)

			// Extract the configuration path from the command flags.
			configPath := workspacecli.ConfigPath(cmd)

			// Obtain the secrets service using the configuration path.
			secretsService, err := f.NewSecretsService(configPath)
			if err != nil {
				return err
			}

			// Generate the keypair using the secrets service.
			result, err := secretsService.GenerateKeypair(group, algorithm)
			if err != nil {
				return err
			}

			// Initialize the console printer for output.
			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			// Output the result of the keypair generation.
			return outputKeypairGenerate(
				console,
				result,
			)
		},
	}
	cipherFlag.Bind(cmd)
	return cmd
}

// outputKeypairGenerate reports the new keypair metadata and target paths without
// printing private-key material.
func outputKeypairGenerate(
	console *printer.Printer,
	result secrets.GenerateKeypairResult,
) error {
	if err := console.LogMessage(fmt.Sprintf(
		"Generated keypair for group %q:\n"+
			"  public key: %s\n"+
			"  secrets store: %s\n"+
			"  private key file: %s",
		result.Keypair.Group,
		result.Keypair.PublicKey,
		str.QuotePath(result.PublicKeyLocation),
		str.QuotePath(result.PrivateKeyLocation),
	)); err != nil {
		return err
	}
	for _, warning := range result.Warnings {
		if err := console.LogWarning(warning); err != nil {
			return err
		}
	}
	return nil
}
