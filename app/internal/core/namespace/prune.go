package namespace

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
)

// defaultIndent is the block indentation used when a namespace file has none.
const defaultIndent = 2

// Prune validates a v3 namespace file against all declared environments, then
// removes mapping entries for unselected environments while preserving
// comments, blank lines, $ metadata, $default, and $internal definitions.
// Retained aliases whose anchors were removed by pruning are resolved inline
// so the output stays valid YAML.
func Prune(
	source []byte, srcPath string, declaredEnvs, selectedEnvs []string,
) ([]byte, error) {
	if _, err := Parse(source, srcPath, declaredEnvs); err != nil {
		return nil, err
	}
	doc, err := yamlx.Parse(source)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", srcPath, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return source, nil
	}
	root := unwrapAlias(doc.Content[0])
	if root.Kind != yaml.MappingNode {
		return source, nil
	}

	changed := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		valNode := unwrapAlias(root.Content[i+1])
		if valNode.Kind != yaml.MappingNode {
			continue
		}
		for j := len(valNode.Content) - 2; j >= 0; j -= 2 {
			k := unwrapAlias(valNode.Content[j]).Value
			if strings.HasPrefix(k, "$") || slices.Contains(selectedEnvs, k) {
				continue
			}
			valNode.Content = slices.Delete(valNode.Content, j, j+2)
			changed = true
		}
	}
	if !changed {
		return source, nil
	}

	retained := make(map[*yaml.Node]struct{})
	collectNodes(doc, retained)
	resolveDanglingAliases(doc, retained)

	indent := defaultIndent
	if detected, ok := yamlx.IndentLevel(doc); ok {
		indent = detected
	}
	out, err := yamlx.Marshal(doc, indent)
	if err != nil {
		return nil, fmt.Errorf("encoding %s: %w", srcPath, err)
	}
	return yamlx.PreserveBlankLines(source, out), nil
}

// collectNodes records every YAML node reachable from node's content tree
// without traversing alias targets.
func collectNodes(node *yaml.Node, seen map[*yaml.Node]struct{}) {
	if node == nil {
		return
	}
	seen[node] = struct{}{}
	for _, child := range node.Content {
		collectNodes(child, seen)
	}
}

// resolveDanglingAliases replaces any alias node whose target is no longer in
// retained with a deep clone of its target.
func resolveDanglingAliases(node *yaml.Node, retained map[*yaml.Node]struct{}) {
	if node == nil {
		return
	}
	for i, child := range node.Content {
		if child.Kind == yaml.AliasNode && child.Alias != nil {
			if _, ok := retained[child.Alias]; !ok {
				node.Content[i] = cloneResolvedNode(
					child.Alias, child, retained, nil,
				)
				continue
			}
		}
		resolveDanglingAliases(child, retained)
	}
}

// cloneResolvedNode deep-clones target with anchors stripped and any nested
// dangling aliases materialized. When alias is non-nil, its comments replace
// target's so comments from a pruned entry do not leak into a retained one.
func cloneResolvedNode(
	target, alias *yaml.Node,
	retained map[*yaml.Node]struct{},
	visiting map[*yaml.Node]bool,
) *yaml.Node {
	var unwrapped []*yaml.Node
	for target.Kind == yaml.AliasNode && target.Alias != nil {
		if _, ok := retained[target.Alias]; ok {
			break
		}
		if visiting[target] {
			break
		}
		if visiting == nil {
			visiting = make(map[*yaml.Node]bool)
		}
		visiting[target] = true
		unwrapped = append(unwrapped, target)
		target = target.Alias
	}
	if len(unwrapped) > 0 {
		defer func() {
			for _, n := range unwrapped {
				delete(visiting, n)
			}
		}()
	}

	clone := &yaml.Node{
		Kind:        target.Kind,
		Style:       target.Style,
		Tag:         target.Tag,
		Value:       target.Value,
		Alias:       target.Alias,
		HeadComment: target.HeadComment,
		LineComment: target.LineComment,
		FootComment: target.FootComment,
	}
	if alias != nil {
		clone.HeadComment = alias.HeadComment
		clone.LineComment = alias.LineComment
		clone.FootComment = alias.FootComment
	}
	if len(target.Content) == 0 {
		return clone
	}
	if visiting == nil {
		visiting = make(map[*yaml.Node]bool)
	}
	if visiting[target] {
		return clone
	}
	visiting[target] = true
	defer delete(visiting, target)

	clone.Content = make([]*yaml.Node, len(target.Content))
	for i, child := range target.Content {
		if child.Kind == yaml.AliasNode && child.Alias != nil {
			if _, ok := retained[child.Alias]; !ok {
				clone.Content[i] = cloneResolvedNode(
					child.Alias, child, retained, visiting,
				)
				continue
			}
		}
		clone.Content[i] = cloneResolvedNode(child, nil, retained, visiting)
	}
	return clone
}
