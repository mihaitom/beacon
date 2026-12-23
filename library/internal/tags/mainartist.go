package tags

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// joiners are the words between two artists of one credit.
var joiners = []string{"feat", "ft", "featuring", "vs", "versus", "and", "und", "et", "y", "e", "with", "mit", "avec", "con", "x",
	"pres", "presents", "meets"}

// MainArtist is the artist an album is filed under where its credit names
// several: "A" for "A, B & C". No name is split on a guess, as "&" is part of
// many: the credit has to be spelled out by the artists of one of its songs,
// each a list of names. Else it is the first of its own artists, as far as
// the tags list them, or the whole credit. byID settles it, where a song has
// one (Track.AlbumArtistByID).
func MainArtist(credit, byID string, own []string, songs [][]string) string {
	if byID != "" {
		return byID
	}
	folded := Fold(credit)
	for _, names := range songs {
		// An artist of that name: it is a band's.
		if slices.ContainsFunc(names, func(n string) bool { return Fold(n) == folded }) {
			return credit
		}
	}
	for _, names := range songs {
		if spells(folded, names) {
			return names[0]
		}
	}
	if len(own) > 1 && own[0] != "" {
		return own[0]
	}
	return credit
}

// spells: names make up the credit in their order, the first in front. A song
// may have guests the album does not name.
func spells(credit string, names []string) bool {
	rest := credit
	for i, name := range names {
		name = Fold(name)
		if name == "" {
			return false
		}
		at := strings.Index(rest, name)
		if i > 0 && (at < 0 || !joins(rest[:at])) {
			continue
		}
		if i == 0 && at != 0 {
			return false
		}
		rest = rest[at+len(name):]
		if strings.TrimSpace(rest) == "" {
			return true
		}
		// "Ana" does not begin "Anastacia & B".
		if r, _ := utf8.DecodeRuneInString(rest); unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return false
}

// joins says whether text between two names is only that.
func joins(between string) bool {
	words := strings.FieldsFunc(between, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return strings.TrimSpace(between) != "" && !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(joiners, w) })
}

// Names are the artists' of credits.
func Names(cs []Credit) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Name
	}
	return out
}

// AlbumArtistByID is the song's artist that the first of the album artist's
// MusicBrainz ids belongs to, "" for none. It says who "A" in "A & B" is
// where the tags do not list the two.
func (t Track) AlbumArtistByID() string {
	if t.albumArtistID != "" {
		for _, a := range t.Artists {
			if a.MBID == t.albumArtistID {
				return a.Name
			}
		}
	}
	return ""
}

// MainAlbumArtist is MainArtist for a file by itself.
func (t Track) MainAlbumArtist() string {
	return MainArtist(t.DisplayAlbumArtist, t.AlbumArtistByID(), Names(t.AlbumArtists), [][]string{Names(t.Artists)})
}
