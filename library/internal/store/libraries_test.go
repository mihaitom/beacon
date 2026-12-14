package store

import (
	"context"
	"errors"
	"testing"
)

func TestLibrariesOverlapOnlyWhenOneHoldsTheOther(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	if _, err := st.CreateLibrary(ctx, "Rock", "/music/Rock", nil); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]error{
		"/music/Rockabilly": nil, // a name that starts the same is another folder
		"/music/Rock/Live":  ErrOverlap,
		"/music":            ErrOverlap,
		"/music/Rock/":      ErrOverlap,
		"/music/Jazz":       nil,
	} {
		if _, err := st.CreateLibrary(ctx, "x", path, nil); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", path, err, want)
		}
	}
}

func TestALibraryChangesAllAtOnceOrNotAtAll(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	u, _ := st.CreateUser(ctx, "someone", "pw", false)
	lib, _ := st.CreateLibrary(ctx, "Old", "/music/a", []string{u.ID})
	name := "New"
	if err := st.ChangeLibrary(ctx, lib.ID, LibraryChange{Name: &name, Users: []string{"nobody"}, SetUsers: true}); !errors.Is(err, ErrUnknownUser) {
		t.Fatalf("%v", err)
	}
	infos, _ := st.LibraryInfos(ctx)
	if infos[0].Name != "Old" || len(infos[0].Users) != 1 {
		t.Errorf("changed halfway: %+v", infos[0])
	}
	if err := st.ChangeLibrary(ctx, 999, LibraryChange{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such library: %v", err)
	}
	// Leaving the users out leaves them.
	if err := st.ChangeLibrary(ctx, lib.ID, LibraryChange{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if infos, _ := st.LibraryInfos(ctx); infos[0].Name != "New" || len(infos[0].Users) != 1 {
		t.Errorf("%+v", infos[0])
	}
}

func TestADeletedLibraryLeavesNoArtistBehind(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	u, _ := st.CreateUser(ctx, "someone", "pw", false)
	lib, _ := st.CreateLibrary(ctx, "x", "/music/x", nil)
	other, _ := st.CreateLibrary(ctx, "y", "/music/y", nil)
	db := st.DB()
	for _, q := range []string{
		`INSERT INTO artist (id, key, name, order_name, created_at, updated_at) VALUES
			('gone', 'gone', 'Gone', 'gone', 0, 0), ('shared', 'shared', 'Shared', 'shared', 0, 0)`,
		`INSERT INTO artist_fts (rowid, name) SELECT rowid, name FROM artist`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	addSong := func(id string, library int64, artist string) {
		if _, err := db.Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, created_at, updated_at)
			VALUES (?, ?, ?, 0, 0, ?, ?, 0, 0)`,
			id, library, id+".mp3", id, id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES (?, ?, 0)`, id, artist); err != nil {
			t.Fatal(err)
		}
	}
	addSong("s1", lib.ID, "gone")
	addSong("s2", lib.ID, "shared")
	addSong("s3", other.ID, "shared")
	for _, item := range []struct{ kind, id string }{{"artist", "gone"}, {"artist", "shared"}, {"song", "s3"}} {
		db.Exec(`INSERT INTO annotation (user_id, item_type, item_id, rating) VALUES (?, ?, ?, 3)`, u.ID, item.kind, item.id)
	}
	db.Exec(`INSERT INTO bookmark (user_id, song_id, position, created_at, updated_at) VALUES (?, 's1', 1, 0, 0), (?, 's3', 1, 0, 0)`, u.ID, u.ID)

	if err := st.DeleteLibrary(ctx, lib.ID); err != nil {
		t.Fatal(err)
	}
	var artists, marks, fts int
	db.QueryRow(`SELECT count(*) FROM artist`).Scan(&artists)
	db.QueryRow(`SELECT count(*) FROM annotation`).Scan(&marks)
	db.QueryRow(`SELECT count(*) FROM artist_fts`).Scan(&fts)
	if artists != 1 || marks != 2 || fts != 1 {
		t.Errorf("artists %d, marks %d, search rows %d", artists, marks, fts)
	}
	var bookmarks int
	db.QueryRow(`SELECT count(*) FROM bookmark`).Scan(&bookmarks)
	if bookmarks != 1 {
		t.Errorf("bookmarks %d, want the other library's one", bookmarks)
	}
	if err := st.DeleteLibrary(ctx, lib.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("twice: %v", err)
	}
}

func TestWithinIsOneWay(t *testing.T) {
	for _, c := range []struct {
		path, dir string
		want      bool
	}{
		{"/music/Rock", "/music", true},
		{"/music", "/music", true},
		{"/music", "/music/Rock", false},
		{"/music/Rockabilly", "/music/Rock", false},
		{"/other", "/music", false},
	} {
		if got := Within(c.path, c.dir); got != c.want {
			t.Errorf("Within(%s, %s) = %v", c.path, c.dir, got)
		}
	}
}
