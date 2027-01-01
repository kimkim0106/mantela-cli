package station

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Validate checks the consistency of the whole station directory and the Mantela rules.
// It returns all errors joined, and appends warnings to st.Warnings.
func (st *Station) Validate() error {
	var errs []error
	errs = append(errs, st.validateStation()...)
	errs = append(errs, st.validateExtensions()...)
	errs = append(errs, st.validateProviders()...)
	errs = append(errs, st.validateDuplicates()...)
	st.warnPrefixes()
	return errors.Join(errs...)
}

func (st *Station) validateStation() []error {
	path := filepath.Join(st.Dir, "station.toml")
	var errs []error
	switch {
	case st.MantelaVersion == "":
		errs = append(errs, fmt.Errorf("%s: [mantela] version is missing", path))
	case !strings.HasPrefix(st.MantelaVersion, "0.1."):
		errs = append(errs, fmt.Errorf("%s: [mantela] version = %q is not supported (only 0.1.x)", path, st.MantelaVersion))
	}
	if st.Secrets == "" || strings.ContainsAny(st.Secrets, "\"\r\n") {
		errs = append(errs, fmt.Errorf("%s: [asterisk] secrets must be a non-empty path without double quotes or newlines", path))
	}
	if st.AboutMe == nil {
		return append(errs, fmt.Errorf("%s: [mantela.aboutMe] is missing", path))
	}
	return append(errs, checkAboutMe(path, st.AboutMe)...)
}

// nameRe and prefixRe accept what can be written in the generated files without changing
// their meaning: both names are section names in pjsip.conf and part of the dialplan, and a
// prefix is part of an extension pattern.
var (
	nameRe   = regexp.MustCompile(`^[0-9A-Za-z*#+][0-9A-Za-z*#+._-]*$`)
	prefixRe = regexp.MustCompile(`^[0-9A-D*#+]+$`)
)

const nameChars = "(use letters, digits, *, #, + and, except at the start, . _ -)"

func (st *Station) validateExtensions() []error {
	var errs []error
	for _, e := range st.Extensions {
		if !nameRe.MatchString(e.Number) {
			errs = append(errs, fmt.Errorf("%s: extension number %q cannot be used in Asterisk config %s", e.File, e.Number, nameChars))
		}
		if e.Publish && e.Name == "" {
			errs = append(errs, fmt.Errorf("%s: name is required for extensions published in Mantela (or set publish = false)", e.File))
		}
		switch {
		case !slices.Contains(extensionTypes, e.Type):
			errs = append(errs, fmt.Errorf("%s: type = %q is not a Mantela extension type (%s)", e.File, e.Type, strings.Join(extensionTypes, " / ")))
		case slices.Contains(transferTypes, e.Type):
			errs = append(errs, fmt.Errorf("%s: type = %q requires kind = \"group\", because Mantela requires transferTo for it", e.File, e.Type))
		}
		if e.Identifier != "" && !isIdentifier(e.Identifier) {
			errs = append(errs, badIdentifier(e.File, e.Identifier))
		}
	}
	return errs
}

func (st *Station) validateProviders() []error {
	var errs []error
	for _, p := range st.Providers {
		if p.Publish {
			for _, f := range []struct{ key, value string }{
				{"name", p.Name}, {"prefix", p.Prefix}, {"identifier", p.Identifier}, {"url", p.URL},
			} {
				if f.value == "" {
					errs = append(errs, fmt.Errorf("%s: %s is required for providers published in Mantela (or set publish = false)", p.File, f.key))
				}
			}
		}
		if p.Identifier != "" && !isIdentifier(p.Identifier) {
			errs = append(errs, badIdentifier(p.File, p.Identifier))
		}
		if !p.GeneratesTrunk() {
			continue
		}
		if !nameRe.MatchString(p.Slug) {
			errs = append(errs, fmt.Errorf("%s: slug %q cannot be used in Asterisk config %s", p.File, p.Slug, nameChars))
		}
		switch {
		case p.Prefix == "" && !p.Publish: // reported above if published
			errs = append(errs, fmt.Errorf("%s: prefix is required to generate the outbound route", p.File))
		case p.Prefix != "" && !prefixRe.MatchString(p.Prefix):
			errs = append(errs, fmt.Errorf("%s: prefix %q cannot be used in the outbound route (use 0-9, A-D, *, # and +)", p.File, p.Prefix))
		}
	}
	return errs
}

func badIdentifier(file, identifier string) error {
	return fmt.Errorf("%s: identifier %q must be printable ASCII characters without spaces", file, identifier)
}

func (st *Station) validateDuplicates() []error {
	var errs []error
	dup := func(kind, value, file string, seen map[string]string) {
		if value == "" {
			return
		}
		if prev, ok := seen[value]; ok {
			errs = append(errs, fmt.Errorf("%s: %s %q is also used in %s", file, kind, value, prev))
			return
		}
		seen[value] = file
	}

	extIDs := map[string]string{}
	for _, e := range st.Extensions {
		dup("identifier", e.Identifier, e.File, extIDs)
	}
	provIDs := map[string]string{}
	prefixes := map[string]string{}
	for _, p := range st.Providers {
		dup("identifier", p.Identifier, p.File, provIDs)
		dup("prefix", p.Prefix, p.File, prefixes)
	}

	// Extension numbers and slugs are both section names in pjsip.conf, so they must not collide
	names := map[string]string{}
	for _, e := range st.Extensions {
		names[e.Number] = e.File
	}
	for _, p := range st.Providers {
		if !p.GeneratesTrunk() {
			continue
		}
		if prev, ok := names[p.Slug]; ok {
			errs = append(errs, fmt.Errorf("%s: slug %q is the same as an extension number (%s), so pjsip.conf section names would collide", p.File, p.Slug, prev))
		}
	}
	return errs
}

// warnPrefixes warns about prefixes that make a dialed number ambiguous.
// Equal prefixes are errors (validateDuplicates).
func (st *Station) warnPrefixes() {
	for _, p := range st.Providers {
		if p.Prefix == "" {
			continue
		}
		for _, q := range st.Providers {
			if q.Prefix != p.Prefix && strings.HasPrefix(q.Prefix, p.Prefix) {
				st.warnf("%s: prefix %q starts with prefix %q of %s", q.File, q.Prefix, p.Prefix, p.File)
			}
		}
		for _, e := range st.Extensions {
			if strings.HasPrefix(e.Number, p.Prefix) {
				st.warnf("%s: extension number %q starts with prefix %q of %s", e.File, e.Number, p.Prefix, p.File)
			}
		}
	}
}
