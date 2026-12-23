package resolve

import "slices"

// graph holds the references between one environment's variables. Building it
// parses each declared text once and takes time linear in the references.
type graph struct {
	// uses lists the present variables that each variable's declared text
	// references, even when a host value replaces that text.
	uses map[*Declaration][]*Declaration
	// acyclic marks the variables whose references never lead into a cycle.
	acyclic map[*Declaration]bool
	// secret marks the variables that derive from a secret, directly or through
	// the variables they reference. A host value counts as secret when the
	// namespace value it replaces does.
	secret map[*Declaration]bool
}

// newGraph builds the graph of d's declared texts.
func newGraph(d *Declared) *graph {
	g := &graph{
		uses:    make(map[*Declaration][]*Declaration, len(d.sorted)),
		acyclic: make(map[*Declaration]bool, len(d.sorted)),
		secret:  make(map[*Declaration]bool),
	}
	usedBy := make(map[*Declaration][]*Declaration, len(d.sorted))
	var secrets, settled []*Declaration
	for _, declaration := range d.sorted {
		if declaration.declared {
			for _, name := range d.grammar.Variables(declaration.text) {
				if next, ok := d.byName[name]; ok && next.Present() {
					g.uses[declaration] = append(g.uses[declaration], next)
					usedBy[next] = append(usedBy[next], declaration)
				}
			}
			if len(d.grammar.Secrets(declaration.text)) > 0 {
				g.secret[declaration] = true
				secrets = append(secrets, declaration)
			}
		}
		if len(g.next(declaration)) == 0 {
			g.acyclic[declaration] = true
			settled = append(settled, declaration)
		}
	}

	for len(secrets) > 0 {
		current := secrets[0]
		secrets = secrets[1:]
		for _, user := range usedBy[current] {
			if !g.secret[user] {
				g.secret[user] = true
				secrets = append(secrets, user)
			}
		}
	}

	// A variable is acyclic once everything it references is.
	resolved := make(map[*Declaration]int, len(d.sorted))
	for len(settled) > 0 {
		current := settled[0]
		settled = settled[1:]
		for _, user := range usedBy[current] {
			resolved[user]++
			if resolved[user] == len(g.next(user)) {
				g.acyclic[user] = true
				settled = append(settled, user)
			}
		}
	}
	return g
}

// next lists the variables that evaluating d reads. A host value has no
// references, so it breaks a cycle.
func (g *graph) next(d *Declaration) []*Declaration {
	if d.host != nil {
		return nil
	}
	return g.uses[d]
}

// cycle returns the shortest reference path from d back to itself, or nil.
func (g *graph) cycle(d *Declaration) []*Declaration {
	if g.acyclic[d] {
		return nil
	}
	previous := make(map[*Declaration]*Declaration)
	queue := []*Declaration{d}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, next := range g.next(current) {
			if next == d {
				path := []*Declaration{d}
				for at := current; at != d; at = previous[at] {
					path = append(path, at)
				}
				path = append(path, d)
				slices.Reverse(path)
				return path
			}
			if _, seen := previous[next]; !seen {
				previous[next] = current
				queue = append(queue, next)
			}
		}
	}
	return nil
}
