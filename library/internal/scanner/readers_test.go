package scanner

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAScanThatFailsLeavesNoReaderBehind(t *testing.T) {
	f := newFixture(t)
	// More than one batch, and more after it than the readers hand on
	// without anyone taking it.
	for i := range 230 {
		f.write(fmt.Sprintf("%03d.mp3", i), nil)
	}
	f.exec(`CREATE TRIGGER refuse BEFORE INSERT ON song BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	if err := f.run(); err == nil {
		t.Fatal("the scan did not fail")
	}
	reading := func() bool {
		buf := make([]byte, 1<<20)
		return strings.Contains(string(buf[:runtime.Stack(buf, true)]), "(*Scanner).readAll")
	}
	for end := time.Now().Add(5 * time.Second); reading(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("readers are still there")
		}
	}
}
