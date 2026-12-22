package filestore

import (
	"fmt"
	"maps"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/go-envx/envx/v3/app/internal/core/workspace"
	"github.com/go-envx/envx/v3/app/internal/lib/filex"
)

const (
	// defaultSecretsFilename is the store filename used when the manifest names none.
	defaultSecretsFilename = "envx.secrets.yaml" //nolint:gosec // filename, not a secret
	// defaultLocalEnvFilename is the machine-local variables file beside the manifest.
	defaultLocalEnvFilename = "envx.local.env"
	// defaultLocalKeysFilename is the machine-local private keys file beside the
	// manifest.
	defaultLocalKeysFilename = "envx.local.keys"
	// defaultCipher is the algorithm used when the manifest names none.
	defaultCipher = "age-pq1"
	// defaultProviderTimeout bounds each external provider call when unset.
	defaultProviderTimeout = 30 * time.Second
	// minIndent and maxIndent bound the YAML block indentation a manifest may imply.
	minIndent = 2
	maxIndent = 9
)

// manifestYAML is the YAML schema representation of a workspace manifest.
type manifestYAML struct {
	// Environments lists the declared environment names.
	Environments []string `yaml:"environments,omitempty"`
	// Settings holds workspace-level resolution defaults.
	Settings settingsYAML `yaml:"settings,omitempty"`
	// Projects maps declared project names to their YAML definitions.
	Projects map[string]projectYAML `yaml:"projects,omitempty"`
	// Secrets configures the secrets store and external providers.
	Secrets secretsConfigYAML `yaml:"secrets,omitempty"`
	// ValidateSeverities maps diagnostic check names to configured severities.
	ValidateSeverities map[string]string `yaml:"validate,omitempty"`
	// LocalEnvPath overrides the path to the machine-local variables file.
	LocalEnvPath string `yaml:"localEnvPath,omitempty"`
	// LocalKeysPath overrides the path to the machine-local private keys file.
	LocalKeysPath string `yaml:"localKeysPath,omitempty"`
}

// toWorkspace converts the decoded manifest into a workspace.Workspace,
// resolving relative paths against path's directory and applying defaults.
func (m manifestYAML) toWorkspace(path string, indent int) *workspace.Workspace {
	root := filepath.Dir(path)

	projects := make(map[string]workspace.Project, len(m.Projects))
	for name, p := range m.Projects {
		projects[name] = p.toDomain(root)
	}

	if indent < minIndent || indent > maxIndent {
		indent = minIndent
	}

	severities := make(map[string]string, len(m.ValidateSeverities))
	maps.Copy(severities, m.ValidateSeverities)

	localEnvPath := m.LocalEnvPath
	if localEnvPath == "" {
		localEnvPath = defaultLocalEnvFilename
	}
	localKeysPath := m.LocalKeysPath
	if localKeysPath == "" {
		localKeysPath = defaultLocalKeysFilename
	}

	return &workspace.Workspace{
		Path:               path,
		Root:               root,
		Indent:             indent,
		Environments:       append([]string(nil), m.Environments...),
		Projects:           projects,
		Settings:           m.Settings.toDomain(),
		Secrets:            m.Secrets.toDomain(root),
		ValidateSeverities: severities,
		LocalEnvPath:       filex.ResolvePath(root, localEnvPath),
		LocalKeysPath:      filex.ResolvePath(root, localKeysPath),
	}
}

// projectYAML is the YAML schema representation of a project definition.
type projectYAML struct {
	// Includes lists the project's namespace paths relative to workspace root.
	Includes []string `yaml:"includes,omitempty"`
	// Settings holds project-level resolution overrides.
	Settings settingsYAML `yaml:"settings,omitempty"`
}

// toDomain converts the decoded project into a workspace.Project, resolving
// include paths against root.
func (p projectYAML) toDomain(root string) workspace.Project {
	paths := make([]string, len(p.Includes))
	for i, include := range p.Includes {
		paths[i] = filepath.Join(root, include)
	}
	return workspace.Project{
		Includes:     p.Includes,
		IncludePaths: paths,
		Settings:     p.Settings.toDomain(),
	}
}

