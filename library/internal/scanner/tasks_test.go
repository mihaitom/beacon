package scanner

import (
	"context"
	"testing"
	"time"
)

func TestAScanIsATaskAndAChangeIsNone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_ = f.scan.WhileIdle(ctx, func() error {
		if all, _ := f.scan.Tasks(); len(all) != 0 {
			t.Errorf("a change is listed as a scan: %+v", all)
		}
		f.scan.StartAgain(ctx)
		return nil
	})
	for deadline := time.Now().Add(10 * time.Second); f.scan.Status().Scanning; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never over")
		}
	}
	listed := 0
	f.scan.OnScanned(func(bool) {
		all, _ := f.scan.Tasks()
		listed += len(all)
	})
	f.mustRun()
	f.scan.running = true
	f.scan.loop(ctx)
	if all, _ := f.scan.Tasks(); listed != 2 || len(all) != 0 {
		t.Errorf("%d while scanning, %+v after it", listed, all)
	}
}
