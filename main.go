// mantela-cli generates the public mantela.json and Asterisk (pjsip) config
// fragments from a station directory written in TOML.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kimkim0106/mantela-cli/internal/build"
	"github.com/kimkim0106/mantela-cli/internal/secrets"
	"github.com/kimkim0106/mantela-cli/internal/station"
)

const usage = `Usage: mantela-cli [-C DIR] <command> [arguments]

Commands:
  check
        check the station directory
  build [--mantela FILE] [--asterisk DIR] [--check]
        generate mantela.json and Asterisk config from the station directory
  secret check [--secrets FILE] [SECRETS_REQUIRED]
        check that the secrets file has every password the Asterisk config needs

Options:
  -C DIR  station directory (default: current directory)
`

// Exit codes
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mantela-cli", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	dir := fs.String("C", ".", "station `DIR`")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}

	if fs.NArg() == 0 {
		fs.Usage()
		return exitUsage
	}
	cmd, rest := fs.Arg(0), fs.Args()[1:]
	switch cmd {
	case "check":
		return runCheck(*dir, rest, stdout, stderr)
	case "build":
		return runBuild(*dir, rest, stdout, stderr)
	case "secret":
		return runSecret(*dir, rest, stdout, stderr)
	case "help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "mantela-cli: unknown command: %s\n\n", cmd)
		fs.Usage()
		return exitUsage
	}
}

// parseFlags parses the arguments of a command that takes at most maxArgs positional
// arguments. If ok is false, the command must exit with code.
func parseFlags(fs *flag.FlagSet, args []string, maxArgs int, synopsis string, stderr io.Writer) (code int, ok bool) {
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: mantela-cli [-C DIR] %s\n\n", synopsis)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK, false
		}
		return exitUsage, false
	}
	if fs.NArg() > maxArgs {
		fmt.Fprintf(stderr, "mantela-cli %s: unexpected arguments: %v\n", fs.Name(), fs.Args()[maxArgs:])
		return exitUsage, false
	}
	return exitOK, true
}

// fail reports err and returns the exit code.
func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "error:\n%s\n", indent(err))
	return exitError
}

func warn(stderr io.Writer, msg string) {
	fmt.Fprintf(stderr, "warning: %s\n", msg)
}

// loadStation loads and validates the station directory, and prints the warnings.
func loadStation(dir string, stderr io.Writer) (*station.Station, error) {
	st, err := station.Load(dir)
	if err == nil {
		err = st.Validate()
	}
	for _, w := range st.Warnings {
		warn(stderr, w)
	}
	return st, err
}

func runCheck(dir string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	if code, ok := parseFlags(fs, args, 0, "check", stderr); !ok {
		return code
	}
	if _, err := loadStation(dir, stderr); err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintln(stdout, "ok")
	return exitOK
}

func runBuild(dir string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	mantelaPath := fs.String("mantela", "", "write mantela.json to `FILE`")
	asteriskDir := fs.String("asterisk", "", "write Asterisk config to `DIR` (a directory dedicated to mantela-cli)")
	check := fs.Bool("check", false, "write nothing; list the outputs that are out of date and fail if there are any")
	if code, ok := parseFlags(fs, args, 0, "build [--mantela FILE] [--asterisk DIR] [--check]", stderr); !ok {
		return code
	}
	if *mantelaPath == "" && *asteriskDir == "" {
		fmt.Fprint(stderr, "mantela-cli build: specify an output with --mantela and/or --asterisk\n")
		return exitUsage
	}

	outputs, err := generate(dir, *mantelaPath, *asteriskDir, stderr)
	if err != nil {
		return fail(stderr, err)
	}
	if *check {
		return checkOutputs(outputs, stdout, stderr)
	}
	if err := writeOutputs(outputs); err != nil {
		return fail(stderr, err)
	}
	return exitOK
}

// output is one generated file.
type output struct {
	path      string
	data      []byte
	protected bool // refuse to overwrite files without the header or edited by hand
}

// generate loads and validates the station directory and returns the outputs.
func generate(dir, mantelaPath, asteriskDir string, stderr io.Writer) ([]output, error) {
	st, err := loadStation(dir, stderr)
	if err != nil {
		return nil, err
	}
	var outputs []output
	if mantelaPath != "" {
		data, err := build.MantelaJSON(st)
		if err != nil {
			return nil, err
		}
		outputs = append(outputs, output{path: mantelaPath, data: data})
	}
	if asteriskDir != "" {
		outputs = append(outputs,
			output{filepath.Join(asteriskDir, "pjsip.conf"), build.WithMark(build.PjsipConf(st)), true},
			output{filepath.Join(asteriskDir, "extensions.conf"), build.WithMark(build.ExtensionsConf(st)), true},
			// secrets.required has only template names, so there is nothing to protect
			output{filepath.Join(asteriskDir, "secrets.required"), build.SecretsRequired(st), false},
		)
	}
	return outputs, nil
}

