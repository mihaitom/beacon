package importing

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Edition are the fields that differ from one edition of an album to the next.
var Edition = []string{"mb_release", "mb_releasetrack", "date", "tracktotal", "disctotal", "discsubtitle", "media", "barcode",
	"catalognumber", "label", "releasecountry", "releasestatus", "albumversion"}

// OtherEdition: the song says it is from another one than the match.
func OtherEdition(has, match map[string][]string) bool {
	if len(Clean("mb_release", has["mb_release"])) > 0 && !SameValues("mb_release", has["mb_release"], match["mb_release"]) {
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

// OfOldEdition are the fields a song has from another edition than the match,
// which has nothing for them. None where it is the same one.
func OfOldEdition(has, match map[string][]string) []string {
	if len(match) == 0 || !OtherEdition(has, match) {
		return nil
	}
	var out []string
	for _, field := range Edition {
		// The year of another edition is better than none.
		onlyYear := field == "date" && len(match["originaldate"])+len(has["originaldate"]) == 0
		if len(Clean(field, match[field])) == 0 && len(Clean(field, has[field])) > 0 && !onlyYear {
			out = append(out, field)
		}
	}
	return out
}

// Named is the match of a shop with the ids the songs have, both by song:
// where it has their barcode, it is the release they name, and nothing they
// say of that is of another edition. As it was where they name several, or it
// has ids of its own.
func Named(songs, match map[string]map[string][]string) map[string]map[string][]string {
	var release, group []string
	same := false
	for id, fields := range match {
		has := songs[id]
		if len(fields) == 0 || len(has) == 0 {
			continue
		}
		if len(fields["mb_release"]) > 0 {
			return match
		}
		mine, theirs := codes(has["barcode"]), codes(fields["barcode"])
		fits := slices.ContainsFunc(mine, func(c string) bool { return slices.Contains(theirs, c) })
		if len(mine) > 0 && len(theirs) > 0 && !fits {
			return match
		}
		named := Clean("mb_release", has["mb_release"])
		if len(named) == 0 {
			continue
		}
		if len(release) > 0 && !SameValues("mb_release", release, named) {
			return match
		}
		release, same = named, same || fits
		if len(has["mb_releasegroup"]) > 0 {
			group = has["mb_releasegroup"]
		}
	}
	if !same {
		return match
	}
	out := map[string]map[string][]string{}
	for id, fields := range match {
		if out[id] = fields; len(fields) == 0 {
			continue
		}
		with, has := maps.Clone(fields), songs[id]
		with["mb_release"] = release
		if len(group) > 0 {
			with["mb_releasegroup"] = group
		}
		// Its track's as long as it is that song.
		if len(has["mb_releasetrack"]) > 0 && sameName(one(has, "title"), one(fields, "title")) {
			with["mb_releasetrack"] = has["mb_releasetrack"]
		}
		out[id] = with
	}
	return out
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

// Clean are values as they are compared: the page's cleanValues
// (services/library/tagEditing.ts), so both call the same thing a change.
func Clean(field string, values []string) []string {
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

// SameValues: rewriting a file for the difference is no gain.
func SameValues(field string, a, b []string) bool {
	return slices.EqualFunc(Clean(field, a), Clean(field, b), func(x, y string) bool {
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
