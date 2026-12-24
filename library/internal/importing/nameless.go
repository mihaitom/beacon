package importing

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/store"
)

// The tags of a damaged file often cannot be read any more. The library then
// knows neither its album nor its title, and it can only be told by what its
// file and folder are called, and by its length.

// nameless is a song of the library without a title or an album.
type nameless struct {
	store.AlbumSong
	disc, track int
	// The name behind the number, in the parts " - " divides it into.
	parts []string
	// cut: it is so long that its end may be missing.
	cut bool
	in  string // the whole path, as duplicates.Letters
}

var (
	numberedName = regexp.MustCompile(`^(?:(\d{1,2})-)?(\d{1,3})[\s._-]+(.+)$`)
	discFolder   = regexp.MustCompile(`(?i)^(?:cd|dis[ck])\s*(\d{1,3})$`)
)

const (
	// Programs that shorten names do so somewhere above this.
	cutFrom = 60
	// What is left of a title has to say something.
	leastOfTitle = 10
)

func withoutBrackets(s string) string {
	if bare := strings.TrimSpace(inBrackets.ReplaceAllString(s, " ")); bare != "" {
		return bare
	}
	return s
}

// namelessOf reads a path, and the albums its folder may be named after.
func namelessOf(s store.AlbumSong) (nameless, []string) {
	n := nameless{AlbumSong: s, in: duplicates.Letters(s.Path)}
	name := stem(path.Base(s.Path))
	n.cut = utf8.RuneCountInString(name) >= cutFrom
	dir := path.Dir(s.Path)
	if m := discFolder.FindStringSubmatch(path.Base(dir)); m != nil {
		n.disc, _ = strconv.Atoi(m[1])
		dir = path.Dir(dir)
	}
	if m := numberedName.FindStringSubmatch(name); m != nil {
		if m[1] != "" {
			n.disc, _ = strconv.Atoi(m[1])
		}
		n.track, _ = strconv.Atoi(m[2])
		name = m[3]
	}
	n.parts = strings.Split(name, " - ")
	if dir == "." {
		return n, nil
	}
	_, album := NamedByFolder(dir)
	albums := []string{duplicates.Letters(withoutBrackets(path.Base(dir))), duplicates.Letters(album)}
	slices.Sort(albums)
	return n, slices.DeleteFunc(slices.Compact(albums), func(a string) bool { return a == "" })
}

// is says whether its names and its length are those of s.
func (n nameless) is(s store.AlbumSong) bool {
	other := func(a, b int) bool { return a > 0 && b > 0 && a != b }
	title, artist := duplicates.Letters(s.Title), duplicates.PrimaryArtist(s.Artist)
	if title == "" || artist == "" || !strings.Contains(n.in, artist) || other(n.track, s.Track) || other(n.disc, s.Disc) ||
		n.Duration <= 0 || s.Duration <= 0 || !duplicates.SameLength(n.DuplicateCandidate, s.DuplicateCandidate) {
		return false
	}
	for i := range n.parts {
		rest := duplicates.Letters(strings.Join(n.parts[i:], " - "))
		if rest == title || (n.cut && utf8.RuneCountInString(rest) >= leastOfTitle && strings.HasPrefix(title, rest)) {
			return true
		}
	}
	return false
}

// namelessLike are the songs without tags that are one of these by name and
// length; with x.mu held.
func (x *shelf) namelessLike(ctx context.Context, as []store.AlbumSong) ([]nameless, error) {
	if x.nameless == nil {
		songs, err := x.on(ctx, "")
		if err != nil {
			return nil, err
		}
		x.nameless = map[string][]nameless{}
		for _, s := range songs {
			if !s.Untitled {
				continue
			}
			n, albums := namelessOf(s)
			for _, album := range albums {
				x.nameless[album] = append(x.nameless[album], n)
			}
		}
	}
	var out []nameless
	for _, a := range as {
		for _, n := range x.nameless[duplicates.Letters(withoutBrackets(a.Album))] {
			if n.is(a) && !slices.ContainsFunc(out, func(o nameless) bool { return o.Path == n.Path }) {
				out = append(out, n)
			}
		}
	}
	return out, nil
}
