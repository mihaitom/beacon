package tags

import (
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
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
// name share.
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	return strings.ToLower(strings.Join(strings.Fields(out), " "))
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

// IndexLetter is the heading an artist is listed under in getArtists: the
// first letter of its order name, "#" for anything that is not a letter.
func IndexLetter(orderName string) string {
	for _, r := range orderName {
		if unicode.IsLetter(r) {
			return strings.ToUpper(string(r))
		}
		return "#"
	}
	return "#"
}
