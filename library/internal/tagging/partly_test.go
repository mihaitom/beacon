package tagging

import (
	"os"
	"path/filepath"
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
		if refused := len(file.Skipped) == 1 && file.Skipped[0] == KeyHardlinked; refused == file.Written {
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

func TestUndoPassesOverAFileDeletedByHand(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	c := e.save(Request{Name: "One", Confirm: agreed, Changes: []Change{change(f["a"], both), change(f["b"], both)}})
	if err := os.Remove(e.path(f["b"].Path)); err != nil {
		t.Fatal(err)
	}
	if u := e.undo(c.ID); u.State != store.TagDone || u.Written != 1 {
		t.Fatalf("%+v", u)
	}
	if got := e.value(f["a"].Path, "ALBUM"); got[0] != "One" {
		t.Errorf("%v", got)
	}
}
