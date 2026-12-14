package subsonic

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// Layer 2 of the compatibility checks (docs/plans/own-library.md,
// "Compatibility with Navidrome"): each of Navidrome's response snapshots
// (testdata/navidrome-snapshots) is read into the library's response types
// and written out again. What the specification leaves open, Navidrome's
// snapshots answer: element or attribute, an empty list sent or left out,
// number or string. A difference is a field the library lacks, leaves out
// where Navidrome sends it, sends where Navidrome leaves it out, or types
// differently.

// notSnapshotted are the snapshots of what the library deliberately does
// not answer, with why.
var notSnapshotted = map[string]string{
	"Shares with data":                 "share links come in phase 7",
	"Shares with only required fields": "share links come in phase 7",
	"Shares without data":              "share links come in phase 7",
}

// snapshotDeviations are differences kept on purpose, by snapshot and
// path ("*" for any one step), with why.
var snapshotDeviations = map[string][]deviation{}

const snapshotDir = "testdata/navidrome-snapshots"

func TestTheResponseTypesHoldWhatNavidromeSends(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(snapshotDir, "Responses *"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no snapshots: %v", err)
	}
	for _, file := range files {
		base := filepath.Base(file)
		name := strings.TrimSuffix(strings.TrimPrefix(base, "Responses "), filepath.Ext(base))
		name = strings.TrimSuffix(name, " should match ")
		kind := strings.TrimPrefix(filepath.Ext(base), ".")
		if _, skip := notSnapshotted[name]; skip {
			continue
		}
		t.Run(name+" "+kind, func(t *testing.T) {
			golden, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var diffs []string
			if kind == "JSON" {
				diffs = jsonRoundTrip(golden)
			} else {
				diffs = xmlRoundTrip(golden)
			}
			for _, d := range diffs {
				if !slices.ContainsFunc(snapshotDeviations[name], func(dv deviation) bool {
					ok, _ := filepathMatch(dv.at, strings.SplitN(d, ":", 2)[0])
					return ok
				}) {
					t.Error(d)
				}
			}
		})
	}
}

func filepathMatch(pattern, at string) (bool, error) {
	return filepath.Match(pattern, at)
}

// jsonRoundTrip reads Navidrome's JSON into Response and compares what
// comes out with it.
func jsonRoundTrip(golden []byte) []string {
	var resp Response
	dec := json.NewDecoder(bytes.NewReader(golden))
	if err := dec.Decode(&resp); err != nil {
		return []string{"(whole): does not read: " + err.Error()}
	}
	ours, err := json.Marshal(&resp)
	if err != nil {
		return []string{"(whole): does not write: " + err.Error()}
	}
	var want, got any
	json.Unmarshal(golden, &want)
	json.Unmarshal(ours, &got)
	return diffValues("", want, got)
}

func diffValues(at string, want, got any) []string {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: Navidrome %s, ours %s", at, show(want), show(got))}
		}
		var out []string
		keys := map[string]bool{}
		for k := range w {
			keys[k] = true
		}
		for k := range g {
			keys[k] = true
		}
		for _, k := range sortedKeys(keys) {
			sub := strings.TrimPrefix(at+"/"+k, "/")
			wv, inW := w[k]
			gv, inG := g[k]
			switch {
			case !inG:
				out = append(out, fmt.Sprintf("%s: Navidrome sends %s, ours leaves it out", sub, show(wv)))
			case !inW:
				out = append(out, fmt.Sprintf("%s: Navidrome leaves it out, ours sends %s", sub, show(gv)))
			default:
				out = append(out, diffValues(sub, wv, gv)...)
			}
		}
		return out
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return []string{fmt.Sprintf("%s: Navidrome %s, ours %s", at, show(want), show(got))}
		}
		var out []string
		for i := range w {
			out = append(out, diffValues(fmt.Sprintf("%s/%d", at, i), w[i], g[i])...)
		}
		return out
	default:
		if !reflect.DeepEqual(want, got) {
			return []string{fmt.Sprintf("%s: Navidrome %s, ours %s", at, show(want), show(got))}
		}
		return nil
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func show(v any) string {
	b, _ := json.Marshal(v)
	if len(b) > 120 {
		return string(b[:120]) + "..."
	}
	return string(b)
}

