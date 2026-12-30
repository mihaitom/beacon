package store

import "testing"

func TestAnAlbumIsNamedAfterWhatMostOfItsSongsSay(t *testing.T) {
	songs := func(names ...string) []*groupSong {
		out := make([]*groupSong, len(names))
		for i, n := range names {
			out[i] = &groupSong{album: n, track: i + 1}
		}
		return out
	}
	name := func(sg *groupSong) string { return sg.album }
	for _, c := range []struct {
		names []string
		want  string
	}{
		{[]string{"With Luv'", "With Luv’", "With Luv’"}, "With Luv’"},
		{[]string{"Room Service", "Room Service + Bonus"}, "Room Service"},
		{[]string{"", "Levels"}, "Levels"},
		{[]string{"", "", "Levels"}, ""},
	} {
		if got := mostCommon(songs(c.names...), name); got != c.want {
			t.Errorf("%q: got %q, want %q", c.names, got, c.want)
		}
	}
	// Two files of one track: whichever comes first by its path.
	for _, names := range [][]string{{"The Band", "Band"}, {"Band", "The Band"}} {
		both := songs(names...)
		both[0].track, both[1].track = 6, 6
		if got := mostCommon(both, name); got != "Band" {
			t.Errorf("%q: %q", names, got)
		}
	}
}
