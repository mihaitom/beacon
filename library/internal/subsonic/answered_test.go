package subsonic

import (
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// answers collects what OnRequest reports.
type answers struct {
	mu   sync.Mutex
	seen []Answered
}

func (a *answers) last(t *testing.T) Answered {
	t.Helper()
	// Reported once the handler returned, which can be a moment after the
	// client has read a streamed body.
	for range 100 {
		a.mu.Lock()
		n := len(a.seen)
		var got Answered
		if n > 0 {
			got = a.seen[n-1]
			a.seen = nil
		}
		a.mu.Unlock()
		if n > 0 {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no request reported")
	return Answered{}
}

func TestOnRequestReportsEndpointClientAndStatus(t *testing.T) {
	e := newEnv(t)
	var got answers
	e.api.OnRequest(func(a Answered) {
		got.mu.Lock()
		got.seen = append(got.seen, a)
		got.mu.Unlock()
	})
	fetch := func(method string, params map[string][]string) {
		t.Helper()
		resp := e.raw(method, params)
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	fetch("ping.view", auth(owner, ownerPw))
	if a := got.last(t); a.Endpoint != "/rest/ping" || a.HTTPMethod != http.MethodGet || a.Client != "test" || a.Status != 0 {
		t.Fatalf("ping: %+v", a)
	}

	// The client only once signed in: anyone can send any `c`.
	fetch("ping", auth(owner, "nope"))
	if a := got.last(t); a.Status != ErrWrongLogin || a.Client != "" {
		t.Fatalf("wrong password: %+v", a)
	}

	fetch("getSong", auth(owner, ownerPw, "id", "no-such-song"))
	if a := got.last(t); a.Endpoint != "/rest/getSong" || a.Status != ErrNotFound {
		t.Fatalf("missing song: %+v", a)
	}

	// A made-up method is one series, and no success.
	fetch("made-up-"+t.Name(), auth(owner, ownerPw))
	if a := got.last(t); a.Endpoint != "/rest/" || a.Status != http.StatusNotFound {
		t.Fatalf("unknown method: %+v", a)
	}

	fetch("download", auth(owner, ownerPw, "id", e.ids["Opening"]))
	if a := got.last(t); a.Endpoint != "/rest/download" || a.Status != http.StatusOK {
		t.Fatalf("download: %+v", a)
	}
}
