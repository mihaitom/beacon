package tagbulk

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"golang.org/x/text/unicode/norm"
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

// edition are the fields that differ from one edition of an album to the next.
var edition = []string{"mb_release", "mb_releasetrack", "date", "tracktotal", "disctotal", "discsubtitle", "media", "barcode",
	"catalognumber", "label", "releasecountry", "releasestatus", "albumversion"}

// wanted are the values of a match that change a song with these fields.
func wanted(has, match map[string][]string, mode string) map[string][]string {
	out := map[string][]string{}
	for field, values := range match {
		if len(clean(field, values)) > 0 && !sameValues(field, has[field], values) {
			out[field] = values
		}
	}
	if mode == All {
		if len(match) > 0 && otherEdition(has, match) {
			for _, field := range edition {
				// The year of another edition is better than none.
				onlyYear := field == "date" && len(match["originaldate"])+len(has["originaldate"]) == 0
				if len(clean(field, match[field])) == 0 && len(clean(field, has[field])) > 0 && !onlyYear {
					out[field] = []string{}
				}
			}
		}
		return withoutStale(has, out, match)
	}
	maps.DeleteFunc(out, func(field string, _ []string) bool { return len(clean(field, has[field])) > 0 })
	for _, b := range belongs {
		// other is a field the song has, and not as the match has it.
		other := func(field string) bool {
			return len(clean(field, has[field])) > 0 && !sameValues(field, has[field], match[field])
		}
		if other(b.to) || (b.one && len(clean(b.to, has[b.to])) == 0 && slices.ContainsFunc(b.fields, other)) {
			delete(out, b.to)
			for _, field := range b.fields {
				delete(out, field)
			}
		}
	}
	if otherEdition(has, match) {
		for _, field := range edition {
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

var asOne = slices.Concat(ofTheAlbum, edition, []string{"mb_releasegroup", "track", "disc"})

// wantedAsOne are the values for a song of an album that is joined from
// several: what makes it one is written over other values too, and what only
// the songs of another edition have to say is taken away. mixed are the
// fields the songs differ in.
func wantedAsOne(has, match map[string][]string, mixed map[string]bool, mode string) map[string][]string {
	one := map[string][]string{}
	other := otherEdition(has, match)
	for _, field := range asOne {
		switch {
		case len(clean(field, match[field])) > 0:
			if !sameValues(field, has[field], match[field]) {
				one[field] = match[field]
			}
		case len(clean(field, has[field])) == 0:
		case (other && slices.Contains(edition, field)) || (mixed[field] && slices.Contains(ofTheAlbum, field)):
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
			return !sameValues(field, f.Fields[field], files[0].Fields[field])
		})
	}
	return out
}

// otherEdition: the song says it is from another one than the match.
func otherEdition(has, match map[string][]string) bool {
	if len(clean("mb_release", has["mb_release"])) > 0 && !sameValues("mb_release", has["mb_release"], match["mb_release"]) {
		return true
	}
	for _, field := range []string{"barcode", "catalognumber"} {
		a, b := codes(has[field]), codes(match[field])
		// One release can have several, of which a file names one.
		if len(a) > 0 && len(b) > 0 && !slices.ContainsFunc(a, func(c string) bool { return slices.Contains(b, c) }) {
			return true
		}
	}
	return false
}

// codes are barcodes or catalogue numbers without what is written in one
// place and not in another: "CK 64935" and "ck-64935", the zeros in front.
func codes(values []string) []string {
	var out []string
	for _, v := range values {
		v = strings.TrimLeft(strings.Map(func(r rune) rune {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				return -1
			}
			return unicode.ToLower(r)
		}, v), "0")
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// clean are values as they are compared: the page's cleanValues
// (services/library/tagEditing.ts), so both call the same thing a change.
func clean(field string, values []string) []string {
	var out []string
	for _, v := range values {
		v = norm.NFC.String(v)
		if field == "comment" {
			v = strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
		} else {
			v = strings.Join(strings.Fields(v), " ")
		}
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func sameValues(field string, a, b []string) bool {
	return slices.EqualFunc(clean(field, a), clean(field, b), func(x, y string) bool {
		return comparable(field, x) == comparable(field, y)
	})
}

func comparable(field, value string) string {
	switch field {
	case "track", "tracktotal", "disc", "disctotal":
		// "03" and "3" are one number.
		if n, err := strconv.Atoi(value); err == nil {
			return strconv.Itoa(n)
		}
	}
	if strings.HasPrefix(field, "mb_") || field == "acoustid" {
		return strings.ToLower(value)
	}
	return value
}

// Moved are the values that put a song onto the album of match: the album's
// as match has them, nothing left of the one before, and what match says of
// the song itself.
func Moved(has, match map[string][]string) map[string][]string {
	out := wanted(has, match, All)
	for _, field := range append([]string{"releasetype"}, asOne...) {
		if len(clean(field, match[field])) == 0 && len(clean(field, has[field])) > 0 {
			out[field] = []string{}
		}
	}
	return out
}
