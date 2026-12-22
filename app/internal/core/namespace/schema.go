package namespace

import (
	"encoding/json"
	"fmt"
	"math"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-envx/envx/v3/app/internal/core/diagnostic"
	"github.com/go-envx/envx/v3/app/internal/lib/str"
)

// VarType identifies a supported $type value constraint.
type VarType string

// Supported $type values.
const (
	TypeString   VarType = "string"
	TypeInteger  VarType = "integer"
	TypeFloat    VarType = "float"
	TypeBoolean  VarType = "boolean"
	TypeDuration VarType = "duration"
	TypePort     VarType = "port"
	TypeURL      VarType = "url"
	TypeJSON     VarType = "json"
	TypeEmail    VarType = "email"
	TypeIP       VarType = "ip"
)

// validVarTypes lists the string names of all supported $type values.
var validVarTypes = []string{
	string(TypeString),
	string(TypeInteger),
	string(TypeFloat),
	string(TypeBoolean),
	string(TypeDuration),
	string(TypePort),
	string(TypeURL),
	string(TypeJSON),
	string(TypeEmail),
	string(TypeIP),
}

// Schema holds the validated schema rules declared for a single variable.
type Schema struct {
	// HasType reports whether $type was explicitly declared.
	HasType bool
	// Type is the declared $type constraint, defaulting to TypeString.
	Type VarType
	// Required reports whether the variable must have a non-blank value.
	Required bool
	// Internal reports whether the variable is marked $internal.
	Internal bool
	// Enum lists the allowed scalar values when $enum is declared.
	Enum []string
	// HasPattern reports whether a $pattern constraint is declared.
	HasPattern bool
	// Pattern is the raw regular expression string declared by $pattern.
	Pattern string
	// pattern is the compiled regular expression for Pattern.
	pattern *regexp.Regexp
	// HasMin reports whether a $min lower bound is declared.
	HasMin bool
	// MinRaw is the raw string form of the $min bound.
	MinRaw string
	// minInt holds the parsed $min bound for integer and port types.
	minInt int64
	// minFloat holds the parsed $min bound for float types.
	minFloat float64
	// minDur holds the parsed $min bound for duration types.
	minDur time.Duration
	// HasMax reports whether a $max upper bound is declared.
	HasMax bool
	// MaxRaw is the raw string form of the $max bound.
	MaxRaw string
	// maxInt holds the parsed $max bound for integer and port types.
	maxInt int64
	// maxFloat holds the parsed $max bound for float types.
	maxFloat float64
	// maxDur holds the parsed $max bound for duration types.
	maxDur time.Duration
}

// effectiveType returns the schema's $type, defaulting to "string".
func (s *Schema) effectiveType() VarType {
	if s.Type == "" {
		return TypeString
	}
	return s.Type
}

// constrained reports whether s declares anything beyond the defaults, which a
// bare value could not express.
func (s *Schema) constrained() bool {
	return s.Required || s.Internal || s.effectiveType() != TypeString ||
		len(s.Enum) > 0 || s.HasPattern || s.HasMin || s.HasMax
}

// supportsPattern reports whether $pattern is permitted for t.
func supportsPattern(t VarType) bool {
	switch t {
	case TypeString, TypeURL, TypeEmail:
		return true
	default:
		return false
	}
}

// supportsBounds reports whether $min/$max are permitted for t.
func supportsBounds(t VarType) bool {
	switch t {
	case TypeInteger, TypeFloat, TypeDuration, TypePort:
		return true
	default:
		return false
	}
}

// supportsEnum reports whether $enum is permitted for t.
func supportsEnum(t VarType) bool {
	return t != TypeBoolean && t != TypeJSON
}

