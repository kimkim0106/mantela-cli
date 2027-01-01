package main

import (
	"bytes"
	"flag"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kimkim0106/mantela-cli/internal/build"
	"github.com/kimkim0106/mantela-cli/internal/station"
)

var update = flag.Bool("update", false, "rewrite the golden files with the current output")

// TestGolden builds testdata/<name>/station and compares the output with testdata/<name>/want.
//
// If want/stderr exists, stderr (warnings) is compared too.
func TestGolden(t *testing.T) {
	cases, err := filepath.Glob("testdata/*/station")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no golden tests in testdata")
	}
	for _, stationDir := range cases {
		caseDir := filepath.Dir(stationDir)
		t.Run(filepath.Base(caseDir), func(t *testing.T) {
			out := t.TempDir()
			var stdout, stderr bytes.Buffer
			code := run([]string{"-C", stationDir, "build",
				"--mantela", filepath.Join(out, "mantela.json"),
				"--asterisk", filepath.Join(out, "asterisk"),
			}, &stdout, &stderr)
			if code != exitOK {
				t.Fatalf("exit code %d\nstderr:\n%s", code, stderr.String())
			}
			if stderr.Len() > 0 {
				if err := os.WriteFile(filepath.Join(out, "stderr"), stderr.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			want := filepath.Join(caseDir, "want")
			if *update {
				if err := os.RemoveAll(want); err != nil {
					t.Fatal(err)
				}
				if err := os.CopyFS(want, os.DirFS(out)); err != nil {
					t.Fatal(err)
				}
				return
			}
			compareDirs(t, want, out)
			validateSchema(t, filepath.Join(out, "mantela.json"))
		})
	}
}

// compareDirs checks that two directories have the same files with the same content.
func compareDirs(t *testing.T, want, got string) {
	t.Helper()
	wantFiles, gotFiles := listFiles(t, want), listFiles(t, got)
	if !slices.Equal(wantFiles, gotFiles) {
		t.Errorf("file lists differ\nwant: %v\ngot:  %v", wantFiles, gotFiles)
	}
	for _, name := range wantFiles {
		if !slices.Contains(gotFiles, name) {
			continue
		}
		w := readFile(t, filepath.Join(want, name))
		g := readFile(t, filepath.Join(got, name))
		if w != g {
			t.Errorf("%s differs\n--- want\n%s\n--- got\n%s", name, w, g)
		}
	}
}

func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		files = append(files, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// writeStation creates a station directory from files (path relative to the directory -> content).
func writeStation(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const minimalStation = `
[mantela-cli]
version = 1

[mantela]
version = "0.1.0"

[mantela.aboutMe]
identifier = "123e4567-e89b-12d3-a456-426614174000"
name = "Example Station"
preferredPrefix = ["200"]
`

const minimalProvider = `
name = "Station A"
prefix = "300"
identifier = "987fcdeb-51a2-43d1-9c4e-5a6b7c8d9e0f"
url = "https://station-a.example.org/.well-known/mantela.json"

[trunk]
mode = "register"
host = "192.0.2.10"
`

// TestBuildErrors checks that build stops with an error and writes nothing, and that check
// reports the same error.
func TestBuildErrors(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  string // substring expected in stderr
	}{
		{
			name:  "no station.toml",
			files: map[string]string{"extensions/6001.toml": `name = "a"`},
			want:  "station.toml not found",
		},
		{
			name:  "no [mantela-cli]",
			files: map[string]string{"station.toml": `[mantela]` + "\n" + `version = "0.1.0"`},
			want:  "[mantela-cli] is missing",
		},
		{
			name:  "no [mantela-cli] version",
			files: map[string]string{"station.toml": "[mantela-cli]\n"},
			want:  "[mantela-cli] version is missing",
		},
		{
			name:  "newer format version",
			files: map[string]string{"station.toml": "[mantela-cli]\nversion = 2\n"},
			want:  "use a newer mantela-cli",
		},
		{
			name: "aboutMe missing a required field",
			files: map[string]string{"station.toml": `
[mantela-cli]
version = 1
[mantela]
version = "0.1.0"
[mantela.aboutMe]
name = "Example Station"
`},
			want: "[mantela.aboutMe] identifier is required",
		},
		{
			name: "Mantela version is not 0.1.x",
			files: map[string]string{
				"station.toml": strings.Replace(minimalStation, `version = "0.1.0"`, `version = "0.2.0"`, 1),
			},
			want: `[mantela] version = "0.2.0" is not supported`,
		},
		{
			name: "kind = group not supported yet",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6000.toml": "name = \"全台\"\nkind = \"group\"\nmembers = [\"6001\"]\n",
			},
			want: `kind = "group" is not supported yet`,
		},
		{
			name: "mode = ip not supported yet",
			files: map[string]string{
				"station.toml":             minimalStation,
				"providers/station-c.toml": strings.Replace(minimalProvider, `"register"`, `"ip"`, 1),
			},
			want: `[trunk] mode = "ip" is not supported yet`,
		},
		{
			name: "register without host",
			files: map[string]string{
				"station.toml":             minimalStation,
				"providers/station-a.toml": strings.Replace(minimalProvider, `host = "192.0.2.10"`, "", 1),
			},
			want: `[trunk] host is required for mode = "register"`,
		},
		{
			name: "published extension without name",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6001.toml": `type = "phone"`,
			},
			want: "name is required for extensions published in Mantela",
		},
		{
			name: "published provider without url",
			files: map[string]string{
				"station.toml":             minimalStation,
				"providers/station-a.toml": strings.Replace(minimalProvider, `url = "https://station-a.example.org/.well-known/mantela.json"`, "", 1),
			},
			want: "url is required for providers published in Mantela",
		},
		{
			name: "duplicate extension identifier",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6001.toml": "name = \"a\"\nidentifier = \"A1B2C3D4\"\n",
				"extensions/6002.toml": "name = \"b\"\nidentifier = \"A1B2C3D4\"\n",
			},
			want: `identifier "A1B2C3D4" is also used in`,
		},
		{
			name: "duplicate provider prefix",
			files: map[string]string{
				"station.toml":             minimalStation,
				"providers/station-a.toml": minimalProvider,
				"providers/station-b.toml": strings.Replace(minimalProvider, "987fcdeb", "11111111", 1),
			},
			want: `prefix "300" is also used in`,
		},
		{
			name: "generated key set in [pjsip.*]",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6001.toml": "name = \"a\"\n[pjsip.endpoint]\naors = \"x\"\n",
			},
			want: "[pjsip.endpoint] aors is generated by mantela-cli and must not be set",
		},
		{
			name: "[pjsip.*] type not allowed for extensions",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6001.toml": "name = \"a\"\n[pjsip.registration]\nexpiration = 60\n",
			},
			want: "[pjsip.registration] is not allowed for extensions",
		},
		{
			name: "[pjsip.*] value type",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6001.toml": "name = \"a\"\n[pjsip.aor]\nmax_contacts = 1.5\n",
			},
			want: "[pjsip.aor] max_contacts must be",
		},
		{
			name: "password in [pjsip.auth]",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6001.toml": "name = \"a\"\n[pjsip.auth]\npassword = \"hunter2\"\n",
			},
			want: "[pjsip.auth] password must not be set",
		},
		{
			name: "generated key set in defaults.toml",
			files: map[string]string{
				"station.toml":  minimalStation,
				"defaults.toml": "[provider.pjsip.aor]\ncontact = \"sip:x\"\n",
			},
			want: "defaults.toml: [provider.pjsip.aor] contact is generated by mantela-cli and must not be set",
		},
		{
			name: "section type not allowed in defaults.toml",
			files: map[string]string{
				"station.toml":  minimalStation,
				"defaults.toml": "[extension.pjsip.identify]\nmatch = \"x\"\n",
			},
			want: "[extension.pjsip.identify] is not allowed for extensions",
		},
		{
			name: "unknown extension type",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6001.toml": "name = \"a\"\ntype = \"telephone\"\n",
			},
			want: `type = "telephone" is not a Mantela extension type`,
		},
		{
			name: "type = main without kind = group",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6000.toml": "name = \"a\"\ntype = \"main\"\n",
			},
			want: `type = "main" requires kind = "group"`,
		},
		{
			name: "extension identifier with a space",
			files: map[string]string{
				"station.toml":         minimalStation,
				"extensions/6001.toml": "name = \"a\"\nidentifier = \"A B\"\n",
			},
			want: `identifier "A B" must be printable ASCII`,
		},
		{
			name: "provider identifier not in ASCII",
			files: map[string]string{
				"station.toml":             minimalStation,
				"providers/station-a.toml": strings.Replace(minimalProvider, "987fcdeb", "局", 1),
			},
			want: "must be printable ASCII",
		},
		{
			name: "extension number that breaks the dialplan",
			files: map[string]string{
				"station.toml":           minimalStation,
				"extensions/6001,2.toml": `name = "a"`,
			},
			want: `extension number "6001,2" cannot be used in Asterisk config`,
		},
		{
			name: "prefix that is an extension pattern",
			files: map[string]string{
				"station.toml":             minimalStation,
				"providers/station-a.toml": strings.Replace(minimalProvider, `"300"`, `"3XX"`, 1),
			},
			want: `prefix "3XX" cannot be used in the outbound route`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeStation(t, tt.files)
			out := t.TempDir()
			var stdout, stderr bytes.Buffer
			code := run([]string{"-C", dir, "build",
				"--mantela", filepath.Join(out, "mantela.json"),
				"--asterisk", filepath.Join(out, "asterisk"),
			}, &stdout, &stderr)
			if code != exitError {
				t.Errorf("exit code %d, want %d", code, exitError)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr does not contain %q\nstderr:\n%s", tt.want, stderr.String())
			}
			if files := listFiles(t, out); len(files) > 0 {
				t.Errorf("files written despite the error: %v", files)
			}

			code, stdout2, stderr2 := runCLI("-C", dir, "check")
			if code != exitError || stdout2 != "" || stderr2 != stderr.String() {
				t.Errorf("check differs from build: exit code %d\nstdout:\n%s\nstderr:\n%s", code, stdout2, stderr2)
			}
		})
	}
}

