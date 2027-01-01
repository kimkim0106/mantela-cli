package station

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/kimkim0106/mantela-cli/internal/ordered"
)

// The rules of the Mantela 0.1.x schema (https://tkytel.github.io/mantela/0.1.x/), checked
// by hand. schema_test.go checks that they agree with the official schema.
// Fields not in the schema are not checked.

// extensionTypes are the values allowed for type of an extension.
var extensionTypes = []string{
	"alias", "application", "cellphone", "conference", "dialphone", "fax", "information",
	"main", "modem", "music", "other", "phone", "pushphone", "reserved", "smartphone",
	"switchboard", "unknown", "unused",
}

// transferTypes are the extension types that require transferTo.
var transferTypes = []string{"alias", "main", "switchboard"}

// fieldRule is the rule for the value of one Mantela field.
type fieldRule struct {
	name     string
	required bool
	ok       func(v any) bool
	want     string // what the value must be, for messages
}

var aboutMeRules = []fieldRule{
	{"name", true, nonEmptyString, "a non-empty string"},
	{"preferredPrefix", true, stringOrStrings, "a string or an array of strings"},
	{"identifier", true, isIdentifier, "printable ASCII characters without spaces"},
	{"sipUsername", false, isString, "a string"},
	{"sipPassword", false, isString, "a string"},
	{"sipServer", false, isString, "a string"},
	{"sipPort", false, isString, "a string"},
	{"sipUri", false, isStrings, "an array of strings"},
	{"geolocationCoordinates", false, isTable, "a table"},
	{"unavailable", false, isBool, "a boolean"},
	{"image", false, isString, "a string"},
}

// TOML has no null, so the null allowed for altitude and altitudeAccuracy cannot occur.
var geolocationRules = []fieldRule{
	{"latitude", true, numberIn(-90, 90), "a number from -90 to 90"},
	{"longitude", true, numberIn(-180, 180), "a number from -180 to 180"},
	{"altitude", false, numberIn(-math.MaxFloat64, math.MaxFloat64), "a number"},
	{"accuracy", false, numberIn(0, math.MaxFloat64), "a number >= 0"},
	{"altitudeAccuracy", false, numberIn(0, math.MaxFloat64), "a number >= 0"},
}

// checkAboutMe checks [mantela.aboutMe], which is output as is.
func checkAboutMe(path string, m *ordered.Map) []error {
	errs := checkFields(path+": [mantela.aboutMe]", m, aboutMeRules)
	if v, _ := m.Get("geolocationCoordinates"); isTable(v) {
		errs = append(errs, checkFields(path+": [mantela.aboutMe] geolocationCoordinates", v.(*ordered.Map), geolocationRules)...)
	}
	return errs
}

func checkFields(where string, m *ordered.Map, rules []fieldRule) []error {
	var errs []error
	for _, r := range rules {
		v, ok := m.Get(r.name)
		switch {
		case !ok && r.required:
			errs = append(errs, fmt.Errorf("%s %s is required (%s)", where, r.name, r.want))
		case ok && !r.ok(v):
			errs = append(errs, fmt.Errorf("%s %s must be %s", where, r.name, r.want))
		}
	}
	return errs
}

func isString(v any) bool { _, ok := v.(string); return ok }
func isBool(v any) bool   { _, ok := v.(bool); return ok }
func isTable(v any) bool  { _, ok := v.(*ordered.Map); return ok }

func nonEmptyString(v any) bool {
	s, ok := v.(string)
	return ok && s != ""
}

// isIdentifier reports whether v matches ^[\x21-\x7E]+$.
func isIdentifier(v any) bool {
	s, _ := v.(string)
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < 0x21 || r > 0x7e })
}

func isStrings(v any) bool {
	arr, ok := v.([]any)
	return ok && !slices.ContainsFunc(arr, func(e any) bool { return !isString(e) })
}

func stringOrStrings(v any) bool { return nonEmptyString(v) || isStrings(v) }

func numberIn(lo, hi float64) func(v any) bool {
	return func(v any) bool {
		var f float64
		switch v := v.(type) {
		case int64:
			f = float64(v)
		case float64:
			f = v
		default:
			return false
		}
		return f >= lo && f <= hi // false for NaN
	}
}
