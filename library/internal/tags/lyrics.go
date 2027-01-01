package tags

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

// LyricLine is one line; Start is nil for unsynced lyrics.
type LyricLine struct {
	Start *int64 // milliseconds
	Value string
}

// Lyrics is OpenSubsonic's structuredLyrics, one per language.
type Lyrics struct {
	Lang          string
	Synced        bool
	Offset        int64
	DisplayArtist string
	DisplayTitle  string
	Lines         []LyricLine
}

var (
	lrcTime = regexp.MustCompile(`^\s*\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)
	lrcMeta = regexp.MustCompile(`^\[([a-zA-Z]+):(.*)\]\s*$`)
)

// UnknownLang is OpenSubsonic's code for lyrics of no stated language.
const UnknownLang = "xxx"

// DecodeLyrics is the text of a lyrics file. Not every one is UTF-8: Windows
// programs write UTF-16 with a mark at the start, older ones Windows-1252.
func DecodeLyrics(data []byte) string {
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || bytes.HasPrefix(data, []byte{0xFE, 0xFF}) {
		if text, err := unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(data); err == nil {
			return string(text)
		}
	}
	if !utf8.Valid(data) {
		if text, err := charmap.Windows1252.NewDecoder().Bytes(data); err == nil {
			return string(text)
		}
	}
	return string(data)
}

var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// ParseLyrics reads LRC (synced, from a sidecar .lrc or a tag that holds
// LRC) or plain text. A text with no timestamps at all is unsynced.
func ParseLyrics(text string) (Lyrics, bool) {
	text = strings.TrimPrefix(text, "\ufeff")
	l := Lyrics{Lang: UnknownLang}
	var plain []LyricLine
	for line := range strings.SplitSeq(lineEnds.Replace(text), "\n") {
		trimmed := strings.TrimSpace(line)

		var starts []int64
		rest := trimmed
		for {
			m := lrcTime.FindStringSubmatchIndex(rest)
			if m == nil {
				break
			}
			starts = append(starts, lrcMillis(rest, m))
			rest = rest[m[1]:]
		}
		if len(starts) > 0 {
			value := strings.TrimSpace(rest)
			for _, start := range starts {
				s := start
				l.Lines = append(l.Lines, LyricLine{Start: &s, Value: value})
			}
			continue
		}
		if m := lrcMeta.FindStringSubmatch(trimmed); m != nil {
			value := strings.TrimSpace(m[2])
			switch strings.ToLower(m[1]) {
			case "ar":
				l.DisplayArtist = value
			case "ti":
				l.DisplayTitle = value
			case "offset":
				if n, err := strconv.ParseInt(strings.TrimPrefix(value, "+"), 10, 64); err == nil {
					l.Offset = n
				}
			case "la", "lang":
				if value != "" {
					l.Lang = value
				}
			}
			continue
		}
		plain = append(plain, LyricLine{Value: trimmed})
	}

	if len(l.Lines) > 0 {
		l.Synced = true
		sortLines(l.Lines)
		return l, true
	}
	plain = trimBlank(plain)
	if len(plain) == 0 {
		return Lyrics{}, false
	}
	l.Lines = plain
	return l, true
}

func lrcMillis(s string, m []int) int64 {
	minutes, _ := strconv.ParseInt(s[m[2]:m[3]], 10, 64)
	seconds, _ := strconv.ParseInt(s[m[4]:m[5]], 10, 64)
	var frac int64
	if m[6] >= 0 {
		digits := s[m[6]:m[7]]
		frac, _ = strconv.ParseInt(digits, 10, 64)
		switch len(digits) {
		case 1:
			frac *= 100
		case 2:
			frac *= 10
		}
	}
	return (minutes*60+seconds)*1000 + frac
}

// sortLines orders by start time, stable so lines sharing a timestamp keep
// the file's order. Insertion sort: lyrics are short and almost sorted.
func sortLines(lines []LyricLine) {
	for i := 1; i < len(lines); i++ {
		for j := i; j > 0 && *lines[j].Start < *lines[j-1].Start; j-- {
			lines[j], lines[j-1] = lines[j-1], lines[j]
		}
	}
}

func trimBlank(lines []LyricLine) []LyricLine {
	for len(lines) > 0 && lines[0].Value == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1].Value == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
