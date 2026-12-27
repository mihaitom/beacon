package tagging

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
)

// agreed: only some songs of the album are written.
var agreed = []string{WarnSplit, WarnMerge}

func (e *env) link(rel string) {
	e.t.Helper()
	if err := os.Link(e.path(rel), filepath.Join(e.t.TempDir(), "seeded")); err != nil {
		e.t.Skip("no hardlinks here:", err)
	}
}

func TestARefusedFileCanBeLeftOutAlone(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	e.link("One/c.m4a")
	req := Request{Name: "One", Partly: true, Confirm: agreed, Changes: []Change{change(f["a"], both), change(f["b"], both), change(f["c"], both)}}
	c := e.save(req)
	if c.State != store.TagPartial || c.Error != KeyHardlinked || c.Written != 2 {
		t.Fatalf("%+v", c)
	}
	files, err := e.store.TagChangeFiles(e.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if refused := len(file.Skipped) == 2 && file.Skipped[0] == KeyHardlinked; refused == file.Written {
			t.Errorf("%+v", file)
		}
	}
	e.noLeftovers()
	if u := e.undo(c.ID); u.State != store.TagDone || u.Written != 2 {
		t.Errorf("%+v", u)
	}
}

func TestAFileChangedSinceIsLeftOutAlone(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	stale := change(f["b"], both)
	stale.Revision = "1-1"
	c := e.save(Request{Name: "One", Partly: true, Confirm: agreed, Changes: []Change{change(f["a"], both), stale}})
	if c.State != store.TagPartial || c.Error != KeyChanged || c.Written != 1 {
		t.Errorf("%+v", c)
	}
	// None left to write is a refusal, not "nothing to do".
	if _, err := e.job.Save(e.ctx, e.ctx, e.guarded, Request{Partly: true, Confirm: agreed, Changes: []Change{stale}}); ErrorKey(err) != KeyChanged {
		t.Errorf("%v", err)
	}
}

func TestAFullDiskEndsAllOfItBeforeAnyIsWritten(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	e.job.free = func(string) (uint64, error) { return spareSpace, nil }
	c := e.save(Request{Name: "One", Partly: true, Confirm: agreed, Changes: []Change{change(f["a"], both), change(f["b"], both)}})
	if c.State != store.TagFailed || c.Error != KeyNoSpace || c.Written != 0 {
		t.Errorf("%+v", c)
	}
	e.noLeftovers()
}

// TestUndoPassesOverAFileDeletedByHand, and asks about nothing for it: gone, it
// is on no album that could be split.
func TestUndoPassesOverAFileDeletedByHand(t *testing.T) {
	for name, fields := range map[string]map[string][]string{"genre": {"genre": {"Rock"}}, "album": {"album": {"New"}}} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			f := e.files()
			key := strings.ToUpper(name)
			was := e.value(f["a"].Path, key)
			c := e.save(Request{Name: "One", Confirm: agreed, Changes: []Change{change(f["a"], fields), change(f["b"], fields), change(f["c"], fields)}})
			if err := os.Remove(e.path(f["b"].Path)); err != nil {
				t.Fatal(err)
			}
			id, err := e.job.Undo(e.ctx, e.ctx, e.guarded, c.ID, nil, "", false)
			if err != nil {
				t.Fatal(err)
			}
			if u := e.ended(id); u.State != store.TagDone || u.Written != 2 {
				t.Fatalf("%+v", u)
			}
			if got := e.value(f["a"].Path, key); !slices.Equal(got, was) {
				t.Errorf("%v, was %v", got, was)
			}
		})
	}
}

func TestSongsAllRefusedHaveAReasonEach(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	stale, gone := change(f["a"], both), change(f["b"], both)
	stale.Revision = "1-1"
	if err := os.Remove(e.path(f["b"].Path)); err != nil {
		t.Fatal(err)
	}
	_, err := e.job.Save(e.ctx, e.ctx, e.guarded, Request{Partly: true, Confirm: agreed, Changes: []Change{stale, gone}})
	var refused *RefusedError
	if !errors.As(err, &refused) || len(refused.Songs) != 2 {
		t.Fatalf("%v", err)
	}
	for _, file := range []File{f["a"], f["b"]} {
		if got := refused.Songs[file.ID]; ErrorKey(got) != KeyChanged || !strings.HasPrefix(Detail(got), file.Path) {
			t.Errorf("%s: %s, %q", file.Path, ErrorKey(got), Detail(got))
		}
	}
}
