package env

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/namespace"
	"github.com/go-envx/envx/v3/app/internal/core/value"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// evaluator diagnoses winners of one merged environment without aborting on a
// per-key failure. Under masking, only references are materialized.
type evaluator struct {
	// merged is the merged environment.
	merged *mergedEnv
	// resolver dereferences values; nil is identity.
	resolver ValueResolver
	// op is the operation context.
	op operation
	// reveal retains materialized plaintext in evaluations.
	reveal bool
	// engine composes substitutions over merged.
	engine *substituter
	// leaves memoizes per-leaf evaluations.
	leaves map[string]value.Evaluation
	// leafFindings memoizes every distinct per-item finding of a leaf.
	leafFindings map[string][]diagnostic.Finding
	// secrets memoizes secret derivation.
	secrets map[string]bool
	// static memoizes whether a variable's whole dependency graph is static.
	static map[string]bool
}

// newEvaluator builds an evaluator over one merged environment.
func newEvaluator(
	merged *mergedEnv, resolver ValueResolver, op operation, reveal bool,
) *evaluator {
	symbols := merged.symbols(resolver, op)
	if reveal {
		symbols.validate = merged.validator(op)
	}
	engine := newSubstituter(op, symbols)
	engine.masked = !reveal
	return &evaluator{
		merged:       merged,
		resolver:     resolver,
		op:           op,
		reveal:       reveal,
		engine:       engine,
		leaves:       make(map[string]value.Evaluation),
		leafFindings: make(map[string][]diagnostic.Finding),
		secrets:      make(map[string]bool),
		static:       make(map[string]bool),
	}
}

// entries evaluates canonical keys in order.
func (e *evaluator) entries(keys []string) []ExplainEntry {
	out := make([]ExplainEntry, 0, len(keys))
	for _, key := range keys {
		out = append(out, e.entry(key))
	}
	return out
}

// entry evaluates one canonical key and produces its affixed ExplainEntry.
func (e *evaluator) entry(key string) ExplainEntry {
	outKey := affixKey(key, e.op.settings.prefix, e.op.settings.suffix)
	spec := e.merged.specs[key]

	var eval value.Evaluation
	var findings []diagnostic.Finding

	if !e.merged.present[key] {
		eval = value.Evaluation{Kind: value.Config}
		if spec.Schema.Required {
			f := e.finding(
				diagnostic.MissingRequiredVariable,
				"required variable is unset or blank",
			)
			eval.Diagnostic = f
			findings = append(findings, f)
		}
	} else {
		leaf := e.merged.values[key]
		eval, findings = e.evaluate(key, leaf, &spec.Schema)
	}

	if msg := e.merged.conflicts[key]; msg != "" && e.op.conflictLevel != severity.None {
		cf := diagnostic.Finding{
			Code:    diagnostic.NamespaceKeyConflict,
			Level:   e.op.conflictLevel,
			Message: msg,
		}
		if cf.Outranks(eval.Diagnostic) {
			eval.Diagnostic = cf
		}
		if !slices.Contains(findings, cf) {
			findings = append(findings, cf)
		}
	}

	findings = slices.Clone(findings)
	for i := range findings {
		findings[i] = e.locate(findings[i], outKey)
	}
	if !eval.Diagnostic.IsZero() {
		eval.Diagnostic = e.locate(eval.Diagnostic, outKey)
	}

	var items []string
	raw := ""
	if e.merged.present[key] {
		leaf := e.merged.values[key]
		if !leaf.Opaque {
			items = slices.Clone(leaf.Items)
			raw = leaf.Literal(e.op.settings.delimiter)
		} else if replaced, ok := e.merged.overridden[key]; ok {
			items = slices.Clone(replaced.Items)
		}
	}

	origin := e.merged.origins[key]
	origin.Shadowed = slices.Clone(origin.Shadowed)
	return ExplainEntry{
		Key:        outKey,
		Raw:        raw,
		Items:      items,
		Evaluation: eval,
		Findings:   findings,
		Origin:     origin,
		Secret:     e.secret(key),
		Internal:   spec.Schema.Internal,
		Absent:     !e.merged.present[key],
	}
}

// locate stamps a finding with the operation's project, environment, and affixed key.
func (e *evaluator) locate(found diagnostic.Finding, outKey string) diagnostic.Finding {
	found.Project = e.op.project
	found.Environment = e.op.environment
	found.Key = outKey
	return found
}

