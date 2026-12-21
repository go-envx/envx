package env

import "github.com/go-envx/envx/v3/app/internal/core/env/namespace"

// resolveLeaf dereferences each item of a non-opaque leaf, preserving list
// boundaries. A nil resolver is identity.
func resolveLeaf(
	leaf namespace.Leaf, resolver ValueResolver, environment string,
) (namespace.Leaf, error) {
	if leaf.Opaque || resolver == nil {
		return leaf, nil
	}
	resolved := namespace.Leaf{Items: make([]string, len(leaf.Items)), List: leaf.List}
	for i, item := range leaf.Items {
		text, err := resolver.Resolve(item, environment)
		if err != nil {
			return namespace.Leaf{}, err
		}
		resolved.Items[i] = text
	}
	return resolved, nil
}
