package store

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// A field left out of columns would be neither written nor noticed when it
// changes.
func TestEveryAlbumFieldIsAColumnOrKnowinglyNot(t *testing.T) {
	apart := map[string]bool{"id": true, "artistIDs": true, "searchText": true, "created": true}
	var a albumRow
	held := map[uintptr]bool{}
	for _, c := range a.columns() {
		held[reflect.ValueOf(c.field).Pointer()] = true
	}
	v := reflect.ValueOf(&a).Elem()
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if !held[v.Field(i).Addr().Pointer()] && !apart[name] {
			t.Errorf("albumRow.%s is in no column", name)
		}
	}
}

func TestAChangeOfAnyAlbumColumnIsStored(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	lib, err := s.EnsureLibrary(ctx, "Music", "/music")
	if err != nil {
		t.Fatal(err)
	}
	write := func(old []*albumRow, a *albumRow) *albumRow {
		t.Helper()
		if err := s.writeGroups(ctx, groupChange{libraryID: lib.ID, oldAlbums: old,
			newAlbums: map[string]*albumRow{a.id: a}}); err != nil {
			t.Fatal(err)
		}
		got, err := s.loadAlbums(ctx, lib.ID)
		if err != nil || len(got) != 1 {
			t.Fatalf("%d albums, %v", len(got), err)
		}
		return got[0]
	}
	stored := write(nil, &albumRow{id: "a"})
	for i, c := range stored.columns() {
		changed := *stored
		field := reflect.ValueOf(changed.columns()[i].field).Elem()
		switch field.Kind() {
		case reflect.String:
			field.SetString(fmt.Sprintf("value %d", i))
		case reflect.Bool:
			field.SetBool(true)
		case reflect.Int, reflect.Int64:
			field.SetInt(int64(100 + i))
		case reflect.Float64:
			field.SetFloat(float64(i) + 0.5)
		default:
			t.Fatalf("%s: a %s is not tried here", c.name, field.Kind())
		}
		got := write([]*albumRow{stored}, &changed)
		if !reflect.DeepEqual(albumValues(got), albumValues(&changed)) {
			t.Errorf("%s: stored %v, want %v", c.name, albumValues(got), albumValues(&changed))
		}
		stored = got
	}
}

// breaksAtSecondRow puts a view in a table's place that reads its first row
// and fails at the second, as a damaged file or a lost share would.
func breaksAtSecondRow(t *testing.T, s *Store, table, broken, rest string) {
	t.Helper()
	for _, q := range []string{
		`ALTER TABLE ` + table + ` RENAME TO real_` + table,
		`CREATE VIEW ` + table + ` AS SELECT ` + rest + `,
			CASE rowid WHEN 2 THEN abs(-9223372036854775806 - rowid) ELSE ` + broken + ` END AS ` + broken + ` FROM real_` + table,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func TestALibraryIsNotAddedWhenTheOthersCannotAllBeRead(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	for _, p := range []string{"/a", "/b"} {
		if _, err := s.CreateLibrary(ctx, p, p, nil); err != nil {
			t.Fatal(err)
		}
	}
	breaksAtSecondRow(t, s, "library", "path", "id, name, created_at")
	if _, err := s.db.Exec(`CREATE TRIGGER add_library INSTEAD OF INSERT ON library BEGIN
		INSERT INTO real_library (name, path, created_at) VALUES (NEW.name, NEW.path, NEW.created_at); END`); err != nil {
		t.Fatal(err)
	}
	// Inside /b, which could not be read.
	if _, err := s.CreateLibrary(ctx, "c", "/b/c", nil); err == nil {
		t.Error("added without knowing every other library's folder")
	}
}

func TestArtistRolesCutShortAreAnError(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	for _, id := range []string{"x", "y"} {
		if _, err := s.db.Exec(`INSERT INTO artist (id, key, name, sort_name, order_name, mbz_artist_id, created_at, updated_at)
			VALUES (?1, ?1, ?1, '', '', '', 0, 0)`, id); err != nil {
			t.Fatal(err)
		}
	}
	breaksAtSecondRow(t, s, "artist", "id", "name")
	if got, err := s.ArtistRoles(ctx, []string{"x", "y"}, Libraries{1}); err == nil {
		t.Errorf("answered %v as if it were all", got)
	}
}
