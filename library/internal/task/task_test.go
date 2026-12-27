package task

import (
	"fmt"
	"testing"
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
