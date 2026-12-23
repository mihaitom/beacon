// Package albumparts tells which albums are likely parts of one: its songs
// scattered over folders, or tagged as different editions of it. One set of
// rules for the import folder (importing) and for tagging many albums
// (tagbulk).
package albumparts

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/tags"
)

var discSuffix = regexp.MustCompile(`(?i)[\s,:-]*[(\[]?\b(?:cd|dis[ck])\s*\d+\b[)\]]?\s*$`)

// WithoutDisc is an album's name without the disc some rippers put behind it.
func WithoutDisc(album string) string {
	if s := strings.TrimSpace(discSuffix.ReplaceAllString(album, "")); s != "" {
		return s
	}
	return strings.TrimSpace(album)
}

// Song is what tells a song from the others on an album.
type Song struct {
	Disc, Track int    // 0 for none
	Side        string // "A1", where Track is 0
	Title       string
	Duration    float64 // seconds, 0 for unknown
}

// Part is an album as it is now. Empty is not known.
type Part struct {
	ID         string
	Name       string // without a disc behind it
	Artist     string // tags.MainArtist
	Credit     string // the album artist in full
	Version    string
	Release    string // MusicBrainz' id, where all its songs that have one agree
	OwnRelease bool   // Release is in the tags of all its songs, not only found
	Group      string // the release group's, likewise
	// Various: several artists and none that is the album's.
	Various bool
	Songs   []Song
}

// Union are parts that may be one album.
type Union struct {
	Parts []string // ids, sorted
	// Certain: a library groups them as one album by their tags as they are.
	// Otherwise a release that holds all of their songs has to show it.
	Certain bool
}

// Unions finds them. apart says of two parts that somebody took them apart.
// Each part is in one union at most.
func Unions(parts []Part, apart func(a, b string) bool) []Union {
	// Compared are only those that share a name: a library has thousands.
	near := map[string][]int{}
	for i, p := range parts {
		for _, k := range keys(p) {
			near[k] = append(near[k], i)
		}
	}
	order := make([]int, len(parts))
	for i := range order {
		order[i] = i
	}
	// The largest first: it is the album, the others are what it lacks.
	slices.SortFunc(order, func(a, b int) int {
		return cmp.Or(cmp.Compare(len(parts[b].Songs), len(parts[a].Songs)), cmp.Compare(parts[a].ID, parts[b].ID))
	})
	rank := make([]int, len(parts))
	for at, i := range order {
		rank[i] = at
	}
	keep := func(i, o int) bool {
		return akin(parts[i], parts[o]) && !overlap(parts[i], parts[o]) && !apart(parts[i].ID, parts[o].ID)
	}
	every := func(in, others []int, f func(i, o int) bool) bool {
		return !slices.ContainsFunc(in, func(i int) bool {
			return slices.ContainsFunc(others, func(o int) bool { return !f(i, o) })
		})
	}
	// What is certain first, or a part that only may belong to one of two
	// would keep the other out.
	sure := make([][]int, len(parts)) // by its first part
	of := make([]int, len(parts))
	for i := range of {
		of[i] = -1
	}
	joined := func(in []int, f func(in, others []int) bool) []int {
		var beside []int
		for _, i := range in {
			for _, k := range keys(parts[i]) {
				beside = append(beside, near[k]...)
			}
		}
		slices.SortFunc(beside, func(a, b int) int { return rank[a] - rank[b] })
		for _, o := range slices.Compact(beside) {
			others := []int{o}
			if of[o] >= 0 {
				others = sure[of[o]]
			}
			if !slices.Contains(in, o) && f(in, others) {
				in = append(slices.Clip(in), others...)
			}
		}
		return in
	}
	for _, first := range order {
		if of[first] >= 0 {
			continue
		}
		in := joined([]int{first}, func(in, others []int) bool {
			return len(others) == 1 && of[others[0]] < 0 && every(in, others, func(i, o int) bool { return together(parts[i], parts[o]) && keep(i, o) })
		})
		for _, i := range in {
			of[i] = first
		}
		sure[first] = in
	}
	var out []Union
	done := make([]bool, len(parts))
	for _, first := range order {
		if of[first] != first || done[first] {
			continue
		}
		in := joined(sure[first], func(in, others []int) bool {
			return !done[of[others[0]]] && every(in, others, keep)
		})
		for _, i := range in {
			done[of[i]] = true
		}
		if len(in) == 1 {
			continue
		}
		u := Union{Certain: len(in) == len(sure[first])}
		for _, i := range in {
			u.Parts = append(u.Parts, parts[i].ID)
		}
		slices.Sort(u.Parts)
		out = append(out, u)
	}
	return out
}

func keys(p Part) []string {
	var out []string
	if p.Group != "" {
		out = append(out, "group:"+p.Group)
	}
	if p.Release != "" {
		out = append(out, "release:"+p.Release)
	}
	if name := nameKey(p); name != "" {
		out = append(out, name)
	}
	return out
}

// nameKey is "" for one whose name says nothing: "Greatest Hits" of nobody
// in particular is on thousands of samplers.
func nameKey(p Part) string {
	name, artist := tags.Fold(p.Name), tags.Fold(p.Artist)
	if name == "" || artist == "" || p.Various {
		return ""
	}
	return "name:" + artist + "\x1f" + name
}

// akin: they may be the same album. A single and the album named after it
// are two release groups, and never are.
func akin(a, b Part) bool {
	if a.Release != "" && a.Release == b.Release {
		return true
	}
	if a.Group != "" && b.Group != "" {
		return a.Group == b.Group
	}
	name := nameKey(a)
	return name != "" && name == nameKey(b)
}

// together is what a library makes one album of (store.albumKey).
func together(a, b Part) bool {
	if a.OwnRelease || b.OwnRelease {
		return a.OwnRelease && b.OwnRelease && a.Release == b.Release
	}
	// Found by a search alone, an id is not in the tags.
	return nameKey(a) != "" && nameKey(a) == nameKey(b) &&
		tags.Fold(a.Credit) == tags.Fold(b.Credit) && tags.Fold(a.Version) == tags.Fold(b.Version)
}

// overlap: both have a song, or a place on the album. Then they are two
// copies or two editions, and to be kept as such.
func overlap(a, b Part) bool {
	return slices.ContainsFunc(a.Songs, func(x Song) bool {
		return slices.ContainsFunc(b.Songs, func(y Song) bool { return same(x, y) })
	})
}

// sameLength is how far two rips of a song are apart at most, in seconds.
const sameLength = 5

func same(x, y Song) bool {
	if (x.Track > 0 || x.Side != "") && x.Track == y.Track && x.Side == y.Side && max(x.Disc, 1) == max(y.Disc, 1) {
		return true
	}
	// An album can hold two songs called "Intro".
	return tags.Fold(x.Title) != "" && strings.EqualFold(tags.Fold(x.Title), tags.Fold(y.Title)) &&
		(x.Duration == 0 || y.Duration == 0 || math.Abs(x.Duration-y.Duration) <= sameLength)
}
