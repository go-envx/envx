package resolve

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/core/resolve/syntax"
	"github.com/go-envx/envx/v3/app/internal/core/value"
	"github.com/go-envx/envx/v3/app/internal/lib/severity"
)

// Resolved evaluates one environment's variables on demand, each at most once.
type Resolved struct {
	*Declared
	// resolver dereferences secret references; nil resolves none.
	resolver ValueResolver
	// reveal decrypts secrets and exposes host values.
	reveal bool
	// secrets memoizes the resolver's evaluation of secret references.
	secrets map[string]value.Evaluation
	// outcomes memoizes evaluated variables by name.
	outcomes map[string]*outcome
}

// outcome is the evaluation of one variable.
type outcome struct {
	// kind classifies the declared text.
	kind value.Kind
	// text is the final value when known.
	text string
	// known reports whether text is the final value. Masked, it is false for
	// anything that depends on a secret or a host value.
	known bool
	// findings lists the variable's distinct findings.
	findings []diagnostic.Finding
	// err explains why the variable has no usable value.
	err *VariableError
	// structural reports that err is a broken reference, which fails dependents
	// even when masked.
	structural bool
}

// Resolve prepares to evaluate the environment, revealing plaintext only when
// reveal is set. Nothing is decrypted until a variable is read.
func (d *Declared) Resolve(reveal bool) (*Resolved, error) {
	r := &Resolved{
		Declared: d,
		reveal:   reveal,
		secrets:  make(map[string]value.Evaluation),
		outcomes: make(map[string]*outcome, len(d.byName)),
	}
	if open := d.definitions.pipeline.deps.NewValueResolver; open != nil {
		resolver, err := open(ResolverParams{Reveal: reveal})
		if err != nil {
			return nil, err
		}
		r.resolver = resolver
	}
	return r, nil
}

// Value returns a variable's value. Revealed, it is the final value, and an
// error is a *VariableError. Masked, it is the declared text with secret
// references in canonical form and everything else as written.
func (r *Resolved) Value(d *Declaration) (string, error) {
	if !r.reveal && d.Present() {
		if d.host != nil || r.resolver == nil {
			return d.Literal(), nil
		}
		text, err := r.grammar.RewriteSecrets(
			d.text, func(reference string) (string, error) {
				return r.resolver.Resolve(reference, r.environment)
			},
		)
		if err != nil {
			return "", fmt.Errorf("%v: %w", d.Location, err)
		}
		return text, nil
	}
	o := r.outcome(d)
	if o.err != nil {
		return "", o.err
	}
	return o.text, nil
}

// Variable returns a variable with every problem found in it.
func (r *Resolved) Variable(d *Declaration) Variable {
	o := r.outcome(d)
	out := Variable{
		Key:        d.Key,
		Evaluation: value.Evaluation{Kind: o.kind},
		Findings:   slices.Clone(o.findings),
		Origin:     d.Origin,
		Location:   d.Location,
		Secret:     r.secret(d),
		Internal:   d.Internal(),
		Absent:     !d.Present(),
	}
	out.Origin.Shadowed = slices.Clone(d.Origin.Shadowed)
	if d.declared {
		out.Declared = d.text
		out.SecretReferences = r.grammar.Secrets(d.text)
		if d.host == nil {
			out.Raw = d.text
		}
	}
	if o.err != nil {
		out.Err = o.err
	}
	switch {
	case o.known && o.err == nil && (r.reveal || o.kind == value.Config):
		out.Evaluation.Value, out.Evaluation.Resolved = o.text, true
	case !r.reveal && o.kind == value.Secret:
		out.Evaluation.Value = r.masked(d)
	}
	if d.conflict != "" {
		found := r.finding(d, diagnostic.NamespaceKeyConflict,
			"declared in more than one namespace: "+d.conflict)
		found.Level = r.definitions.pipeline.conflictLevel
		out.Findings = append(out.Findings, found)
		if out.Err == nil && found.Level == severity.Error {
			out.Err = fmt.Errorf("%w: %s", ErrNamespaceKeyConflict, d.conflict)
		}
	}
	for _, found := range out.Findings {
		if found.Outranks(out.Evaluation.Diagnostic) {
			out.Evaluation.Diagnostic = found
		}
	}
	return out
}

