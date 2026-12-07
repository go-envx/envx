package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-envx/envx/v2/app/internal/core/secrets"
	workspacecli "github.com/go-envx/envx/v2/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v2/app/internal/lib/printer"
	"github.com/go-envx/envx/v2/app/internal/lib/str"
	"github.com/spf13/cobra"
)

const (
	rotateUsage = "rotate <group>..."
	rotateShort = "Rotate secret-group keypairs"
	rotateLong  = `
		Replace each GROUP's keypair and re-encrypt its values under a new public
		key using the workspace's configured secrets.cipher by default, or the
		algorithm selected with --cipher. Groups are rotated one at a time in order
		with duplicates ignored; if one group fails, it is restored to its previous
		key when possible and rotation continues for the rest, exiting non-zero at
		the end. Each group's current private key must be available so existing
		values can be decrypted and re-encrypted. New public keys are written to
		secrets.yaml and new private keys to the configured local env file; when a
		group's current key comes from a higher-priority process environment
		variable, rotation into the local env file is refused. Private-key material
		is never printed.
	`
	rotateExample = `
		envx keypair rotate production
		envx keypair rotate production staging
		envx keypair rotate production staging --cipher nacl-box
	`
)

// newKeypairRotateCommand builds the keypair rotation command.
func newKeypairRotateCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     rotateUsage,
		Short:   rotateShort,
		Long:    str.Dedent(rotateLong),
		Example: str.Dedent(rotateExample, 2),
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Extract command-line flags and configuration path.
			algorithm := cipherFlag.Value(cmd)
			configPath := workspacecli.ConfigPath(cmd)

			// Obtain the secrets service using the configuration path.
			secretsService, err := f.NewSecretsService(configPath)
			if err != nil {
				return err
			}

			// Rotate the requested groups using the secrets service.
			result, rotateErr := secretsService.RotateKeypairs(args, algorithm)

			// Initialize the console printer so any rotated groups always render.
			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			if err := outputKeypairRotations(console, result); err != nil {
				return errors.Join(rotateErr, err)
			}
			return rotateErr
		},
	}
	cipherFlag.Bind(cmd)
	return cmd
}

// outputKeypairRotations prints one block per rotated group and, when multiple
// groups were attempted and any failed, logs a summary to stderr.
func outputKeypairRotations(
	console *printer.Printer,
	result secrets.RotateKeypairsResult,
) error {
	for i := range result.Rotated {
		if i > 0 {
			// Separate rotated group blocks on stdout (LogBlank writes to stderr).
			if err := console.LogMessage(""); err != nil {
				return err
			}
		}
		if err := outputKeypairRotate(console, result.Rotated[i]); err != nil {
			return err
		}
	}

	total := len(result.Rotated) + len(result.Failed)
	if len(result.Failed) > 0 && total > 1 {
		if len(result.Rotated) > 0 {
			if err := console.LogBlank(); err != nil {
				return err
			}
		}
		return console.LogError(fmt.Sprintf(
			"rotated %d of %s; failed: %s",
			len(result.Rotated),
			str.Pluralize(total, "group", "groups"),
			strings.Join(result.Failed, ", "),
		))
	}
	return nil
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
