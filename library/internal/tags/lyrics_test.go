package tags

import (
	"slices"
	"testing"
)

func TestSyncedLyricsWithSharedTimestampsAndMetadata(t *testing.T) {
	l, ok := ParseLyrics("\ufeff[ar:Someone]\n[offset:+250]\n[00:12.5]Chorus\n[00:01.00][00:20.123]Again\n")
	if !ok || !l.Synced {
		t.Fatalf("not synced: %+v", l)
	}
	if l.DisplayArtist != "Someone" || l.Offset != 250 {
		t.Fatalf("metadata %+v", l)
	}
	want := []struct {
		start int64
		value string
	}{{1000, "Again"}, {12500, "Chorus"}, {20123, "Again"}}
	if len(l.Lines) != len(want) {
		t.Fatalf("lines %+v", l.Lines)
	}
	for i, w := range want {
		if *l.Lines[i].Start != w.start || l.Lines[i].Value != w.value {
			t.Fatalf("line %d = %d %q", i, *l.Lines[i].Start, l.Lines[i].Value)
		}
	}
}

func TestPlainLyricsAreUnsyncedAndKeepInnerBlankLines(t *testing.T) {
	l, ok := ParseLyrics("\n\nVerse one\n\nVerse two\n\n")
	if !ok || l.Synced {
		t.Fatalf("%+v", l)
	}
	if len(l.Lines) != 3 || l.Lines[1].Value != "" || l.Lines[0].Start != nil {
		t.Fatalf("lines %+v", l.Lines)
	}
	if l.Lang != UnknownLang {
		t.Fatalf("lang %q", l.Lang)
	}
}

func TestEmptyLyricsAreNone(t *testing.T) {
	if _, ok := ParseLyrics(" \n\n"); ok {
		t.Fatal("blank text counted as lyrics")
	}
}

// A line and its translation share a time: which comes first is the file's.
func TestLinesOfOneTimeKeepTheFilesOrder(t *testing.T) {
	l, _ := ParseLyrics("[00:05.00]Later\n[00:01.00]Bonjour\n[00:01.00]Hello\n[00:01.00]Hallo\n")
	var got []string
	for _, line := range l.Lines {
		got = append(got, line.Value)
	}
	if !slices.Equal(got, []string{"Bonjour", "Hello", "Hallo", "Later"}) {
		t.Errorf("order %q", got)
	}
}

func TestTimestampsWithAColonOrSpacesAroundThem(t *testing.T) {
	l, ok := ParseLyrics(" [00:10:50]One\n[00:20.00] [00:40.00]Chorus\n")
	if !ok || len(l.Lines) != 3 {
		t.Fatalf("lines %+v", l.Lines)
	}
	for i, want := range []LyricLine{{new(int64(10500)), "One"}, {new(int64(20000)), "Chorus"}, {new(int64(40000)), "Chorus"}} {
		if got := l.Lines[i]; *got.Start != *want.Start || got.Value != want.Value {
			t.Errorf("line %d: %d %q", i, *got.Start, got.Value)
		}
	}
}

func TestEveryKindOfLineEnd(t *testing.T) {
	l, _ := ParseLyrics("One\rTwo\r\nThree\nFour")
	if len(l.Lines) != 4 || l.Lines[1].Value != "Two" {
		t.Errorf("lines %+v", l.Lines)
	}
}

func TestLyricsFilesThatAreNotUTF8(t *testing.T) {
	for name, data := range map[string]string{
		"UTF-8":        "Fr\u00fch",
		"UTF-16LE":     "\xff\xfeF\x00r\x00\xfc\x00h\x00",
		"UTF-16BE":     "\xfe\xff\x00F\x00r\x00\xfc\x00h",
		"Windows-1252": "Fr\xfch",
	} {
		if got := DecodeLyrics([]byte(data)); got != "Fr\u00fch" {
			t.Errorf("%s: %q", name, got)
		}
	}
}
