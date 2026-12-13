package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// Every song is in one of the counts or in none, per library: what the
// tools page draws its bars and lines from.
func TestCoverageCountsEachSongOnce(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	a, _ := st.EnsureLibrary(ctx, "A", "/music/a")
	b, _ := st.EnsureLibrary(ctx, "B", "/music/b")
	st.EnsureLibrary(ctx, "Empty", "/music/empty")

	type song struct {
		lib                       int64
		suffix                    string
		track, album              bool
		loudChecked, tempoChecked bool
		bpm                       int
		missing                   bool
	}
	songs := []song{
		{lib: a.ID, suffix: "flac", track: true, album: true, bpm: 120},     // done, done
		{lib: a.ID, suffix: "flac"},                                         // open, open
		{lib: a.ID, suffix: "flac", track: true, loudChecked: true},         // partial, open
		{lib: a.ID, suffix: "flac", loudChecked: true, tempoChecked: true},  // unsure, unsure
		{lib: a.ID, suffix: "flac", album: true, loudChecked: true},         // unsure: too short in a measured album
		{lib: a.ID, suffix: "aac"},                                          // not written
		{lib: a.ID, suffix: "aac", track: true, album: true},                // done though not written
		{lib: a.ID, suffix: "flac", missing: true},                          // not counted
		{lib: b.ID, suffix: "mp3", track: true, loudChecked: true, bpm: 90}, // partial, done
	}
	const mtime = 100
	for i, s := range songs {
		var track, album any
		if s.track {
			track = -6.5
		}
		if s.album {
			album = -7.0
		}
		checked := func(c bool) int {
			if c {
				return mtime
			}
			return 0
		}
		_, err := st.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title,
			created_at, updated_at, suffix, rg_track_gain, rg_album_gain, bpm,
			loudness_checked_mtime, tempo_checked_mtime, missing)
			VALUES (?, ?, ?, ?, 1, 't', 't', 0, 0, ?, ?, ?, ?, ?, ?, ?)`,
			NewID(), s.lib, string(rune('a'+i)), mtime, s.suffix, track, album, s.bpm,
			checked(s.loudChecked), checked(s.tempoChecked), s.missing)
		if err != nil {
			t.Fatal(err)
		}
	}

	got, err := st.Coverage(ctx, []string{"flac", "mp3"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]Coverage{
		a.ID: {Songs: 7, Writable: 5,
			Loudness: CoverageCount{Done: 2, Open: 1, Partial: 1, Unsure: 2},
			Tempo:    CoverageCount{Done: 1, Open: 3, Unsure: 1}},
		b.ID: {Songs: 1, Writable: 1,
			Loudness: CoverageCount{Partial: 1},
			Tempo:    CoverageCount{Done: 1}},
	}
	if len(got) != len(want) {
		t.Errorf("libraries %v", got)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("library %d: got %+v, want %+v", id, got[id], w)
		}
	}
}

func TestDuplicatesAreListedByKindWordsAndPage(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	lib, _ := st.EnsureLibrary(ctx, "A", "/music/a")
	add := func(path, title string, missing bool) string {
		id := NewID()
		if _, err := st.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title,
			created_at, updated_at, missing) VALUES (?, ?, ?, 1, 1, ?, ?, 0, 0, ?)`,
			id, lib.ID, path, title, title, missing); err != nil {
			t.Fatal(err)
		}
		return id
	}
	groups := []DuplicateGroup{
		{ID: "g1", Kind: "exact", SongIDs: []string{add("1a", "Hello", false), add("1b", "Hello", false)}},
		{ID: "g2", Kind: "tags", SongIDs: []string{add("2a", "100% Pure", false), add("2b", "100% Pure", false)}},
		{ID: "g3", Kind: "tags", SongIDs: []string{add("3a", "1000 Pure", false), add("3b", "Other", false)}},
		// One copy left since the search: not a group any more.
		{ID: "g4", Kind: "tags", SongIDs: []string{add("4a", "Gone", false), add("4b", "Gone", true)}},
	}
	for i := range groups {
		groups[i].Suggested = groups[i].SongIDs[0]
	}
	if err := st.ReplaceDuplicates(ctx, groups, time.Unix(5, 0)); err != nil {
		t.Fatal(err)
	}
	list := func(f DuplicateFilter) []string {
		t.Helper()
		if f.Limit == 0 {
			f.Limit = 20
		}
		got, err := st.Duplicates(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, g := range got.Groups {
			out = append(out, g.ID)
		}
		return append(out, fmt.Sprint(got.Total))
	}
	for name, c := range map[string]struct {
		f    DuplicateFilter
		want []string
	}{
		"all":            {DuplicateFilter{}, []string{"g1", "g2", "g3", "3"}},
		"kind":           {DuplicateFilter{Kind: "tags"}, []string{"g2", "g3", "2"}},
		"a % is literal": {DuplicateFilter{Words: []string{"100%"}}, []string{"g2", "1"}},
		"every word":     {DuplicateFilter{Words: []string{"pure", "other"}}, []string{"g3", "1"}},
		"a page":         {DuplicateFilter{Offset: 1, Limit: 1}, []string{"g2", "3"}},
	} {
		if got := list(c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if at, _ := st.DuplicateSearchedAt(ctx); at.Unix() != 5 {
		t.Errorf("searched at %v", at)
	}
}
