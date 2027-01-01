//go:build integration

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// asteriskDir has the Dockerfile and releases.sha256, which lists the Asterisk releases to
// test with (the LTS versions in DESIGN.md) in the format of the .sha256 files in
// https://downloads.asterisk.org/pub/telephony/asterisk/releases/
const asteriskDir = "test/asterisk"

var releaseRe = regexp.MustCompile(`(?m)^([0-9a-f]{64})  asterisk-([0-9.]+)\.tar\.gz$`)

// asteriskImage returns the image of an Asterisk release, and builds it if there is none.
//
// The tag has a hash of asteriskDir, so the image is built again only when a file there
// changes. Building compiles Asterisk, which takes several minutes.
func asteriskImage(t *testing.T, version, sum string) string {
	t.Helper()
	image := "mantela-cli-test-asterisk:" + version + "-" + hashDir(t, asteriskDir)
	if exec.Command("docker", "image", "inspect", image).Run() == nil {
		return image
	}
	docker(t, "build", "--quiet", "--tag", image,
		"--build-arg", "ASTERISK_VERSION="+version,
		"--build-arg", "ASTERISK_SHA256="+sum,
		asteriskDir)
	return image
}

// hashDir returns a short hash of the names and contents of the files in dir.
func hashDir(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	for _, name := range listFiles(t, dir) {
		content := readFile(t, filepath.Join(dir, name))
		fmt.Fprintf(h, "%s %d\n%s", name, len(content), content)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// TestAsteriskLoad loads the generated config into a real Asterisk in Docker.
//
// /etc/asterisk is samples/pbx (the files the user writes), with the output for
// testdata/sample/station in mantela-cli/.
func TestAsteriskLoad(t *testing.T) {
	releases := releaseRe.FindAllStringSubmatch(readFile(t, filepath.Join(asteriskDir, "releases.sha256")), -1)
	if len(releases) == 0 {
		t.Fatal("no Asterisk releases to test with")
	}
	for _, r := range releases {
		sum, version := r[1], r[2]
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			image := asteriskImage(t, version, sum)

			t.Run("loads", func(t *testing.T) { t.Parallel(); testLoads(t, image) })
			t.Run("secrets file missing", func(t *testing.T) {
				t.Parallel()
				// Nothing in pjsip.conf is loaded
				testBadSecrets(t, image, "", "", nil)
			})
			t.Run("template missing", func(t *testing.T) {
				t.Parallel()
				// Asterisk stops reading at the section that needs the template, so 6002 and
				// everything after it is lost
				testBadSecrets(t, image, "[secret-6002]", "[secret-other]", []string{"6001"})
			})
			t.Run("password empty", func(t *testing.T) {
				t.Parallel()
				testBadSecrets(t, image, "change-me-6002", "", []string{"6001", "6003", "6009", "station-a"})
			})
		})
	}
}

// testLoads checks that Asterisk logs no error and has what the station directory defines.
func testLoads(t *testing.T, image string) {
	etc := asteriskConfig(t)
	if code, _, stderr := secretCheck(etc); code != exitOK {
		t.Fatalf("secret check failed: %s", stderr)
	}
	c := startAsterisk(t, image, etc)
	if problems := c.problems(t); len(problems) > 0 {
		t.Errorf("Asterisk logged problems:\n%s", strings.Join(problems, "\n"))
	}

	endpoints := c.cli(t, "pjsip show endpoints")
	for _, name := range []string{"6001", "6002", "6003", "6009", "station-a"} {
		if !regexp.MustCompile(`(?m)^ *Endpoint: +` + name + `[ /]`).MatchString(endpoints) {
			t.Errorf("no endpoint %s:\n%s", name, endpoints)
		}
	}
	for _, tt := range []struct {
		command string
		want    map[string]string // parameter -> value
	}{
		{"pjsip show endpoint 6001", map[string]string{
			"allow": "(alaw|ulaw|opus)", "aors": "6001", "auth": "6001", "context": "mantela-phones",
			"dtmf_mode": "inband", "language": "ja", "tone_zone": "jp", "transport": "transport-udp",
		}},
		{"pjsip show endpoint 6003", map[string]string{"allow": "(ulaw)", "t38_udptl": "true"}},
		{"pjsip show endpoint station-a", map[string]string{
			"allow": "(alaw|ulaw)", "outbound_auth": "station-a", "context": "mantela-from-station-a", "dtmf_mode": "rfc4733",
		}},
		{"pjsip show aor 6002", map[string]string{"max_contacts": "2"}},
		{"pjsip show aor station-a", map[string]string{"contact": "sip:192.0.2.10"}},
		// The password comes from the template in the secrets file
		{"pjsip show auth 6001", map[string]string{"auth_type": "userpass", "username": "6001", "password": "change-me-6001"}},
		{"pjsip show auth station-a", map[string]string{"username": "SIP-TRUNK-12345678", "password": "change-me-station-a"}},
		{"pjsip show registration station-a", map[string]string{
			"client_uri": "sip:SIP-TRUNK-12345678@192.0.2.10", "server_uri": "sip:192.0.2.10",
			"contact_user": "SIP-TRUNK-12345678", "outbound_auth": "station-a",
		}},
		{"pjsip show identify station-a", map[string]string{"endpoint": "station-a", "match": "192.0.2.10/255.255.255.255"}},
	} {
		out := c.cli(t, tt.command)
		for key, want := range tt.want {
			if !regexp.MustCompile(`(?m)^ *` + key + ` +: ` + regexp.QuoteMeta(want) + ` *$`).MatchString(out) {
				t.Errorf("%s: %s is not %q\n%s", tt.command, key, want, out)
			}
		}
	}
	for _, tt := range []struct{ command, want string }{
		{"dialplan show 6001@mantela-phones", "Dial(PJSIP/6001)"},
		{"dialplan show 3001234@mantela-phones", "Dial(PJSIP/${EXTEN:3}@station-a)"},
		{"dialplan show 6001@mantela-from-station-a", "Dial(PJSIP/6001)"},
		{"dialplan show 3001234@mantela-from-station-a", "There is no existence of"},
	} {
		if out := c.cli(t, tt.command); !strings.Contains(out, tt.want) {
			t.Errorf("%s: no %q\n%s", tt.command, tt.want, out)
		}
	}
}

