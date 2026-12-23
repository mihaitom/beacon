package tagwrite

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// aCopy is a.mp3 with a finished copy beside it, whose name ends in the
// song's extension.
func aCopy(t *testing.T, j Journal) (path string, c *Copy, expect Expect) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "a.mp3")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Lstat(path)
	c, f, err := NewCopy(context.Background(), j, path, ".mp3")
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("the copy")
	if err := c.Finish(f, fi, 8); err != nil {
		t.Fatal(err)
	}
	if ok, _ := filepath.Match(".beacon-write-*.tmp.mp3", filepath.Base(c.Name())); !ok {
		t.Errorf("called %s", c.Name())
	}
	return path, c, expectOf(t, path)
}

func wantOnly(t *testing.T, j *memJournal, path, content string) {
	t.Helper()
	if got, _ := os.ReadFile(path); string(got) != content {
		t.Errorf("holds %q, want %q", got, content)
	}
	if got := leftovers(t, filepath.Dir(path)); !slices.Equal(got, []string{"a.mp3"}) {
		t.Errorf("left %v", got)
	}
	if len(j.entries) != 0 {
		t.Errorf("%d entries left", len(j.entries))
	}
}

func TestACopyTakesTheOriginalsPlace(t *testing.T) {
	ctx, j := context.Background(), newJournal()
	path, c, expect := aCopy(t, j)
	renameAs(t, smbRename)
	if err := c.Swap(ctx, expect); err != nil {
		t.Fatal(err)
	}
	if err := c.Discard(ctx); err != nil {
		t.Error(err)
	}
	wantOnly(t, j, path, "the copy")
}

func TestACopyThatCannotTakeThePlace(t *testing.T) {
	ctx, inUse := context.Background(), errors.New("in use")
	for name, refused := range map[string]func(from, to string) bool{
		"the original stays put":        func(_, to string) bool { return filepath.Ext(to) == ".old" },
		"the copy cannot take its name": func(from, _ string) bool { return filepath.Ext(from) == ".mp3" && filepath.Base(from) != "a.mp3" },
	} {
		t.Run(name, func(t *testing.T) {
			j := newJournal()
			path, c, expect := aCopy(t, j)
			renameAs(t, func(from, to string) error {
				if refused(from, to) {
					return inUse
				}
				return os.Rename(from, to)
			})
			if err := c.Swap(ctx, expect); !errors.Is(err, inUse) {
				t.Errorf("err = %v", err)
			}
			for range 2 {
				if err := c.Discard(ctx); err != nil {
					t.Error(err)
				}
			}
			wantOnly(t, j, path, "original")
		})
	}
}

// The original can neither go back nor may its backup be cleared away.
func TestDiscardLeavesAnUnfinishedSwapToTheNextStart(t *testing.T) {
	ctx, j := context.Background(), newJournal()
	path, c, expect := aCopy(t, j)
	renameAs(t, func(from, to string) error {
		if filepath.Ext(to) == ".old" {
			return os.Rename(from, to)
		}
		return errors.New("the share went away")
	})
	if err := c.Swap(ctx, expect); err == nil {
		t.Fatal("no error")
	}
	if err := c.Discard(ctx); err != nil {
		t.Error(err)
	}
	if len(j.entries) != 1 || len(leftovers(t, filepath.Dir(path))) != 2 {
		t.Fatalf("%d entries, %v", len(j.entries), leftovers(t, filepath.Dir(path)))
	}
	rename = os.Rename
	if err := Recover(ctx, j, nil); err != nil {
		t.Fatal(err)
	}
	wantOnly(t, j, path, "original")
}

func TestACopyIsNotSwappedForAChangedFile(t *testing.T) {
	ctx, j := context.Background(), newJournal()
	path, c, expect := aCopy(t, j)
	os.WriteFile(path, []byte("somebody else's"), 0o644)
	if err := c.Swap(ctx, expect); !errors.Is(err, ErrChanged) {
		t.Errorf("err = %v", err)
	}
	c.Discard(ctx)
	wantOnly(t, j, path, "somebody else's")
}
