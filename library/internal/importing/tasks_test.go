package importing

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/task"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

func TestTakingInIsATask(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.in, "first/one.flac", tagged("One", "A", "First", 1, "1999"))
	testmusic.Write(t, e.in, "second/one.flac", tagged("One", "B", "Second", 1, "1999"))
	all := e.arrive()
	if len(all) != 2 {
		t.Fatalf("%+v", all)
	}
	for _, a := range all {
		if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
			t.Fatal(err)
		}
	}
	e.job.watched = e.job.watched.AddDate(-1, 0, 0)
	before := e.job.watched
	p, _ := e.job.nextTake()
	tasks, _ := e.job.Tasks()
	if len(tasks) != 1 || tasks[0].Name != p.album.Name || tasks[0].Done != 0 || tasks[0].Total != 2 || tasks[0].Unit != task.Albums || len(tasks[0].Can) != 1 {
		t.Fatalf("%+v", tasks)
	}
	if e.job.watched != before {
		t.Error("the folder is looked through as if somebody was on the page")
	}
	e.job.take(e.ctx, p)
	p, _ = e.job.nextTake()
	if tasks, _ = e.job.Tasks(); tasks[0].Done != 1 || len(tasks[0].Can) != 0 {
		t.Errorf("the last one cannot be stopped: %+v", tasks)
	}
	e.job.take(e.ctx, p)
	if tasks, failed := e.job.Tasks(); len(tasks) != 0 || len(failed) != 0 {
		t.Errorf("%+v %+v", tasks, failed)
	}
}

func TestAnAlbumNotTakenInIsTold(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	e.pattern("{title}/{track}")
	write(t, e.root, "Two", "in the way")
	e.take(Take{ID: a.ID, Revision: a.Revision})
	_, failed := e.job.Tasks()
	if len(failed) != 1 || failed[0].Failed != 1 || failed[0].Total != 1 || failed[0].Name != a.Name || failed[0].Error == "" {
		t.Fatalf("%+v", failed)
	}
}

func TestFailuresAreToldWhenTheRestIsStopped(t *testing.T) {
	e := newEnv(t)
	e.album()
	testmusic.Write(t, e.in, "second/one.flac", tagged("One", "B", "Second", 1, "1999"))
	for _, a := range e.arrive() {
		if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
			t.Fatal(err)
		}
	}
	e.pattern("{title}/{track}")
	write(t, e.root, "One", "in the way")
	write(t, e.root, "Two", "in the way")
	p, _ := e.job.nextTake()
	e.job.take(e.ctx, p)
	if _, failed := e.job.Tasks(); len(failed) != 0 {
		t.Errorf("told before the end: %+v", failed)
	}
	e.job.Stop() // before the next one is begun
	if tasks, failed := e.job.Tasks(); len(tasks) != 0 || len(failed) != 1 || failed[0].Total != 1 || failed[0].Name != p.album.Name {
		t.Errorf("%+v %+v", tasks, failed)
	}
}

