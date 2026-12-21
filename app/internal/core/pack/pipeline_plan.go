package pack

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/go-envx/envx/v3/app/internal/lib/filex"
	"github.com/go-envx/envx/v3/app/internal/lib/yamlx"
)

// maxFilenameLen is the per-component filename limit on ext4, APFS, NTFS, and
// most other filesystems; pack errors rather than produce a longer name.
const maxFilenameLen = 255

// includeFiles is one namespace's source file within a project.
type includeFiles struct {
	// rel is the include as written in the manifest.
	rel string
	// file is the absolute namespace file path (<include>.yaml).
	file string
}

// projectBundle is one selected project's contribution to the bundle.
type projectBundle struct {
	// name is the manifest project name.
	name string
	// dir is the bundle-relative project directory.
	dir string
	// includes are the project's namespaces in include order.
	includes []includeFiles
	// names maps each include's rel to its filename stem within dir.
	names map[string]string
}

// copyItem pairs a source file with its bundle-relative destination.
type copyItem struct {
	// src is the absolute source path.
	src string
	// dest is the slash-separated bundle-relative destination.
	dest string
	// data is the pruned namespace content.
	data []byte
}

// planProjects discovers each project's namespace files and assigns their names
// within the project's directory. A namespace two projects include is planned
// twice.
func planProjects(
	projects []project, dirs map[string]string,
) ([]projectBundle, error) {
	bundles := make([]projectBundle, 0, len(projects))
	for _, p := range projects {
		includes, err := discoverIncludes(p)
		if err != nil {
			return nil, err
		}
		names, err := assignProjectNames(includes)
		if err != nil {
			return nil, err
		}
		bundles = append(bundles, projectBundle{
			name:     p.name,
			dir:      dirs[p.name],
			includes: includes,
			names:    names,
		})
	}
	return bundles, nil
}

// discoverIncludes collects each distinct include's single namespace file. An
// include matching no file fails so a typo cannot ship silently.
func discoverIncludes(p project) ([]includeFiles, error) {
	seen := make(map[string]struct{}, len(p.includes))
	var includes []includeFiles
	for _, inc := range p.includes {
		if _, ok := seen[inc.rel]; ok {
			continue
		}
		seen[inc.rel] = struct{}{}

		path := strings.TrimSuffix(inc.path, ".yaml") + ".yaml"
		if !exists(path) {
			return nil, fmt.Errorf(
				"include %q in project %q matches no namespace file (%s)",
				inc.rel, p.name, path,
			)
		}
		includes = append(includes, includeFiles{rel: inc.rel, file: path})
	}
	return includes, nil
}

// planFiles reads each namespace file once, prunes unselected environment
// entries from its YAML AST while preserving comments, blank lines, and $
// metadata, and maps each file to "<dir>/<stem>.yaml".
func planFiles(
	bundles []projectBundle, selectedEnvs []string,
) ([]copyItem, error) {
	cache := make(map[string][]byte)
	var items []copyItem
	for _, bundle := range bundles {
		for _, inc := range bundle.includes {
			data, ok := cache[inc.file]
			if !ok {
				raw, err := filex.Read(inc.file)
				if err != nil {
					return nil, fmt.Errorf("reading %s: %w", inc.file, err)
				}
				pruned, err := pruneNamespace(raw, inc.file, selectedEnvs)
				if err != nil {
					return nil, err
				}
				data = pruned
				cache[inc.file] = data
			}
			dest := bundle.dir + "/" + bundle.names[inc.rel] + ".yaml"
			items = append(items, copyItem{src: inc.file, dest: dest, data: data})
		}
	}
	return items, nil
}

// pruneNamespace removes mapping entries for unselected environments from a
// v3 namespace file while preserving comments, blank lines, $ metadata,
// $default, and $internal definitions. Retained aliases whose anchors were
// removed by pruning are resolved inline so the output stays valid YAML.
func pruneNamespace(
	source []byte, srcPath string, selectedEnvs []string,
) ([]byte, error) {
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

// unwrapAlias resolves a YAML alias node to its target.
func unwrapAlias(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.AliasNode && node.Alias != nil {
		return node.Alias
	}
	return node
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

// assignProjectDirs maps each project to a unique, filesystem-safe directory
// name that avoids reserved root names, suffixing "-2", "-3", … in order.
func assignProjectDirs(
	projects []project, reserved []string,
) (map[string]string, error) {
	used := make(map[string]bool, len(projects)+len(reserved))
	for _, name := range reserved {
		used[name] = true
	}
	dirs := make(map[string]string, len(projects))
	for _, p := range projects {
		base := sanitizeDirName(p.name)
		candidate := base
		for n := 2; used[candidate]; n++ {
			candidate = fmt.Sprintf("%s-%d", base, n)
		}
		if len(candidate) > maxFilenameLen {
			return nil, fmt.Errorf(
				"cannot pack project %q: its bundle directory name exceeds the"+
					" %d-character filename limit",
				p.name, maxFilenameLen,
			)
		}
		used[candidate] = true
		dirs[p.name] = candidate
	}
	return dirs, nil
}

// assignProjectNames maps each namespace to a filename stem from its final
// segment, suffixing "-2", "-3", … in include order.
func assignProjectNames(includes []includeFiles) (map[string]string, error) {
	usedStems := make(map[string]bool, len(includes))
	names := make(map[string]string, len(includes))
	for _, inc := range includes {
		base := strings.TrimSuffix(filepath.Base(inc.rel), ".yaml")
		candidate := base
		for n := 2; ; n++ {
			filename := candidate + ".yaml"
			if len(filename) > maxFilenameLen {
				return nil, fmt.Errorf(
					"cannot pack include %q: its bundle filename exceeds the"+
						" %d-character filename limit",
					inc.rel, maxFilenameLen,
				)
			}
			if !usedStems[candidate] {
				break
			}
			candidate = fmt.Sprintf("%s-%d", base, n)
		}
		usedStems[candidate] = true
		names[inc.rel] = candidate
	}
	return names, nil
}

// sanitizeDirName keeps [A-Za-z0-9-] and collapses every other run of
// characters, including "_", "." and "/", into one "_", so a project cannot
// escape the bundle root. A name that sanitizes to empty becomes "project".
func sanitizeDirName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	prevUnderscore := false
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-':
			b.WriteRune(r)
			prevUnderscore = false
		case !prevUnderscore:
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	if b.Len() == 0 {
		return "project"
	}
	return b.String()
}
