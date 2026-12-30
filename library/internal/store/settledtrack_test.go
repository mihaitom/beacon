package store

import (
	"testing"
)

func TestTracksChosenBeforeAreSettled(t *testing.T) {
	st, err := Open(t.Context(), t.TempDir()+"/library.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := st.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO library (id, name, path, created_at) VALUES (1, 'one', '/music', 1)`)
	for id, choice := range map[string]string{
		"chosen":  `{"kind":"song","option":{"track":"TRACK"}}`,
		"another": `{"kind":"song","option":{"track":"other"}}`,
		"cleared": `{"kind":"clear"}`,
		"nothing": ``,
	} {
		exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, artist, artists, created_at, updated_at, duration, mbz_release_track_id)
			VALUES (?1, 1, ?1, 1, 1, ?1, '', 'A', '[]', 0, 0, 100, 'track')`, id)
		exec(`INSERT INTO sound_check (song_id, title, artist, artists, recording, duration, mtime, size, verdict, heard_title, heard_artist, checked_at, choice)
			VALUES (?1, ?1, 'A', '[]', '', 100, 1, 1, 'same', '', '', 1, ?2)`, id, choice)
	}
	exec(`ALTER TABLE sound_check DROP COLUMN settled_as`)
	exec(`ALTER TABLE sound_check DROP COLUMN settled_length`)
	for _, name := range []string{"0061_settled_track.sql", "0062_settled_as.sql"} {
		body, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
	}
	var got string
	if err := st.db.QueryRow(`SELECT group_concat(s.title) FROM song s JOIN sound_check c ON c.song_id = s.id WHERE ` + settled + ``).Scan(&got); err != nil || got != "chosen" {
		t.Errorf("settled: %q, %v", got, err)
	}
}