// TestOverwriteProtection checks that files without the header and generated files edited
// by hand are not overwritten.
func TestOverwriteProtection(t *testing.T) {
	dir := writeStation(t, map[string]string{
		"station.toml":         minimalStation,
		"extensions/6001.toml": `name = "a"`,
	})
	buildTo := func(out string) (int, string) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"-C", dir, "build",
			"--mantela", filepath.Join(out, "mantela.json"),
			"--asterisk", filepath.Join(out, "asterisk"),
		}, &stdout, &stderr)
		return code, stderr.String()
	}

	t.Run("generated files can be overwritten", func(t *testing.T) {
		out := t.TempDir()
		for range 2 {
			if code, stderr := buildTo(out); code != exitOK {
				t.Fatalf("exit code %d\n%s", code, stderr)
			}
		}
	})

	t.Run("file without the header", func(t *testing.T) {
		out := t.TempDir()
		userConf := "[global]\ntype = global\n"
		writeFile(t, filepath.Join(out, "asterisk", "pjsip.conf"), userConf)
		code, stderr := buildTo(out)
		if code != exitError || !strings.Contains(stderr, "not generated by mantela-cli") {
			t.Fatalf("exit code %d\n%s", code, stderr)
		}
		if got := readFile(t, filepath.Join(out, "asterisk", "pjsip.conf")); got != userConf {
			t.Errorf("the user's file was rewritten:\n%s", got)
		}
		// If any file cannot be overwritten, no other output is written either
		if files := listFiles(t, out); !slices.Equal(files, []string{"asterisk/pjsip.conf"}) {
			t.Errorf("other outputs were written: %v", files)
		}
	})

	t.Run("generated file edited by hand", func(t *testing.T) {
		out := t.TempDir()
		if code, stderr := buildTo(out); code != exitOK {
			t.Fatalf("exit code %d\n%s", code, stderr)
		}
		path := filepath.Join(out, "asterisk", "extensions.conf")
		edited := readFile(t, path) + "exten => 9999,1,Hangup()\n"
		writeFile(t, path, edited)
		code, stderr := buildTo(out)
		if code != exitError || !strings.Contains(stderr, "edited by hand") {
			t.Fatalf("exit code %d\n%s", code, stderr)
		}
		if got := readFile(t, path); got != edited {
			t.Errorf("the edited file was rewritten")
		}
	})
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestMark checks that the hash in the header is the sha256 of the body after the header,
// the same scheme as the hand-written expected files in samples/out/asterisk.
func TestMark(t *testing.T) {
	for _, path := range []string{"samples/out/asterisk/pjsip.conf", "samples/out/asterisk/extensions.conf"} {
		if err := build.CheckOverwrite(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	data := string(build.WithMark("\n[a]\n"))
	if !strings.HasPrefix(data, build.MarkLine+"\n; sha256:") {
		t.Errorf("unexpected header:\n%s", data)
	}
}

// runCLI runs mantela-cli and returns the exit code, stdout and stderr.
func runCLI(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// TestCheck checks that check passes for the golden stations and prints their warnings.
func TestCheck(t *testing.T) {
	for _, name := range []string{"sample", "variations", "defaults"} {
		caseDir := filepath.Join("testdata", name)
		var warnings string
		if data, err := os.ReadFile(filepath.Join(caseDir, "want", "stderr")); err == nil {
			warnings = string(data)
		}
		code, stdout, stderr := runCLI("-C", filepath.Join(caseDir, "station"), "check")
		if code != exitOK || stdout != "ok\n" || stderr != warnings {
			t.Errorf("%s: exit code %d\nstdout:\n%s\nstderr:\n%s", name, code, stdout, stderr)
		}
	}
}

// TestGeneratedKeys checks that every key mantela-cli generates in pjsip.conf is rejected in
// [pjsip.*], so that the keys in internal/station and internal/build stay in sync.
func TestGeneratedKeys(t *testing.T) {
	files := map[string]string{
		"station.toml":             minimalStation,
		"extensions/6001.toml":     "name = \"a\"\n",
		"providers/station-a.toml": minimalProvider,
	}
	st, err := station.Load(writeStation(t, files))
	if err != nil {
		t.Fatal(err)
	}
	var file, typ string
	count := 0
	for line := range strings.Lines(build.PjsipConf(st)) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "[6001]"):
			file = "extensions/6001.toml"
		case strings.HasPrefix(line, "[station-a]"):
			file = "providers/station-a.toml"
		}
		key, value, ok := strings.Cut(line, " = ")
		if !ok || strings.HasPrefix(line, ";") {
			continue
		}
		if key == "type" {
			typ = value
		}
		if key == "context" { // a default the user may override
			continue
		}
		count++
		withKey := maps.Clone(files)
		withKey[file] += "\n[pjsip." + typ + "]\n" + key + " = \"x\"\n"
		want := "[pjsip." + typ + "] " + key + " is generated by mantela-cli"
		if code, _, stderr := runCLI("-C", writeStation(t, withKey), "check"); code != exitError || !strings.Contains(stderr, want) {
			t.Errorf("%s: [pjsip.%s] %s: exit code %d\n%s", file, typ, key, code, stderr)
		}
	}
	if count != 23 {
		t.Errorf("%d generated keys found, want 23", count)
	}
}

