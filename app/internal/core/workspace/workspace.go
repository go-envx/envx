package workspace

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"time"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
)

// environmentNamePattern restricts declared environments to lowercase
// identifiers starting with a letter, preventing collisions with "$" metadata
// keys and ensuring predictable cross-platform naming.
var environmentNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// SchemaDocsURL is the URL of the workspace manifest schema reference.
const SchemaDocsURL = "https://go-envx.github.io/envx/configuration/schema/"

// LocalFilePattern matches every machine-local envx file that must never be committed.
const LocalFilePattern = "envx.local.*"

// Workspace represents the validated workspace domain entity.
type Workspace struct {
	// Path is the absolute path to the workspace manifest file.
	Path string
	// Root is the workspace root directory containing the manifest.
	Root string
	// Indent is the block indentation for rewritten YAML, within 2 to 9.
	Indent int
	// Environments lists the declared environment names in declaration order.
	Environments []string
	// Projects maps declared project names to their definitions.
	Projects map[string]Project
	// Settings holds workspace-level resolution defaults.
	Settings Settings
	// Secrets configures the workspace secrets store and external providers.
	Secrets SecretsConfig
	// ValidateSeverities maps diagnostic check names to configured severities.
	ValidateSeverities map[string]string
	// LocalEnvPath is the absolute machine-local variables file; it may not exist.
	LocalEnvPath string
	// LocalKeysPath is the absolute machine-local private keys file; it may not
	// exist.
	LocalKeysPath string
}

// Project defines one project's environment configuration within a workspace.
type Project struct {
	// Includes are the namespace prefixes as declared, relative to the workspace root.
	Includes []string
	// IncludePaths are Includes joined onto the workspace root, in the same order.
	IncludePaths []string
	// Settings holds project-level resolution overrides.
	Settings Settings
}

// Settings holds global and project-level workspace resolution options.
type Settings struct {
	// Env selects the target environment.
	Env *string
	// Overload lets file values override existing host environment variables.
	Overload *bool
	// Prefix is prepended to every resolved variable key.
	Prefix *string
	// Suffix is appended to every resolved variable key.
	Suffix *string
}

// SecretsConfig configures the workspace-level secrets store. A loaded workspace
// carries an absolute SecretsPath and a non-empty Cipher.
type SecretsConfig struct {
	// SecretsPath is the absolute path to the secrets store file.
	SecretsPath string
	// Cipher is the configured encryption algorithm name.
	Cipher string
	// Providers declares the enabled external providers.
	Providers ProvidersConfig
}

// Schemes maps every supported secret-reference scheme to whether the workspace
// enables it. The built-in store is always enabled; an external provider is
// enabled once declared.
func (c SecretsConfig) Schemes() map[string]bool {
	return map[string]bool{
		"secret":        true,
		"op":            c.Providers.OnePassword != nil,
		"bws":           c.Providers.Bitwarden != nil,
		"passwordstate": c.Providers.Passwordstate != nil,
	}
}

// ProvidersConfig declares the enabled external secret providers; nil disables
// one.
type ProvidersConfig struct {
	// OnePassword enables op:// references.
	OnePassword *CLIProviderConfig
	// Bitwarden enables bws:// references.
	Bitwarden *BitwardenConfig
	// Passwordstate enables passwordstate:// references.
	Passwordstate *PasswordstateConfig
}

// CLIProviderConfig configures a CLI-backed provider.
type CLIProviderConfig struct {
	// Timeout bounds each CLI invocation; always positive.
	Timeout time.Duration
}

// BitwardenConfig configures the Bitwarden Secrets Manager provider.
type BitwardenConfig struct {
	// Timeout bounds each CLI invocation; always positive.
	Timeout time.Duration
	// Projects maps an environment to the project of its short references.
	Projects map[string]string
}

// PasswordstateConfig configures the Passwordstate REST provider.
type PasswordstateConfig struct {
	// Timeout bounds each HTTP request; always positive.
	Timeout time.Duration
	// URL is the Passwordstate base URL.
	URL string
	// ListIDs maps an environment to the list of its short references.
	ListIDs map[string]int
	// Field is the field read when a reference names none; empty when unset.
	Field string
}

