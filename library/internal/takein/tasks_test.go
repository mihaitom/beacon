package takein

import (
	"testing"

	"github.com/mihaitom/beacon/library/internal/task"
)

func TestADownloadIsATaskUntilItIsThrough(t *testing.T) {
	e := newEnv(t)
	e.ask(e.offer("a", tagsOf("A", "X", "Y", 1)))
	broken := e.offer("b", tagsOf("B", "X", "Y", 2))
	e.server.errs["b"] = ErrUnreachable
	e.ask(broken, e.offer("c", tagsOf("C", "X", "Y", 3)))
	first := e.job.nextDownload()
	all, _ := e.job.Tasks()
	if len(all) != 2 || all[0].State != task.Running || all[1].WaitingFor != task.ForDownload || all[1].Total != 2 || all[0].Name != "friend's" {
		t.Fatalf("%+v", all)
	}
	e.job.run(e.ctx, first)
	e.work()
	all, failed := e.job.Tasks()
	if len(all) != 0 || len(failed) != 1 || failed[0].Failed != 1 || failed[0].Total != 2 || failed[0].Name != "friend's" {
		t.Fatalf("%+v %+v", all, failed)
	}
}
