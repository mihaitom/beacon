package task

import (
	"fmt"
	"testing"
	"time"
)

func TestOnlyTheLastFailuresAreKept(t *testing.T) {
	var f Failures
	for i := range Kept + 5 {
		f.Add(Failure{Kind: Bulk, Name: fmt.Sprint(i)})
	}
	all := f.All()
	if len(all) != Kept || all[0].Name != fmt.Sprint(Kept+4) {
		t.Fatalf("%d, the first %+v", len(all), all[0])
	}
	if all[0].ID == all[1].ID || all[0].At.IsZero() {
		t.Errorf("%+v %+v", all[0], all[1])
	}
	all[0].Name = "changed"
	if f.All()[0].Name == "changed" {
		t.Error("handed out itself, not a copy")
	}
}

func TestWhatGotThroughIsKeptOncePerJob(t *testing.T) {
	var e Ends
	long := time.Now().Add(-time.Minute)
	e.Add(Finished{Kind: Sorting, Phase: Looking, Name: "A"}, time.Now())
	if all := e.Finished(); len(all) != 0 {
		t.Errorf("too short to have been in the list: %+v", all)
	}
	e.Add(Finished{Kind: Sorting, Phase: Looking, Name: "A", Total: 1}, long)
	e.Add(Finished{Kind: Sorting, Phase: Looking, Name: "B"}, long)
	e.Add(Finished{Kind: Sorting, Phase: Looking, Name: "A", Total: 2}, long)
	all := e.Finished()
	if len(all) != 2 || all[0].Name != "A" || all[0].Total != 2 || all[1].Name != "B" || all[0].ID == all[1].ID || all[0].At.IsZero() {
		t.Fatalf("%+v", all)
	}
	for i := range Kept + 5 {
		e.Add(Finished{Kind: Sorting, Name: fmt.Sprint(i)}, long)
	}
	if all := e.Finished(); len(all) != Kept {
		t.Errorf("%d", len(all))
	}
}