func TestBuildCheck(t *testing.T) {
	out := t.TempDir()
	dir := writeStation(t, map[string]string{
		"station.toml":         minimalStation,
		"extensions/6001.toml": `name = "a"`,
	})
	mantela := filepath.Join(out, "mantela.json")
	asterisk := filepath.Join(out, "asterisk")
	args := []string{"-C", dir, "build", "--mantela", mantela, "--asterisk", asterisk}
	check := func(wantCode int, wantOut, wantErr string) {
		t.Helper()
		before := listFiles(t, out)
		code, stdout, stderr := runCLI(append(args, "--check")...)
		if code != wantCode || stdout != wantOut || !strings.Contains(stderr, wantErr) || (wantErr == "") != (stderr == "") {
			t.Errorf("exit code %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		if after := listFiles(t, out); !slices.Equal(before, after) {
			t.Errorf("build --check changed the files: %v -> %v", before, after)
		}
	}
	line := func(path string) string { return "out of date: " + path + "\n" }
	pjsip := filepath.Join(asterisk, "pjsip.conf")
	extensions := filepath.Join(asterisk, "extensions.conf")
	required := filepath.Join(asterisk, "secrets.required")

	check(exitError, line(mantela)+line(pjsip)+line(extensions)+line(required), "") // not built yet
	if code, _, stderr := runCLI(args...); code != exitOK {
		t.Fatalf("exit code %d\n%s", code, stderr)
	}
	check(exitOK, "", "")

	writeFile(t, filepath.Join(dir, "extensions", "6001.toml"), "name = \"a\"\n[pjsip.aor]\nmax_contacts = 2\n")
	check(exitError, line(pjsip), "")

	if code, _, stderr := runCLI(args...); code != exitOK {
		t.Fatalf("exit code %d\n%s", code, stderr)
	}
	writeFile(t, extensions, readFile(t, extensions)+"; edited\n")
	check(exitError, line(extensions), "edited by hand")
}

func TestSecretCheck(t *testing.T) {
	const good = `
; a comment with [secret-6001]
[common](!)
password = from-base

[secret-6001](!)            ; comment
password = p\;w
[secret-trunk-station-a](!,common)
`
	tests := []struct {
		name    string
		secrets string
		want    []string // substrings expected in stderr (success if empty)
	}{
		{"all present", good, nil},
		{"password added later", strings.Replace(good, "password = p\\;w", "", 1) + "[secret-6001](+)\npassword => x\n", nil},
		{"missing", "[secret-6001](!)\npassword = hunter2\n", []string{"[secret-trunk-station-a](!) is missing"}},
		{"all missing", "", []string{"[secret-6001](!) is missing", "[secret-trunk-station-a](!) is missing"}},
		{"commented out", ";--\n" + good + "--;\n", []string{"[secret-6001](!) is missing"}},
		{"line comment that looks like a block", ";---- secrets ----\n" + good, nil},
		{"not a template", strings.Replace(good, "[secret-6001](!)", "[secret-6001]", 1), nil},
		{"no password", strings.Replace(good, "password = p\\;w", "password =", 1), []string{"[secret-6001](!) has no password"}},
		{"commented password", strings.Replace(good, "password = p\\;w", "password = ;x", 1), []string{"[secret-6001](!) has no password"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			path := filepath.Join(tmp, "pjsip_secrets.conf")
			writeFile(t, path, tt.secrets)
			dir := writeStation(t, map[string]string{
				"station.toml":             minimalStation + "\n[asterisk]\nsecrets = \"" + path + "\"\n",
				"extensions/6001.toml":     `name = "a"`,
				"providers/station-a.toml": minimalProvider,
			})
			out := filepath.Join(tmp, "out")
			if code, _, stderr := runCLI("-C", dir, "build", "--asterisk", out); code != exitOK {
				t.Fatalf("exit code %d\n%s", code, stderr)
			}
			required := filepath.Join(out, "secrets.required")
			for _, args := range [][]string{
				{"-C", dir, "secret", "check"},                    // in the station directory
				{"secret", "check", required},                     // on a PBX without it
				{"secret", "check", "--secrets", path, required},  // explicit secrets file
				{"-C", dir, "secret", "check", "--secrets", path}, // the same in the station directory
			} {
				code, stdout, stderr := runCLI(args...)
				if len(tt.want) == 0 {
					if code != exitOK || stdout != "ok\n" || stderr != "" {
						t.Errorf("%q: exit code %d\n%s%s", args, code, stdout, stderr)
					}
					continue
				}
				if code != exitError {
					t.Errorf("%q: exit code %d, want %d", args, code, exitError)
				}
				for _, want := range tt.want {
					if !strings.Contains(stderr, want) {
						t.Errorf("%q: stderr does not contain %q\n%s", args, want, stderr)
					}
				}
				if strings.Contains(stderr, "hunter2") {
					t.Errorf("%q: a password is shown\n%s", args, stderr)
				}
			}
		})
	}
}

// TestSecretCheckFiles checks the cases about the files themselves.
func TestSecretCheckFiles(t *testing.T) {
	out := t.TempDir()
	dir := writeStation(t, map[string]string{
		"station.toml":         minimalStation + "\n[asterisk]\nsecrets = \"" + filepath.Join(out, "none.conf") + "\"\n",
		"extensions/6001.toml": `name = "a"`,
	})
	if code, _, stderr := runCLI("-C", dir, "build", "--asterisk", out); code != exitOK {
		t.Fatalf("exit code %d\n%s", code, stderr)
	}
	required := filepath.Join(out, "secrets.required")
	expect := func(wantCode int, want string, args ...string) {
		t.Helper()
		code, _, stderr := runCLI(append([]string{"secret", "check"}, args...)...)
		if code != wantCode || !strings.Contains(stderr, want) {
			t.Errorf("%q: exit code %d\n%s", args, code, stderr)
		}
	}
	expect(exitError, "none.conf", required) // the secrets file does not exist

	good := filepath.Join(out, "good.conf")
	writeFile(t, good, "#include other.conf\n[secret-6001](!)\npassword = x\n")
	expect(exitOK, "#include other.conf is not followed", "--secrets", good, required)

	pjsip := filepath.Join(out, "pjsip.conf")
	writeFile(t, pjsip, readFile(t, pjsip)+"; edited\n")
	expect(exitOK, "edited by hand", "--secrets", good, required)

	if err := os.Remove(pjsip); err != nil {
		t.Fatal(err)
	}
	expect(exitError, "specify the secrets file with --secrets", required)
}

func TestUsage(t *testing.T) {
	tests := []struct {
		args []string
		code int
	}{
		{nil, exitUsage},
		{[]string{"unknown"}, exitUsage},
		{[]string{"build"}, exitUsage}, // no output specified
		{[]string{"build", "extra"}, exitUsage},
		{[]string{"check", "extra"}, exitUsage},
		{[]string{"secret"}, exitUsage},
		{[]string{"secret", "gen"}, exitUsage},
		{[]string{"secret", "check", "a", "b"}, exitUsage},
		{[]string{"secret", "check", "-h"}, exitOK},
		{[]string{"-h"}, exitOK},
	}
	for _, tt := range tests {
		var stdout, stderr bytes.Buffer
		if code := run(tt.args, &stdout, &stderr); code != tt.code {
			t.Errorf("run(%q) = %d, want %d\n%s", tt.args, code, tt.code, stderr.String())
		}
	}
}