// testBadSecrets checks what Asterisk loads with a broken secrets file, and that secret check
// finds it beforehand. It replaces old with new in the file, or removes the file if old is
// empty. wantAuths are the auth sections that are still loaded.
func testBadSecrets(t *testing.T, image, old, new string, wantAuths []string) {
	etc := asteriskConfig(t)
	path := filepath.Join(etc, "pjsip_secrets.conf")
	if old != "" {
		writeFile(t, path, strings.Replace(readFile(t, path), old, new, 1))
	} else if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := secretCheck(etc); code != exitError {
		t.Errorf("secret check passed\n%s", stderr)
	}
	c := startAsterisk(t, image, etc)
	if problems := c.problems(t); len(problems) == 0 {
		t.Error("Asterisk logged no problem")
	}
	var auths []string
	out := c.cli(t, "pjsip show auths")
	for _, m := range regexp.MustCompile(`(?m)^ *Auth: +([^</ ]+)/`).FindAllStringSubmatch(out, -1) {
		auths = append(auths, m[1])
	}
	if !slices.Equal(auths, wantAuths) {
		t.Errorf("auths loaded: %v, want %v\n%s", auths, wantAuths, out)
	}
}

// secretCheck runs secret check as on a PBX where etc is /etc/asterisk.
func secretCheck(etc string) (int, string, string) {
	return runCLI("secret", "check",
		"--secrets", filepath.Join(etc, "pjsip_secrets.conf"),
		filepath.Join(etc, "mantela-cli", "secrets.required"))
}

// asteriskConfig makes the files to put in /etc/asterisk.
func asteriskConfig(t *testing.T) string {
	t.Helper()
	etc := t.TempDir()
	if err := os.CopyFS(etc, os.DirFS("samples/pbx/etc/asterisk")); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCLI("-C", "testdata/sample/station", "build", "--asterisk", filepath.Join(etc, "mantela-cli")); code != exitOK {
		t.Fatalf("exit code %d\n%s", code, stderr)
	}
	return etc
}

type container string

// startAsterisk starts Asterisk with the files of etc and waits until it has booted.
// The files are copied, not mounted, because Docker may not share the temporary directory.
func startAsterisk(t *testing.T, image, etc string) container {
	t.Helper()
	// No network, so that the registration sends nothing
	id := strings.TrimSpace(docker(t, "create", "--network", "none", image))
	t.Cleanup(func() { docker(t, "rm", "--force", "--volumes", id) })
	docker(t, "cp", etc+"/.", id+":/etc/asterisk/")
	docker(t, "start", id)

	c := container(id)
	var out []byte
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		out, _ = exec.Command("docker", "exec", id, "asterisk", "-rx", "core waitfullybooted").CombinedOutput()
		if strings.Contains(string(out), "fully booted") {
			return c
		}
	}
	t.Fatalf("Asterisk did not boot: %s\n%s", out, docker(t, "logs", id))
	return ""
}

func (c container) cli(t *testing.T, command string) string {
	t.Helper()
	return docker(t, "exec", string(c), "asterisk", "-rx", command)
}

// problems returns the warnings and errors in the log, except that the registration gets no
// response, because the container has no network.
func (c container) problems(t *testing.T) []string {
	t.Helper()
	var problems []string
	for line := range strings.Lines(docker(t, "logs", string(c))) {
		if strings.Contains(line, "on registration attempt to") {
			continue
		}
		if strings.Contains(line, "ERROR[") || strings.Contains(line, "WARNING[") {
			problems = append(problems, strings.TrimSpace(line))
		}
	}
	return problems
}

// docker runs docker and returns its stdout and stderr.
func docker(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	cmd := exec.Command("docker", args...)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatal(fmt.Errorf("docker %s: %w\n%s", strings.Join(args, " "), err, out.String()))
	}
	return out.String()
}