// evaluate classifies one present winner, validates its schema, and returns its
// distinct findings.
func (e *evaluator) evaluate(
	key string, leaf namespace.Leaf, schema *namespace.Schema,
) (value.Evaluation, []diagnostic.Finding) {
	if leaf.Opaque {
		eval := value.Evaluation{Kind: value.Config}
		var findings []diagnostic.Finding
		if e.reveal {
			eval.Value = leaf.Items[0]
			eval.Resolved = true
			code, msg := schema.ValidateItems(leaf.Items, false, leaf.Items[0])
			if code != "" {
				f := e.finding(code, msg)
				eval.Diagnostic = f
				eval.Resolved = false
				findings = append(findings, f)
			}
		}
		return eval, findings
	}

	literal := leaf.Literal(e.op.settings.delimiter)
	refs := len(e.op.grammar.References(literal)) > 0
	if refs || e.op.grammar.HasEscape(literal) {
		return e.substitution(key, refs, schema)
	}

	eval := e.leaf(key)
	findings := slices.Clone(e.leafFindings[key])

	// Schema validation:
	// - When revealed: validate the resolved items if the leaf resolved.
	// - When masked (offline static pass): validate only static plaintext items
	//   (skipping secret/external references).
	if e.reveal {
		if eval.Resolved && eval.Diagnostic.IsZero() {
			items := e.resolvedItems(key, leaf)
			code, msg := schema.ValidateItems(items, leaf.List, eval.Value)
			if code != "" {
				f := e.finding(code, msg)
				if f.Outranks(eval.Diagnostic) {
					eval.Diagnostic = f
				}
				eval.Resolved = false
				if !slices.Contains(findings, f) {
					findings = append(findings, f)
				}
			}
		}
	} else {
		e.validateStaticLeaf(leaf, schema, &eval, &findings)
	}
	return eval, findings
}

// resolvedItems returns the resolved per-item values for a non-opaque leaf
// under reveal mode.
func (e *evaluator) resolvedItems(key string, leaf namespace.Leaf) []string {
	if !leaf.List {
		return []string{e.leaf(key).Value}
	}
	items := make([]string, len(leaf.Items))
	for i, item := range leaf.Items {
		if e.resolver != nil {
			out := e.resolver.Evaluate(item, e.op.environment)
			items[i] = out.Value
		} else {
			items[i] = item
		}
	}
	return items
}

// validateStaticLeaf checks static plaintext literals in offline/masked mode,
// skipping secret and external provider references. As at runtime, a blank
// required value reports only the missing variable, not its item violations.
func (e *evaluator) validateStaticLeaf(
	leaf namespace.Leaf,
	schema *namespace.Schema,
	eval *value.Evaluation,
	findings *[]diagnostic.Finding,
) {
	allStatic := true
	values := make([]string, len(leaf.Items))
	static := make([]bool, len(leaf.Items))
	for i, item := range leaf.Items {
		values[i], static[i] = e.staticItemValue(item)
		allStatic = allStatic && static[i]
	}
	joined := strings.Join(values, e.op.settings.delimiter)
	if allStatic && schema.Required && strings.TrimSpace(joined) == "" {
		mergeFindings(&eval.Diagnostic, findings, []diagnostic.Finding{
			e.finding(
				diagnostic.MissingRequiredVariable,
				"required variable is unset or blank",
			),
		})
		return
	}
	for i, val := range values {
		if !static[i] {
			continue
		}
		msg := schema.ValidateItem(val, true)
		if msg == "" {
			continue
		}
		if leaf.List {
			msg = fmt.Sprintf("list item %d %s", i+1, msg)
		}
		mergeFindings(&eval.Diagnostic, findings, []diagnostic.Finding{
			e.finding(diagnostic.InvalidVariableValue, msg),
		})
	}
}

// staticItemValue returns item's resolved plaintext and true when item is a
// static plaintext literal (not a secret or external provider reference).
func (e *evaluator) staticItemValue(item string) (string, bool) {
	if e.resolver == nil {
		return item, true
	}
	out := e.resolver.Evaluate(item, e.op.environment)
	if out.Kind == value.Config && out.Resolved && out.Diagnostic.IsZero() {
		return out.Value, true
	}
	return "", false
}

