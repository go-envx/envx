package pack

import (
	"errors"
	"fmt"
	"slices"

	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
	"gopkg.in/yaml.v3"
)

// defaultIndent is the block indentation for a manifest with none of its own.
const defaultIndent = 2

// rewriteManifest points each selected project's includes at its bundle
// directory, removes unselected projects and environments, and drops an explicit
// secrets path, localEnvPath, and localKeysPath, preserving comments, key order,
// and formatting.
func rewriteManifest(
	source []byte, bundles []projectBundle, environments []string,
) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(source, &doc); err != nil {
		return nil, fmt.Errorf("parsing manifest: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, errors.New("manifest is empty")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("manifest root is not a mapping")
	}

	if err := rewriteIncludes(root, bundles); err != nil {
		return nil, err
	}
	trimEnvironments(root, environments)
	// The bundled store sits beside the manifest at the default path.
	yamlx.DeleteMappingEntry(root, "localEnvPath")
	yamlx.DeleteMappingEntry(root, "localKeysPath")
	if entry, found := yamlx.FindMappingEntry(root, "secrets"); found &&
		entry.ValueNode != nil && entry.ValueNode.Kind == yaml.MappingNode {
		block := entry.ValueNode
		yamlx.DeleteMappingEntry(block, "path")
		trimProviderEnvironments(block, environments)
		if len(block.Content) == 0 {
			yamlx.DeleteMappingEntry(root, "secrets")
		}
	}

	indent := defaultIndent
	if detected, ok := yamlx.IndentLevel(&doc); ok {
		indent = detected
	}
	out, err := yamlx.Marshal(&doc, indent)
	if err != nil {
		return nil, fmt.Errorf("encoding manifest: %w", err)
	}
	return yamlx.PreserveBlankLines(source, out), nil
}

// trimEnvironments keeps only the selected environments in the declared list, so
// the bundle never declares an unselected environment and the first-declared
// default resolves to a packed one.
func trimEnvironments(root *yaml.Node, selected []string) {
	entry, found := yamlx.FindMappingEntry(root, "environments")
	if !found || entry.ValueNode == nil || entry.ValueNode.Kind != yaml.SequenceNode {
		return
	}
	seq := entry.ValueNode
	kept := seq.Content[:0]
	for _, item := range seq.Content {
		if slices.Contains(selected, item.Value) {
			kept = append(kept, item)
		}
	}
	seq.Content = kept
}

// trimProviderEnvironments removes unselected environment keys from
// environment-indexed secret provider settings (bws.project and
// passwordstate.listId), dropping any mapping left empty.
func trimProviderEnvironments(secretsBlock *yaml.Node, selected []string) {
	for _, target := range []struct {
		provider string
		field    string
	}{
		{provider: "bws", field: "project"},
		{provider: "passwordstate", field: "listId"},
	} {
		providerEntry, found := yamlx.FindMappingEntry(secretsBlock, target.provider)
		if !found || providerEntry.ValueNode == nil ||
			providerEntry.ValueNode.Kind != yaml.MappingNode {
			continue
		}
		providerBlock := providerEntry.ValueNode
		fieldEntry, found := yamlx.FindMappingEntry(providerBlock, target.field)
		if !found || fieldEntry.ValueNode == nil ||
			fieldEntry.ValueNode.Kind != yaml.MappingNode {
			continue
		}
		mapping := fieldEntry.ValueNode
		for i := len(mapping.Content) - 2; i >= 0; i -= 2 {
			if !slices.Contains(selected, mapping.Content[i].Value) {
				mapping.Content = slices.Delete(mapping.Content, i, i+2)
			}
		}
		if len(mapping.Content) == 0 {
			yamlx.DeleteMappingEntry(providerBlock, target.field)
		}
		if len(providerBlock.Content) == 0 {
			yamlx.DeleteMappingEntry(secretsBlock, target.provider)
		}
	}
}

// rewriteIncludes replaces selected projects' includes with "<dir>/<stem>" and
// deletes projects the bundle does not carry.
func rewriteIncludes(root *yaml.Node, bundles []projectBundle) error {
	projectsEntry, found := yamlx.FindMappingEntry(root, "projects")
	if !found || projectsEntry.ValueNode == nil ||
		projectsEntry.ValueNode.Kind != yaml.MappingNode {
		return errors.New("manifest has no projects mapping")
	}
	projects := projectsEntry.ValueNode

	byName := make(map[string]projectBundle, len(bundles))
	for _, bundle := range bundles {
		byName[bundle.name] = bundle
	}

	// Walk back to front so deleting an entry never shifts one still to visit.
	for i := len(projects.Content) - 2; i >= 0; i -= 2 {
		name := projects.Content[i].Value
		bundle, ok := byName[name]
		if !ok {
			yamlx.DeleteMappingEntry(projects, name)
			continue
		}
		includesEntry, found := yamlx.FindMappingEntry(projects.Content[i+1], "includes")
		if !found || includesEntry.ValueNode == nil ||
			includesEntry.ValueNode.Kind != yaml.SequenceNode {
			continue
		}
		for _, entry := range includesEntry.ValueNode.Content {
			if stem, ok := bundle.names[entry.Value]; ok {
				yamlx.SetScalarNode(entry, bundle.dir+"/"+stem)
			}
		}
	}
	return nil
}
