package albumparts

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func never(string, string) bool { return false }

func part(id string, tracks ...int) Part {
	p := Part{ID: id, Name: "Low Tide", Artist: "Dave", Credit: "Dave"}
	for _, n := range tracks {
		p.Songs = append(p.Songs, Song{Disc: 1, Track: n, Title: fmt.Sprint("Song ", n), Duration: float64(100 + 20*n)})
	}
	return p
}

func with(p Part, f func(*Part)) Part { f(&p); return p }

func TestUnions(t *testing.T) {
	of := func(certain bool, ids ...string) []Union { return []Union{{Parts: ids, Certain: certain}} }
	release := func(id string) func(*Part) { return func(p *Part) { p.Release, p.OwnRelease = id, true } }
	group := func(id, g string) func(*Part) {
		return func(p *Part) { p.Release, p.OwnRelease, p.Group = id, true, g }
	}
	cases := []struct {
		name  string
		parts []Part
		want  []Union
	}{
		{"complement each other, tagged alike", []Part{part("a", 1, 2), part("b", 3)}, of(true, "a", "b")},
		{"another album artist beside the same main one", []Part{part("a", 1), with(part("b", 2), func(p *Part) { p.Credit = "Dave feat. Mia" })}, of(false, "a", "b")},
		{"one edition", []Part{with(part("a", 1), release("r")), with(part("b", 2), release("r"))}, of(true, "a", "b")},
		{"two editions of one album, named differently", []Part{with(part("a", 1), group("r", "g")),
			with(part("b", 2), func(p *Part) { group("s", "g")(p); p.Name = "Low Tide (Deluxe)" })}, of(false, "a", "b")},
		{"an id only one has", []Part{with(part("a", 1), release("r")), part("b", 2)}, of(false, "a", "b")},
		{"an edition only found", []Part{with(part("a", 1), func(p *Part) { p.Release, p.Group = "r", "g" }), part("b", 2)}, of(true, "a", "b")},
		{"single and album of one name", []Part{with(part("a", 1), group("r", "g")), with(part("b", 2), group("s", "h"))}, nil},
		{"the same number", []Part{part("a", 1, 2), with(part("b", 2), func(p *Part) { p.Songs[0].Title = "Other" })}, nil},
		{"the same song under another number", []Part{part("a", 1, 2), with(part("b", 2), func(p *Part) { p.Songs[0].Track = 7 })}, nil},
		{"two songs of one name", []Part{part("a", 1, 2), with(part("b", 2), func(p *Part) { p.Songs[0].Track, p.Songs[0].Duration = 7, 30 })}, of(true, "a", "b")},
		{"samplers of one name", []Part{with(part("a", 1), func(p *Part) { p.Various = true }), with(part("b", 2), func(p *Part) { p.Various = true })}, nil},
		{"samplers of one edition", []Part{with(part("a", 1), func(p *Part) { p.Various = true; release("r")(p) }),
			with(part("b", 2), func(p *Part) { p.Various = true; release("r")(p) })}, of(true, "a", "b")},
		{"no names", []Part{{ID: "a"}, {ID: "b"}}, nil},
		{"one that only may belong does not keep a certain one out", []Part{part("a", 1, 2, 3),
			with(part("b", 4, 5), func(p *Part) { p.Version = "Deluxe" }), part("c", 4)}, of(true, "a", "c")},
		{"two certain ones and a doubtful third", []Part{part("a", 1, 2),
			with(part("b", 4), func(p *Part) { p.Version = "Deluxe" }), part("c", 3)}, of(false, "a", "b", "c")},
		{"the same place on a record", []Part{with(part("a", 0), func(p *Part) { p.Songs[0].Side = "A1" }),
			with(part("b", 0), func(p *Part) { p.Songs[0].Side, p.Songs[0].Title = "A1", "Other" })}, nil},
		{"two places on a record", []Part{with(part("a", 0), func(p *Part) { p.Songs[0].Side = "A1" }),
			with(part("b", 0), func(p *Part) { p.Songs[0].Side, p.Songs[0].Title = "B1", "Other" })}, of(true, "a", "b")},
		{"a copy beside two parts", []Part{part("a", 1, 2), part("b", 3), part("c", 3)}, of(true, "a", "b")},
	}
	for _, c := range cases {
		if got := Unions(c.parts, never); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if got := Unions([]Part{part("a", 1), part("b", 2)}, func(a, b string) bool { return a != b }); got != nil {
		t.Errorf("what was taken apart is joined again: %v", got)
	}
}

func TestALargeLibraryIsQuick(t *testing.T) {
	var parts []Part
	for i := range 40_000 {
		parts = append(parts, with(part(fmt.Sprint(i), i%9+1), func(p *Part) { p.Name = fmt.Sprint("Album ", i/2) }))
	}
	start := time.Now()
	if got := Unions(parts, never); len(got) < 15_000 {
		t.Errorf("%d unions", len(got))
	}
	// A fifth of a second, five in CI with -race and coverage. Comparing each
	// with each would take many minutes.
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("took %s", took)
	}
}
