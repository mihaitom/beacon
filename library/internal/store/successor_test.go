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
	// gone: missing, never offered however new.
	if _, err := e.st.db.Exec(`UPDATE song SET created_at = CASE id WHEN 'paranoid' THEN 100
		WHEN 'sowhat' THEN 99 WHEN 'gone' THEN 200 ELSE 0 END`); err != nil {
		t.Fatal(err)
	}
	got, err := e.st.SongsAddedSince(context.Background(), 100)
	if err != nil || len(got) != 1 || got[0].ID != "paranoid" {
		t.Errorf("%+v %v", got, err)
	}
}

func TestAPlaylistHoldingSeveralMissingSongsCountsOnce(t *testing.T) {
	e := newSmartEnv(t)
	st, ctx := e.st, context.Background()
	var lib int64
	st.db.QueryRow(`SELECT library_id FROM song LIMIT 1`).Scan(&lib)
	if _, err := st.db.Exec(`INSERT INTO song (id, library_id, path, missing, missing_since, mtime, size, title,
		order_title, created_at, updated_at) VALUES ('also', ?, 'also.flac', 1, 5, 0, 1, 'also', 'also', 0, 0)`, lib); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreatePlaylist(ctx, e.me, "both", []string{"gone", "also"}); err != nil {
		t.Fatal(err)
	}
	page, err := st.MissingSongs(ctx, 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if page.Removable.Playlists != 1 || page.Songs[0].Held.Playlists != 1 || page.Songs[1].Held.Playlists != 1 {
		t.Errorf("all %d, each %d %d", page.Removable.Playlists, page.Songs[0].Held.Playlists, page.Songs[1].Held.Playlists)
	}
}

func TestAMissingCandidateIsOnlyAMissingSong(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	if _, err := e.st.db.Exec(`UPDATE song SET missing_since = 77, mbz_recording_id = 'rec' WHERE id = 'gone'`); err != nil {
		t.Fatal(err)
	}
	c, since, err := e.st.MissingCandidate(ctx, "gone")
	if err != nil || c.Title != "All Blues" || c.Recording != "rec" || c.LibraryPath == "" || since != 77 {
		t.Errorf("%+v since %d: %v", c, since, err)
	}
	for _, id := range []string{"blue", "nothing"} {
		if _, _, err := e.st.MissingCandidate(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

func TestAnUnknownSuccessorIsRefused(t *testing.T) {
	e := newSmartEnv(t)
	if err := e.st.TakeOver(context.Background(), "gone", DuplicateSong{ID: "nothing"}); !errors.Is(err, ErrSuccessorGone) {
		t.Errorf("%v", err)
	}
	var n int
	e.st.db.QueryRow(`SELECT count(*) FROM song WHERE id = 'gone'`).Scan(&n)
	if n != 1 {
		t.Error("the missing song went anyway")
	}
}

func TestPresentSongsAreFoundByEveryWord(t *testing.T) {
	e := newSmartEnv(t) // blue, sowhat, paranoid there; gone missing
	ctx := context.Background()
	if _, err := e.st.db.Exec(`UPDATE song SET artist = CASE id WHEN 'paranoid' THEN 'Black Sabbath' ELSE 'Miles Davis' END`); err != nil {
		t.Fatal(err)
	}
	ids := func(songs []DuplicateSong) []string {
		var out []string
		for _, s := range songs {
			out = append(out, s.ID)
		}
		return out
	}
	// "All Blues" is missing: never offered.
	if got, err := e.st.FindPresentSongs(ctx, []string{"miles", "blue"}, 10); err != nil || !slices.Equal(ids(got), []string{"blue"}) {
		t.Errorf("miles blue: %v %v", ids(got), err)
	}
	if got, _ := e.st.FindPresentSongs(ctx, []string{"100%"}, 10); len(got) != 0 {
		t.Errorf("a percent sign matched as a wildcard: %v", ids(got))
	}
	if got, _ := e.st.FindPresentSongs(ctx, []string{"flac"}, 2); len(got) != 2 {
		t.Errorf("limit: %v", ids(got))
	}
	if got, _ := e.st.PresentSongs(ctx, []string{"paranoid", "gone", "blue"}); !slices.Equal(ids(got), []string{"paranoid", "blue"}) {
		t.Errorf("present, in the order asked: %v", ids(got))
	}
}
