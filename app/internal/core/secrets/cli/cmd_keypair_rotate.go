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
	rotateUsage = "rotate (<group>... | --all)"
	rotateShort = "Rotate secret-group keypairs"
	rotateLong  = `
		Replace each GROUP's keypair and re-encrypt its values under a new public
		key using the workspace's configured secrets.cipher by default, or the
		algorithm selected with --cipher. Pass --all instead of group names to
		rotate every group with a public key in envx.secrets.yaml in alphabetical
		order (groups without a public key are skipped); --all cannot be combined
		with group arguments. Groups are rotated one at a time in order with
		duplicates ignored; if one group fails (for example, its private key is
		not available locally), its previous keypair stays in use and rotation
		continues for the rest, exiting non-zero at the end. Each
		group's current private key must be available so existing values can be
		decrypted and re-encrypted. New public keys are written to envx.secrets.yaml
		and new private keys are appended to the configured local keys file, which
		keeps the previous keys; if ENVX_PRIVATE_KEY is set, the new key is still
		written there and a warning reminds you to add it wherever
		ENVX_PRIVATE_KEY comes from. Private-key material is never printed.
	`
	rotateExample = `
		envx keypair rotate production
		envx keypair rotate production staging
		envx keypair rotate production staging --cipher nacl-box
		envx keypair rotate --all
		envx keypair rotate --all --cipher nacl-box
	`
)

// newKeypairRotateCommand builds the keypair rotation command.
func newKeypairRotateCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     rotateUsage,
		Short:   rotateShort,
		Long:    str.Dedent(rotateLong),
		Example: str.Dedent(rotateExample, 2),
		Args:    validateRotateArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Extract command-line flags and configuration path.
			algorithm := cipherFlag.Value(cmd)
			rotateAll := allFlag.Value(cmd)
			configPath := workspacecli.ConfigPath(cmd)

			// Obtain the secrets service using the configuration path.
			secretsService, err := f.NewSecretsService(configPath)
			if err != nil {
				return err
			}

			// Rotate either every keyed group or the requested groups.
			var (
				result    secrets.RotateKeypairsResult
				rotateErr error
			)
			if rotateAll {
				result, rotateErr = secretsService.RotateAllKeypairs(algorithm)
			} else {
				result, rotateErr = secretsService.RotateKeypairs(args, algorithm)
			}

			// Initialize the console printer so any rotated groups always render.
			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			if err := outputKeypairRotations(console, result, rotateErr); err != nil {
				return errors.Join(rotateErr, err)
			}
			return rotateErr
		},
	}
	cipherFlag.Bind(cmd)
	allFlag.Bind(cmd)
	return cmd
}

// validateRotateArgs requires either --all or at least one positional group,
// and rejects combining both.
func validateRotateArgs(cmd *cobra.Command, args []string) error {
	if allFlag.Value(cmd) {
		if len(args) > 0 {
			return errors.New("cannot combine --all with group arguments")
		}
		return nil
	}
	if len(args) == 0 {
		return errors.New("specify at least one group or pass --all")
	}
	return nil
}

// outputKeypairRotations prints one block per rotated group and, when multiple
// groups were attempted and any failed, logs a summary to stderr.
func outputKeypairRotations(
	console *printer.Printer,
	result secrets.RotateKeypairsResult,
	rotateErr error,
) error {
	if rotateErr == nil && len(result.Rotated) == 0 && len(result.Failed) == 0 {
		return console.LogMessage("No keypairs to rotate.")
	}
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
	for _, warning := range result.Warnings {
		if err := console.LogWarning(warning); err != nil {
			return err
		}
	}
	return nil
}
