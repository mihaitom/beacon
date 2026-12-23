// Package naming turns a library's path pattern and a song's tags into
// where its file belongs, below the library and without its extension.
//
//	{album}            a value; without one the song has no name to go by
//	{a|b}              the first of these that has a value
//	[ ({year})]        left out as a whole when a value in it is missing
//	\[  \{  \\         the character itself
package naming

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// Default is how files are named until an administrator chooses otherwise.
const Default = "{mainartist|artist}/{album}[ ({year})]/[[{disc}-]{track} ]{title}"

// MaxPattern is as long as a pattern may be.
const MaxPattern = 500

// The names a pattern may use.
const (
	MainArtist   = "mainartist" // the first where the album has several (tags.MainArtist)
	AlbumArtist  = "albumartist"
	Artist       = "artist"
	Album        = "album"
	Version      = "version"
	Year         = "year"
	OriginalYear = "originalyear"
	Disc         = "disc"
	Track        = "track"
	Title        = "title"
	Genre        = "genre"
	Type         = "type"
	Format       = "format"
)

// known are all of them; the settings offer them too
// (services/connect/filePaths.ts).
var known = []string{MainArtist, AlbumArtist, Artist, Album, Year, Disc, Track, Title, OriginalYear, Version, Genre, Type, Format}

// Values are a song's, by name. One that leaves nothing of a file name
// counts as none.
type Values map[string]string

// Number is a year or a disc, "" for none.
func Number(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// TrackNumber has two digits at least, so that files sort as they play.
func TrackNumber(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("%02d", n)
}

// What is wrong with a pattern.
const (
	Empty    = "empty"
	TooLong  = "too_long"
	Unknown  = "unknown"  // Detail is the name
	Brackets = "brackets" // one not closed, or closed without being opened
	Optional = "optional" // [...] without a value that could be missing
	NoTitle  = "no_title" // the file's name says neither title nor number
)

// Error is a pattern that cannot be used.
type Error struct{ Key, Detail string }

func (e *Error) Error() string { return strings.TrimSpace("path pattern: " + e.Key + " " + e.Detail) }

// Pattern is a parsed one.
type Pattern struct{ parts []part }

// part is text, a value or an optional part, whichever is set.
type part struct {
	text     string
	names    []string
	optional []part
}

// slash separates folders while a pattern is filled in: a slash within a
// value must not make one. No name holds it (component).
const slash = "\x00"

// Parse reads a pattern; "" is Default. A slash in front changes nothing.
func Parse(s string) (Pattern, error) {
	if s == "" {
		s = Default
	}
	if len(s) > MaxPattern {
		return Pattern{}, &Error{Key: TooLong}
	}
	if strings.Trim(s, "/ ") == "" {
		return Pattern{}, &Error{Key: Empty}
	}
	r := &reader{rest: s}
	parts, err := r.parts(false)
	if err != nil {
		return Pattern{}, err
	}
	p := Pattern{parts}
	if !namesFile(parts) {
		return Pattern{}, &Error{Key: NoTitle}
	}
	return p, nil
}

type reader struct{ rest string }

func (r *reader) parts(inside bool) ([]part, error) {
	var out []part
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, part{text: text.String()})
			text.Reset()
		}
	}
	for r.rest != "" {
		c, size := utf8.DecodeRuneInString(r.rest)
		at := r.rest[:size]
		r.rest = r.rest[size:]
		switch c {
		case '\\':
			if r.rest != "" {
				_, size = utf8.DecodeRuneInString(r.rest)
				text.WriteString(r.rest[:size])
				r.rest = r.rest[size:]
			}
		case '/':
			text.WriteString(slash)
		case '{':
			name, after, closed := strings.Cut(r.rest, "}")
			if !closed {
				return nil, &Error{Key: Brackets, Detail: "{"}
			}
			r.rest = after
			names := strings.Split(strings.ToLower(name), "|")
			for i := range names {
				names[i] = strings.TrimSpace(names[i])
				if !slices.Contains(known, names[i]) {
					return nil, &Error{Key: Unknown, Detail: names[i]}
				}
			}
			flush()
			out = append(out, part{names: names})
		case '[':
			optional, err := r.parts(true)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(optional, func(p part) bool { return p.names != nil || p.optional != nil }) {
				return nil, &Error{Key: Optional}
			}
			flush()
			out = append(out, part{optional: optional})
		case ']':
			if !inside {
				return nil, &Error{Key: Brackets, Detail: "]"}
			}
			flush()
			return out, nil
		case '}':
			return nil, &Error{Key: Brackets, Detail: "}"}
		default:
			text.WriteString(at)
		}
	}
	if inside {
		return nil, &Error{Key: Brackets, Detail: "["}
	}
	flush()
	return out, nil
}