// DefaultEnvironment returns the first declared environment, or an empty string.
func (w *Workspace) DefaultEnvironment() string {
	if w == nil || len(w.Environments) == 0 {
		return ""
	}
	return w.Environments[0]
}

// HasEnvironment reports whether env is declared in the workspace.
func (w *Workspace) HasEnvironment(env string) bool {
	if w == nil {
		return false
	}
	return slices.Contains(w.Environments, env)
}

// HasInclude reports whether any project declares includePath in its includes.
func (w *Workspace) HasInclude(includePath string) bool {
	if w == nil {
		return false
	}
	for _, project := range w.Projects {
		if slices.Contains(project.Includes, includePath) {
			return true
		}
	}
	return false
}

// LookupProject finds a project by name, returning its definition and
// whether it was found.
func (w *Workspace) LookupProject(name string) (Project, bool) {
	if w == nil {
		return Project{}, false
	}
	p, ok := w.Projects[name]
	return p, ok
}

// Validate enforces the workspace's structural constraints: at least one
// environment and one project must be declared, every project must have at least
// one include, no include entry may be empty, and every setting that names an
// environment must name a declared one. It reads only the declared schema and
// performs no I/O.
func (w *Workspace) Validate() error {
	if len(w.Environments) == 0 {
		return errors.New("manifest: environments list must not be empty")
	}
	seenEnvs := make(map[string]struct{}, len(w.Environments))
	for _, env := range w.Environments {
		if !environmentNamePattern.MatchString(env) {
			return fmt.Errorf(
				"manifest: environment %q is invalid (must match %s)",
				env, environmentNamePattern.String(),
			)
		}
		if _, dup := seenEnvs[env]; dup {
			return fmt.Errorf("manifest: duplicate environment %q", env)
		}
		seenEnvs[env] = struct{}{}
	}
	if len(w.Projects) == 0 {
		return errors.New("manifest: at least one project must be defined")
	}

	for name, project := range w.Projects {
		if len(project.Includes) == 0 {
			return fmt.Errorf("manifest: project %q has no includes", name)
		}
		if slices.Contains(project.Includes, "") {
			return fmt.Errorf("manifest: project %q contains an empty include", name)
		}
	}

	if err := checkDefaultEnvironments(w); err != nil {
		return err
	}

	// Reject an unknown check or an invalid severity in the validate block so a
	// typo fails at load rather than being silently ignored.
	if _, err := diagnostic.Resolve(w.ValidateSeverities); err != nil {
		return fmt.Errorf("manifest: validate: %w", err)
	}

	providers := w.Secrets.Providers
	if providers.Bitwarden != nil {
		err := checkEnvironmentKeys(w, "bws.project", providers.Bitwarden.Projects)
		if err != nil {
			return err
		}
	}
	if providers.Passwordstate != nil {
		err := checkEnvironmentKeys(
			w, "passwordstate.listId", providers.Passwordstate.ListIDs,
		)
		if err != nil {
			return err
		}
	}

	return nil
}

// checkDefaultEnvironments rejects a workspace or project default environment that
// is not declared. An empty default counts as unset.
func checkDefaultEnvironments(w *Workspace) error {
	undeclared := func(env *string) bool {
		return env != nil && *env != "" && !w.HasEnvironment(*env)
	}
	if env := w.Settings.Env; undeclared(env) {
		return fmt.Errorf("manifest: settings.env: environment %q is not declared", *env)
	}
	for _, name := range slices.Sorted(maps.Keys(w.Projects)) {
		if env := w.Projects[name].Settings.Env; undeclared(env) {
			return fmt.Errorf(
				"manifest: project %q: settings.env: environment %q is not declared",
				name, *env,
			)
		}
	}
	return nil
}

// checkEnvironmentKeys rejects a per-environment provider setting keyed by an
// undeclared environment.
func checkEnvironmentKeys[V any](
	w *Workspace, setting string, byEnv map[string]V,
) error {
	for _, env := range slices.Sorted(maps.Keys(byEnv)) {
		if !w.HasEnvironment(env) {
			return fmt.Errorf(
				"manifest: secrets.%s: environment %q is not declared",
				setting, env,
			)
		}
	}
	return nil
}
