package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// A write begun and never finished is still there after a restart.
func TestAnUnfinishedWriteSurvivesARestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	j := s.Journal()
	runs := []tagwrite.Run{{Offset: 12, Old: []byte("old"), New: []byte("new")}}
	inPlace, err := j.Begin(ctx, tagwrite.JournalEntry{Path: "/music/a.mp3", Runs: runs})
	if err != nil {
		t.Fatal(err)
	}
	copied, err := j.Begin(ctx, tagwrite.JournalEntry{Path: "/music/b.flac", Temp: "/music/.beacon-write-1.tmp"})
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Done(ctx, copied); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pending, err := s.Journal().Pending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].ID != inPlace || pending[0].Path != "/music/a.mp3" ||
		len(pending[0].Runs) != 1 || string(pending[0].Runs[0].Old) != "old" || pending[0].Runs[0].Offset != 12 {
		t.Fatalf("pending: %+v", pending)
	}
}
