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
	rotateUsage = "rotate <group>"
	rotateShort = "Rotate a secret-group keypair"
	rotateLong  = `
		Replace GROUP's keypair and re-encrypt every value in the group under a new
		public key using the workspace's configured secrets.cipher by default, or the
		algorithm selected with --cipher. The current private key must be available so
		existing values can be decrypted and re-encrypted. The new public key is
		written to secrets.yaml and the new private key to the configured local env
		file; when the current key comes from a higher-priority process environment
		variable, rotation into the local env file is refused. Private-key material
		is never printed.
	`
	rotateExample = `
		envx keypair rotate production
		envx keypair rotate production --cipher nacl-box
		envx keypair rotate shared
	`
)

// newKeypairRotateCommand builds the keypair rotation command.
func newKeypairRotateCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     rotateUsage,
		Short:   rotateShort,
		Long:    str.Dedent(rotateLong),
		Example: str.Dedent(rotateExample, 2),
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

			// Rotate the keypair using the secrets service.
			result, err := secretsService.RotateKeypair(group, algorithm)
			if err != nil {
				return err
			}

			// Initialize the console printer for output.
			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			// Output the result of the keypair rotation.
			return outputKeypairRotate(console, result)
		},
	}
	cipherFlag.Bind(cmd)
	return cmd
}

// outputKeypairRotate reports the re-encryption count and file locations without keys.
func outputKeypairRotate(
	console *printer.Printer,
	result secrets.RotateKeypairResult,
) error {
	cipherLine := ""
	if result.PreviousAlgorithm != "" &&
		result.PreviousAlgorithm != result.Algorithm {
		cipherLine = fmt.Sprintf(
			"  cipher: %s -> %s\n", result.PreviousAlgorithm, result.Algorithm,
		)
	}
	if err := console.LogMessage(fmt.Sprintf(
		"Rotated keypair for group %q and re-encrypted %s:\n"+
			"%s"+
			"  public key: %s\n"+
			"  secrets store: %s\n"+
			"  private key file: %s",
		result.Keypair.Group,
		str.Pluralize(len(result.Secrets), "secret", "secrets"),
		cipherLine,
		result.Keypair.PublicKey,
		str.QuotePath(result.PublicKeyLocation),
		str.QuotePath(result.PrivateKeyLocation),
	)); err != nil {
		return err
	}
	if result.Warning != "" {
		return console.LogWarning(result.Warning)
	}
	return nil
}
