package tags

import (
	"reflect"
	"testing"
)

func TestSplitsAnArtistCreditButKeepsItsDisplayForm(t *testing.T) {
	tr := Parse(map[string][]string{"ARTIST": {"Daft Punk feat. Pharrell Williams"}})
	if got := names(tr.Artists); !reflect.DeepEqual(got, []string{"Daft Punk", "Pharrell Williams"}) {
		t.Fatalf("artists %v", got)
	}
	if tr.DisplayArtist != "Daft Punk feat. Pharrell Williams" {
		t.Fatalf("display %q", tr.DisplayArtist)
	}
}

func TestTheMultiValuedArtistsTagWinsOverSplitting(t *testing.T) {
	tr := Parse(map[string][]string{
		"ARTIST":               {"Simon & Garfunkel / Someone"},
		"ARTISTS":              {"Simon & Garfunkel", "Someone"},
		"MUSICBRAINZ_ARTISTID": {"AAA", "BBB"},
	})
	if got := names(tr.Artists); !reflect.DeepEqual(got, []string{"Simon & Garfunkel", "Someone"}) {
		t.Fatalf("artists %v", got)
	}
	if tr.Artists[1].MBID != "bbb" {
		t.Fatalf("mbid not paired by position: %+v", tr.Artists)
	}
}

func TestMBIDsAreNotGuessedWhenCountsDiffer(t *testing.T) {
	tr := Parse(map[string][]string{
		"ARTISTS":              {"A", "B"},
		"MUSICBRAINZ_ARTISTID": {"only-one"},
	})
	for _, a := range tr.Artists {
		if a.MBID != "" {
			t.Fatalf("guessed an id: %+v", tr.Artists)
		}
	}
}

func TestAlbumArtistFallsBackToTheFirstTrackArtist(t *testing.T) {
	tr := Parse(map[string][]string{"ARTIST": {"A feat. B"}})
	if got := names(tr.AlbumArtists); !reflect.DeepEqual(got, []string{"A"}) {
		t.Fatalf("album artists %v", got)
	}
	if tr.DisplayAlbumArtist != "A" {
		t.Fatalf("display %q", tr.DisplayAlbumArtist)
	}
}

func TestACompilationWithoutAlbumArtistIsVariousArtists(t *testing.T) {
	tr := Parse(map[string][]string{"ARTIST": {"A"}, "COMPILATION": {"1"}})
	if len(tr.AlbumArtists) != 1 || tr.AlbumArtists[0].MBID != VariousArtistsMBID {
		t.Fatalf("album artists %+v", tr.AlbumArtists)
	}
	if tr.DisplayAlbumArtist != VariousArtists {
		t.Fatalf("display %q", tr.DisplayAlbumArtist)
	}
}

func TestVariousArtistsByIdMakesACompilation(t *testing.T) {
	tr := Parse(map[string][]string{
		"ALBUMARTIST":               {"Verschiedene"},
		"MUSICBRAINZ_ALBUMARTISTID": {VariousArtistsMBID},
	})
	if !tr.Compilation {
		t.Fatal("not a compilation")
	}
	// Named as tagged: "[Various Artists]" is a common, deliberate choice.
	if tr.DisplayAlbumArtist != "Verschiedene" {
		t.Fatalf("renamed to %q", tr.DisplayAlbumArtist)
	}
}

func TestTheReleaseCommentIsTheVersionAlsoUnderItsID3Name(t *testing.T) {
	tr := Parse(map[string][]string{"ALBUM": {"Duran Duran"}, "MUSICBRAINZ ALBUM COMMENT": {"debut album"}})
	if tr.AlbumVersion != "debut album" {
		t.Fatalf("version %q", tr.AlbumVersion)
	}
}

func TestAVinylsNumberIsItsSide(t *testing.T) {
	for value, want := range map[string]string{"A1": "A1", " b12/20 ": "B12", "AA": "AA", "7": "", "": "", "n/a": "", "NO": "", "Side A": "", "A1b": ""} {
		if tr := Parse(map[string][]string{"TRACKNUMBER": {value}}); tr.TrackSide != want {
			t.Errorf("%q: side %q, want %q", value, tr.TrackSide, want)
		}
	}
}

func TestNumbersDatesAndGenres(t *testing.T) {
	tr := Parse(map[string][]string{
		"TRACKNUMBER":  {"03/12"},
		"DISCNUMBER":   {"2"},
		"DATE":         {"1983-05-02"},
		"ORIGINALYEAR": {"1979"},
		"GENRE":        {"Art Rock", "Rock; Pop/Rock"},
		"BPM":          {"127.6"},
	})
	if tr.Track != 3 || tr.Disc != 2 {
		t.Fatalf("track %d disc %d", tr.Track, tr.Disc)
	}
	if tr.Year != 1983 || tr.OriginalYear != 1979 {
		t.Fatalf("years %d %d", tr.Year, tr.OriginalYear)
	}
	if !reflect.DeepEqual(tr.Genres, []string{"Art Rock", "Rock", "Pop"}) {
		t.Fatalf("genres %v", tr.Genres)
	}
	if tr.BPM != 128 {
		t.Fatalf("bpm %d", tr.BPM)
	}
}