// isStaticItem reports whether item is a static plaintext literal (not a secret
// or external provider reference).
func (e *evaluator) isStaticItem(item string) bool {
	_, ok := e.staticItemValue(item)
	return ok
}

// isStaticItemGraph reports whether item and every variable it transitively
// references are static plaintext literals (no secrets, external providers, or
// host opaque values).
func (e *evaluator) isStaticItemGraph(
	item string, visiting map[string]bool,
) bool {
	if !e.isStaticItem(item) {
		return false
	}
	for _, ref := range e.op.grammar.References(item) {
		if !e.merged.present[ref] {
			// References a host-only variable, which is unrevealed offline.
			return false
		}
		if !e.isStaticGraph(ref, visiting) {
			return false
		}
	}
	return true
}

// isStaticGraph reports whether key and every variable it transitively
// references are static plaintext literals (no secrets, external providers, or
// host opaque values). Results are memoized: a key that reaches a cycle is
// non-static from every starting key, so a traversal cut short by visiting
// still yields a final answer.
func (e *evaluator) isStaticGraph(key string, visiting map[string]bool) bool {
	if static, ok := e.static[key]; ok {
		return static
	}
	if visiting[key] {
		return false
	}
	leaf, ok := e.merged.values[key]
	if !ok || leaf.Opaque {
		return false
	}
	visiting[key] = true
	defer delete(visiting, key)

	static := !slices.ContainsFunc(leaf.Items, func(item string) bool {
		return !e.isStaticItemGraph(item, visiting)
	})
	e.static[key] = static
	return static
}

// validateStaticComposed checks statically-resolvable items of a substituted
// leaf in offline/masked mode, skipping items that depend on secrets, external
// providers, or host values.
func (e *evaluator) validateStaticComposed(
	key string,
	composed composedLeaf,
	schema *namespace.Schema,
	eval *value.Evaluation,
	findings *[]diagnostic.Finding,
) {
	leaf := e.merged.values[key]
	staticItem := make([]bool, len(leaf.Items))
	allStatic := true
	for i, rawItem := range leaf.Items {
		staticItem[i] = e.isStaticItemGraph(rawItem, map[string]bool{key: true})
		if !staticItem[i] {
			allStatic = false
		}
	}
	if allStatic && schema.Required && strings.TrimSpace(composed.rendered) == "" {
		f := e.finding(
			diagnostic.MissingRequiredVariable,
			"required variable is unset or blank",
		)
		if f.Outranks(eval.Diagnostic) {
			eval.Diagnostic = f
		}
		if !slices.Contains(*findings, f) {
			*findings = append(*findings, f)
		}
		return
	}
	delim := e.op.settings.delimiter
	for i, item := range composed.items {
		if !staticItem[i] {
			continue
		}
		if composed.list && delim != "" && strings.Contains(item, delim) {
			f := e.finding(
				diagnostic.InvalidVariableValue,
				fmt.Sprintf("list item %d contains the delimiter %q", i+1, delim),
			)
			if f.Outranks(eval.Diagnostic) {
				eval.Diagnostic = f
			}
			if !slices.Contains(*findings, f) {
				*findings = append(*findings, f)
			}
		}
		if msg := schema.ValidateItem(item, true); msg != "" {
			if composed.list {
				msg = fmt.Sprintf("list item %d %s", i+1, msg)
			}
			f := e.finding(diagnostic.InvalidVariableValue, msg)
			if f.Outranks(eval.Diagnostic) {
				eval.Diagnostic = f
			}
			if !slices.Contains(*findings, f) {
				*findings = append(*findings, f)
			}
		}
	}
}

