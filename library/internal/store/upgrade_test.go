package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Whoever updates keeps everything: a filled database of the released
// version goes through the migrations since, row by row the same. A
// migration that changes a table's rows on purpose is named in changed.
func TestAReleasedLibraryKeepsEverythingThroughAnUpdate(t *testing.T) {
	const schema, fixture = 27, "testdata/v2.0.0.sql"
	changed := map[string]bool{}

	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(what, query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	files, err := fs.Glob(migrations, "migrations/*.sql") // sorted
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files[:schema] {
		body, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		exec(name, string(body))
	}
	exec("version", "PRAGMA user_version = "+itoa(schema))
	filled, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	exec(fixture, string(filled))
	key := make([]byte, 32)
	sealer := &Store{}
	if err := sealer.UseKey(key); err != nil {
		t.Fatal(err)
	}
	sealed, err := sealer.sealSecret("app-secret", "ap1")
	if err != nil {
		t.Fatal(err)
	}
	exec("app password", `INSERT INTO app_password (id, user_id, kind, name, sealed, created_at) VALUES ('ap1', 'u1', 'app', 'Phone', ?, 1)`, sealed)

	before := map[string]string{} // table -> its rows
	queries := map[string]string{}
	for _, table := range column(t, db, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE '%\_fts%' ESCAPE '\' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'`) {
		columns := column(t, db, `SELECT name FROM pragma_table_info(?)`, table)
		queries[table] = `SELECT json_array(` + quoted(columns) + `) FROM "` + table + `" ORDER BY 1`
		before[table] = strings.Join(column(t, db, queries[table]), "\n")
		if before[table] == "" {
			t.Errorf("%s has no row in %s", table, fixture)
		}
	}
	db.Close()

	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for table, rows := range before {
		if changed[table] {
			continue
		}
		if after := strings.Join(column(t, st.DB(), queries[table]), "\n"); after != rows {
			t.Errorf("%s:\n%s\nafter the update:\n%s", table, rows, after)
		}
	}
	if broken := column(t, st.DB(), `SELECT "table" FROM pragma_foreign_key_check`); len(broken) != 0 {
		t.Errorf("references broken in %v", broken)
	}

	// And this version finds its way around in it.
	if err := st.UseKey(key); err != nil {
		t.Fatal(err)
	}
	if err := st.HashKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if p, err := st.AppPasswordByKey(ctx, "app-secret"); err != nil || p.ID != "ap1" {
		t.Errorf("app password: %+v, %v", p, err)
	}
	libs, err := st.UserLibraries(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if p, songs, err := st.Playlist(ctx, "p1", "u1", libs); err != nil || p.Name != "Road trip" || len(songs) != 2 || songs[0].ID != "s2" {
		t.Errorf("playlist: %+v, %d songs, %v", p, len(songs), err)
	}
	artists, albums, songs, err := st.SearchAll(ctx, Search{Query: "alpha", ArtistCount: 5, AlbumCount: 5, SongCount: 5}, libs)
	if err != nil || len(artists) != 1 || len(albums) != 1 || len(songs) != 2 {
		t.Errorf("search: %d artists, %d albums, %d songs, %v", len(artists), len(albums), len(songs), err)
	}
}

func quoted(columns []string) string {
	out := make([]string, len(columns))
	for i, c := range columns {
		// json_array takes no blob.
		out[i] = fmt.Sprintf(`CASE typeof("%s") WHEN 'blob' THEN hex("%s") ELSE "%s" END`, c, c, c)
	}
	return strings.Join(out, ", ")
}

func column(t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.Query(query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// A duplicate resolved before 0034 leaves its path to the copy kept, a song
// deleted or merely missing keeps its own.
func TestResolvedDuplicatesAreSetAside(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE song (id TEXT, library_id INTEGER, path TEXT, missing INTEGER, deleted_at INTEGER, UNIQUE (library_id, path));
		CREATE TABLE trash_file (song_id TEXT, kind TEXT, main INTEGER);
		INSERT INTO song VALUES ('dup', 1, 'a.mp3', 1, 0), ('gone', 1, 'b.mp3', 1, 0), ('deleted', 1, 'c.mp3', 1, 5), ('back', 1, 'd.mp3', 0, 0);
		INSERT INTO trash_file VALUES ('dup', 'duplicate', 1), ('deleted', 'deleted', 1), ('back', 'duplicate', 1);`)
	body, err := migrations.ReadFile("migrations/0034_duplicates_set_aside.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(body))
	got := strings.Join(column(t, db, `SELECT path FROM song ORDER BY id`), " ")
	if got != "d.mp3 c.mp3 .beacon-duplicates/a.mp3 b.mp3" {
		t.Errorf("%s", got)
	}
}