// replacedSoon has a song taken in for an old one, that is still there.
func (e *env) replacedSoon() {
	e.t.Helper()
	e.have("Old/place.mp3", tagged("Song", "A", "Tide", 1, ""))
	testmusic.Write(e.t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	e.replace()
	e.job.settleOpen(e.ctx)
}

func (e *env) task() task.Task {
	e.t.Helper()
	all, _ := e.job.Tasks()
	if len(all) != 1 {
		e.t.Fatalf("%+v", all)
	}
	return all[0]
}

func TestOldSongsStillToBeReplacedAreATask(t *testing.T) {
	e := newEnv(t)
	e.replacedSoon()
	if w := e.task(); w.Phase != task.Replacing || w.WaitingFor != task.ForScan || w.Total != 1 || w.Done != 0 {
		t.Fatalf("%+v", w)
	}
	e.scan()
	real := e.job.whileIdle
	e.job.whileIdle = func(func() error) error { return scanner.ErrBusy }
	e.job.settleOpen(e.ctx)
	if w := e.task(); w.WaitingFor != task.ForFiles || w.Total != 1 {
		t.Fatalf("%+v", w)
	}
	var during task.Task
	e.job.whileIdle = real
	e.job.afterEntering = func() {
		if all, _ := e.job.Tasks(); len(all) == 1 {
			during = all[0]
		}
	}
	e.job.settleOpen(e.ctx)
	if during.State != task.Running || !during.AtFiles {
		t.Errorf("%+v", during)
	}
	if all, failed := e.job.Tasks(); len(all) != 0 || len(failed) != 0 {
		t.Errorf("%+v %+v", all, failed)
	}
}

func TestReplacingWaitsForTheFolder(t *testing.T) {
	e := newEnv(t)
	e.replacedSoon()
	kept := e.root + ".away"
	if err := errors.Join(os.Rename(e.root, kept), os.Mkdir(e.root, 0o755)); err != nil {
		t.Fatal(err)
	}
	e.job.settleOpen(e.ctx)
	if w := e.task(); w.WaitingFor != task.ForFolder {
		t.Errorf("%+v", w)
	}
	if err := errors.Join(os.Remove(e.root), os.Rename(kept, e.root)); err != nil {
		t.Fatal(err)
	}
}

func TestAnOldSongThatStaysBesideIsTold(t *testing.T) {
	e := newEnv(t)
	e.replacedSoon()
	e.scan()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(e.root+"/Old/place.mp3", later, later); err != nil {
		t.Fatal(err)
	}
	e.job.settleOpen(e.ctx)
	all, failed := e.job.Tasks()
	if len(all) != 0 || len(failed) != 1 || failed[0].Phase != task.Replacing || failed[0].Failed != 1 || failed[0].Total != 1 || failed[0].Unit != task.Songs {
		t.Fatalf("%+v %+v", all, failed)
	}
}

func TestAnOldSongGoneBeforeIsNoFailure(t *testing.T) {
	e := newEnv(t)
	e.replacedSoon()
	e.scan()
	if err := os.Remove(e.root + "/Old/place.mp3"); err != nil {
		t.Fatal(err)
	}
	e.scan()
	e.job.settleOpen(e.ctx)
	if open, _ := e.store.ImportReplacements(e.ctx); len(open) != 0 {
		t.Fatalf("%+v", open)
	}
	if all, failed := e.job.Tasks(); len(all) != 0 || len(failed) != 0 {
		t.Errorf("%+v %+v", all, failed)
	}
}

func TestASongTakenBackIsNoLongerToBeReplaced(t *testing.T) {
	e := newEnv(t)
	e.replacedSoon()
	if err := os.Remove(e.root + "/Old/place.flac"); err != nil {
		t.Fatal(err)
	}
	e.job.settleOpen(e.ctx)
	if all, failed := e.job.Tasks(); len(all) != 0 || len(failed) != 0 {
		t.Errorf("%+v %+v", all, failed)
	}
}

func TestAlbumsTakenInAreTold(t *testing.T) {
	e := newEnv(t)
	e.album()
	testmusic.Write(t, e.in, "second/one.flac", tagged("One", "B", "Second", 1, "1999"))
	ask := func() {
		for _, a := range e.arrive() {
			if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
				t.Fatal(err)
			}
		}
		e.job.taking = time.Now().Add(-time.Minute)
	}
	ask()
	p, _ := e.job.nextTake()
	e.job.Stop()
	e.job.take(e.ctx, p)
	if all := e.job.Finished(); len(all) != 0 {
		t.Errorf("stopped: %+v", all)
	}
	ask()
	p, _ = e.job.nextTake()
	e.job.take(e.ctx, p)
	if all := e.job.Finished(); len(all) != 1 || all[0].Name != p.album.Name || all[0].Total != 1 || all[0].Unit != task.Albums {
		t.Errorf("%+v", all)
	}
}

func TestOldSongsThatWereReplacedAreTold(t *testing.T) {
	e := newEnv(t)
	e.replacedSoon()
	e.job.old.since = time.Now().Add(-time.Minute)
	e.scan()
	e.job.settleOpen(e.ctx)
	e.job.settleOpen(e.ctx)
	if all := e.job.Finished(); len(all) != 1 || all[0].Phase != task.Replacing || all[0].Total != 1 {
		t.Errorf("%+v", all)
	}
}
