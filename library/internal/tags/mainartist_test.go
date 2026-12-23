package tags

import "testing"

func TestTheMainArtistOfACredit(t *testing.T) {
	for _, c := range []struct {
		credit string
		own    []string
		songs  [][]string
		want   string
	}{
		{"David Guetta, Alok & Stick Figure", nil, [][]string{{"David Guetta", "Alok", "Stick Figure"}}, "David Guetta"},
		{"David Guetta & Chris Willis vs. Tocadisco", nil, [][]string{{"David Guetta", "Chris Willis", "Tocadisco"}}, "David Guetta"},
		// Split at "feat." only, the first of them is two.
		{"A & B feat. C", []string{"A & B", "C"}, [][]string{{"A", "B", "C"}}, "A"},
		{"A & B feat. C", []string{"A & B", "C"}, nil, "A & B"},
		{"A feat. B", []string{"A", "B"}, [][]string{{"Z"}}, "A"},
		// One song that says it is enough, also with a guest of its own.
		{"A & B", nil, [][]string{{"A"}, {"A", "B", "Guest"}}, "A"},
		{"A & B, C & D", nil, [][]string{{"A & B", "C", "Guest", "D"}}, "A & B"},
		{"A, B & C", nil, [][]string{{"A", "C"}}, "A, B & C"},
		{"Beyoncé & JAY-Z", nil, [][]string{{"BEYONCE", "Jay-Z"}}, "BEYONCE"},
		// Bands, and what nobody spells out.
		{"Simon & Garfunkel", []string{"Simon & Garfunkel"}, [][]string{{"Simon & Garfunkel"}}, "Simon & Garfunkel"},
		{"Nick Cave & The Bad Seeds", nil, [][]string{{"Nick Cave"}, {"Nick Cave", "Warren Ellis"}}, "Nick Cave & The Bad Seeds"},
		{"Nick & Co", nil, [][]string{{"Nick", "Co"}, {"Nick & Co"}}, "Nick & Co"},
		{"Anastacia & B", nil, [][]string{{"Ana", "B"}}, "Anastacia & B"},
		{"The A & B", nil, [][]string{{"A", "B"}}, "The A & B"},
		{"A plus B", nil, [][]string{{"A", "B"}}, "A plus B"},
		{"Various Artists", []string{"Various Artists"}, [][]string{{"A"}, {"B", "C"}}, "Various Artists"},
		{"", nil, [][]string{nil}, ""},
	} {
		if got := MainArtist(c.credit, "", c.own, c.songs); got != c.want {
			t.Errorf("%q by %v: %q, want %q", c.credit, c.songs, got, c.want)
		}
	}
}

func TestTheMainArtistByMusicBrainzId(t *testing.T) {
	raw := map[string][]string{"ALBUMARTIST": {"A & B"}, "MUSICBRAINZ_ALBUMARTISTID": {"ID-A", "ID-B"},
		"ARTIST": {"A"}, "MUSICBRAINZ_ARTISTID": {"id-a"}}
	if got := Parse(raw).MainAlbumArtist(); got != "A" {
		t.Errorf("%q", got)
	}
	raw["MUSICBRAINZ_ARTISTID"] = []string{"id-z"}
	if got := Parse(raw).MainAlbumArtist(); got != "A & B" {
		t.Errorf("another artist's: %q", got)
	}
}