// settingsYAML is the YAML schema representation of resolution settings.
type settingsYAML struct {
	// Delimiter joins list-valued leaves into a single string.
	Delimiter *textYAML `yaml:"delimiter,omitempty"`
	// Env selects the target environment.
	Env *string `yaml:"env,omitempty"`
	// Overload lets file values override existing host environment variables.
	Overload *bool `yaml:"overload,omitempty"`
	// Prefix is prepended to every resolved variable key.
	Prefix *string `yaml:"prefix,omitempty"`
	// ReferencePattern overrides the variable interpolation regex pattern.
	ReferencePattern *textYAML `yaml:"referencePattern,omitempty"`
	// Suffix is appended to every resolved variable key.
	Suffix *string `yaml:"suffix,omitempty"`
}

// textYAML is free-form text that may hold line breaks or whitespace.
type textYAML string

// toDomain converts the decoded settings into workspace.Settings.
func (s settingsYAML) toDomain() workspace.Settings {
	return workspace.Settings{
		Delimiter:        (*string)(s.Delimiter),
		Env:              s.Env,
		Overload:         s.Overload,
		Prefix:           s.Prefix,
		ReferencePattern: (*string)(s.ReferencePattern),
		Suffix:           s.Suffix,
	}
}

// secretsConfigYAML is the YAML schema representation of the secrets block.
type secretsConfigYAML struct {
	// SecretsPath overrides the path to the secrets store file.
	SecretsPath string `yaml:"path,omitempty"`
	// Cipher selects the encryption algorithm for stored secrets.
	Cipher string `yaml:"cipher,omitempty"`
	// OnePassword enables op:// references.
	OnePassword *cliProviderYAML `yaml:"op,omitempty"`
	// Bitwarden enables bws:// references.
	Bitwarden *bitwardenYAML `yaml:"bws,omitempty"`
	// Passwordstate enables passwordstate:// references.
	Passwordstate *passwordstateYAML `yaml:"passwordstate,omitempty"`
}

// toDomain resolves the store path against root and applies default timeouts to
// the declared providers.
func (s secretsConfigYAML) toDomain(root string) workspace.SecretsConfig {
	secretsPath := s.SecretsPath
	if secretsPath == "" {
		secretsPath = defaultSecretsFilename
	}
	secretsPath = filex.ResolvePath(root, secretsPath)

	algorithm := s.Cipher
	if algorithm == "" {
		algorithm = defaultCipher
	}

	var providers workspace.ProvidersConfig
	if s.OnePassword != nil {
		providers.OnePassword = s.OnePassword.toDomain()
	}
	if s.Bitwarden != nil {
		providers.Bitwarden = &workspace.BitwardenConfig{
			Timeout:  s.Bitwarden.Timeout.orDefault(),
			Projects: s.Bitwarden.Projects,
		}
	}
	if s.Passwordstate != nil {
		providers.Passwordstate = &workspace.PasswordstateConfig{
			Timeout: s.Passwordstate.Timeout.orDefault(),
			URL:     s.Passwordstate.URL,
			ListIDs: s.Passwordstate.ListIDs,
			Field:   string(s.Passwordstate.Field),
		}
	}

	return workspace.SecretsConfig{
		SecretsPath: secretsPath,
		Cipher:      algorithm,
		Providers:   providers,
	}
}

// cliProviderYAML configures a CLI-backed provider.
type cliProviderYAML struct {
	// Timeout bounds each CLI invocation.
	Timeout durationYAML `yaml:"timeout,omitempty"`
}

// toDomain applies the default timeout.
func (c cliProviderYAML) toDomain() *workspace.CLIProviderConfig {
	return &workspace.CLIProviderConfig{Timeout: c.Timeout.orDefault()}
}