// outcome evaluates a variable once.
func (r *Resolved) outcome(d *Declaration) *outcome {
	if o, ok := r.outcomes[d.Name]; ok {
		return o
	}
	o := r.evaluate(d)
	r.outcomes[d.Name] = o
	return o
}

// evaluate composes and validates a variable. A decrypted or fetched value and a
// host value are literal; only declared text is a template.
func (r *Resolved) evaluate(d *Declaration) *outcome {
	o := &outcome{}
	switch {
	case !d.Present():
		// Only $required applies to a missing value.
		if d.schema.Required {
			r.validate(d, o)
		}
		return o
	case d.host != nil:
		o.text, o.known = d.host.Value, r.reveal
	default:
		o.text, o.known = d.text, true
		r.checkPlainText(d, o)
		r.compose(d, o)
	}
	if o.known && o.err == nil {
		r.validate(d, o)
	}
	return o
}

// checkPlainText reports when d's text reads as a bare reference to a supported
// provider but is ordinary text, because the workspace does not declare it.
func (r *Resolved) checkPlainText(d *Declaration, o *outcome) {
	scheme, _, ok := strings.Cut(d.text, "://")
	if !ok {
		return
	}
	enabled, supported := r.definitions.pipeline.schemes[scheme]
	if supported && !enabled {
		o.findings = append(o.findings, r.finding(
			d, diagnostic.ExternalProviderNotEnabled, fmt.Sprintf(
				"looks like a secret reference but is used as plain text, because the %q "+
					"provider is not declared under secrets in envx.yaml", scheme,
			),
		))
	}
}

// evaluateSecret evaluates a secret reference once, dereferencing it when
// revealing.
func (r *Resolved) evaluateSecret(reference string) value.Evaluation {
	if evaluation, ok := r.secrets[reference]; ok {
		return evaluation
	}
	evaluation := value.Evaluation{Kind: value.Secret, Value: reference}
	if r.resolver != nil {
		evaluation = r.resolver.Evaluate(reference, r.environment)
	}
	r.secrets[reference] = evaluation
	return evaluation
}

// masked returns d's declared text with secret references in canonical form.
func (r *Resolved) masked(d *Declaration) string {
	// The rewrite cannot fail.
	text, _ := r.grammar.RewriteSecrets(
		d.text, func(reference string) (string, error) {
			return r.evaluateSecret(reference).Value, nil
		},
	)
	return text
}

// checkSecrets records the finding of each distinct secret reference and, when
// revealing, fails on the first one without a value.
func (r *Resolved) checkSecrets(d *Declaration, o *outcome, references []string) {
	seen := make(map[string]bool, len(references))
	for _, reference := range references {
		if seen[reference] {
			continue
		}
		seen[reference] = true
		secret := r.evaluateSecret(reference)
		if !secret.Diagnostic.IsZero() {
			o.findings = append(o.findings, r.locate(d, secret.Diagnostic))
		}
		if r.reveal && !secret.Resolved && o.err == nil {
			r.failSecret(d, o, reference, secret.Diagnostic)
		}
	}
}

// failSecret records that a revealed secret reference has no value. The resolver
// supplies the typed cause, since its evaluation carries only a finding.
func (r *Resolved) failSecret(
	d *Declaration, o *outcome, reference string, found diagnostic.Finding,
) {
	var err error
	if r.resolver != nil {
		_, err = r.resolver.Resolve(reference, r.environment)
	}
	if err == nil {
		err = errors.New("the reference could not be resolved")
	}
	o.known = false
	if found.IsZero() {
		found = r.finding(d, diagnostic.SecretReferenceIsUnresolved, err.Error())
		o.findings = append(o.findings, found)
	}
	o.err = &VariableError{Variable: d.Location, Code: found.Code, Err: err}
}

