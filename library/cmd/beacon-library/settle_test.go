package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

func TestWhatACutOffWriteLeftIsPutRight(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.EnsureLibrary(ctx, "Music", root); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	job := tagging.New(st, scanner.New(st, 1, log), t.TempDir(), log)
	if left, err := writesLeft(ctx, st, job); err != nil || left {
		t.Fatalf("left at the start: %v %v", left, err)
	}
	song := filepath.Join(root, "song.mp3")
	if err := os.WriteFile(song, []byte("NEW old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Journal().Begin(ctx, tagwrite.JournalEntry{Path: song, Runs: []tagwrite.Run{
		{Offset: 0, Old: []byte("old"), New: []byte("NEW")}, {Offset: 4, Old: []byte("old"), New: []byte("NEW")}}}); err != nil {
		t.Fatal(err)
	}
	if err := settleFiles(ctx, st, job); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(song); string(got) != "old old" {
		t.Errorf("the song holds %q", got)
	}
	if left, err := writesLeft(ctx, st, job); err != nil || left {
		t.Errorf("left after: %v %v", left, err)
	}
}