// bitwardenYAML configures the Bitwarden Secrets Manager provider.
type bitwardenYAML struct {
	// Timeout bounds each CLI invocation.
	Timeout durationYAML `yaml:"timeout,omitempty"`
	// Projects maps an environment to the project of its short references.
	Projects projectsYAML `yaml:"project,omitempty"`
}

// projectsYAML decodes a map of environments to non-empty Bitwarden projects.
type projectsYAML map[string]string

// UnmarshalYAML parses a mapping of non-empty strings.
func (p *projectsYAML) UnmarshalYAML(node *yaml.Node) error {
	projects, err := decodeByEnvironment(
		node, "project", "development: web-app-dev",
		func(value *yaml.Node) (string, bool) {
			var name string
			err := value.Decode(&name)
			return name, err == nil && name != ""
		},
		"a non-empty project name or ID",
	)
	*p = projects
	return err
}

// passwordstateYAML configures the Passwordstate REST provider.
type passwordstateYAML struct {
	// URL is the Passwordstate base URL.
	URL string `yaml:"url,omitempty"`
	// ListIDs maps an environment to the list of its short references.
	ListIDs listIDsYAML `yaml:"listId,omitempty"`
	// Field is the field read when a reference names none.
	Field fieldYAML `yaml:"field,omitempty"`
	// Timeout bounds each HTTP request.
	Timeout durationYAML `yaml:"timeout,omitempty"`
}

// listIDsYAML decodes a map of environments to positive Passwordstate list IDs.
type listIDsYAML map[string]int

// UnmarshalYAML parses a mapping of positive integers.
func (l *listIDsYAML) UnmarshalYAML(node *yaml.Node) error {
	ids, err := decodeByEnvironment(
		node, "listId", "development: 1988",
		func(value *yaml.Node) (int, bool) {
			var id int
			err := value.Decode(&id)
			return id, err == nil && id > 0
		},
		"a positive integer",
	)
	*l = ids
	return err
}

// decodeByEnvironment decodes a mapping of environment names to values that
// parse accepts; example shows one entry of the map form for a scalar.
func decodeByEnvironment[V any](
	node *yaml.Node, key, example string,
	parse func(value *yaml.Node) (V, bool), want string,
) (map[string]V, error) {
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf(
			"line %d: %s must map each environment to a value, such as "+
				"\"%s: {%s}\"",
			node.Line, key, key, example,
		)
	}
	byEnv := make(map[string]V, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		env, value := node.Content[i], node.Content[i+1]
		parsed, ok := parse(value)
		if value.Kind != yaml.ScalarNode || !ok {
			return nil, fmt.Errorf(
				"line %d: %s for environment %q must be %s",
				value.Line, key, env.Value, want,
			)
		}
		byEnv[env.Value] = parsed
	}
	return byEnv, nil
}

// fieldYAML decodes a non-empty Passwordstate field name.
type fieldYAML string

// UnmarshalYAML parses a non-empty string.
func (f *fieldYAML) UnmarshalYAML(node *yaml.Node) error {
	var name string
	if err := node.Decode(&name); err != nil || name == "" {
		return fmt.Errorf("line %d: field must be a non-empty string", node.Line)
	}
	*f = fieldYAML(name)
	return nil
}

// durationYAML decodes a positive Go duration string such as "30s".
type durationYAML time.Duration

// UnmarshalYAML parses a positive Go duration.
func (d *durationYAML) UnmarshalYAML(node *yaml.Node) error {
	var text string
	if err := node.Decode(&text); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(text)
	if err != nil || parsed <= 0 {
		return fmt.Errorf(
			"line %d: timeout %q must be a positive duration such as \"30s\"",
			node.Line, text,
		)
	}
	*d = durationYAML(parsed)
	return nil
}

// orDefault returns the duration, or defaultProviderTimeout when unset.
func (d durationYAML) orDefault() time.Duration {
	if d <= 0 {
		return defaultProviderTimeout
	}
	return time.Duration(d)
}
