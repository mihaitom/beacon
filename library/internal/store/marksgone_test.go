package store

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
)

// Albums remembered before artists were are so still.
func TestAlbumsGoneAreRememberedThroughTheUpdate(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	const before = 54
	for _, name := range files[:before] {
		body, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 54`,
		`INSERT INTO library (id, name, path, created_at) VALUES (1, 'one', '/music', 1)`,
		`INSERT INTO user (id, username, password_hash, created_at) VALUES ('ann', 'ann', x'00', 1)`,
		`INSERT INTO album_gone VALUES ('old', 1, 'key', 'into', unixepoch())`,
		`INSERT INTO album_gone_mark VALUES ('old', 'ann', 5, 4, 3, 9, NULL, 1, 2)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.remembered(ctx, ItemAlbum, 1)
	if err != nil || got["key"] != "old" {
		t.Fatalf("remembered %v, %v", got, err)
	}
	var marks string
	if err := st.db.QueryRow(`SELECT json_array(o.into_id, g.user_id, g.starred_at, g.rating, g.play_count, g.played_at,
		g.into_starred_at, g.into_rating, g.into_played_at) FROM mark_gone_by g JOIN mark_gone o USING (item_type, item_id)`).Scan(&marks); err != nil {
		t.Fatal(err)
	}
	if want := `["into","ann",5,4,3,9,null,1,2]`; marks != want {
		t.Errorf("marks %s, want %s", marks, want)
	}
}
