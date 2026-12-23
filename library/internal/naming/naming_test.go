package naming

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func song(change Values) Values {
	v := Values{MainArtist: "MA", AlbumArtist: "AA", Artist: "A", Album: "Al", Year: "2001", Disc: "1", Track: "03", Title: "T", Format: "FLAC"}
	for k, s := range change {
		v[k] = s
	}
	return v
}

func TestAPatternFilledIn(t *testing.T) {
	for _, c := range []struct {
		pattern string
		change  Values
		want    string
	}{
		{"", nil, "MA/Al (2001)/1-03 T"},
		{"", Values{MainArtist: "", Year: "", Disc: ""}, "A/Al/03 T"},
		// The disc says nothing without the number behind it.
		{"", Values{Track: ""}, "MA/Al (2001)/T"},
		{"/{artist}/{album}/{track} - {title}", nil, "A/Al/03 - T"},
		{"{artist}/[Disc {disc}/]{title}", nil, "A/Disc 1/T"},
		{"{artist}/[Disc {disc}/]{title}", Values{Disc: ""}, "A/T"},
		{"{artist}/[Disc {disc}]/{title}", Values{Disc: ""}, "A/T"},
		{`{album} \[{format}\]/{title}`, nil, "Al [FLAC]/T"},
		{"{ Artist | album }/{TITLE}", nil, "A/T"},
		// A value makes no folder, and nothing a file system refuses.
		{"{artist}/{title}", Values{Artist: "AC/DC", Title: `a:b?`}, "AC_DC/a_b_"},
		{"{artist}/{title}", Values{Artist: "a\x00b", Title: "T"}, "ab/T"},
		{"{artist}/{title}", Values{Artist: "..", Title: "T"}, "/T"},
		{"../{artist}/./{title}", nil, "A/T"},
		{"{artist} ({year})/{title}", Values{Artist: "R.I.O."}, "R.I.O. (2001)/T"},
		{"{artist}/{title}", Values{Artist: "@eaDir"}, "_@eaDir/T"},
	} {
		p, err := Parse(c.pattern)
		if err != nil {
			t.Errorf("%q: %v", c.pattern, err)
			continue
		}
		got, missing := p.Path(song(c.change))
		if len(missing) > 0 {
			got = "/" + got
		}
		if got != c.want {
			t.Errorf("%q with %v: %q, want %q", c.pattern, c.change, got, c.want)
		}
	}
}

func TestWhatASongLacks(t *testing.T) {
	p, _ := Parse("{albumartist|artist}/{album}/[{year} ]{title}")
	if _, missing := p.Path(Values{Title: "T", Album: "..."}); !slices.Equal(missing, []string{AlbumArtist, Album}) {
		t.Errorf("%v", missing)
	}
	if got := p.PathAnyway(Values{}); got != "Unknown Artist/Unknown Album/Untitled" {
		t.Error(got)
	}
}

func TestPatternsRefused(t *testing.T) {
	for pattern, key := range map[string]string{
		" / ":                       Empty,
		strings.Repeat("a", 501):    TooLong,
		"{artist}/{titel}":          Unknown,
		"{artist|}/{title}":         Unknown,
		"{artist/{title}":           Unknown,
		"{title":                    Brackets,
		"{artist}}/{title}":         Brackets,
		"[{artist}/{title}":         Brackets,
		"{artist}]/{title}":         Brackets,
		"{artist} [live]/{title}":   Optional,
		"{title}/{album}":           NoTitle,
		"{artist}/{title}/":         NoTitle,
		"{artist}/{title}[/{disc}]": NoTitle,
	} {
		_, err := Parse(pattern)
		var e *Error
		if !errors.As(err, &e) || e.Key != key {
			t.Errorf("%q: %v, want %s", pattern, err, key)
		}
	}
}

func TestALongNameKeepsWholeLetters(t *testing.T) {
	p, _ := Parse("{title}")
	got, _ := p.Path(Values{Title: strings.Repeat("ü", 300)})
	if len(got) != 200 || !strings.HasSuffix(got, "ü") {
		t.Errorf("%d bytes", len(got))
	}
}

func TestInFolder(t *testing.T) {
	for pattern, want := range map[string]bool{
		"{artist}/{album}/{title}": true, "[{version|album}/]{title}": true, "{artist}/{album} - {title}": false,
		"{artist}/{title}": false, "{artist}/{title}[ ({album})]": false,
	} {
		p, err := Parse(pattern)
		if err != nil || p.InFolder(Album) != want {
			t.Errorf("%s: %v, %v", pattern, !want, err)
		}
	}
}
