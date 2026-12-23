package tagbulk

import (
	"maps"
	"slices"
	"strconv"
	"strings"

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
	// What differs from one edition to the next.
	{"mb_release", []string{"tracktotal", "disctotal", "discsubtitle", "media", "barcode", "catalognumber", "label",
		"releasecountry", "releasestatus", "albumversion"}, false},
}

// wanted are the values of a match that change a song with these fields.
func wanted(has, match map[string][]string, mode string) map[string][]string {
	out := map[string][]string{}
	for field, values := range match {
		if len(clean(field, values)) > 0 && !sameValues(field, has[field], values) {
			out[field] = values
		}
	}
	if mode == All {
		return out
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
	if strings.HasPrefix(field, "mb_") {
		return strings.ToLower(value)
	}
	return value
}
