package importing

import (
	"testing"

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