// compileAndValidate validates all self-contained schema invariants at parse
// time, compiling $pattern and parsing $min/$max bounds.
func (s *Schema) compileAndValidate(rawKey string) error {
	t := s.Type
	if !s.HasType {
		t = s.effectiveType()
	}
	if !slices.Contains(validVarTypes, string(t)) {
		if t != "" {
			if suggestion, ok := str.Closest(string(t), validVarTypes, 3); ok {
				return fmt.Errorf(
					"%q: unknown $type %q (did you mean %q?)", rawKey, t, suggestion,
				)
			}
		}
		return fmt.Errorf(
			"%q: unknown $type %q (supported: %s)",
			rawKey, t, strings.Join(validVarTypes, ", "),
		)
	}
	s.Type = t

	if s.HasPattern || s.Pattern != "" {
		if !supportsPattern(t) {
			return fmt.Errorf(
				"%q: $pattern is not supported for $type %q", rawKey, t,
			)
		}
		if s.Pattern == "" {
			return fmt.Errorf("%q: $pattern must not be empty", rawKey)
		}
		re, err := regexp.Compile(s.Pattern)
		if err != nil {
			return fmt.Errorf("%q: invalid $pattern: %w", rawKey, err)
		}
		s.pattern = re
	}

	if s.HasMin {
		if !supportsBounds(t) {
			return fmt.Errorf("%q: $min is not supported for $type %q", rawKey, t)
		}
		if err := s.parseMin(); err != nil {
			return fmt.Errorf("%q: invalid $min: %w", rawKey, err)
		}
	}

	if s.HasMax {
		if !supportsBounds(t) {
			return fmt.Errorf("%q: $max is not supported for $type %q", rawKey, t)
		}
		if err := s.parseMax(); err != nil {
			return fmt.Errorf("%q: invalid $max: %w", rawKey, err)
		}
	}

	if s.HasMin && s.HasMax && s.maxLessThanMin() {
		return fmt.Errorf(
			"%q: $max (%s) must be >= $min (%s)", rawKey, s.MaxRaw, s.MinRaw,
		)
	}

	if len(s.Enum) > 0 {
		if !supportsEnum(t) {
			return fmt.Errorf("%q: $enum is not supported for $type %q", rawKey, t)
		}
		for i, choice := range s.Enum {
			if msg := s.ValidateItem(choice, false); msg != "" {
				return fmt.Errorf(
					"%q: $enum[%d] %s", rawKey, i, msg,
				)
			}
		}
	}

	return nil
}

// parseMin parses MinRaw into the typed lower bound for s.Type.
func (s *Schema) parseMin() error {
	switch s.Type {
	case TypeInteger:
		n, err := strconv.ParseInt(s.MinRaw, 10, 64)
		if err != nil {
			return fmt.Errorf("must be a valid integer")
		}
		s.minInt = n
	case TypePort:
		n, err := strconv.ParseInt(s.MinRaw, 10, 64)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("must be a valid port (1-65535)")
		}
		s.minInt = n
	case TypeFloat:
		f, err := strconv.ParseFloat(s.MinRaw, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("must be a valid finite float")
		}
		s.minFloat = f
	case TypeDuration:
		d, err := time.ParseDuration(s.MinRaw)
		if err != nil {
			return fmt.Errorf("must be a valid duration")
		}
		s.minDur = d
	default:
		return fmt.Errorf("not supported for $type %q", s.Type)
	}
	return nil
}

// parseMax parses MaxRaw into the typed upper bound for s.Type.
func (s *Schema) parseMax() error {
	switch s.Type {
	case TypeInteger:
		n, err := strconv.ParseInt(s.MaxRaw, 10, 64)
		if err != nil {
			return fmt.Errorf("must be a valid integer")
		}
		s.maxInt = n
	case TypePort:
		n, err := strconv.ParseInt(s.MaxRaw, 10, 64)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("must be a valid port (1-65535)")
		}
		s.maxInt = n
	case TypeFloat:
		f, err := strconv.ParseFloat(s.MaxRaw, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("must be a valid finite float")
		}
		s.maxFloat = f
	case TypeDuration:
		d, err := time.ParseDuration(s.MaxRaw)
		if err != nil {
			return fmt.Errorf("must be a valid duration")
		}
		s.maxDur = d
	default:
		return fmt.Errorf("not supported for $type %q", s.Type)
	}
	return nil
}

// maxLessThanMin reports whether the parsed upper bound is below the lower bound.
func (s *Schema) maxLessThanMin() bool {
	switch s.Type {
	case TypeInteger, TypePort:
		return s.maxInt < s.minInt
	case TypeFloat:
		return s.maxFloat < s.minFloat
	case TypeDuration:
		return s.maxDur < s.minDur
	default:
		return false
	}
}

