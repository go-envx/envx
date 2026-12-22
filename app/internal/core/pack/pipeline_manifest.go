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
	root := yamlx.UnwrapAlias(doc.Content[0])
	if root == nil || root.Kind != yaml.MappingNode {
		return nil, errors.New("manifest root is not a mapping")
	}

	if err := rewriteIncludes(root, bundles); err != nil {
		return nil, err
	}
	trimEnvironments(root, environments)
	trimDefaultEnvironments(root, environments)
	// The bundled store sits beside the manifest at the default path.
	yamlx.DeleteMappingEntry(root, "localEnvPath")
	yamlx.DeleteMappingEntry(root, "localKeysPath")
	if entry, found := yamlx.FindMappingEntry(root, "secrets"); found {
		if block := yamlx.UnwrapAlias(entry.ValueNode); block != nil &&
			block.Kind == yaml.MappingNode {
			yamlx.DeleteMappingEntry(block, "path")
			trimProviderEnvironments(block, environments)
			if len(block.Content) == 0 {
				yamlx.DeleteMappingEntry(root, "secrets")
			}
		}
	}
	yamlx.ResolveDanglingAliases(&doc)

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
	if !found {
		return
	}
	seq := yamlx.UnwrapAlias(entry.ValueNode)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return
	}
	kept := seq.Content[:0]
	for _, item := range seq.Content {
		resolved := yamlx.UnwrapAlias(item)
		if resolved != nil && slices.Contains(selected, resolved.Value) {
			kept = append(kept, item)
		}
	}
	seq.Content = kept
}

// trimDefaultEnvironments removes workspace- and project-level settings.env
// entries that reference an unselected environment, dropping empty settings
// blocks so packed bundles fall back to a retained environment.
func trimDefaultEnvironments(root *yaml.Node, selected []string) {
	trimSettingsEnv(root, selected)
	projectsEntry, found := yamlx.FindMappingEntry(root, "projects")
	if !found {
		return
	}
	projects := yamlx.UnwrapAlias(projectsEntry.ValueNode)
	if projects == nil || projects.Kind != yaml.MappingNode {
		return
	}
	for i := 1; i < len(projects.Content); i += 2 {
		proj := yamlx.UnwrapAlias(projects.Content[i])
		if proj != nil && proj.Kind == yaml.MappingNode {
			trimSettingsEnv(proj, selected)
		}
	}
}

// trimSettingsEnv removes settings.env from parent when it points to an
// unselected environment, dropping the settings mapping if it becomes empty.
func trimSettingsEnv(parent *yaml.Node, selected []string) {
	settingsEntry, found := yamlx.FindMappingEntry(parent, "settings")
	if !found {
		return
	}
	settingsBlock := yamlx.UnwrapAlias(settingsEntry.ValueNode)
	if settingsBlock == nil || settingsBlock.Kind != yaml.MappingNode {
		return
	}
	envEntry, found := yamlx.FindMappingEntry(settingsBlock, "env")
	if !found {
		return
	}
	envNode := yamlx.UnwrapAlias(envEntry.ValueNode)
	if envNode == nil || envNode.Kind != yaml.ScalarNode {
		return
	}
	if slices.Contains(selected, envNode.Value) {
		return
	}
	yamlx.DeleteMappingEntry(settingsBlock, "env")
	if len(settingsBlock.Content) == 0 {
		yamlx.DeleteMappingEntry(parent, "settings")
	}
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
// deletes projects the bundle does not carry. Each selected project receives an
// independent includes sequence so aliased or shared include lists and entries
// are rewritten per project without mutating shared anchors.
func rewriteIncludes(root *yaml.Node, bundles []projectBundle) error {
	projectsEntry, found := yamlx.FindMappingEntry(root, "projects")
	if !found {
		return errors.New("manifest has no projects mapping")
	}
	projects := yamlx.UnwrapAlias(projectsEntry.ValueNode)
	if projects == nil || projects.Kind != yaml.MappingNode {
		return errors.New("manifest has no projects mapping")
	}

	byName := make(map[string]projectBundle, len(bundles))
	for _, bundle := range bundles {
		byName[bundle.name] = bundle
	}

	// Walk back to front so deleting an entry never shifts one still to visit.
	for i := len(projects.Content) - 2; i >= 0; i -= 2 {
		keyNode := yamlx.UnwrapAlias(projects.Content[i])
		if keyNode == nil || keyNode.Kind != yaml.ScalarNode {
			continue
		}
		name := keyNode.Value
		bundle, ok := byName[name]
		if !ok {
			yamlx.DeleteMappingEntry(projects, name)
			continue
		}
		projNode := projects.Content[i+1]
		proj := yamlx.UnwrapAlias(projNode)
		if proj == nil || proj.Kind != yaml.MappingNode {
			continue
		}
		if projNode.Kind == yaml.AliasNode {
			proj = cloneMappingShallow(proj, projNode)
			projects.Content[i+1] = proj
		}
		includesEntry, found := yamlx.FindMappingEntry(proj, "includes")
		if !found {
			continue
		}
		seq := yamlx.UnwrapAlias(includesEntry.ValueNode)
		if seq == nil || seq.Kind != yaml.SequenceNode {
			continue
		}
		proj.Content[includesEntry.Index+1] = rewriteIncludeSequence(
			seq, includesEntry.ValueNode, bundle,
		)
	}
	return nil
}

// cloneMappingShallow returns a shallow copy of mapping with its anchor
// cleared and comments taken from alias.
func cloneMappingShallow(mapping, alias *yaml.Node) *yaml.Node {
	return &yaml.Node{
		Kind:        mapping.Kind,
		Style:       mapping.Style,
		Tag:         mapping.Tag,
		HeadComment: alias.HeadComment,
		LineComment: alias.LineComment,
		FootComment: alias.FootComment,
		Content:     slices.Clone(mapping.Content),
	}
}

// rewriteIncludeSequence builds a fresh includes sequence for bundle with each
// scalar or aliased include entry rewritten to "<dir>/<stem>".
func rewriteIncludeSequence(
	seq, original *yaml.Node, bundle projectBundle,
) *yaml.Node {
	rewritten := &yaml.Node{
		Kind:        yaml.SequenceNode,
		Style:       seq.Style,
		Tag:         "!!seq",
		HeadComment: original.HeadComment,
		LineComment: original.LineComment,
		FootComment: original.FootComment,
		Content:     make([]*yaml.Node, len(seq.Content)),
	}
	for i, entry := range seq.Content {
		resolved := yamlx.UnwrapAlias(entry)
		if resolved == nil || resolved.Kind != yaml.ScalarNode {
			rewritten.Content[i] = entry
			continue
		}
		val := resolved.Value
		if stem, ok := bundle.names[val]; ok {
			val = bundle.dir + "/" + stem
		}
		item := &yaml.Node{
			HeadComment: entry.HeadComment,
			LineComment: entry.LineComment,
			FootComment: entry.FootComment,
		}
		yamlx.SetScalarNode(item, val)
		rewritten.Content[i] = item
	}
	return rewritten
}
