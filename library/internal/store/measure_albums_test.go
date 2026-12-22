package store

import (
	"slices"
	"testing"
)

// A song gone from the disk is no reason to measure its album.
func TestAnAlbumWithOnlyAMissingSongUnmeasuredIsNotMeasured(t *testing.T) {
	st := openTestStore(t, nil)
	lib, err := st.EnsureLibrary(t.Context(), "Music", "/music")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		id, album string
		missing   bool
	}{{"gone", "a", true}, {"there", "b", false}} {
		if _, err := st.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, album_id,
			suffix, missing, created_at, updated_at) VALUES (?, ?, ?, 1, 1, 't', 't', ?, 'mp3', ?, 0, 0)`,
			s.id, lib.ID, s.id+".mp3", s.album, s.missing); err != nil {
			t.Fatal(err)
		}
	}
	for _, all := range []bool{false, true} {
		got, err := st.AlbumsToMeasure(t.Context(), []string{"mp3"}, true, true, all)
		if err != nil || !slices.Equal(got, []string{"b"}) {
			t.Errorf("all %v: %v, %v", all, got, err)
		}
	}
}
