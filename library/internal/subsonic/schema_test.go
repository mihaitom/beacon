package subsonic

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Layer 1 of the compatibility checks (docs/plans/own-library.md,
// "Compatibility with Navidrome"): every JSON answer the suite receives
// through e.call is validated against the OpenSubsonic specification's
// schema of its method (testdata/opensubsonic). An "ok" answer against the
// success branch, a "failed" one against the failure branch, so a mismatch
// reads as what it is instead of as "neither branch matched".

// deviation is a place where Navidrome itself answers against the
// specification and the library answers as Navidrome does: apps are
// written against Navidrome's answers, not against the schema.
type deviation struct {
	method string // "" for every method
	at     string // the instance location, "*" for any one step
	why    string
}

// An album carries userRating 0 when unrated, the specification's minimum
// is 1: Navidrome 0.65 sends 0 for albums (its OpenSubsonicAlbumID3 has no
// omitempty), and leaves it out for artists and songs.
const unratedAlbum = "an unrated album has userRating 0, as in Navidrome"

var deviations = []deviation{
	{"", "album/userRating", unratedAlbum},
	{"", "*/album/*/userRating", unratedAlbum},
	{"getNowPlaying", "nowPlaying", "nowPlaying is {} with nobody playing, the specification requires entry: " +
		"Navidrome 0.65 answers {} (checked 2026-12-14)"},
}

// Methods that answer with a file; at most their failure is JSON.
var withoutSchema = map[string]string{
	"stream":             "audio, not JSON",
	"download":           "audio, not JSON",
	"getCoverArt":        "an image, not JSON",
	"getAvatar":          "an image, not JSON",
	"getTranscodeStream": "audio, not JSON",
}

type answerSchema struct {
	ok, failed *jsonschema.Schema
}

var (
	schemaMu       sync.Mutex
	schemaCompiler *jsonschema.Compiler
	schemaCache    = map[string]*answerSchema{}
	schemaPrinter  = message.NewPrinter(language.English)
)

func schemaDir() string {
	dir, err := filepath.Abs(filepath.Join("testdata", "opensubsonic"))
	if err != nil {
		panic(err)
	}
	return dir
}

func readJSON(t *testing.T, file string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return v
}

func dig(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// schemaFor follows the endpoint's description to the schema of its JSON
// answer: nil for a method the specification does not describe, or one
// that answers with something other than JSON.
func schemaFor(t *testing.T, method string) *answerSchema {
	t.Helper()
	schemaMu.Lock()
	defer schemaMu.Unlock()
	if s, ok := schemaCache[method]; ok {
		return s
	}
	root := schemaDir()
	if schemaCompiler == nil {
		schemaCompiler = jsonschema.NewCompiler()
		schemaCompiler.AssertFormat()
	}
	compile := func(file string) *jsonschema.Schema {
		s, err := schemaCompiler.Compile(file)
		if err != nil {
			t.Fatalf("schema %s: %v", file, err)
		}
		return s
	}
	endpoint := filepath.Join(root, "endpoints", method+".json")
	if _, err := os.Stat(endpoint); err != nil {
		schemaCache[method] = nil
		return nil
	}
	ep := readJSON(t, endpoint)
	op := dig(ep, "get")
	if op == nil {
		op = dig(ep, "post")
	}
	answer, base := dig(op, "responses", "200"), filepath.Dir(endpoint)
	if ref, ok := dig(answer, "$ref").(string); ok {
		file := filepath.Join(base, ref)
		answer, base = readJSON(t, file), filepath.Dir(file)
	}
	js := dig(answer, "content", "application/json", "schema")
	if js == nil {
		schemaCache[method] = nil
		return nil
	}
	s := &answerSchema{failed: compile(filepath.Join(root, "schemas", "SubsonicResponse", "SubsonicFailureResponse.json"))}
	if ref, ok := dig(js, "$ref").(string); ok {
		file := filepath.Join(base, ref)
		branches, _ := dig(readJSON(t, file), "properties", "subsonic-response", "oneOf").([]any)
		for _, b := range branches {
			if r, ok := dig(b, "$ref").(string); ok && !strings.Contains(r, "Failure") {
				s.ok = compile(filepath.Join(filepath.Dir(file), r))
			}
		}
	} else {
		// Described in place, as the inner object's properties.
		url := "file://" + filepath.ToSlash(filepath.Join(base, "inline-"+method+".json"))
		if err := schemaCompiler.AddResource(url, js); err != nil {
			t.Fatal(err)
		}
		s.ok = compile(url)
	}
	// Without a success branch (audio, pictures) only a failure is JSON.
	schemaCache[method] = s
	return s
}

// checkSchema fails the test when a JSON answer does not match the
// specification's schema of its method, deviations aside.
func checkSchema(t *testing.T, method string, body []byte) {
	t.Helper()
	s := schemaFor(t, method)
	if s == nil {
		return
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		return // not JSON: the caller says so
	}
	inner, _ := dig(doc, "subsonic-response").(map[string]any)
	if inner == nil {
		t.Errorf("%s: no subsonic-response", method)
		return
	}
	schema := s.ok
	if inner["status"] == "failed" {
		schema = s.failed
	}
	if schema == nil {
		t.Errorf("%s answers JSON, the specification only a file:\n%s", method, abbreviated(body))
		return
	}
	err = schema.Validate(inner)
	var ve *jsonschema.ValidationError
	if err == nil {
		return
	}
	if !errorsAs(err, &ve) {
		t.Fatal(err)
	}
	for _, leaf := range leaves(ve) {
		at := strings.Join(leaf.InstanceLocation, "/")
		if deviates(method, at) {
			continue
		}
		t.Errorf("%s does not answer as OpenSubsonic describes: at %q: %s\n%s", method, at,
			leaf.ErrorKind.LocalizedString(schemaPrinter), abbreviated(body))
	}
}

func errorsAs(err error, target **jsonschema.ValidationError) bool {
	ve, ok := err.(*jsonschema.ValidationError)
	*target = ve
	return ok
}

// leaves are the errors that say what is wrong, without the "allOf
// failed" above them.
func leaves(e *jsonschema.ValidationError) []*jsonschema.ValidationError {
	if len(e.Causes) == 0 {
		return []*jsonschema.ValidationError{e}
	}
	var out []*jsonschema.ValidationError
	for _, c := range e.Causes {
		out = append(out, leaves(c)...)
	}
	return out
}

func deviates(method, at string) bool {
	return slices.ContainsFunc(deviations, func(d deviation) bool {
		if d.method != "" && d.method != method {
			return false
		}
		ok, _ := path.Match(d.at, at)
		return ok
	})
}

func abbreviated(body []byte) string {
	if len(body) < 1500 {
		return string(body)
	}
	return string(body[:1500]) + "..."
}

func TestEveryMethodHasASchema(t *testing.T) {
	for method := range (&Server{}).routes() {
		if _, known := withoutSchema[method]; known {
			continue
		}
		if schemaFor(t, method) == nil {
			t.Errorf("%s has no answer schema in testdata/opensubsonic: "+
				"add it to withoutSchema with why", method)
		}
	}
}
