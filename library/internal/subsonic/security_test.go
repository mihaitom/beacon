package subsonic

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
)

// A name compared as Go folds case is looked up as the database folds it,
// ASCII only: "Ä" asking about "ä" is asking about someone else.
func TestGetUserIsAboutTheAccountFoundNotTheNameAsked(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	asker, err := e.store.CreateUser(ctx, "Ärger", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.CreateUser(ctx, "ärger", "y", true); err != nil {
		t.Fatal(err)
	}
	_, pw, err := e.store.CreateAppPassword(ctx, asker.ID, store.KindApp, "app")
	if err != nil {
		t.Fatal(err)
	}
	if r := e.call("getUser", auth("Ärger", pw, "username", "ärger")); errorCode(r) != ErrNotAuthorized {
		t.Errorf("another account's: %v", r)
	}
	if r := e.call("getUser", auth("Ärger", pw, "username", "Ärger")); r["status"] != "ok" {
		t.Errorf("its own: %v", r)
	}
}

// One account runs a bounded number of ffmpegs at once; the next is
// refused rather than started, and another account is not held up by it.
func TestAnAccountTranscodesABoundedNumberAtOnce(t *testing.T) {
	e := newEnv(t)
	u, err := e.store.UserByName(context.Background(), owner)
	if err != nil {
		t.Fatal(err)
	}
	for range maxTranscodes {
		if !e.api.transcodes.start(u.ID) {
			t.Fatal("refused below the limit")
		}
	}
	params := auth(owner, ownerPw, "id", e.ids["Opening"], "format", "opus")
	if r := e.call("stream", params); errorCode(r) != ErrGeneric {
		t.Errorf("past the limit: %v", r)
	}
	e.api.transcodes.done(u.ID)
	resp := e.raw("stream", params)
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "audio/ogg" {
		t.Errorf("with one free: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if e.api.transcodes.running[u.ID] != maxTranscodes-1 {
		t.Errorf("not given back: %d running", e.api.transcodes.running[u.ID])
	}
}

// The address a failed login is logged with comes before the name, which
// whoever sends the login chooses: a pattern taking the line's first
// "address=" finds the real one.
func TestAFailedLoginNamesTheAddressFirst(t *testing.T) {
	e := newEnv(t)
	var logged strings.Builder
	e.api.log = slog.New(slog.NewTextHandler(&logged, nil))
	e.call("ping", auth("x address=198.51.100.7", "wrong"))
	line := logged.String()
	if i := strings.Index(line, "address="); i < 0 || !strings.HasPrefix(line[i:], "address=127.0.0.1") {
		t.Errorf("%s", line)
	}
}
