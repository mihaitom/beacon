package duplicates

import (
	"path"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// Lengths closer than this are the same outright; further apart, the
// fingerprints decide.
const durationTolerance = 2.0

// "Song (1).mp3", "Song (2).mp3": copies a browser or download tool made.
var copySuffix = regexp.MustCompile(`\s\(\d+\)$`)

// After these, an artist string only lists featured or secondary artists.
var artistSplit = regexp.MustCompile(`(?i)\s+(?:feat\.?|ft\.?|featuring|with|x|vs\.?|&|and|\+)\s+|\s*[,;/]\s*`)

// Tag values that identify nothing: never grouped on.
var (
	placeholderArtists = map[string]bool{"": true, "unknown": true, "unknownartist": true,
		"va": true, "variousartists": true, "none": true}
	placeholderTitle = regexp.MustCompile(`^(?:unknown|untitled|none|track\d*)$`)
)

// Version qualifiers: "Song (2012 Remaster)", "Song [Live]", "Song - Extended Mix".
var (
	bracket    = regexp.MustCompile(`[\(\[]([^\)\]]*)[\)\]]`)
	dashSuffix = regexp.MustCompile(`\s+[-–]\s+(.+)$`)
)

// Qualifiers that mean other audio: such versions are never duplicates
// of each other. "radio edit" and "album version" are left out on
// purpose, as they are usually the same audio. Go's regexp has no
// lookbehind, so "mix" not preceded by "original" or "radio" is checked
// in code (isRemix).
var versionTags = []struct {
	name string
	re   *regexp.Regexp
}{
	{"extended", regexp.MustCompile(`\bextended\b`)},
	{"live", regexp.MustCompile(`\blive\b|\bunplugged\b`)},
	{"acoustic", regexp.MustCompile(`\bacoustic\b|\bakustik\b`)},
	{"instrumental", regexp.MustCompile(`\binstrumental\b|\bkaraoke\b|\ba ?cappella\b|\bacapella\b`)},
	{"mono", regexp.MustCompile(`\bmono\b`)},
	{"stereo", regexp.MustCompile(`\bstereo\b`)},
	{"demo", regexp.MustCompile(`\bdemo\b`)},
	{"tempo", regexp.MustCompile(`\bsped ?up\b|\bslowed\b`)},
}

var (
	remixWord = regexp.MustCompile(`re-?mix|\brmx\b|\bdub\b`)
	mixWord   = regexp.MustCompile(`\bmix\b`)
	// A new mastering of the same recording: still a duplicate, but the
	// one suggested when nothing else tells them apart.
	remaster = regexp.MustCompile(`remaster`)
)

func isRemix(q string) bool {
	if remixWord.MatchString(q) {
		return true
	}
	for _, loc := range mixWord.FindAllStringIndex(q, -1) {
		before := strings.TrimSpace(q[:loc[0]])
		if !strings.HasSuffix(before, "original") && !strings.HasSuffix(before, "radio") {
			return true
		}
	}
	return false
}

// normalize folds case and accents away and keeps letters and digits only,
// of any script.
func normalize(s string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func primaryArtist(artist string) string {
	return normalize(artistSplit.Split(artist, 2)[0])
}

// tagKey is the artist and title a tag duplicate shares, or "" for a song
// whose tags identify nothing.
func tagKey(c *candidate) string {
	artist := primaryArtist(c.Artist)
	title := normalize(c.Title)
	if placeholderArtists[artist] || title == "" || placeholderTitle.MatchString(title) {
		return ""
	}
	return artist + "\x00" + title
}

// splitTitle: "Song (2012 Remaster) - Live" is "song" with the qualifiers
// "2012 remaster live".
func splitTitle(title string) (base, qualifiers string) {
	var quals []string
	for _, m := range bracket.FindAllStringSubmatch(title, -1) {
		quals = append(quals, m[1])
	}
	t := bracket.ReplaceAllString(title, "")
	if m := dashSuffix.FindStringSubmatchIndex(t); m != nil {
		quals = append(quals, t[m[2]:m[3]])
		t = t[:m[0]]
	}
	return normalize(t), strings.ToLower(strings.Join(quals, " "))
}

// qualifiers of the title, and of the file's name: some files carry
// "(acoustic)" only there.
func qualifiers(c *candidate) string {
	_, q := splitTitle(c.Title)
	stem := strings.TrimSuffix(path.Base(c.Path), path.Ext(c.Path))
	parts := []string{q}
	for _, m := range bracket.FindAllStringSubmatch(stem, -1) {
		parts = append(parts, m[1])
	}
	return strings.ToLower(strings.Join(parts, " "))
}

func versionOf(c *candidate) string {
	q := qualifiers(c)
	var tags []string
	if isRemix(q) {
		tags = append(tags, "remix")
	}
	for _, v := range versionTags {
		if v.re.MatchString(q) {
			tags = append(tags, v.name)
		}
	}
	return strings.Join(tags, ",")
}

// sameSong: the base titles agree (which keeps a mistagged file carrying
// another song's recording id apart) and so do the versions.
func sameSong(a, b *candidate) bool {
	if a.base != "" && b.base != "" && a.base != b.base {
		return false
	}
	return a.version == b.version
}

func formatRank(suffix string) int {
	switch strings.ToLower(suffix) {
	case "flac", "wav", "aiff", "aif", "alac", "wv", "ape", "dsf", "dff":
		return 3
	case "mp3", "m4a", "aac", "mp4":
		return 2
	case "ogg", "opus":
		return 1
	}
	return 0
}

// Better is better for songs outside a search.
func Better(a, b store.DuplicateCandidate) bool { return better(newCandidate(a), newCandidate(b)) }

// isBroken: a damaged WAV is lossless by its name only.
func isBroken(c *candidate) bool {
	if c.broken == nil {
		b := tagwrite.Broken(ondisk.Path(c.LibraryPath, c.Path))
		c.broken = &b
	}
	return *c.broken
}

// better says whether a is the copy to keep over b: whole, format, then bitrate,
// then a remaster, then not a "(1)" copy, then size; the path last, so the
// choice does not depend on the order songs were read in.
func better(a, b *candidate) bool {
	if x, y := isBroken(a), isBroken(b); x != y {
		return y
	}
	if x, y := formatRank(a.Suffix), formatRank(b.Suffix); x != y {
		return x > y
	}
	if a.Bitrate != b.Bitrate {
		return a.Bitrate > b.Bitrate
	}
	if a.remaster != b.remaster {
		return a.remaster
	}
	if a.copy != b.copy {
		return !a.copy
	}
	if a.Size != b.Size {
		return a.Size > b.Size
	}
	return a.Path < b.Path
}

func best(cs []*candidate) *candidate {
	top := cs[0]
	for _, c := range cs[1:] {
		if better(c, top) {
			top = c
		}
	}
	return top
}
