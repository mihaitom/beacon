package store

import "testing"

func TestAnAlbumIsNamedAfterWhatMostOfItsSongsSay(t *testing.T) {
	songs := func(names ...string) []*groupSong {
		out := make([]*groupSong, len(names))
		for i, n := range names {
			out[i] = &groupSong{album: n}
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
}
