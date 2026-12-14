package compat

import (
	"encoding/json"
	"slices"
	"testing"
)

// The comparing runs only with Docker; a fault in it would report two
// different answers as the same, so it is held here on every run.

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func paths(ds []difference) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.at)
	}
	return out
}

func TestDiffFindsEveryKindOfDifference(t *testing.T) {
	cases := []struct {
		name, want, got string
		at              []string
	}{
		{"the same", `{"a":1,"b":[1,2],"c":{"d":"x"}}`, `{"c":{"d":"x"},"b":[1,2],"a":1}`, nil},
		{"a value", `{"a":1}`, `{"a":2}`, []string{"a"}},
		{"a type", `{"a":1}`, `{"a":"1"}`, []string{"a"}},
		{"absent here", `{"a":1}`, `{}`, []string{"a"}},
		{"absent there", `{}`, `{"a":1}`, []string{"a"}},
		{"an object for a list", `{"a":[1]}`, `{"a":{"x":1}}`, []string{"a"}},
		{"null for a list", `{"a":[]}`, `{"a":null}`, []string{"a"}},
		{"a plain list shorter", `{"a":[1,2]}`, `{"a":[1]}`, []string{"a"}},
		{"a plain list longer", `{"a":[1]}`, `{"a":[1,2]}`, []string{"a"}},
		{"a plain list's item", `{"a":[1,2]}`, `{"a":[1,3]}`, []string{"a/1"}},
		{"a plain list's order", `{"a":[1,2]}`, `{"a":[2,1]}`, []string{"a/0", "a/1"}},
		{"deep down", `{"a":{"b":{"c":[{"d":1}]}}}`, `{"a":{"b":{"c":[{"d":2}]}}}`, []string{"a/b/c/0/d"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := paths(diff("", decode(t, c.want), decode(t, c.got))); !slices.Equal(got, c.at) {
				t.Errorf("differences at %q, want %q", got, c.at)
			}
		})
	}
}

func TestListsOfNamedItemsAreComparedItemByItem(t *testing.T) {
	cases := []struct {
		name, want, got string
		at              []string
	}{
		{"by id, reordered", `[{"id":"a","v":1},{"id":"b","v":2}]`, `[{"id":"b","v":2},{"id":"a","v":1}]`,
			[]string{"x/(order)"}},
		{"by id, one changed", `[{"id":"a","v":1},{"id":"b","v":2}]`, `[{"id":"a","v":1},{"id":"b","v":3}]`,
			[]string{"x/b/v"}},
		{"one missing", `[{"id":"a"},{"id":"b"}]`, `[{"id":"a"}]`, []string{"x/(order)"}},
		{"one too many", `[{"id":"a"}]`, `[{"id":"a"},{"id":"b"}]`, []string{"x/(order)"}},
		{"by name", `[{"name":"a","v":1}]`, `[{"name":"a","v":2}]`, []string{"x/a/v"}},
		{"by value", `[{"value":"Rock","n":1}]`, `[{"value":"Rock","n":2}]`, []string{"x/Rock/n"}},
		{"a bookmark by its song", `[{"entry":{"id":"a"},"position":1},{"entry":{"id":"b"},"position":2}]`,
			`[{"entry":{"id":"b"},"position":2},{"entry":{"id":"a"},"position":3}]`, []string{"x/(order)", "x/a/position"}},
		// Not named once each: item by item, in place.
		{"a name twice", `[{"id":"a","v":1},{"id":"a","v":2}]`, `[{"id":"a","v":2},{"id":"a","v":1}]`,
			[]string{"x/0/v", "x/1/v"}},
		{"one unnamed", `[{"id":"a"},{"v":1}]`, `[{"id":"a"},{"v":2}]`, []string{"x/1/v"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := paths(diff("x", decode(t, c.want), decode(t, c.got))); !slices.Equal(got, c.at) {
				t.Errorf("differences at %q, want %q", got, c.at)
			}
		})
	}
}

func TestASingleItemIsNamedInThePath(t *testing.T) {
	want := decode(t, `{"song":{"id":"song:A","bitDepth":16},"user":{"id":"7","x":1}}`)
	got := decode(t, `{"song":{"id":"song:A","bitDepth":0},"user":{"id":"7","x":2}}`)
	if at := paths(diff("", want, got)); !slices.Equal(at, []string{"song/song:A/bitDepth", "user/x"}) {
		t.Errorf("differences at %q", at)
	}
}

func TestNormalisingDropsWhatAlwaysDiffersAndNamesTheIDs(t *testing.T) {
	s := &server{symbols: map[string]string{"x1": "song:One", "x2": "album:Two"}}
	got := s.normalise(decode(t, `{"id":"x1","albumId":"x2","coverArt":"x1","created":"now","starred":"2026-01-01T00:00:00Z","played":"",
		"roles":["maincredit","albumartist","artist"],"title":"x1 is not an id","child":[{"id":"x2","path":"a/b"}]}`))
	want := decode(t, `{"id":"song:One","albumId":"album:Two","starred":"(a time)","played":"",
		"roles":["albumartist","artist","maincredit"],"title":"x1 is not an id","child":[{"id":"album:Two"}]}`)
	if d := diff("", want, got); len(d) > 0 {
		t.Errorf("normalised: %v", d)
	}
}

func TestOnlyTheDeliberateDifferencesAreLetThrough(t *testing.T) {
	cases := []struct {
		method, at string
		let        bool
	}{
		{"getUser", "user/shareRole", true},
		{"getUser", "user/adminRole", false},
		{"getArtist", "user/shareRole", false},
		{"search3", "searchResult3/song/(order)", true},
		{"search3", "searchResult3/song/song:A/title", false},
		{"getAlbum", "searchResult3/song/(order)", false},
		// "**/" at any depth, only for the item named.
		{"getSong", "song/song:TC AAC Track/bitDepth", true},
		{"getAlbum", "album/album:X/song/song:TC AAC Track/bitDepth", true},
		{"getSong", "song/song:TC FLAC Standard/bitDepth", false},
		{"getSong", "song/song:TC AAC Track/bitRate", false},
		{"getSong", "song/song:TC AAC Track/bitDepth/more", false},
	}
	for _, c := range cases {
		if got := isDeliberate(c.method, c.at); got != c.let {
			t.Errorf("%s %s: let through %v, want %v", c.method, c.at, got, c.let)
		}
	}
	for _, d := range deliberate {
		if d.why == "" {
			t.Errorf("%s %s: no reason given", d.method, d.at)
		}
	}
}