// validateStaticItemsOnError checks independently resolvable static items of a
// substituted leaf when whole-leaf substitution fails in offline/masked mode.
func (e *evaluator) validateStaticItemsOnError(
	key string,
	schema *namespace.Schema,
	eval *value.Evaluation,
	findings *[]diagnostic.Finding,
) {
	leaf := e.merged.values[key]
	if !leaf.List {
		return
	}
	delim := e.op.settings.delimiter
	for i, rawItem := range leaf.Items {
		if !e.isStaticItemGraph(rawItem, map[string]bool{key: true}) {
			continue
		}
		staticVal, _ := e.staticItemValue(rawItem)
		resolved, err := e.engine.resolveItem(key, staticVal)
		if err != nil {
			continue
		}
		if delim != "" && strings.Contains(resolved, delim) {
			f := e.finding(
				diagnostic.InvalidVariableValue,
				fmt.Sprintf("list item %d contains the delimiter %q", i+1, delim),
			)
			if f.Outranks(eval.Diagnostic) {
				eval.Diagnostic = f
			}
			if !slices.Contains(*findings, f) {
				*findings = append(*findings, f)
			}
		}
		if msg := schema.ValidateItem(resolved, true); msg != "" {
			f := e.finding(
				diagnostic.InvalidVariableValue,
				fmt.Sprintf("list item %d %s", i+1, msg),
			)
			if f.Outranks(eval.Diagnostic) {
				eval.Diagnostic = f
			}
			if !slices.Contains(*findings, f) {
				*findings = append(*findings, f)
			}
		}
	}
}

// itemResolverFindings collects deduplicated resolver diagnostics across every
// item of key's leaf.
func (e *evaluator) itemResolverFindings(key string) []diagnostic.Finding {
	if e.resolver == nil {
		return nil
	}
	leaf := e.merged.values[key]
	var findings []diagnostic.Finding
	for _, item := range leaf.Items {
		out := e.resolver.Evaluate(item, e.op.environment)
		if !out.Diagnostic.IsZero() && !slices.Contains(findings, out.Diagnostic) {
			findings = append(findings, out.Diagnostic)
		}
	}
	return findings
}

// mergeFindings appends unseen findings to dst and updates worst when any
// finding outranks it.
func mergeFindings(
	worst *diagnostic.Finding, dst *[]diagnostic.Finding, src []diagnostic.Finding,
) {
	for _, f := range src {
		if f.Outranks(*worst) {
			*worst = f
		}
		if !slices.Contains(*dst, f) {
			*dst = append(*dst, f)
		}
	}
}

// substitution evaluates a value through the engine and validates the composed
// value when revealed (or each statically plaintext item offline).
func (e *evaluator) substitution(
	key string, variable bool, schema *namespace.Schema,
) (value.Evaluation, []diagnostic.Finding) {
	eval := value.Evaluation{Kind: value.Config}
	if variable {
		eval.Kind = value.Variable
	}
	resolverFindings := e.itemResolverFindings(key)
	composed, err := e.engine.resolveLeaf(key)
	if err != nil {
		var findings []diagnostic.Finding
		mergeFindings(&eval.Diagnostic, &findings, resolverFindings)

		if ve, ok := errors.AsType[*validationError](err); ok {
			msg := ve.msg
			if ve.key != key {
				msg = fmt.Sprintf("depends on invalid variable %s: %s", ve.outKey, ve.msg)
			}
			f := e.finding(ve.code, msg)
			mergeFindings(&eval.Diagnostic, &findings, []diagnostic.Finding{f})
			return eval, findings
		}
		if de, ok := errors.AsType[*namespace.DelimiterError](err); ok {
			msg := de.Error()
			if de.Path == e.merged.origins[key].Winner.Key {
				msg = fmt.Sprintf("list item %d contains the delimiter %q", de.Index, de.Delimiter)
			}
			f := e.finding(diagnostic.InvalidVariableValue, msg)
			mergeFindings(&eval.Diagnostic, &findings, []diagnostic.Finding{f})
			if !e.reveal {
				e.validateStaticItemsOnError(key, schema, &eval, &findings)
			}
			return eval, findings
		}
		_, isMissingRef := errors.AsType[*MissingReferenceError](err)
		if errors.Is(err, ErrCircularReference) || isMissingRef ||
			len(resolverFindings) == 0 {
			code := substitutionCode(err)
			message := "references an undefined variable"
			if code == diagnostic.CircularVariableReference {
				message = "reference cycle detected"
			}
			f := e.finding(code, message)
			mergeFindings(&eval.Diagnostic, &findings, []diagnostic.Finding{f})
		}
		if !e.reveal {
			e.validateStaticItemsOnError(key, schema, &eval, &findings)
		}
		return eval, findings
	}

	var findings []diagnostic.Finding
	mergeFindings(&eval.Diagnostic, &findings, resolverFindings)

	if e.reveal {
		if eval.Diagnostic.Level != severity.Error {
			eval.Value = composed.rendered
			eval.Resolved = true
		}
		return eval, findings
	}

	e.validateStaticComposed(key, composed, schema, &eval, &findings)
	return eval, findings
}

