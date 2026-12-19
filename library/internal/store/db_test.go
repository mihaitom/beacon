package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestADatabaseFromANewerVersionIsRefused(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`PRAGMA user_version = 999`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	if _, err := Open(ctx, path); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("opened a newer schema: %v", err)
	}
}

func TestOpeningTwiceMigratesOnce(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	for range 2 {
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
}

func TestAnEmptyLibrarySetSeesNothing(t *testing.T) {
	if in, _ := (Libraries{}).clause("x"); in != "0" {
		t.Fatalf("empty set gives %q", in)
	}
	if got := (Libraries{1, 2}).Narrow([]int64{2, 3}); len(got) != 1 || got[0] != 2 {
		t.Fatalf("narrow: %v", got)
	}
	if got := (Libraries{1}).Narrow([]int64{3}); len(got) != 0 {
		t.Fatalf("asking for a library one may not see: %v", got)
	}
}

func TestADataFolderMayBeNamedAnything(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a b?c#d%20e&f")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "library.db")
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("not where it was asked to be: %v", err)
	}
}
