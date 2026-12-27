package tagbulk

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
)

// shown is how many albums the library shows under names the run gave them.
func (e *env) shown() int {
	e.t.Helper()
	var n int
	if err := e.store.DB().QueryRow(`SELECT count(*) FROM album WHERE name LIKE 'New %' AND missing = 0`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// many are n albums found under other names, waiting to be written.
func (e *env) many(n int) {
	e.t.Helper()
	for i := range n {
		name := fmt.Sprintf("A%02d", i)
		e.album(name, nil)
		e.mb.match[name] = says(fmt.Sprintf("00000000-0000-4000-8000-%012d", i), fields{"album": {"New " + name}})
	}
	e.scan()
	e.search()
}

func (e *env) queueAll(mode string) {
	e.t.Helper()
	var ids []string
	for _, a := range e.run().Albums {
		ids = append(ids, a.ID)
	}
	if err := e.job.Write(e.ctx, ids, mode); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) turn() {
	e.t.Helper()
	if !e.step() {
		e.t.Fatal("nothing to do")
	}
}

func TestTheLibraryIsRegroupedNowAndThenAndAtTheEnd(t *testing.T) {
	e := newEnv(t)
	e.many(4)
	before := map[string]bool{}
	for _, a := range e.run().Albums {
		before[a.ID] = true
	}
	e.queueAll(All)
	e.turn()
	if n := e.shown(); n != 0 {
		t.Errorf("%d albums regrouped at once", n)
	}
	e.clock = e.clock.Add(2 * regroupWithin)
	e.turn()
	if n := e.shown(); n != 2 {
		t.Errorf("%d albums after a while, want 2", n)
	}
	e.turn()
	if n := e.shown(); n != 2 {
		t.Errorf("%d albums, want 2 still", n)
	}
	// A page that sees the run end reads the albums again.
	e.turn()
	if n := e.shown(); n != 4 || e.run().State != RunReady {
		t.Errorf("%d albums at the end, %s", n, e.run().State)
	}
	for _, a := range e.run().Albums {
		if !before[a.ID] || a.State != Written {
			t.Errorf("%+v", a)
		}
	}
	e.undo()
	e.work()
	if n := e.shown(); n != 0 || e.run().State != RunReady {
		t.Errorf("%d albums after taking it back, %s", n, e.run().State)
	}
	if len(e.job.ungrouped) != 0 {
		t.Errorf("%v left", e.job.ungrouped)
	}
}

// The second is refused although the first one is not regrouped yet.
func TestTwoAlbumsThatWouldMeetAreSeenBeforeRegrouping(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.turn()
	files, err := e.tags.Read(e.ctx, nil, []string{e.of("A01").ID})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.tags.Preview(e.ctx, tagging.Request{Changes: []tagging.Change{{ID: files[0].ID, Revision: files[0].Revision,
		Fields: fields{"album": {"New A00"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Warnings) == 0 {
		t.Error("no warning")
	}
}

func TestStopLeavesNothingUngrouped(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.turn()
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.work()
	if n := e.shown(); n != 1 {
		t.Errorf("%d albums, want the one written", n)
	}
}

func TestAMeasuringInTheWayIsWaitedOut(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.turn()
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.busy.Store(true)
	if wait := e.job.catchUp(e.ctx, time.Hour); wait != regroupAgain || e.shown() != 0 {
		t.Errorf("waits %v, %d albums", wait, e.shown())
	}
	e.busy.Store(false)
	e.clock = e.clock.Add(regroupAgain)
	if wait := e.job.catchUp(e.ctx, time.Hour); wait != time.Hour || e.shown() != 1 {
		t.Errorf("waits %v, %d albums", wait, e.shown())
	}
}

// A change by hand in between regroups what the run has left.
func TestAnotherChangeRegroupsWhatIsLeft(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.turn()
	files, err := e.tags.Read(e.ctx, nil, []string{e.of("A02").ID})
	if err != nil {
		t.Fatal(err)
	}
	over := make(chan struct{})
	if _, err := e.tags.Save(e.ctx, e.ctx, func(f func() error) error { defer close(over); return e.guard(f) }, tagging.Request{
		Changes: []tagging.Change{{ID: files[0].ID, Revision: files[0].Revision, Fields: fields{"title": {"By hand"}}}}}); err != nil {
		t.Fatal(err)
	}
	<-over
	if n := e.shown(); n != 1 {
		t.Errorf("%d albums, want 1", n)
	}
}

// two are two albums that get these fields, waiting to be written.
func (e *env) two(first, second fields) {
	e.t.Helper()
	e.album("A", map[string][]string{"ARTIST": {"Ann"}})
	e.album("B", map[string][]string{"ARTIST": {"Bob"}})
	e.mb.match["A"], e.mb.match["B"] = says("r1", first), says("r2", second)
	e.scan()
	e.search()
}

// The folder was away when the library started, so its scan failed.
func TestARestartKnowsWhatIsNotRegrouped(t *testing.T) {
	e := newEnv(t)
	same := fields{"album": {"Same"}, "artist": {"X"}}
	e.two(same, same)
	e.write(All, "A")
	if err := e.job.Write(e.ctx, []string{e.of("B").ID}, All); err != nil {
		t.Fatal(err)
	}
	e.turn()
	e.tags = tagging.New(e.store, e.sc, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.restart()
	e.work()
	states := map[string]int{}
	for _, a := range e.run().Albums {
		states[a.State+" "+a.Error]++
	}
	if states["written "] != 1 || states["failed confirm"] != 1 {
		t.Errorf("%v", states)
	}
}

// One takes the name another has just left: the star goes with the album, and
// with the artist, it was given to.
func TestMarksDoNotStayWithANameThatWasLeft(t *testing.T) {
	t.Run("an album", func(t *testing.T) {
		marksFollow(t, fields{"album": {"A2"}}, fields{"album": {"A"}, "artist": {"Ann"}}, "A2", "Ann")
	})
	t.Run("an artist", func(t *testing.T) {
		marksFollow(t, fields{"artist": {"Ann Two"}}, fields{"artist": {"Ann"}}, "A", "Ann Two")
	})
}

func marksFollow(t *testing.T, first, second fields, wantAlbum, wantArtist string) {
	t.Helper()
	e := newEnv(t)
	e.two(first, second)
	u, err := e.store.CreateUser(e.ctx, "ann", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	id := func(table, name string) (id string) {
		t.Helper()
		if err := e.store.DB().QueryRow(`SELECT id FROM `+table+` WHERE name = ?`, name).Scan(&id); err != nil {
			t.Fatalf("%s %s: %v", table, name, err)
		}
		return id
	}
	album, artist := id("album", "A"), id("artist", "Ann")
	for kind, starred := range map[string]string{store.ItemAlbum: album, store.ItemArtist: artist} {
		if err := e.store.Star(e.ctx, u.ID, kind, []string{starred}, true); err != nil {
			t.Fatal(err)
		}
	}
	e.write(All, "A")
	if err := e.job.Write(e.ctx, []string{e.of("B").ID}, All); err != nil {
		t.Fatal(err)
	}
	e.work()
	e.is("B", Written, "")
	if id("album", wantAlbum) != album {
		t.Error("the album is taken for another")
	}
	if id("artist", wantArtist) != artist {
		t.Error("the artist is taken for another")
	}
	marks := 0
	if err := e.store.DB().QueryRow(`SELECT count(*) FROM annotation WHERE starred_at IS NOT NULL AND item_id IN (?, ?)`,
		album, artist).Scan(&marks); err != nil || marks != 2 {
		t.Errorf("%d stars, %v", marks, err)
	}
}

func TestAFailedRegroupingIsTriedAgain(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.turn()
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.job.turn.Rules.Guard = func(func() error) error { return errors.New("broken") }
	if wait := e.job.catchUp(e.ctx, time.Hour); wait != regroupWithin || e.shown() != 0 {
		t.Errorf("waits %v, %d albums", wait, e.shown())
	}
	e.job.turn.Rules.Guard = e.guard
	e.clock = e.clock.Add(regroupWithin)
	if e.job.catchUp(e.ctx, time.Hour); e.shown() != 1 {
		t.Errorf("%d albums", e.shown())
	}
}

func TestARunIsOneEntryOfTheHistory(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.work()
	e.undo()
	e.work()
	h, n, err := e.store.TagHistory(e.ctx, 0, 10)
	if err != nil || n != 2 {
		t.Fatalf("%d entries, %v", n, err)
	}
	if h[0].Kind != store.TagUndo || h[0].Albums != 3 || h[1].Batch != e.run().ID || h[1].Albums != 3 || !h[1].Undone {
		t.Errorf("%+v", h)
	}
}
