package scanner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// albums are every album's name and cover, as stored.
func (f *fixture) albumCovers() []string {
	f.t.Helper()
	rows, err := f.store.DB().Query(`SELECT name, cover_path, coalesce(cover_song_id, ''), cover_version FROM album ORDER BY id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name, path, song, version string
		if err := rows.Scan(&name, &path, &song, &version); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, fmt.Sprint(name, "|", path, "|", song, "|", version))
	}
	return out
}

// Regrouping after a few files were written comes to what a scan would.
func TestRegroupingAFewFoldersMatchesAScan(t *testing.T) {
	f := newFixture(t)
	for _, album := range []string{"One", "Two", "Three"} {
		testmusic.Write(t, f.root, album+"/1.mp3", testmusic.Song("1", "X", album, 1))
	}
	for _, p := range []string{"One/cover.jpg", "Two/folder.png", "Two/back.jpg"} {
		if err := os.WriteFile(filepath.Join(f.root, p), []byte(p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.mustRun()
	// The folder touched has a new, better image; the others are not
	// looked into, and keep theirs.
	if err := os.WriteFile(filepath.Join(f.root, "Three/cover.jpg"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	libs, err := f.store.Libraries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.scan.RegroupAfter(context.Background(), libs[0], []string{"Three"}); err != nil {
		t.Fatal(err)
	}
	got := f.albumCovers()
	f.mustRun()
	if want := f.albumCovers(); !slices.Equal(got, want) {
		t.Errorf("regrouped:\n%v\nscanned:\n%v", got, want)
	}
	if cover, _ := CoverFile(f.root, []string{"Two"}); cover != "Two/folder.png" {
		t.Errorf("Two shows %q", cover)
	}
}

// Stored composed whatever the disk holds, as the scan stores it.
func TestADecomposedImageNameIsAnsweredComposed(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Beyonce\u0301.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := imagesIn(root, "."); err != nil || len(got) != 1 || got[0].name != "Beyonc\u00e9.jpg" {
		t.Errorf("%+v, %v", got, err)
	}
}
