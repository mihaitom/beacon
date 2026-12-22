package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestARenamedArtistIsLookedUpAgain(t *testing.T) {
	st := openTestStore(t, make([]byte, 32))
	ctx := context.Background()
	if _, err := st.db.Exec(`INSERT INTO artist (id, key, name, order_name, mbz_artist_id, created_at, updated_at)
		VALUES ('a1', 'name:alpha', 'Alpha', 'alpha', '', 0, 0), ('b1', 'name:beta', 'Beta', 'beta', '', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	lib, err := st.EnsureLibrary(ctx, "Music", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	links := map[string][]string{}
	for _, id := range []string{"a1", "b1"} {
		if _, err := st.db.Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title,
			created_at, updated_at) VALUES (?, ?, ?, 0, 1, 't', 't', 0, 0)`, "s"+id, lib.ID, id+".mp3"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES (?, ?, 0)`, "s"+id, id); err != nil {
			t.Fatal(err)
		}
		links["s"+id] = []string{id}
	}
	for _, id := range []string{"a1", "b1"} {
		if err := st.SaveArtistInfo(ctx, ArtistInfo{ArtistID: id, ImageURL: "x", FetchedAt: 1}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveFanart(ctx, id, "y", nil, time.Unix(1, 0), time.Unix(2, 0)); err != nil {
			t.Fatal(err)
		}
	}
	err = st.writeGroups(ctx, groupChange{
		libraryID:      lib.ID,
		songArtists:    links,
		oldSongArtists: links,
		oldArtists: map[string]*artistRow{
			"a1": {id: "a1", key: "name:alpha", name: "Alpha", orderName: "alpha"},
			"b1": {id: "b1", key: "name:beta", name: "Beta", orderName: "beta"},
		},
		newArtists: []artistRow{
			{id: "a1", key: "name:alpha", name: "Alpha", sortName: "Alpha, The", orderName: "alpha"},
			{id: "b1", key: "name:beta", name: "Beta!", orderName: "beta"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	rows, err := st.db.Query(`SELECT artist_id FROM artist_fanart`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		kept = append(kept, id)
	}
	rows.Close()
	if len(kept) != 1 || kept[0] != "a1" {
		t.Errorf("Fanart.tv's pictures kept for %v, want only the artist not renamed", kept)
	}
	if _, err := st.ArtistInfo(ctx, "a1"); err != nil {
		t.Errorf("a new sort name is no reason to ask again: %v", err)
	}
	if _, err := st.ArtistInfo(ctx, "b1"); err != ErrNotFound {
		t.Errorf("renamed, still known: %v", err)
	}
	// Info for an artist gone meanwhile is not kept.
	if err := st.SaveArtistInfo(ctx, ArtistInfo{ArtistID: "gone", FetchedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ArtistInfo(ctx, "gone"); err != ErrNotFound {
		t.Errorf("kept for no one: %v", err)
	}
}

func TestExternalInfoIsOnUntilSwitchedOff(t *testing.T) {
	st := openTestStore(t, make([]byte, 32))
	ctx := context.Background()
	if !st.ExternalInfoOn(ctx) {
		t.Error("off by default")
	}
	st.SetSetting(ctx, SettingExternalInfo, "off")
	if st.ExternalInfoOn(ctx) {
		t.Error("still on")
	}
	st.SetSetting(ctx, SettingExternalInfo, "on")
	if !st.ExternalInfoOn(ctx) {
		t.Error("not on again")
	}
}

func TestAnArtistOnlyOnAlbumsHasItsPicture(t *testing.T) {
	st := openTestStore(t, make([]byte, 32))
	ctx := context.Background()
	lib, err := st.EnsureLibrary(ctx, "Music", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO artist (id, key, name, order_name, mbz_artist_id, created_at, updated_at)
			VALUES ('c1', 'name:composer', 'Composer', 'composer', '', 0, 0)`,
		`INSERT INTO album (id, library_id, key, name, order_name, created_at, updated_at)
			VALUES ('al1', ?, 'k', 'Works', 'works', 0, 0)`,
		`INSERT INTO album_artist (album_id, artist_id, position) VALUES ('al1', 'c1', 0)`,
	} {
		var args []any
		if strings.Contains(q, "?") {
			args = []any{lib.ID}
		}
		if _, err := st.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	if todo, err := st.ArtistsToLookUp(ctx, time.Now(), 10); err != nil || len(todo) != 1 {
		t.Fatalf("not looked up: %v %v", todo, err)
	}
	if err := st.SaveArtistInfo(ctx, ArtistInfo{ArtistID: "c1", ImageURL: "https://x.dzcdn.net/c.jpg", FetchedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if url, err := st.ArtistPicture(ctx, "c1", Libraries{lib.ID}); err != nil || url == "" {
		t.Errorf("album artist: %q %v", url, err)
	}
	if _, err := st.ArtistPicture(ctx, "c1", Libraries{lib.ID + 1}); err != ErrNotFound {
		t.Errorf("a stranger: %v", err)
	}
}
