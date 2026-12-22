package filestore

import (
	"bytes"
	"fmt"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/go-envx/envx/v3/app/internal/core/workspace"
)

// Encode writes ws as a minimal manifest that loads back to the same
// workspace. Values equal to their defaults are omitted. The secrets store and
// machine-local file paths are always omitted, so in the encoded manifest they
// refer to the default files beside it.
func Encode(ws *workspace.Workspace) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(defaultManifestIndent)
	if err := encoder.Encode(newManifestYAML(ws)); err != nil {
		return nil, fmt.Errorf("encoding manifest: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("encoding manifest: %w", err)
	}
	return buffer.Bytes(), nil
}

// newManifestYAML converts ws to its YAML schema representation.
func newManifestYAML(ws *workspace.Workspace) manifestYAML {
	projects := make(map[string]projectYAML, len(ws.Projects))
	for name, p := range ws.Projects {
		projects[name] = projectYAML{
			Includes: p.Includes,
			Settings: newSettingsYAML(p.Settings),
		}
	}
	return manifestYAML{
		Settings:           newSettingsYAML(ws.Settings),
		Environments:       ws.Environments,
		Projects:           projects,
		Secrets:            newSecretsConfigYAML(ws.Secrets),
		ValidateSeverities: ws.ValidateSeverities,
	}
}

// newSettingsYAML converts settings to their YAML schema representation.
func newSettingsYAML(s workspace.Settings) settingsYAML {
	return settingsYAML{
		Delimiter:        (*textYAML)(s.Delimiter),
		Env:              s.Env,
		Overload:         s.Overload,
		Prefix:           s.Prefix,
		ReferencePattern: (*textYAML)(s.ReferencePattern),
		Suffix:           s.Suffix,
	}
}

// newSecretsConfigYAML converts s to its YAML schema representation without the
// store path. A declared provider stays declared even with no settings, since
// its presence enables its references.
func newSecretsConfigYAML(s workspace.SecretsConfig) secretsConfigYAML {
	var out secretsConfigYAML
	if s.Cipher != defaultCipher {
		out.Cipher = s.Cipher
	}
	if p := s.Providers.OnePassword; p != nil {
		out.OnePassword = &cliProviderYAML{Timeout: newDurationYAML(p.Timeout)}
	}
	if p := s.Providers.Bitwarden; p != nil {
		out.Bitwarden = &bitwardenYAML{
			Timeout:  newDurationYAML(p.Timeout),
			Projects: p.Projects,
		}
	}
	if p := s.Providers.Passwordstate; p != nil {
		out.Passwordstate = &passwordstateYAML{
			URL:     p.URL,
			ListIDs: p.ListIDs,
			Field:   fieldYAML(p.Field),
			Timeout: newDurationYAML(p.Timeout),
		}
	}
	return out
}

// newDurationYAML converts d, mapping the default timeout to unset.
func newDurationYAML(d time.Duration) durationYAML {
	if d == defaultProviderTimeout {
		return 0
	}
	return durationYAML(d)
}

// MarshalYAML writes the duration in the form UnmarshalYAML reads.
func (d durationYAML) MarshalYAML() (any, error) {
	return time.Duration(d).String(), nil
}

// MarshalYAML writes the text double-quoted, the one style that preserves every
// line break and surrounding space.
func (t textYAML) MarshalYAML() (any, error) {
	return &yaml.Node{
		Kind: yaml.ScalarNode, Tag: "!!str", Value: string(t), Style: yaml.DoubleQuotedStyle,
	}, nil
}