// checkOutputs lists the outputs whose files differ from what build would write.
func checkOutputs(outputs []output, stdout, stderr io.Writer) int {
	code := exitOK
	for _, o := range outputs {
		ok, err := build.UpToDate(o.path, o.data)
		if err != nil {
			return fail(stderr, err)
		}
		if ok {
			continue
		}
		code = exitError
		fmt.Fprintf(stdout, "out of date: %s\n", o.path)
		if o.protected {
			if err := build.CheckOverwrite(o.path); err != nil {
				warn(stderr, err.Error())
			}
		}
	}
	return code
}

// writeOutputs writes the outputs. Nothing is written if any of them must not be overwritten.
func writeOutputs(outputs []output) error {
	var errs []error
	for _, o := range outputs {
		if o.protected {
			errs = append(errs, build.CheckOverwrite(o.path))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	for _, o := range outputs {
		if err := build.WriteFile(o.path, o.data); err != nil {
			return err
		}
	}
	return nil
}

func runSecret(dir string, args []string, stdout, stderr io.Writer) int {
	const synopsis = "secret check [--secrets FILE] [SECRETS_REQUIRED]"
	if len(args) == 0 {
		fmt.Fprintf(stderr, "Usage: mantela-cli [-C DIR] %s\n", synopsis)
		return exitUsage
	}
	switch args[0] {
	case "check":
	case "gen", "set", "list":
		fmt.Fprintf(stderr, "mantela-cli secret: %s is not supported yet\n", args[0])
		return exitUsage
	default:
		fmt.Fprintf(stderr, "mantela-cli secret: unknown command: %s\n", args[0])
		return exitUsage
	}

	fs := flag.NewFlagSet("secret check", flag.ContinueOnError)
	secretsPath := fs.String("secrets", "", "secrets `FILE` (default: the one the generated pjsip.conf includes)")
	if code, ok := parseFlags(fs, args[1:], 1, synopsis, stderr); !ok {
		return code
	}

	var required []string
	path := *secretsPath
	var err error
	if fs.NArg() == 1 {
		required, path, err = requiredFromFile(fs.Arg(0), path, stderr)
	} else {
		required, path, err = requiredFromStation(dir, path, stderr)
	}
	if err != nil {
		return fail(stderr, err)
	}
	if err := checkSecrets(path, required, stderr); err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintln(stdout, "ok")
	return exitOK
}

// requiredFromStation returns the required templates and the secrets file of the station
// directory. secretsPath overrides the secrets file unless empty.
func requiredFromStation(dir, secretsPath string, stderr io.Writer) ([]string, string, error) {
	st, err := loadStation(dir, stderr)
	if err != nil {
		return nil, "", err
	}
	if secretsPath == "" {
		secretsPath = secrets.Resolve(st.Secrets)
	}
	return st.RequiredSecrets(), secretsPath, nil
}

// requiredFromFile returns the required templates in secrets.required, and the secrets file
// #included by the generated pjsip.conf next to it, so that a PBX without the station
// directory can be checked. secretsPath overrides the secrets file unless empty.
//
// It warns about generated files next to it that were edited by hand.
func requiredFromFile(file, secretsPath string, stderr io.Writer) ([]string, string, error) {
	required, err := secrets.ReadRequired(file)
	if err != nil {
		return nil, "", err
	}
	pjsip := filepath.Join(filepath.Dir(file), "pjsip.conf")
	for _, path := range []string{pjsip, filepath.Join(filepath.Dir(file), "extensions.conf")} {
		if err := build.CheckMark(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			warn(stderr, err.Error())
		}
	}
	if secretsPath == "" {
		included, ok, err := secrets.Included(pjsip)
		if err == nil && !ok {
			err = fmt.Errorf("%s: no #include of the secrets file", pjsip)
		}
		if err != nil {
			return nil, "", fmt.Errorf("%w; specify the secrets file with --secrets", err)
		}
		secretsPath = secrets.Resolve(included)
	}
	return required, secretsPath, nil
}

// checkSecrets checks that the secrets file at path has every required template.
func checkSecrets(path string, required []string, stderr io.Writer) error {
	// Asterisk fails to load pjsip.conf if the #included file does not exist, so the file
	// must be there even if no template is required.
	f, err := secrets.Load(path)
	if err != nil {
		return err
	}
	for _, line := range f.Includes {
		warn(stderr, fmt.Sprintf("%s: %s is not followed", path, line))
	}
	var errs []error
	for _, err := range f.Check(required) {
		errs = append(errs, fmt.Errorf("%s: %w", path, err))
	}
	return errors.Join(errs...)
}

// indent indents each line of a multi-line error.
func indent(err error) string {
	return "  " + strings.ReplaceAll(err.Error(), "\n", "\n  ")
}
