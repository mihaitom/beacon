package takein

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mihaitom/beacon/library/internal/playreport"
)

func TestConnectIsAskedForTheFileWithTheLibrarysToken(t *testing.T) {
	var asked *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r
		w.Header().Set("Content-Type", "audio/flac")
		io.WriteString(w, "music")
	}))
	defer srv.Close()
	c := NewConnect(srv.URL+"/", "secret")

	for path, get := range map[string]func(context.Context, string, string, string) (File, error){
		"/library-take-in/song": c.Song, "/library-take-in/cover": c.Cover,
	} {
		f, err := get(t.Context(), "Zoë & co", "server-1", "a/b?c")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(f.Body)
		f.Body.Close()
		if string(body) != "music" || f.Length != 5 || f.Type != "audio/flac" {
			t.Errorf("%s: %q, %d bytes of %s", path, body, f.Length, f.Type)
		}
		q := asked.URL.Query()
		if asked.URL.Path != path || q.Get("user") != "Zoë & co" || q.Get("server") != "server-1" || q.Get("id") != "a/b?c" {
			t.Errorf("asked for %s", asked.URL)
		}
		if asked.Header.Get(playreport.TokenHeader) != "secret" {
			t.Errorf("%s: without the token", path)
		}
	}
}

// A refusal is final and a song is not asked for again; connect away or
// failing is not. The statuses are connect/routes/library_take_in.py's.
func TestWhatConnectAnswersSaysWhetherToAskAgain(t *testing.T) {
	status := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	}))
	defer srv.Close()
	c := NewConnect(srv.URL, "secret")

	for code, why := range map[int]string{http.StatusForbidden: WhyRefused, http.StatusNotFound: WhyNotFound} {
		status = code
		var refused *Refusal
		if _, err := c.Song(t.Context(), "u", "s", "1"); !errors.As(err, &refused) || refused.Why != why {
			t.Errorf("%d: %v, want refused as %s", code, err, why)
		}
	}
	for code, away := range map[int]bool{http.StatusServiceUnavailable: true, http.StatusBadGateway: false, http.StatusUnauthorized: false} {
		status = code
		var refused *Refusal
		_, err := c.Song(t.Context(), "u", "s", "1")
		if err == nil || errors.As(err, &refused) || errors.Is(err, ErrUnreachable) != away {
			t.Errorf("%d: %v", code, err)
		}
	}

	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Song(stopped, "u", "s", "1"); !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnreachable) {
		t.Errorf("stopped: %v", err)
	}
	srv.Close()
	if _, err := c.Song(t.Context(), "u", "s", "1"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("connect away: %v", err)
	}
}
