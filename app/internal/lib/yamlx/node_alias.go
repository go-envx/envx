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