// node is an XML element as compared: name, attributes, text, children.
type node struct {
	name     string
	attrs    map[string]string
	text     string
	children []*node
}

func parseXML(b []byte) (*node, error) {
	dec := xml.NewDecoder(bytes.NewReader(b))
	var stack []*node
	var root *node
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return root, nil
		}
		if err != nil {
			return nil, err
		}
		switch tk := tok.(type) {
		case xml.StartElement:
			n := &node{name: tk.Name.Local, attrs: map[string]string{}}
			for _, a := range tk.Attr {
				if a.Name.Local == "xmlns" || a.Name.Space == "xmlns" {
					continue
				}
				n.attrs[a.Name.Local] = a.Value
			}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			} else {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text += strings.TrimSpace(string(tk))
			}
		}
	}
}

// xmlRoundTrip reads Navidrome's XML into Response and compares what
// comes out with it.
func xmlRoundTrip(golden []byte) []string {
	var resp Response
	if err := xml.Unmarshal(golden, &resp); err != nil {
		return []string{"(whole): does not read: " + err.Error()}
	}
	ours, err := xml.Marshal(&resp)
	if err != nil {
		return []string{"(whole): does not write: " + err.Error()}
	}
	want, err := parseXML(golden)
	if err != nil {
		return []string{"(whole): golden does not parse: " + err.Error()}
	}
	got, err := parseXML(ours)
	if err != nil {
		return []string{"(whole): ours does not parse: " + err.Error()}
	}
	return diffNodes(want.name, want, got)
}

func diffNodes(at string, want, got *node) []string {
	var out []string
	if want.name != got.name {
		return []string{fmt.Sprintf("%s: Navidrome <%s>, ours <%s>", at, want.name, got.name)}
	}
	keys := map[string]bool{}
	for k := range want.attrs {
		keys[k] = true
	}
	for k := range got.attrs {
		keys[k] = true
	}
	for _, k := range sortedKeys(keys) {
		wv, inW := want.attrs[k]
		gv, inG := got.attrs[k]
		switch {
		case !inG:
			out = append(out, fmt.Sprintf("%s/@%s: Navidrome sends %q, ours leaves it out", at, k, wv))
		case !inW:
			out = append(out, fmt.Sprintf("%s/@%s: Navidrome leaves it out, ours sends %q", at, k, gv))
		case wv != gv:
			out = append(out, fmt.Sprintf("%s/@%s: Navidrome %q, ours %q", at, k, wv, gv))
		}
	}
	if want.text != got.text {
		out = append(out, fmt.Sprintf("%s: text Navidrome %q, ours %q", at, want.text, got.text))
	}
	// Elements of different names may come in any order; those of one name
	// keep theirs.
	byName := func(n *node) (map[string][]*node, []string) {
		m := map[string][]*node{}
		var order []string
		for _, c := range n.children {
			if _, seen := m[c.name]; !seen {
				order = append(order, c.name)
			}
			m[c.name] = append(m[c.name], c)
		}
		return m, order
	}
	w, order := byName(want)
	g, gotOrder := byName(got)
	for _, name := range gotOrder {
		if _, ok := w[name]; !ok {
			order = append(order, name)
		}
	}
	for _, name := range order {
		ws, gs := w[name], g[name]
		for i := 0; i < max(len(ws), len(gs)); i++ {
			sub := fmt.Sprintf("%s/%s[%d]", at, name, i)
			switch {
			case i >= len(gs):
				out = append(out, sub+": Navidrome sends it, ours leaves it out")
			case i >= len(ws):
				out = append(out, sub+": Navidrome leaves it out, ours sends it")
			default:
				out = append(out, diffNodes(sub, ws[i], gs[i])...)
			}
		}
	}
	return out
}