// namesFile says whether the last name of the path holds a title or a
// number: without, every song of an album would have the same.
func namesFile(parts []part) bool {
	found := false
	var walk func([]part)
	walk = func(parts []part) {
		for _, p := range parts {
			if strings.Contains(p.text, slash) {
				found = false
			}
			if slices.Contains(p.names, Title) || slices.Contains(p.names, Track) {
				found = true
			}
			walk(p.optional)
		}
	}
	walk(parts)
	return found
}

// Path fills the pattern in. missing are the values it needs and the song
// does not have; the path is then not one to use.
func (p Pattern) Path(v Values) (path string, missing []string) {
	filled, missing := fill(p.parts, v, func(string) string { return "" })
	return join(filled), missing
}

// placeholders stand for what a song coming from elsewhere does not say.
var placeholders = map[string]string{Title: "Untitled", Album: "Unknown Album", Artist: "Unknown Artist", MainArtist: "Unknown Artist", AlbumArtist: "Unknown Artist"}

// PathAnyway is Path with a placeholder for every missing value.
func (p Pattern) PathAnyway(v Values) string {
	filled, _ := fill(p.parts, v, func(name string) string {
		if s, ok := placeholders[name]; ok {
			return s
		}
		return "Unknown"
	})
	return join(filled)
}

func fill(parts []part, v Values, instead func(name string) string) (string, []string) {
	var out strings.Builder
	var missing []string
	for _, p := range parts {
		switch {
		case p.names != nil:
			value := ""
			for _, name := range p.names {
				if s := strings.TrimSpace(v[name]); component(s) != "" {
					value = strings.ReplaceAll(s, slash, "")
					break
				}
			}
			if value == "" {
				missing = append(missing, p.names[0])
				value = instead(p.names[0])
			}
			out.WriteString(value)
		case p.optional != nil:
			if s, lacks := fill(p.optional, v, instead); len(lacks) == 0 {
				out.WriteString(s)
			}
		default:
			out.WriteString(p.text)
		}
	}
	return out.String(), missing
}

func join(filled string) string {
	var out []string
	for _, c := range strings.Split(filled, slash) {
		// A folder of which nothing is left is none.
		if c = component(c); c != "" {
			out = append(out, c)
		}
	}
	return strings.Join(out, "/")
}

// maxComponent leaves room for "_1" and an extension within the 255 bytes
// a name may have.
const maxComponent = 200

// component is one folder or file name: what no file system takes
// replaced, no dot in front (the scanner skips such) or at the end, and
// short enough. "" when nothing is left.
func component(s string) string {
	s = tags.NFC(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case strings.ContainsRune(`/\:*?"<>|`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s = strings.TrimSpace(strings.TrimLeft(b.String(), ". "))
	for len(s) > maxComponent {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	s = strings.TrimRight(s, ". ")
	switch s {
	case "@eaDir", "#recycle", "#snapshot": // a NAS's own, which the scanner skips
		return "_" + s
	}
	return s
}

// InFolder: a value is part of the folders a pattern makes, not only of the
// file's name.
func (p Pattern) InFolder(name string) bool {
	seen, in := false, false
	var walk func([]part)
	walk = func(parts []part) {
		for _, x := range parts {
			seen = seen || slices.Contains(x.names, name)
			in = in || (seen && strings.Contains(x.text, slash))
			walk(x.optional)
		}
	}
	walk(p.parts)
	return in
}
