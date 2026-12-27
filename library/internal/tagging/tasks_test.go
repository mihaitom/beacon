package tagging

import (
	"errors"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/task"
)

// seen are the tasks there are while a change holds the guard.
func (e *env) seen(during *[]task.Task) Guard {
	return func(f func() error) error {
		return e.guarded(func() error {
			e.job.afterProgress = func() {
				if all, _ := e.job.Tasks(); len(all) > 0 {
					*during = all
				}
			}
			defer func() { e.job.afterProgress = nil }()
			return f()
		})
	}
}

func TestAChangeIsATaskWhileItIsWritten(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	var during []task.Task
	req := Request{Name: "One", Confirm: []string{WarnSplit, WarnMerge}, Changes: []Change{change(f["a"], both), change(f["b"], both)}}
	id, err := e.job.Save(e.ctx, e.ctx, e.seen(&during), req)
	if err != nil {
		t.Fatal(err)
	}
	e.ended(id)
	if len(during) != 1 || during[0].Phase != task.Tags || during[0].Name != "One" || during[0].Total != 2 || during[0].Done == 0 || during[0].Unit != task.Files {
		t.Fatalf("%+v", during)
	}
	if all, failed := e.job.Tasks(); len(all) != 0 || len(failed) != 0 {
		t.Errorf("%+v %+v", all, failed)
	}
	during = nil
	if id, err = e.job.Undo(e.ctx, e.ctx, e.seen(&during), id, req.Confirm, "", false); err != nil {
		t.Fatal(err)
	}
	e.ended(id)
	if len(during) != 1 || during[0].Phase != task.Undo {
		t.Errorf("%+v", during)
	}
}

func TestAChangeOfARunIsNoTaskOfItsOwn(t *testing.T) {
	e := newEnv(t)
	var during []task.Task
	id, err := e.job.Save(e.ctx, e.ctx, e.seen(&during), Request{Batch: "run", Confirm: []string{WarnSplit, WarnMerge},
		Changes: []Change{change(e.files()["a"], both)}})
	if err != nil {
		t.Fatal(err)
	}
	e.ended(id)
	if len(during) != 0 {
		t.Errorf("%+v", during)
	}
}

func TestAChangeThatFailedIsTold(t *testing.T) {
	e := newEnv(t)
	if _, err := e.store.DB().Exec(`CREATE TRIGGER broken BEFORE INSERT ON tag_change_file BEGIN SELECT RAISE(ABORT, 'disk'); END`); err != nil {
		t.Fatal(err)
	}
	c := e.save(Request{Name: "One", Confirm: []string{WarnSplit, WarnMerge}, Changes: []Change{change(e.files()["a"], both)}})
	if c.State != store.TagFailed {
		t.Fatal(errors.New(c.State))
	}
	_, failed := e.job.Tasks()
	if len(failed) != 1 || failed[0].Name != "One" || failed[0].Failed != 1 || failed[0].Total != 1 || failed[0].Error != c.Error || c.Error == "" {
		t.Fatalf("%+v, %+v", failed, c)
	}
}

func TestAChangeThatCannotBeLookedUpAgainIsNotCalledFailed(t *testing.T) {
	e := newEnv(t)
	c := store.TagChange{ID: "gone", Kind: store.TagSave, Name: "One"}
	e.job.listed(c)
	e.job.end(e.ctx, c.ID, store.TagDone, nil)
	e.job.unlisted(e.ctx, c, 3)
	if all, failed := e.job.Tasks(); len(all) != 0 || len(failed) != 0 {
		t.Fatalf("%+v %+v", all, failed)
	}
	e.job.listed(c)
	e.job.end(e.ctx, c.ID, store.TagFailed, errors.New("no"))
	e.job.unlisted(e.ctx, c, 3)
	if _, failed := e.job.Tasks(); len(failed) != 1 || failed[0].Failed != 0 || failed[0].Error == "" {
		t.Fatalf("%+v", failed)
	}
}
