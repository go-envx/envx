package cli

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/go-envx/envx/v3/app/internal/core/emit"
	workspacecli "github.com/go-envx/envx/v3/app/internal/core/workspace/cli"
	"github.com/go-envx/envx/v3/app/internal/lib/atomicfile"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
	"github.com/go-envx/envx/v3/app/internal/lib/printer"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
	"github.com/spf13/cobra"
)

// Command metadata for the emit command.
const (
	emitUsage = "emit <project> --target <format>"
	emitShort = "Render a resolved environment to a delivery target"
	emitLong  = `
		Emit fully resolves and decrypts a single project environment and renders
		it to a delivery target. It reveals every value through the ordinary
		resolution path, so a value that cannot be resolved or decrypted aborts the
		command before any output is written — emit never produces a partial result.

		The --target flag selects the output shape:
		  k8s         canonical Kubernetes resources — a ConfigMap and/or Secret with
		              each value its own data key (consume with envFrom)
		  k8s-bundle  the slice packed into a single data key holding one JSON blob,
		              so the resource can be volume-mounted as one file
		  json        a flat JSON object
		  dotenv      KEY=value lines

		The --only flag restricts the output to one slice — "secrets" for the
		secret-derived values or "config" for the plain ones; omitting it emits
		everything (for k8s, both a Secret and a ConfigMap).

		By default the k8s targets name their resources <project>-config /
		<project>-secrets (a merged bundle is <project>-config-secrets); an explicit
		--name is used verbatim instead. A k8s-bundle's data key — also the mounted
		filename — defaults to config.json (secrets.json for a secrets-only bundle);
		--key overrides it, and its extension (.json or .env) picks the body format.

		The target environment is chosen by --env, the ENVX_ENV env var, a manifest
		env setting, or the first environment declared in envx.yaml. Output goes to
		stdout unless --output names a file, which is written with private
		permissions because it may carry plaintext secrets.
	`
	emitExample = `
		envx emit api-service --target dotenv
		envx emit api-service --target json --only secrets --env production
		envx emit api-service --target k8s --env production
		envx emit api-service --target k8s-bundle --only config
		envx emit api-service --target k8s-bundle --only secrets
		envx emit api-service --target k8s-bundle --only config --name web
	`
)

// NewEmitCommand builds the "emit" command.
func NewEmitCommand(f Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     emitUsage,
		Short:   emitShort,
		Long:    str.Dedent(emitLong),
		Example: str.Dedent(emitExample, 2),
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project := args[0]

			configPath := workspacecli.ConfigPath(cmd)
			options := emit.EmitOptions{
				Target: emit.Target(targetFlag.Value(cmd)),
				Only:   onlyFlag.Value(cmd),
				Name:   nameFlag.Value(cmd),
				Key:    keyFlag.Value(cmd),
			}
			outputPath := outputFlag.Value(cmd)
			settings := workspacecli.Settings(cmd)

			// Fail fast before decryption if the output directory is missing, since
			// emit writes the file without creating parent directories.
			if outputPath != "" {
				dir := filepath.Dir(outputPath)
				if err := filex.AssertDirectoryExists(dir); err != nil {
					return fmt.Errorf("output directory %s does not exist", dir)
				}
			}

			emitService, err := f.NewEmitService(configPath)
			if err != nil {
				return err
			}

			result, err := emitService.Emit(emit.EmitParams{
				Project:  project,
				Options:  options,
				Settings: settings,
			})
			if err != nil {
				return err
			}

			// Use the printer for status messages while raw output goes directly to
			// stdout.
			console := printer.New(printer.Options{
				Out: cmd.OutOrStdout(),
				Err: cmd.ErrOrStderr(),
			})

			return outputEmit(
				console, cmd.OutOrStdout(), result, outputPath, project, options,
			)
		},
	}

	targetFlag.Bind(cmd)
	onlyFlag.Bind(cmd)
	nameFlag.Bind(cmd)
	keyFlag.Bind(cmd)
	outputFlag.Bind(cmd)
	workspacecli.BindSettings(cmd)
	_ = cmd.MarkFlagRequired(targetFlag.Name)

	return cmd
}

// outputEmit writes the rendered bytes to stdout when outputPath is empty, or
// atomically to outputPath with private permissions otherwise. File output logs
// a confirmation and, when secrets are present, a stderr warning.
func outputEmit(
	console *printer.Printer,
	stdout io.Writer,
	result emit.EmitResult,
	outputPath string,
	project string,
	options emit.EmitOptions,
) error {
	if outputPath == "" {
		_, err := stdout.Write(result.Data)
		return err
	}

	// Persist with private permissions because the output may carry plaintext
	// secrets.
	if err := atomicfile.WritePrivate(outputPath, result.Data); err != nil {
		return err
	}

	slice := "config and secrets"
	switch options.Only {
	case emit.OnlySecrets:
		slice = "secrets"
	case emit.OnlyConfig:
		slice = "config"
	}
	summary := fmt.Sprintf("Wrote %s %s to %s.", project, slice, outputPath)
	if options.Target == emit.TargetKubernetesBundle {
		summary += " Read the docs to learn how to use the file in a Kubernetes volume."
	}
	if err := console.LogMessage(summary); err != nil {
		return err
	}

	if !result.ContainsSecrets {
		return nil
	}
	if err := console.LogBlank(); err != nil {
		return err
	}
	return console.LogWarning(
		"the output carries unencrypted secret values; do not commit it",
	)
}
