package cli

import (
	"fmt"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/lib/crypt"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata for "keypair new".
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

		Use --output json or --output env for scripting. Capture the output once:
		each run creates a different keypair.

		WARNING: This command prints private-key material to stdout. Do not run it
		where terminal output is logged (for example, in CI).
	`
	newExample = `
		envx keypair new --cipher age-pq1
		envx keypair new --cipher nacl-box
		envx keypair new --cipher age-pq1 --output json
		eval "$(envx keypair new --cipher nacl-box --output env)"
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
			format := newOutputFlag.Value(cmd)
			if err := validateKeypairNewFormat(format); err != nil {
				return err
			}

			ciphers, err := f.NewCiphers(algorithm)
			if err != nil {
				return err
			}

			pair, err := ciphers.Target().Keypair()
			if err != nil {
				return err
			}

			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			return outputKeypairNew(console, algorithm, pair, format)
		},
	}

	cipherFlag.Bind(cmd)
	newOutputFlag.Bind(cmd)
	_ = cmd.MarkFlagRequired(cipherFlag.Name)

	return cmd
}

// keypairNewJSON is the machine-readable form of a new keypair.
type keypairNewJSON struct {
	// Cipher names the cryptographic algorithm used to generate the keypair.
	Cipher string `json:"cipher"`
	// PublicKey is the native-format public key.
	PublicKey string `json:"public_key"`
	// PrivateKey is the native-format private key.
	PrivateKey string `json:"private_key"`
}

// validateKeypairNewFormat rejects unknown formats before a keypair is created.
func validateKeypairNewFormat(format string) error {
	switch format {
	case "", "text", "json", "env":
		return nil
	default:
		return fmt.Errorf(
			"invalid output format %q (want text, json, or env)", format,
		)
	}
}

// outputKeypairNew renders the native keypair as text, JSON, or shell
// assignments; format must already be validated.
func outputKeypairNew(
	console *printer.Printer, algorithm string, pair crypt.Keypair, format string,
) error {
	switch format {
	case "json":
		return console.WriteJSON(keypairNewJSON{
			Cipher:     algorithm,
			PublicKey:  pair.PublicKey,
			PrivateKey: pair.PrivateKey,
		})
	case "env":
		return console.LogMessage(
			"PUBLIC_KEY=" + shellQuote(pair.PublicKey) + "\n" +
				"PRIVATE_KEY=" + shellQuote(pair.PrivateKey),
		)
	default:
		return outputKeypairNewText(console, algorithm, pair)
	}
}

// shellQuote single-quotes value so eval and dotenv parsers read it literally.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// outputKeypairNewText prints the cipher and the native public and private keys
// to stdout, each under its own styled label and separated by blank lines.
func outputKeypairNewText(
	console *printer.Printer, algorithm string, pair crypt.Keypair,
) error {
	s := console.OutStyle()
	return console.LogMessage(fmt.Sprintf(
		"%s\n%s\n\n%s\n%s\n\n%s\n%s",
		s.Yellow("cipher:"),
		algorithm,
		s.Yellow("public key:"),
		pair.PublicKey,
		s.Yellow("private key:"),
		pair.PrivateKey,
	))
}