// leaf evaluates each item of a leaf through the resolver, keeping the worst
// finding and joining item values. It is resolved only when every item is.
func (e *evaluator) leaf(key string) value.Evaluation {
	if eval, ok := e.leaves[key]; ok {
		return eval
	}
	leaf := e.merged.values[key]
	eval := value.Evaluation{Kind: value.Config, Resolved: true}
	var findings []diagnostic.Finding
	items := make([]string, len(leaf.Items))
	delim := e.op.settings.delimiter
	delimiterViolation := false
	for i, item := range leaf.Items {
		out := value.Evaluation{Kind: value.Config, Value: item, Resolved: true}
		if e.resolver != nil {
			out = e.resolver.Evaluate(item, e.op.environment)
		}
		if out.Kind == value.Secret {
			eval.Kind = value.Secret
		}
		if out.Diagnostic.Outranks(eval.Diagnostic) {
			eval.Diagnostic = out.Diagnostic
		}
		if !out.Diagnostic.IsZero() && !slices.Contains(findings, out.Diagnostic) {
			findings = append(findings, out.Diagnostic)
		}
		if leaf.List && out.Resolved && out.Diagnostic.IsZero() &&
			delim != "" && strings.Contains(out.Value, delim) {
			delimiterViolation = true
			f := e.finding(
				diagnostic.InvalidVariableValue,
				fmt.Sprintf("list item %d contains the delimiter %q", i+1, delim),
			)
			if f.Outranks(eval.Diagnostic) {
				eval.Diagnostic = f
			}
			if !slices.Contains(findings, f) {
				findings = append(findings, f)
			}
		}
		items[i] = out.Value
		eval.Resolved = eval.Resolved && out.Resolved
	}
	eval.Value = strings.Join(items, delim)
	if delimiterViolation {
		eval.Value, eval.Resolved = "", false
	}
	e.leaves[key] = eval
	e.leafFindings[key] = findings
	return eval
}

// secret reports whether key derives from a secret, directly or through the
// namespace variables it references. A host value that overrides a
// secret-derived namespace value is treated as secret.
func (e *evaluator) secret(key string) bool {
	derived, _ := e.derives(key, make(map[string]bool))
	return derived
}

// derives reports whether key derives from a secret and whether a negative
// answer is complete. A traversal cut short by a cycle is not cached as false,
// since another starting key may reach a secret through the cut path.
func (e *evaluator) derives(
	key string, visiting map[string]bool,
) (derived, complete bool) {
	if derived, ok := e.secrets[key]; ok {
		return derived, true
	}
	leaf, ok := e.merged.values[key]
	if !ok {
		return false, true
	}
	if visiting[key] {
		return false, false
	}
	if leaf.Opaque {
		if leaf, ok = e.merged.overridden[key]; !ok {
			return false, true
		}
		derived = e.hasSecretItem(leaf)
	} else {
		derived = e.leaf(key).Kind == value.Secret
	}
	complete = true
	visiting[key] = true
	literal := leaf.Literal(e.op.settings.delimiter)
	for _, name := range e.op.grammar.References(literal) {
		if derived {
			break
		}
		if !e.merged.present[name] {
			continue
		}
		var done bool
		derived, done = e.derives(name, visiting)
		complete = complete && done
	}
	delete(visiting, key)
	if derived || complete {
		e.secrets[key] = derived
		return derived, true
	}
	return false, false
}

// hasSecretItem reports whether any item of leaf is a secret reference.
func (e *evaluator) hasSecretItem(leaf namespace.Leaf) bool {
	if e.resolver == nil {
		return false
	}
	for _, item := range leaf.Items {
		if e.resolver.Evaluate(item, e.op.environment).Kind == value.Secret {
			return true
		}
	}
	return false
}

// finding builds a finding at the code's built-in severity.
func (e *evaluator) finding(code diagnostic.Code, message string) diagnostic.Finding {
	def, _ := diagnostic.Lookup(code)
	return diagnostic.Finding{Code: code, Level: def.Level, Message: message}
}
