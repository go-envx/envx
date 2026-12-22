package resolve

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/go-envx/envx/v3/app/internal/core/resolve/syntax"
	"github.com/go-envx/envx/v3/app/internal/core/workspace"
)

// prefixPattern and suffixPattern restrict affixes to those that keep every
// exported key a portable environment variable name. Empty affixes are allowed.
var (
	prefixPattern = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)?$`)
	suffixPattern = regexp.MustCompile(`^[A-Za-z0-9_]*$`)
)

// settings are the effective settings after precedence.
type settings struct {
	// prefix is prepended to every exported key.
	prefix string
	// suffix is appended to every exported key.
	suffix string
	// referencePattern is the reference syntax; empty is the default.
	referencePattern string
	// overload lets namespace values win over host values.
	overload bool
}

// newSettings applies precedence: overrides, project, then workspace.
func newSettings(overrides, project, global workspace.Settings) settings {
	return settings{
		prefix: firstString(overrides.Prefix, project.Prefix, global.Prefix),
		suffix: firstString(overrides.Suffix, project.Suffix, global.Suffix),
		referencePattern: firstString(
			overrides.ReferencePattern, project.ReferencePattern, global.ReferencePattern,
		),
		overload: firstBool(overrides.Overload, project.Overload, global.Overload),
	}
}

// validateAffixes rejects a prefix or suffix that would produce an invalid
// environment variable name.
func (s settings) validateAffixes() error {
	if !prefixPattern.MatchString(s.prefix) {
		return fmt.Errorf(
			"%w: prefix %q (must start with a letter or underscore and contain only "+
				"letters, digits, and underscores)", ErrInvalidAffix, s.prefix,
		)
	}
	if !suffixPattern.MatchString(s.suffix) {
		return fmt.Errorf(
			"%w: suffix %q (must contain only letters, digits, and underscores)",
			ErrInvalidAffix, s.suffix,
		)
	}
	return nil
}

// export returns name with the uppercased prefix and suffix.
func (s settings) export(name string) string {
	if prefix := strings.ToUpper(strings.TrimRight(s.prefix, "_")); prefix != "" {
		name = prefix + "_" + name
	}
	if suffix := strings.ToUpper(strings.TrimLeft(s.suffix, "_")); suffix != "" {
		name += "_" + suffix
	}
	return name
}

// ValidatePatterns rejects any reference pattern ws declares that does not
// compile.
func ValidatePatterns(ws *workspace.Workspace) error {
	if _, err := syntax.Compile(firstString(ws.Settings.ReferencePattern)); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(ws.Projects)) {
		pattern := firstString(ws.Projects[name].Settings.ReferencePattern)
		if _, err := syntax.Compile(pattern); err != nil {
			return fmt.Errorf("project %q: %w", name, err)
		}
	}
	return nil
}

// ValidateSettings rejects a reference pattern or affix in ws that would fail
// every operation on a project, judging each project's effective settings
// without overrides. It performs no I/O.
func ValidateSettings(ws *workspace.Workspace) error {
	if err := ValidatePatterns(ws); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(ws.Projects)) {
		effective := newSettings(
			workspace.Settings{}, ws.Projects[name].Settings, ws.Settings,
		)
		if err := effective.validateAffixes(); err != nil {
			return fmt.Errorf("project %q: %w", name, err)
		}
	}
	return nil
}

// firstString returns explicit when set, even if empty, then the first
// non-empty layer, then "".
func firstString(explicit *string, layers ...*string) string {
	if explicit != nil {
		return *explicit
	}
	for _, layer := range layers {
		if layer != nil && *layer != "" {
			return *layer
		}
	}
	return ""
}

// firstBool returns the first set value, then false.
func firstBool(layers ...*bool) bool {
	for _, layer := range layers {
		if layer != nil {
			return *layer
		}
	}
	return false
}

// cloneSettings returns a deep copy of all pointer fields in in.
func cloneSettings(in workspace.Settings) workspace.Settings {
	return workspace.Settings{
		Env:              clonePtr(in.Env),
		Overload:         clonePtr(in.Overload),
		Prefix:           clonePtr(in.Prefix),
		ReferencePattern: clonePtr(in.ReferencePattern),
		Suffix:           clonePtr(in.Suffix),
	}
}

// clonePtr copies the pointed-to value.
func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