// ValidateItems checks a resolved scalar or list against $required and all
// item-level schema rules ($type, $min, $max, $pattern, $enum). Error messages
// never include the offending value.
func (s *Schema) ValidateItems(
	items []string, isList bool, joined string,
) (code diagnostic.Code, message string) {
	if s.Required && strings.TrimSpace(joined) == "" {
		return diagnostic.MissingRequiredVariable, "required variable is unset or blank"
	}
	if !isList {
		if len(items) == 0 {
			return "", ""
		}
		if msg := s.ValidateItem(items[0], true); msg != "" {
			return diagnostic.InvalidVariableValue, msg
		}
		return "", ""
	}
	for i, item := range items {
		if msg := s.ValidateItem(item, true); msg != "" {
			return diagnostic.InvalidVariableValue, fmt.Sprintf("list item %d %s", i+1, msg)
		}
	}
	return "", ""
}

// ValidateItem validates a single scalar string against $type, $min, $max,
// $pattern, and optionally $enum. It never echoes v in the returned message.
func (s *Schema) ValidateItem(v string, checkEnum bool) string {
	switch s.effectiveType() {
	case TypeString:
		// Any string satisfies $type: string.
	case TypeInteger:
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return "must be a valid integer"
		}
		if s.HasMin && n < s.minInt {
			return fmt.Sprintf("must be >= %s", s.MinRaw)
		}
		if s.HasMax && n > s.maxInt {
			return fmt.Sprintf("must be <= %s", s.MaxRaw)
		}
	case TypeFloat:
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "must be a valid finite float"
		}
		if s.HasMin && f < s.minFloat {
			return fmt.Sprintf("must be >= %s", s.MinRaw)
		}
		if s.HasMax && f > s.maxFloat {
			return fmt.Sprintf("must be <= %s", s.MaxRaw)
		}
	case TypeBoolean:
		if v != "true" && v != "false" && v != "1" && v != "0" {
			return "must be a valid boolean (true, false, 1, or 0)"
		}
	case TypeDuration:
		d, err := time.ParseDuration(v)
		if err != nil {
			return "must be a valid duration"
		}
		if s.HasMin && d < s.minDur {
			return fmt.Sprintf("must be >= %s", s.MinRaw)
		}
		if s.HasMax && d > s.maxDur {
			return fmt.Sprintf("must be <= %s", s.MaxRaw)
		}
	case TypePort:
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > 65535 {
			return "must be a valid port (1-65535)"
		}
		if s.HasMin && n < s.minInt {
			return fmt.Sprintf("must be >= %s", s.MinRaw)
		}
		if s.HasMax && n > s.maxInt {
			return fmt.Sprintf("must be <= %s", s.MaxRaw)
		}
	case TypeURL:
		u, err := url.Parse(v)
		if err != nil || u.Scheme == "" || u.Hostname() == "" {
			return "must be a valid url"
		}
	case TypeJSON:
		if !json.Valid([]byte(v)) {
			return "must be valid json"
		}
	case TypeEmail:
		if !isBareRFC5322Email(v) {
			return "must be a valid email address"
		}
	case TypeIP:
		if _, err := netip.ParseAddr(v); err != nil {
			return "must be a valid ip address"
		}
	}

	if s.pattern != nil && !s.pattern.MatchString(v) {
		return fmt.Sprintf("must match pattern %s", s.Pattern)
	}

	if checkEnum && len(s.Enum) > 0 && !slices.Contains(s.Enum, v) {
		return fmt.Sprintf("must be one of [%s]", strings.Join(s.Enum, ", "))
	}

	return ""
}

// isBareRFC5322Email reports whether v is a bare RFC 5322 addr-spec
// (local-part@domain) with no display name, angle brackets, comments, or
// surrounding whitespace, while allowing quoted local parts.
func isBareRFC5322Email(v string) bool {
	if v == "" || strings.TrimSpace(v) != v {
		return false
	}
	addr, err := mail.ParseAddress(v)
	if err != nil || addr.Name != "" {
		return false
	}
	if !strings.HasPrefix(v, `"`) {
		return addr.Address == v
	}
	at := strings.LastIndexByte(addr.Address, '@')
	if at < 0 {
		return false
	}
	addrLocal, addrDomain := addr.Address[:at], addr.Address[at+1:]

	var local strings.Builder
	closed := -1
	for i := 1; i < len(v); i++ {
		if v[i] == '\\' {
			if i+1 >= len(v) {
				return false
			}
			i++
			local.WriteByte(v[i])
			continue
		}
		if v[i] == '"' {
			closed = i
			break
		}
		local.WriteByte(v[i])
	}
	if closed < 0 || closed+1 >= len(v) || v[closed+1] != '@' {
		return false
	}
	return local.String() == addrLocal && v[closed+2:] == addrDomain
}
