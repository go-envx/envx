package cli

import (
	"fmt"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt"
	"github.com/go-envx/envx/v2/app/internal/lib/printer"
	"github.com/go-envx/envx/v2/app/internal/lib/str"
	"github.com/spf13/cobra"
)

const (
	newUsage = "new"
	newShort = "Create a standalone native keypair for use outside envx"
	newLong  = `
		Create a standalone asymmetric keypair in the cipher's native format
		(without envx prefixes), print it to stdout, and write nothing to disk.
		This command never reads envx.yaml and works outside a workspace.

		Supported cipher formats:
		  - age-pq1: age1pq1... public key and AGE-SECRET-KEY-PQ-1... identity,
		    accepted by age / filippo.io/age v1.3+
		  - nacl-box: 32-byte Curve25519 public and private keys in standard padded
		    base64, accepted by NaCl and libsodium tooling

		WARNING: This command prints private-key material to stdout. Do not run it
		where terminal output is logged (for example, in CI).
	`
	newExample = `
		envx keypair new --cipher age-pq1
		envx keypair new --cipher nacl-box
	`
)

// newKeypairNewCommand builds the standalone native keypair command.
func newKeypairNewCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     newUsage,
		Short:   newShort,
		Long:    str.Dedent(newLong),
		Example: str.Dedent(newExample, 2),
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			algorithm := cipherFlag.Value(cmd)

			ciphers, err := f.NewCiphers(algorithm)
			if err != nil {
				return err
			}

			pair, err := ciphers.Target().NativeKeypair()
			if err != nil {
				return err
			}

			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			return outputKeypairNew(console, pair)
		},
	}

	cipherFlag.Bind(cmd)
	_ = cmd.MarkFlagRequired(cipherFlag.Name)

	return cmd
}

// outputKeypairNew prints the native public and private keys to stdout, with
// each label on its own styled line and a blank line separating the two keys.
func outputKeypairNew(console *printer.Printer, pair crypt.Keypair) error {
	s := console.OutStyle()
	return console.LogMessage(fmt.Sprintf(
		"%s\n%s\n\n%s\n%s",
		s.Cyan("public key:"),
		pair.PublicKey,
		s.Yellow("private key:"),
		pair.PrivateKey,
	))
}
