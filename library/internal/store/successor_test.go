package store

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestAMissingSongsHistoryGoesToItsSuccessor(t *testing.T) {
	e := newSmartEnv(t) // blue, sowhat and paranoid there, gone missing
	st, ctx := e.st, context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := st.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	var lib int64
	st.db.QueryRow(`SELECT library_id FROM song LIMIT 1`).Scan(&lib)
	exec(`INSERT INTO album (id, library_id, key, name, order_name, created_at, updated_at) VALUES
		('old', ?, 'old', 'Old', 'old', 0, 0), ('new', ?, 'new', 'New', 'new', 0, 0)`, lib, lib)
	exec(`UPDATE song SET album_id = 'old' WHERE id = 'gone'`)
	exec(`UPDATE song SET album_id = 'new' WHERE id = 'paranoid'`)
	exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating, play_count, played_at) VALUES
		(?, 'song', 'gone', 1, 4, 3, 10), (?, 'album', 'old', 1, 0, 0, NULL)`, e.me, e.me)
	exec(`INSERT INTO bookmark (user_id, song_id, position, created_at, updated_at) VALUES (?, 'gone', 7, 0, 0)`, e.me)
	exec(`INSERT INTO play (id, user_id, song_id, played_at, for_connect) VALUES ('p1', ?, 'gone', 1, 1)`, e.me)
	both, err := st.CreatePlaylist(ctx, e.me, "both", []string{"gone", "paranoid"})
	if err != nil {
		t.Fatal(err)
	}
	only, err := st.CreatePlaylist(ctx, e.me, "only", []string{"blue", "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SavePlayQueue(ctx, e.me, []string{"blue", "gone"}, 1, 0, "test"); err != nil {
		t.Fatal(err)
	}

	successor, err := st.PresentSongs(ctx, []string{"paranoid"})
	if err != nil || len(successor) != 1 {
		t.Fatalf("%v %v", successor, err)
	}
	exec(`INSERT INTO duplicate_move (song_id, from_path, to_path) VALUES ('paranoid', 'a', 'b')`)
	if err := st.TakeOver(ctx, "gone", successor[0]); !errors.Is(err, ErrMoving) {
		t.Errorf("a successor being moved: %v", err)
	}
	exec(`DELETE FROM duplicate_move`)
	if err := st.TakeOver(ctx, "blue", successor[0]); !errors.Is(err, ErrNotFound) {
		t.Errorf("a song that is there: %v", err)
	}
	if err := st.TakeOver(ctx, "gone", DuplicateSong{ID: "gone"}); !errors.Is(err, ErrSuccessorGone) {
		t.Errorf("a missing successor: %v", err)
	}
	if err := st.TakeOver(ctx, "gone", successor[0]); err != nil {
		t.Fatal(err)
	}

	var starred, rating, plays int
	st.db.QueryRow(`SELECT starred_at IS NOT NULL, rating, play_count FROM annotation
		WHERE item_type = 'song' AND item_id = 'paranoid' AND user_id = ?`, e.me).Scan(&starred, &rating, &plays)
	// paranoid had one play of its own.
	if starred != 1 || rating != 4 || plays != 4 {
		t.Errorf("song marks: starred %d, rating %d, plays %d", starred, rating, plays)
	}
	var albumStarred int
	st.db.QueryRow(`SELECT count(*) FROM annotation WHERE item_type = 'album' AND item_id = 'new' AND starred_at IS NOT NULL`).Scan(&albumStarred)
	if albumStarred != 1 {
		t.Error("the emptied album's favourite did not go to the successor's album")
	}
	for name, q := range map[string]string{
		"the missing song":   `SELECT count(*) FROM song WHERE id = 'gone'`,
		"its old album":      `SELECT count(*) FROM album WHERE id = 'old'`,
		"its marks":          `SELECT count(*) FROM annotation WHERE item_id IN ('gone', 'old')`,
		"plays of it":        `SELECT count(*) FROM play WHERE song_id = 'gone'`,
		"its bookmark":       `SELECT count(*) FROM bookmark WHERE song_id = 'gone'`,
		"its playlist place": `SELECT count(*) FROM playlist_song WHERE song_id = 'gone'`,
		"its queue place":    `SELECT count(*) FROM play_queue_song WHERE song_id = 'gone'`,
	} {
		var n int
		st.db.QueryRow(q).Scan(&n)
		if n != 0 {
			t.Errorf("%s is still there", name)
		}
	}
	var played string
	st.db.QueryRow(`SELECT song_id FROM play WHERE id = 'p1'`).Scan(&played)
	var bookmark int64
	st.db.QueryRow(`SELECT position FROM bookmark WHERE song_id = 'paranoid'`).Scan(&bookmark)
	if played != "paranoid" || bookmark != 7 {
		t.Errorf("play went to %q, bookmark at %d", played, bookmark)
	}
	for id, want := range map[string][]string{both: {"paranoid"}, only: {"blue", "paranoid"}} {
		if got, _ := playlistSongIDs(ctx, st.db, id); !slices.Equal(got, want) {
			t.Errorf("playlist %v, want %v", got, want)
		}
	}
	queue, _ := stringColumnDB(st, `SELECT song_id FROM play_queue_song WHERE user_id = ? ORDER BY position`, e.me)
	if !slices.Equal(queue, []string{"blue", "paranoid"}) {
		t.Errorf("queue %v", queue)
	}
	rs, err := st.DuplicateResolutions(ctx)
	if err != nil || len(rs) != 1 || rs[0].KeptID != "paranoid" || !slices.Equal(rs[0].Moved, []string{"gone"}) ||
		rs[0].Title != "Paranoid" {
		t.Errorf("for connect: %+v %v", rs, err)
	}
}

func TestLosingReachNamesWhoSeesOnlyTheMissingSongsLibrary(t *testing.T) {
	e := newSmartEnv(t) // me sees the first library, other none
	st, ctx := e.st, context.Background()
	var first int64
	st.db.QueryRow(`SELECT library_id FROM song LIMIT 1`).Scan(&first)
	second, err := st.EnsureLibrary(ctx, "Second", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO user_library (user_id, library_id) VALUES (?, ?)`, e.other, second.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.LosingReach(ctx, first, second.ID); !slices.Equal(got, []string{"me"}) {
		t.Errorf("first to second: %v", got)
	}
	if got, _ := st.LosingReach(ctx, first, first); len(got) != 0 {
		t.Errorf("within one library: %v", got)
	}
	if _, err := st.db.Exec(`INSERT INTO user_library (user_id, library_id) VALUES (?, ?)`, e.me, second.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.LosingReach(ctx, first, second.ID); len(got) != 0 {
		t.Errorf("me sees both: %v", got)
	}
}

func TestSongsAddedSinceAreThoseFirstScannedThen(t *testing.T) {
	e := newSmartEnv(t)
	if _, err := e.st.db.Exec(`UPDATE song SET created_at = 100 WHERE id = 'paranoid'`); err != nil {
		t.Fatal(err)
	}
	got, err := e.st.SongsAddedSince(context.Background(), 50)
	if err != nil || len(got) != 1 || got[0].ID != "paranoid" {
		t.Errorf("%+v %v", got, err)
	}
}
