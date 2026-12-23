package cli

import (
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata for the "keypair" parent command.
const (
	keypairUsage = "keypair [command]"
	keypairShort = "Manage asymmetric keypairs"
	keypairLong  = `
		Generate, inspect, or rotate managed keypairs for secret groups, or create
		standalone native keypairs for use outside envx. Managed public keys are
		stored in envx.secrets.yaml; private keys are stored in the configured
		git-ignored local keys file (envx.local.keys by default).
	`
)

// NewKeypairCommand builds the "keypair" parent command and registers its subcommands.
func NewKeypairCommand(factory Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   keypairUsage,
		Short: keypairShort,
		Long:  str.Dedent(keypairLong),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(newKeypairGenerateCommand(factory))
	cmd.AddCommand(newKeypairInspectCommand(factory))
	cmd.AddCommand(newKeypairNewCommand(factory))
	cmd.AddCommand(newKeypairRotateCommand(factory))
	return cmd
}
