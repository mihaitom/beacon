package duplicates

import (
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/task"
)

func TestASearchIsATaskAndItsFailureTold(t *testing.T) {
	e := newResolveEnv(t)
	e.job.status = Status{Running: true, Phase: "compare", Done: 3, Total: 9, Started: time.Now()}
	all, _ := e.job.Tasks()
	if len(all) != 1 || all[0].Phase != "compare" || all[0].Done != 3 || all[0].Total != 9 || all[0].Can[0] != task.Stop {
		t.Fatalf("%+v", all)
	}
	e.job.status = Status{}
	e.exec(`ALTER TABLE song RENAME TO gone`)
	if err := e.job.Start(e.ctx, store.DuplicateScope{}); err != nil {
		t.Fatal(err)
	}
	for e.job.Status().Running {
		time.Sleep(time.Millisecond)
	}
	if all, failed := e.job.Tasks(); len(all) != 0 || len(failed) != 1 || failed[0].Error == "" {
		t.Fatalf("%+v %+v", all, failed)
	}
}

func TestASearchThatGotThroughIsTold(t *testing.T) {
	e := newResolveEnv(t)
	e.job.status = Status{Running: true, Phase: "compare", Started: time.Now().Add(-time.Hour)}
	e.job.run(e.ctx, store.DuplicateScope{})
	if all := e.job.Finished(); len(all) != 1 || all[0].Kind != task.Duplicates || all[0].Phase != "" {
		t.Errorf("%+v", all)
	}
}