func TestReplayGainReadsDecibelsAndFallsBackToR128(t *testing.T) {
	tr := Parse(map[string][]string{
		"REPLAYGAIN_TRACK_GAIN": {"-6.50 dB"},
		"REPLAYGAIN_TRACK_PEAK": {"0.98"},
		"R128_ALBUM_GAIN":       {"-1280"},
	})
	rg := tr.ReplayGain
	if rg.TrackGain == nil || *rg.TrackGain != -6.5 || *rg.TrackPeak != 0.98 {
		t.Fatalf("track %+v", rg)
	}
	// -1280/256 = -5 dB against -23 LUFS is 0 dB against -18.
	if rg.AlbumGain == nil || *rg.AlbumGain != 0 {
		t.Fatalf("album gain from R128: %v", rg.AlbumGain)
	}
	if rg.AlbumPeak != nil {
		t.Fatal("a missing peak must stay missing, not 0")
	}
}

func TestOrderNameDropsArticlesAndDiacritics(t *testing.T) {
	cases := map[[2]string]string{
		{"The Beatles", ""}:   "beatles",
		{"Ärzte", ""}:         "arzte",
		{"The", ""}:           "the",
		{"Beatles, The", "x"}: "x",
		{"Los Lobos", ""}:     "lobos",
		{"Björk", ""}:         "bjork",
		{"Ελευθερία", ""}:     "ελευθερια",
		{"Ёлка", ""}:          "елка",
		// Elsewhere the marks are part of the word.
		{"プラチナ・ジェット", ""}: "プラチナ・ジェット",
		{"ภาษาไทย", ""}:   "ภาษาไทย",
	}
	for in, want := range cases {
		if got := OrderName(in[0], in[1]); got != want {
			t.Errorf("OrderName(%q,%q) = %q, want %q", in[0], in[1], got, want)
		}
	}
	for name, want := range map[string]string{"arzte": "A", "10cc": "#", "wham": "W", "xtc": "X-Z", "zz top": "X-Z", "シートベルツ": "#", "": "#"} {
		if got := IndexLetter(name); got != want {
			t.Errorf("IndexLetter(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestNFCJoinsDecomposedNames(t *testing.T) {
	if NFC("Björk") != "Björk" {
		t.Fatal("not composed")
	}
}

func names(credits []Credit) []string {
	out := make([]string, len(credits))
	for i, c := range credits {
		out[i] = c.Name
	}
	return out
}

func TestFeaturingIsSplitWithoutItsDotAndInAnyCase(t *testing.T) {
	for _, credit := range []string{"A Feat. B", "A feat B", "A FT B", "A ft. B"} {
		tr := Parse(map[string][]string{"ALBUMARTIST": {credit}})
		if got := names(tr.AlbumArtists); !reflect.DeepEqual(got, []string{"A", "B"}) {
			t.Errorf("%q: %v", credit, got)
		}
	}
	// Inside a word it is no separator.
	tr := Parse(map[string][]string{"ARTIST": {"Left Feather"}})
	if got := names(tr.Artists); !reflect.DeepEqual(got, []string{"Left Feather"}) {
		t.Fatalf("%v", got)
	}
}

// Fold drops a mark only after a Latin, Greek or Cyrillic letter, mark by
// mark: the letter before each one decides.
func TestFoldStripsMarksOnlyFromLatinGreekAndCyrillic(t *testing.T) {
	for in, want := range map[string]string{
		"Crème Brûlée":    "creme brulee",
		"é":              "e",      // decomposed already
		"́e":              "́e",     // a mark with no letter before it stays
		"ガ é パ":          "ガ e パ",  // each mark goes with its own letter
		"é̂":              "e",      // two marks on one letter
		"Ā゙":              "a",      // a kana mark after a Latin letter goes too
		"が́":              "が́",     // a Latin mark after kana stays
		"ΆΣΜΑ":            "ασμα",   // Greek
		"Йошкар":          "иошкар", // Cyrillic (Й is И with a breve)
		"  Two   Spaces ": "two spaces",
	} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLyricsUnderAnotherName(t *testing.T) {
	for _, c := range []struct {
		raw  map[string][]string
		want string
	}{
		{map[string][]string{"LYRICS": {"a"}, "SYNCEDLYRICS": {"b"}}, "a"},
		{map[string][]string{"LYRICS": {""}, "SYNCEDLYRICS": {"b"}, "UNSYNCEDLYRICS": {"c"}}, "b"},
		{map[string][]string{"UNSYNCEDLYRICS": {"c"}, "LYRICS:ENG": {"d"}}, "c"},
		{map[string][]string{"LYRICS:ENG": {"d"}, "LYRICS:DEU": {"e"}, "LYRICS:": {""}}, "e"},
		{map[string][]string{"LYRICIST": {"f"}}, ""},
	} {
		if got := Parse(c.raw).Lyrics; got != c.want {
			t.Errorf("%v: %q", c.raw, got)
		}
	}
}
