package yamlx

import "gopkg.in/yaml.v3"

// UnwrapAlias resolves a YAML alias chain to its target node, bounding hops to
// avoid infinite loops on cyclic aliases.
func UnwrapAlias(node *yaml.Node) *yaml.Node {
	for range 16 {
		if node == nil || node.Kind != yaml.AliasNode || node.Alias == nil {
			break
		}
		node = node.Alias
	}
	return node
}

// ResolveDanglingAliases replaces any YAML alias node in doc whose anchor
// target is no longer reachable from doc with an inline deep clone of its
// target, preserving the alias node's comments.
func ResolveDanglingAliases(doc *yaml.Node) {
	retained := make(map[*yaml.Node]struct{})
	collectNodes(doc, retained)
	resolveDanglingAliases(doc, retained)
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
