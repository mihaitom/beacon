package tags

import "testing"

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