// compose classifies o.text and substitutes its references, failing on a cycle,
// a reference without a value, or a dependency that is not usable.
func (r *Resolved) compose(d *Declaration, o *outcome) {
	secrets := r.grammar.Secrets(o.text)
	switch {
	case len(secrets) > 0 && r.grammar.IsReference(o.text):
		o.kind = value.Secret
	case len(secrets) > 0 || len(r.grammar.Variables(o.text)) > 0:
		o.kind = value.Variable
	}
	if cycle := r.cycle(d); cycle != nil {
		o.known, o.structural = false, true
		first := d.Name
		err := &CircularReferenceError{}
		for _, member := range cycle {
			first = min(first, member.Name)
			err.Cycle = append(err.Cycle, member.Location)
		}
		r.fail(d, o, diagnostic.CircularVariableReference, err)
		o.err.Secondary = first != d.Name
		return
	}

	r.checkSecrets(d, o, secrets)
	if o.err != nil {
		return
	}

	var failed *outcome
	text, err := r.grammar.Substitute(o.text, func(name string) (string, error) {
		if syntax.IsSecret(name) {
			secret := r.evaluateSecret(name)
			o.known = o.known && secret.Resolved
			return secret.Value, nil
		}
		dependency, declared := r.byName[name]
		if !declared {
			host, ok := r.host[name]
			if !ok {
				return "", &MissingReferenceError{Reference: name}
			}
			o.known = o.known && r.reveal
			return host.Value, nil
		}
		if !dependency.Present() {
			return "", &MissingReferenceError{
				Reference: name, Declared: &dependency.Location, Environment: r.environment,
			}
		}
		used := r.outcome(dependency)
		if used.err != nil && (r.reveal || used.structural) {
			failed = used
			return "", &DependencyError{
				Dependency: dependency.Location, Err: used.err.Err,
			}
		}
		o.known = o.known && used.known
		return used.text, nil
	})
	switch {
	case failed != nil:
		o.known, o.structural = false, failed.structural
		r.fail(d, o, failed.err.Code, err)
		o.err.Secondary = true
	case err != nil:
		o.known, o.structural = false, true
		r.fail(d, o, diagnostic.UnresolvedVariableReference, err)
	default:
		o.text = text
	}
}

// validate checks a known or missing value against the variable's schema.
func (r *Resolved) validate(d *Declaration, o *outcome) {
	code, message := d.schema.Validate(o.text)
	if code == "" {
		return
	}
	o.findings = append(o.findings, r.finding(d, code, message))
	o.err = &VariableError{
		Variable: d.Location,
		Code:     code,
		Err:      fmt.Errorf("%w: %s", ErrValidationFailed, message),
	}
}

// fail records err as both the variable's error and a finding.
func (r *Resolved) fail(d *Declaration, o *outcome, code diagnostic.Code, err error) {
	o.err = &VariableError{Variable: d.Location, Code: code, Err: err}
	o.findings = append(o.findings, r.finding(d, code, err.Error()))
}

// finding builds a located finding at the code's built-in severity.
func (r *Resolved) finding(
	d *Declaration, code diagnostic.Code, message string,
) diagnostic.Finding {
	def, _ := diagnostic.Lookup(code)
	return r.locate(d, diagnostic.Finding{
		Code: code, Level: def.Level, Message: message,
	})
}

// locate stamps found with the operation's scope and the variable's names and
// position.
func (r *Resolved) locate(d *Declaration, found diagnostic.Finding) diagnostic.Finding {
	found.Project = r.Project()
	found.Environment = r.environment
	found.Key = d.Key
	found.YAMLKey = d.Location.YAMLKey
	found.Source = d.Location.Position()
	return found
}

// cycle returns the shortest reference path from d back to itself, or nil. A
// host value has no references, so it breaks a cycle.
func (r *Resolved) cycle(d *Declaration) []*Declaration {
	previous := make(map[*Declaration]*Declaration)
	queue := []*Declaration{d}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.host != nil {
			continue
		}
		for _, next := range r.references(current) {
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

// secret reports whether d derives from a secret, directly or through the
// variables it references. A host value counts as secret when the namespace
// value it replaces does.
func (r *Resolved) secret(d *Declaration) bool {
	seen := map[*Declaration]bool{d: true}
	queue := []*Declaration{d}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if !current.declared {
			continue
		}
		if len(r.grammar.Secrets(current.text)) > 0 {
			return true
		}
		for _, next := range r.references(current) {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

// references lists the present variables that d's declared text references, even
// when a host value replaces that text.
func (r *Resolved) references(d *Declaration) []*Declaration {
	if !d.declared {
		return nil
	}
	var out []*Declaration
	for _, name := range r.grammar.Variables(d.text) {
		if next, ok := r.byName[name]; ok && next.Present() {
			out = append(out, next)
		}
	}
	return out
}
