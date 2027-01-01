// Package secrets checks the secrets file on the PBX (by default
// /etc/asterisk/pjsip_secrets.conf) against the templates the generated pjsip.conf needs.
//
// It never puts a password in its results or errors.
package secrets

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ConfigDir is the directory Asterisk resolves relative #include paths from.
const ConfigDir = "/etc/asterisk"

// File is a parsed secrets file.
type File struct {
	sections map[string]*section
	// Includes are the #include, #tryinclude and #exec lines, which are not followed.
	Includes []string
}

type section struct {
	hasPassword bool
}

// Load reads a secrets file.
func Load(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parse(string(data)), nil
}

var headerRe = regexp.MustCompile(`^\[([^\]]*)\]\s*(?:\(([^)]*)\))?`)

// parse reads the subset of the Asterisk config syntax needed to find templates and whether
// they have a password: sections with (+) and inherited templates, "key = value" and
// "key => value", and comments.
//
// Whether a section has (!) does not matter: Asterisk also lets a section inherit from one
// that is not a template, and ignores it otherwise because it has no type.
func parse(data string) *File {
	f := &File{sections: map[string]*section{}}
	var cur *section
	for line := range strings.Lines(stripBlockComments(data)) {
		line = strings.TrimSpace(stripComment(line))
		switch {
		case line == "":
		case strings.HasPrefix(line, "#"):
			f.Includes = append(f.Includes, line)
		case strings.HasPrefix(line, "["):
			m := headerRe.FindStringSubmatch(line)
			if m == nil {
				cur = nil
				continue
			}
			cur = f.open(m[1], m[2])
		case cur != nil:
			key, value, ok := strings.Cut(line, "=")
			if ok && strings.TrimSpace(key) == "password" {
				cur.hasPassword = strings.TrimSpace(strings.TrimPrefix(value, ">")) != ""
			}
		}
	}
	return f
}

// open starts the section name with the options in parentheses, such as "!,base" or "+".
func (f *File) open(name, options string) *section {
	s := &section{}
	for opt := range strings.SplitSeq(options, ",") {
		switch opt = strings.TrimSpace(opt); {
		case opt == "+":
			if prev := f.sections[name]; prev != nil {
				s = prev
			}
		case f.sections[opt] != nil:
			s.hasPassword = s.hasPassword || f.sections[opt].hasPassword
		}
	}
	f.sections[name] = s
	return s
}

// stripComment removes a comment starting with ; unless it is escaped as \;.
func stripComment(line string) string {
	for i := range len(line) {
		if line[i] == ';' && (i == 0 || line[i-1] != '\\') {
			return line[:i]
		}
	}
	return line
}

// stripBlockComments removes ;-- ... --; comments, which may span lines.
// ;--- is a normal comment.
func stripBlockComments(data string) string {
	var b strings.Builder
	for {
		i := strings.Index(data, ";--")
		if i < 0 {
			return b.String() + data
		}
		if strings.HasPrefix(data[i+3:], "-") {
			end := strings.IndexByte(data[i:], '\n')
			if end < 0 {
				return b.String() + data[:i]
			}
			b.WriteString(data[:i+end])
			data = data[i+end:]
			continue
		}
		b.WriteString(data[:i])
		end := strings.Index(data[i+3:], "--;")
		if end < 0 {
			return b.String()
		}
		data = data[i+3+end+3:]
	}
}

// Check returns one error for each required template that is missing or has no password.
func (f *File) Check(required []string) []error {
	var errs []error
	for _, name := range required {
		switch s := f.sections[name]; {
		case s == nil:
			errs = append(errs, fmt.Errorf("[%s](!) is missing", name))
		case !s.hasPassword:
			errs = append(errs, fmt.Errorf("[%s](!) has no password", name))
		}
	}
	return errs
}

// ReadRequired reads the template names in secrets.required, one per line.
func ReadRequired(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

// Included returns the secrets file #included first in the generated pjsip.conf at path.
// ok is false if the file has no #include.
func Included(path string) (secrets string, ok bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	for line := range strings.Lines(string(data)) {
		if rest, found := strings.CutPrefix(strings.TrimSpace(line), "#include "); found {
			return strings.Trim(strings.TrimSpace(rest), `"`), true, nil
		}
	}
	return "", false, nil
}

// Resolve returns path as Asterisk opens it: relative to ConfigDir unless absolute.
func Resolve(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(ConfigDir, path)
}
