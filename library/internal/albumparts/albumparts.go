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
	Disc, Track int // 0 for none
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
	taken := make([]bool, len(parts))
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
	var out []Union
	for _, first := range order {
		if taken[first] {
			continue
		}
		in := []int{first}
		var others []int
		for _, k := range keys(parts[first]) {
			others = append(others, near[k]...)
		}
		slices.SortFunc(others, func(a, b int) int { return rank[a] - rank[b] })
		certain := true
		for _, o := range slices.Compact(others) {
			if o == first || taken[o] {
				continue
			}
			fits := !slices.ContainsFunc(in, func(i int) bool {
				return !akin(parts[i], parts[o]) || overlap(parts[i], parts[o]) || apart(parts[i].ID, parts[o].ID)
			})
			if fits {
				certain = certain && !slices.ContainsFunc(in, func(i int) bool { return !together(parts[i], parts[o]) })
				in = append(in, o)
			}
		}
		if len(in) == 1 {
			continue
		}
		u := Union{Certain: certain}
		for _, i := range in {
			taken[i] = true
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
	if x.Track > 0 && x.Track == y.Track && max(x.Disc, 1) == max(y.Disc, 1) {
		return true
	}
	// An album can hold two songs called "Intro".
	return tags.Fold(x.Title) != "" && strings.EqualFold(tags.Fold(x.Title), tags.Fold(y.Title)) &&
		(x.Duration == 0 || y.Duration == 0 || math.Abs(x.Duration-y.Duration) <= sameLength)
}
