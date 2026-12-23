package tagedit_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// A copy waiting for its swap, and one a crash left, end in the song's own
// extension: a scan at that moment must not take them for songs.
func TestAScanSeesNoCopy(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := testmusic.Write(t, root, "A/01.mp3", testmusic.Song("One", "A", "Album", 1))
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.EnsureLibrary(ctx, "Music", root); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Lstat(path)
	p, err := tagedit.Prepare(ctx, st.Journal(), path, tagwrite.Expect{ModTime: fi.ModTime(), Size: fi.Size()},
		tagedit.Edit{Fields: map[string][]string{"title": {"Two"}}}, tagedit.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Discard(ctx)
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 2 {
		t.Fatalf("the folder holds %v", entries)
	}
	if err := scanner.New(st, 1, slog.New(slog.NewTextHandler(io.Discard, nil))).Run(ctx); err != nil {
		t.Fatal(err)
	}
	var songs int
	if err := st.DB().QueryRow(`SELECT count(*) FROM song`).Scan(&songs); err != nil || songs != 1 {
		t.Errorf("%d songs, %v", songs, err)
	}
}
