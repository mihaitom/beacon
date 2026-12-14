package loginlimit

import (
	"fmt"
	"testing"
	"time"
)

func clocked(limit int, window time.Duration) (*Limiter, *time.Time) {
	l := New(limit, window)
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }
	return l, &now
}

func TestAKeyIsStoppedAtItsLimitAndLetGoAfterTheWindow(t *testing.T) {
	l, now := clocked(3, time.Minute)
	for i := range 3 {
		if l.Exceeded("a") {
			t.Fatalf("stopped after %d", i)
		}
		l.Hit("a")
		*now = now.Add(10 * time.Second)
	}
	if !l.Exceeded("a") {
		t.Error("not stopped at the limit")
	}
	if l.Exceeded("b") {
		t.Error("another key stopped too")
	}
	if !l.Exceeded("b", "a") {
		t.Error("any key over its limit stops")
	}
	// The first failure leaves the window: one more is let through.
	*now = now.Add(31 * time.Second)
	if l.Exceeded("a") {
		t.Error("still stopped once the first failure is older than the window")
	}
}

func TestOneHitCountsAgainstEveryKey(t *testing.T) {
	l, _ := clocked(2, time.Minute)
	l.Hit("address", "account")
	l.Hit("address", "account")
	if !l.Exceeded("address") || !l.Exceeded("account") {
		t.Error("each key counts the failure")
	}
}

func TestManyKeysDoNotGrowTheMapWithoutEnd(t *testing.T) {
	l, now := clocked(10, time.Minute)
	for i := range maxKeys + 50 {
		l.Hit(fmt.Sprintf("k%d", i))
		*now = now.Add(time.Millisecond)
	}
	if len(l.hits) > maxKeys {
		t.Errorf("%d keys kept", len(l.hits))
	}
	// The one pushed out first is the one hit longest ago.
	if _, kept := l.hits["k0"]; kept {
		t.Error("the oldest key kept")
	}
	if _, kept := l.hits[fmt.Sprintf("k%d", maxKeys+49)]; !kept {
		t.Error("the newest key pushed out")
	}
}
