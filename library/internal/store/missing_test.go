package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestMissingSongsAreRemovedWithWhatHangsOnThem(t *testing.T) {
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
	exec(`INSERT INTO artist (id, key, name, order_name, created_at, updated_at) VALUES ('ghost', 'ghost', 'Ghost', 'ghost', 0, 0)`)
	exec(`INSERT INTO album (id, library_id, key, name, order_name, created_at, updated_at) VALUES
		('kob', ?, 'kob', 'Kind of Blue', 'kind of blue', 0, 0), ('lost', ?, 'lost', 'Lost', 'lost', 0, 0)`, lib, lib)
	exec(`UPDATE song SET album_id = 'kob' WHERE id IN ('blue', 'sowhat', 'gone')`)
	// lost: missing, the only song of its album and artist. waits: missing,
	// with a play Beacon's play history has not taken yet.
	for _, id := range []string{"lost", "waits"} {
		exec(`INSERT INTO song (id, library_id, path, missing, missing_since, mtime, size, title, order_title, album_id,
			created_at, updated_at) VALUES (?, ?, ?, 1, 5, 0, 1, ?, ?, ?, 0, 0)`, id, lib, id+".flac", id, id,
			map[string]string{"lost": "lost", "waits": "kob"}[id])
	}
	exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES ('lost', 'ghost', 0), ('waits', 'miles', 0)`)
	exec(`INSERT INTO album_artist (album_id, artist_id, position) VALUES ('lost', 'ghost', 0), ('kob', 'miles', 0)`)
	exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating) VALUES
		(?, 'song', 'gone', 1, 5), (?, 'album', 'lost', 1, 0), (?, 'artist', 'ghost', 1, 0)`, e.me, e.me, e.me)
	exec(`INSERT INTO bookmark (user_id, song_id, position, created_at, updated_at) VALUES (?, 'gone', 1, 0, 0)`, e.me)
	exec(`INSERT INTO play (id, user_id, song_id, played_at, for_connect) VALUES
		('p1', ?, 'gone', 1, 0), ('p2', ?, 'waits', 2, 1)`, e.me, e.me)
	exec(`INSERT INTO duplicate_group (id, position, kind, suggested) VALUES ('g1', 0, 'tags', 'blue'), ('g2', 1, 'tags', 'sowhat'),
		('g3', 2, 'tags', 'gone')`)
	exec(`INSERT INTO duplicate_song (group_id, song_id, position) VALUES
		('g1', 'blue', 0), ('g1', 'gone', 1), ('g2', 'blue', 0), ('g2', 'sowhat', 1), ('g2', 'gone', 2),
		('g3', 'blue', 0), ('g3', 'sowhat', 1), ('g3', 'gone', 2)`)
	playlist, err := st.CreatePlaylist(ctx, e.me, "mix", []string{"blue", "gone", "sowhat"})
	if err != nil {
		t.Fatal(err)
	}
	untouched, err := st.CreatePlaylist(ctx, e.me, "other", []string{"blue"})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE playlist SET updated_at = 1`)
	// The current song is the missing one: the next takes its place.
	if err := st.SavePlayQueue(ctx, e.me, []string{"blue", "gone", "sowhat", "waits"}, 1, 0, "test"); err != nil {
		t.Fatal(err)
	}

	missing, err := st.MissingSongs(ctx, 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	list, total, waitingAll := missing.Songs, missing.Total, missing.Waiting
	if total != 3 || waitingAll != 1 || len(list) != 3 || list[0].ID != "gone" || !list[2].Waiting {
		t.Fatalf("listed %d (%d waiting): %+v", total, waitingAll, list)
	}
	if want := (Held{Favourites: 1, Ratings: 1, Playlists: 1}); list[0].Held != want || missing.Removable != want {
		t.Errorf("held by gone %+v, by all removable %+v", list[0].Held, missing.Removable)
	}
	if removed, waiting, err := st.RemoveMissing(ctx, []string{"blue"}, false, 0); err != nil || removed != 0 || waiting != 0 {
		t.Errorf("a song that is there: %d %d %v", removed, waiting, err)
	}
	if removed, _, err := st.RemoveMissing(ctx, nil, false, 0); err != nil || removed != 0 {
		t.Errorf("no ids without all removed %d: %v", removed, err)
	}
	if removed, _, err := st.RemoveMissing(ctx, nil, true, lib+1); err != nil || removed != 0 {
		t.Errorf("another library's removed %d: %v", removed, err)
	}
	// lost is being moved by the duplicates resolver: not now, and says so.
	exec(`INSERT INTO duplicate_move (song_id, from_path, to_path) VALUES ('lost', 'a', 'b')`)
	if _, _, err := st.RemoveMissing(ctx, []string{"lost"}, false, 0); !errors.Is(err, ErrMoving) {
		t.Errorf("a copy being moved: %v", err)
	}
	if _, _, err := st.RemoveMissing(ctx, []string{"gone"}, false, 0); err != nil {
		t.Errorf("another song than the one moved: %v", err)
	}
	exec(`DELETE FROM duplicate_move`)
	removed, waiting, err := st.RemoveMissing(ctx, nil, true, 0)
	if err != nil || removed != 1 || waiting != 1 {
		t.Fatalf("removed %d, waiting %d, %v", removed, waiting, err)
	}

	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := st.db.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for what, q := range map[string]string{
		"songs":                                `SELECT count(*) FROM song WHERE id IN ('gone', 'lost')`,
		"their marks":                          `SELECT count(*) FROM annotation WHERE item_id IN ('gone', 'lost', 'ghost')`,
		"their plays":                          `SELECT count(*) FROM play WHERE id = 'p1'`,
		"their bookmarks":                      `SELECT count(*) FROM bookmark`,
		"an emptied album":                     `SELECT count(*) FROM album WHERE id = 'lost'`,
		"its artist":                           `SELECT count(*) FROM artist WHERE id = 'ghost'`,
		"a group of one":                       `SELECT count(*) FROM duplicate_group WHERE id = 'g1'`,
		"a group without the copy it suggests": `SELECT count(*) FROM duplicate_group WHERE id = 'g3'`,
		"search entries":                       `SELECT count(*) FROM song_fts WHERE rowid NOT IN (SELECT rowid FROM song)`,
	} {
		if n := count(q); n != 0 {
			t.Errorf("%s left: %d", what, n)
		}
	}
	if count(`SELECT count(*) FROM duplicate_song WHERE group_id = 'g2'`) != 2 || count(`SELECT count(*) FROM album WHERE id = 'kob'`) != 1 {
		t.Error("a group of two left, or an album with songs, went too")
	}
	if count(`SELECT count(*) FROM song WHERE id = 'waits'`) != 1 || count(`SELECT count(*) FROM play WHERE id = 'p2'`) != 1 {
		t.Error("a song with a play to send went")
	}
	if ids, _ := playlistSongIDs(ctx, st.db, playlist); !slices.Equal(ids, []string{"blue", "sowhat"}) {
		t.Errorf("playlist: %v", ids)
	}
	// Clients cache a playlist by when it changed.
	if count(`SELECT updated_at FROM playlist WHERE id = ?`, playlist) <= 1 ||
		count(`SELECT updated_at FROM playlist WHERE id = ?`, untouched) != 1 {
		t.Error("the changed playlist's time not moved, or the other's moved")
	}
	var current int
	st.db.QueryRow(`SELECT current FROM play_queue WHERE user_id = ?`, e.me).Scan(&current)
	queue, _ := stringColumnDB(st, `SELECT song_id FROM play_queue_song WHERE user_id = ? ORDER BY position`, e.me)
	if !slices.Equal(queue, []string{"blue", "sowhat", "waits"}) || current != 1 {
		t.Errorf("queue %v, current %d", queue, current)
	}
	if left, _ := st.MissingSongs(ctx, 0, 0, 10); left.Total != 1 || left.Songs[0].ID != "waits" || !left.Songs[0].Waiting {
		t.Errorf("still missing: %+v", left)
	}
}

func TestAQueueLosingItsLastSongsKeepsACurrentOne(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	if err := e.st.SavePlayQueue(ctx, e.me, []string{"blue", "gone"}, 1, 0, "test"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SavePlayQueue(ctx, e.other, []string{"gone"}, 0, 0, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.RemoveMissing(ctx, []string{"gone"}, false, 0); err != nil {
		t.Fatal(err)
	}
	var current int
	e.st.db.QueryRow(`SELECT current FROM play_queue WHERE user_id = ?`, e.me).Scan(&current)
	if current != 0 {
		t.Errorf("current %d past the end", current)
	}
	var n int
	e.st.db.QueryRow(`SELECT count(*) FROM play_queue WHERE user_id = ?`, e.other).Scan(&n)
	if n != 0 {
		t.Error("an emptied queue is kept")
	}
}

func stringColumnDB(st *Store, q string, args ...any) ([]string, error) {
	rows, err := st.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		rows.Scan(&v)
		out = append(out, v)
	}
	return out, rows.Err()
}

func TestAQueuesCurrentSongStaysWhenSongsBeforeItGo(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	if err := e.st.SavePlayQueue(ctx, e.me, []string{"gone", "blue", "sowhat", "paranoid"}, 2, 42_000, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.RemoveMissing(ctx, nil, true, 0); err != nil {
		t.Fatal(err)
	}
	libs, _ := e.st.UserLibraries(ctx, e.me)
	q, err := e.st.GetPlayQueue(ctx, e.me, libs)
	if err != nil {
		t.Fatal(err)
	}
	if q.Current != 1 || q.Songs[q.Current].ID != "sowhat" || q.Position != 42_000 {
		t.Errorf("current %d at %d ms", q.Current, q.Position)
	}
}

func TestAQueuesNewCurrentSongStartsAtItsBeginning(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	if err := e.st.SavePlayQueue(ctx, e.me, []string{"blue", "gone", "sowhat"}, 1, 42_000, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.RemoveMissing(ctx, []string{"gone"}, false, 0); err != nil {
		t.Fatal(err)
	}
	libs, _ := e.st.UserLibraries(ctx, e.me)
	q, err := e.st.GetPlayQueue(ctx, e.me, libs)
	if err != nil {
		t.Fatal(err)
	}
	if q.Songs[q.Current].ID != "sowhat" || q.Position != 0 {
		t.Errorf("current %d at %d ms", q.Current, q.Position)
	}
}

func TestAPlayWaitingForAScrobblingServiceKeepsItsSong(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO scrobble_target (id, user_id, kind, url, sealed_token, created_at) VALUES ('lb', ?, 'listenbrainz', 'u', 't', 0)`,
		`INSERT INTO play (id, user_id, song_id, played_at, for_connect) VALUES ('p', ?, 'gone', 1, 0)`,
	} {
		if _, err := e.st.db.Exec(q, e.me); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.st.db.Exec(`INSERT INTO scrobble_queue (target_id, play_id) VALUES ('lb', 'p')`); err != nil {
		t.Fatal(err)
	}
	if removed, waiting, err := e.st.RemoveMissing(ctx, nil, true, 0); err != nil || removed != 0 || waiting != 1 {
		t.Errorf("removed %d, waiting %d: %v", removed, waiting, err)
	}
}

