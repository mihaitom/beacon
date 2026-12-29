package tagbulk

import (
	"maps"
	"slices"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/tagging"
)

// The two ways of writing a match (Write).
const (
	Missing = "missing" // only what a song has no value for
	All     = "all"     // every value the match has
)

// belongs are fields that only say something beside another one.
var belongs = []struct {
	to     string
	fields []string
	// one: together they name one artist or one release. Then the first is
	// not filled in either beside a field that names another.
	one bool
}{
	{"artist", []string{"artists", "artistsort", "mb_artist"}, true},
	{"albumartist", []string{"albumartists", "albumartistsort", "mb_albumartist"}, true},
	{"albumartist", []string{"compilation"}, false},
	{"track", []string{"tracktotal"}, false},
	{"disc", []string{"disctotal", "discsubtitle"}, false},
	{"mb_release", []string{"mb_recording", "mb_releasetrack", "mb_releasegroup"}, true},
}

// wanted are the values of a match that change a song with these fields.
func wanted(has, match map[string][]string, mode string) map[string][]string {
	out := map[string][]string{}
	for field, values := range match {
		if len(importing.Clean(field, values)) > 0 && !importing.SameValues(field, has[field], values) {
			out[field] = values
		}
	}
	if mode == All {
		for _, field := range importing.OfOldEdition(has, match) {
			out[field] = []string{}
		}
		return withoutStale(has, out, match)
	}
	maps.DeleteFunc(out, func(field string, _ []string) bool { return len(importing.Clean(field, has[field])) > 0 })
	for _, b := range belongs {
		// other is a field the song has, and not as the match has it.
		other := func(field string) bool {
			return len(importing.Clean(field, has[field])) > 0 && !importing.SameValues(field, has[field], match[field])
		}
		if other(b.to) || (b.one && len(importing.Clean(b.to, has[b.to])) == 0 && slices.ContainsFunc(b.fields, other)) {
			delete(out, b.to)
			for _, field := range b.fields {
				delete(out, field)
			}
		}
	}
	if importing.OtherEdition(has, match) {
		for _, field := range importing.Edition {
			delete(out, field)
		}
	}
	return out
}

// withoutStale are changes that also take away what went with the names they
// replace.
func withoutStale(has, changes, match map[string][]string) map[string][]string {
	if len(match) > 0 {
		for _, field := range importing.Stale(has, changes, match) {
			changes[field] = []string{}
		}
	}
	return changes
}

// ofTheAlbum are the fields that make songs one album, and it one kind of
// album. Its edition's do too, and where its songs stand on it.
var ofTheAlbum = []string{"album", "albumartist", "albumartists", "albumartistsort", "mb_albumartist", "compilation", "albumversion"}

var asOne = slices.Concat(ofTheAlbum, importing.Edition, []string{"mb_releasegroup", "track", "disc"})

// wantedAsOne are the values for a song of an album that is joined from
// several: what makes it one is written over other values too, and what only
// the songs of another edition have to say is taken away. mixed are the
// fields the songs differ in.
func wantedAsOne(has, match map[string][]string, mixed map[string]bool, mode string) map[string][]string {
	one := map[string][]string{}
	other := importing.OtherEdition(has, match)
	for _, field := range asOne {
		switch {
		case len(importing.Clean(field, match[field])) > 0:
			if !importing.SameValues(field, has[field], match[field]) {
				one[field] = match[field]
			}
		case len(importing.Clean(field, has[field])) == 0:
		case (other && slices.Contains(importing.Edition, field)) || (mixed[field] && slices.Contains(ofTheAlbum, field)):
			one[field] = []string{}
		}
	}
	// The rest goes by what the song has then.
	then := maps.Clone(has)
	maps.Copy(then, one)
	out := wanted(then, match, mode)
	maps.Copy(out, one)
	return withoutStale(has, out, match)
}

// mixedIn are the fields that songs do not all have the same values in.
func mixedIn(files []tagging.File) map[string]bool {
	out := map[string]bool{}
	for _, field := range ofTheAlbum {
		out[field] = slices.ContainsFunc(files, func(f tagging.File) bool {
			return !importing.SameValues(field, f.Fields[field], files[0].Fields[field])
		})
	}
	return out
}

// Moved are the values that put a song onto the album of match: the album's
// as match has them, nothing left of the one before, and what match says of
// the song itself.
func Moved(has, match map[string][]string) map[string][]string {
	out := wanted(has, match, All)
	for _, field := range append([]string{"releasetype"}, asOne...) {
		if len(importing.Clean(field, match[field])) == 0 && len(importing.Clean(field, has[field])) > 0 {
			out[field] = []string{}
		}
	}
	return out
}
