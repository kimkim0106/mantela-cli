package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/kimkim0106/mantela-cli/internal/build"
	"github.com/kimkim0106/mantela-cli/internal/station"
)

const schemaDir = "testdata/mantela-schema/0.1.x"

// mantelaSchema compiles the official schema from the copies in testdata.
func mantelaSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	files, err := filepath.Glob(filepath.Join(schemaDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		doc := readJSON(t, file)
		if err := c.AddResource(doc.(map[string]any)["$id"].(string), doc); err != nil {
			t.Fatal(err)
		}
	}
	// The URL put in $schema of mantela.json must be the one the schema is published at
	sch, err := c.Compile(build.SchemaURL("0.1.0"))
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

func readJSON(t *testing.T, path string) any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return doc
}

func validateSchema(t *testing.T, path string) {
	t.Helper()
	if err := mantelaSchema(t).Validate(readJSON(t, path)); err != nil {
		t.Errorf("%s does not match the Mantela schema:\n%v", path, err)
	}
}

// TestSchemaAgreement checks that the hand-written rules in internal/station agree with the
// official schema: what one rejects, the other rejects too.
//
// Each case adds lines to [mantela.aboutMe] or to an extension.
func TestSchemaAgreement(t *testing.T) {
	tests := []struct {
		name      string
		aboutMe   string
		extension string
		valid     bool
	}{
		{"base", "", "", true},
		{"all fields", `
sipUri = ["sip:pbx.example.net"]
sipUsername = "u"
sipPassword = "p"
sipServer = "pbx.example.net"
sipPort = "5060"
unavailable = true
image = "https://example.net/a.png"
geolocationCoordinates = { latitude = -90, longitude = 180.0, altitude = -1.5, accuracy = 0, altitudeAccuracy = 3 }
`, "", true},
		{"unknown field", `x-new = { a = [1, "b"] }`, "", true},
		{"sipUri is a string", `sipUri = "sip:pbx.example.net"`, "", false},
		{"sipUri element", `sipUri = [5060]`, "", false},
		{"sipPort is a number", `sipPort = 5060`, "", false},
		{"sipUsername", `sipUsername = 1`, "", false},
		{"sipPassword", `sipPassword = 1`, "", false},
		{"sipServer", `sipServer = 1`, "", false},
		{"image", `image = true`, "", false},
		{"unavailable is a string", `unavailable = "true"`, "", false},
		{"geolocationCoordinates is an array", `geolocationCoordinates = [35.68, 139.76]`, "", false},
		{"latitude missing", `geolocationCoordinates = { longitude = 139.76 }`, "", false},
		{"longitude missing", `geolocationCoordinates = { latitude = 35.68 }`, "", false},
		{"latitude out of range", `geolocationCoordinates = { latitude = 90.1, longitude = 0 }`, "", false},
		{"longitude out of range", `geolocationCoordinates = { latitude = 0, longitude = -181 }`, "", false},
		{"latitude is a string", `geolocationCoordinates = { latitude = "0", longitude = 0 }`, "", false},
		{"altitude is a string", `geolocationCoordinates = { latitude = 0, longitude = 0, altitude = "0" }`, "", false},
		{"accuracy negative", `geolocationCoordinates = { latitude = 0, longitude = 0, accuracy = -1 }`, "", false},
		{"altitudeAccuracy negative", `geolocationCoordinates = { latitude = 0, longitude = 0, altitudeAccuracy = -1 }`, "", false},
		{"extension identifier", "", `identifier = "A B"`, false},
		{"extension type", "", `type = "telephone"`, false},
		{"alias without transferTo", "", `type = "alias"`, false},
		{"main without transferTo", "", `type = "main"`, false},
		{"switchboard without transferTo", "", `type = "switchboard"`, false},
	}
	for _, typ := range []string{
		"application", "cellphone", "conference", "dialphone", "fax", "information", "modem",
		"music", "other", "phone", "pushphone", "reserved", "smartphone", "unknown", "unused",
	} {
		tests = append(tests, struct {
			name      string
			aboutMe   string
			extension string
			valid     bool
		}{"type " + typ, "", `type = "` + typ + `"`, true})
	}

	sch := mantelaSchema(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeStation(t, map[string]string{
				"station.toml":             minimalStation + tt.aboutMe,
				"extensions/6001.toml":     "name = \"a\"\n" + tt.extension,
				"providers/station-a.toml": minimalProvider,
			})
			st, err := station.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			// Generate without validating, to see what the schema says about it
			data, err := build.MantelaJSON(st)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "mantela.json")
			writeFile(t, path, string(data))
			if err := sch.Validate(readJSON(t, path)); (err == nil) != tt.valid {
				t.Errorf("schema: valid = %v, want %v\n%v", err == nil, tt.valid, err)
			}
			if err := st.Validate(); (err == nil) != tt.valid {
				t.Errorf("check: valid = %v, want %v\n%v", err == nil, tt.valid, err)
			}
		})
	}
}
