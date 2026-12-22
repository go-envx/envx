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

	yamlx.ResolveDanglingAliases(doc)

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
