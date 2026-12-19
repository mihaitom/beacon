package tags

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// IgnoredArticles are left out when sorting and indexing names, Navidrome's
// default list. Subsonic apps are told about them (getArtists'
// ignoredArticles) so they can sort the same way.
var IgnoredArticles = []string{"The", "El", "La", "Los", "Las", "Le", "Les", "Os", "As", "O", "A"}

// NFC is how paths and names are compared. A share from macOS or over SMB
// may hand the same name over decomposed, which would otherwise count as a
// different file.
func NFC(s string) string { return norm.NFC.String(s) }

// Fold lowercases and strips diacritics: the key two spellings of the same
// name share. Only from Latin, Greek and Cyrillic letters: elsewhere a mark
// is part of the word (プ is not フ, Thai vowels are marks).
func Fold(s string) string {
	var b strings.Builder
	strip := false
	for _, r := range norm.NFD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			if !strip {
				b.WriteRune(r)
			}
			continue
		}
		strip = unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic)
		b.WriteRune(r)
	}
	return strings.ToLower(strings.Join(strings.Fields(norm.NFC.String(b.String())), " "))
}

// OrderName is what a name sorts by: its sort name if it has one, folded,
// without a leading article.
func OrderName(name, sort string) string {
	if strings.TrimSpace(sort) != "" {
		name = sort
	}
	folded := Fold(name)
	for _, article := range IgnoredArticles {
		prefix := strings.ToLower(article) + " "
		if strings.HasPrefix(folded, prefix) && len(folded) > len(prefix) {
			return folded[len(prefix):]
		}
	}
	return folded
}

// IndexLetter is the heading an artist is listed under in getArtists, in
// Navidrome's default groups: A to W each, X to Z together as "X-Z",
// anything else "#". The order name is folded already, "É" is under E.
func IndexLetter(orderName string) string {
	for _, r := range orderName {
		switch r = unicode.ToUpper(r); {
		case r >= 'A' && r <= 'W':
			return string(r)
		case r >= 'X' && r <= 'Z':
			return "X-Z"
		}
		return "#"
	}
	return "#"
}