func TestMissingSongsArePagedAndFilteredByLibrary(t *testing.T) {
	e := newSmartEnv(t)
	st, ctx := e.st, context.Background()
	other, err := st.EnsureLibrary(ctx, "Other", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var lib int64
	st.db.QueryRow(`SELECT library_id FROM song WHERE id = 'gone'`).Scan(&lib)
	// The same path at the same time in both libraries: the id decides.
	for _, row := range []struct {
		id      string
		library int64
	}{{"z", lib}, {"y", other.ID}, {"x", other.ID}} {
		if _, err := st.db.Exec(`INSERT INTO song (id, library_id, path, missing, missing_since, mtime, size, title,
			order_title, created_at, updated_at) VALUES (?, ?, ?, 1, 9, 0, 1, 't', 't', 0, 0)`,
			row.id, row.library, map[string]string{"x": "b.flac", "y": "a.flac", "z": "a.flac"}[row.id]); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	for offset := 0; ; offset += 2 {
		page, err := st.MissingSongs(ctx, 0, offset, 2)
		if err != nil || page.Total != 4 {
			t.Fatalf("total %d: %v", page.Total, err)
		}
		if len(page.Songs) == 0 {
			break
		}
		for _, m := range page.Songs {
			seen = append(seen, m.ID)
		}
	}
	if !slices.Equal(seen, []string{"gone", "y", "z", "x"}) {
		t.Errorf("paged: %v", seen)
	}
	page, _ := st.MissingSongs(ctx, other.ID, 0, 10)
	if page.Total != 2 || len(page.Songs) != 2 || page.Songs[0].Library != "Other" {
		t.Errorf("one library: %+v", page)
	}
}

func TestAnyNumberOfIDsCanBeRemoved(t *testing.T) {
	e := newSmartEnv(t)
	ids := make([]string, 40_000)
	for i := range ids {
		ids[i] = fmt.Sprint("nothing", i)
	}
	ids[len(ids)-1] = "gone"
	if removed, _, err := e.st.RemoveMissing(context.Background(), ids, false, 0); err != nil || removed != 1 {
		t.Errorf("removed %d: %v", removed, err)
	}
}
