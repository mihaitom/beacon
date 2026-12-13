package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/scrobbling"
)

// fakeTokens answers like a service: "good" is lb-user's, anything else no
// one's; an address with "nothing" in it does not answer, one with "busy"
// asks to come back later, one with "web" is a website.
type fakeTokens struct{}

func (fakeTokens) Validate(_ context.Context, root, token string) (string, error) {
	switch {
	case strings.Contains(root, "nothing"):
		return "", scrobbling.ErrUnreachable
	case strings.Contains(root, "busy"):
		return "", scrobbling.ErrBusy
	case strings.Contains(root, "web"):
		return "", scrobbling.ErrNotListenBrainz
	case token != "good":
		return "", scrobbling.ErrToken
	}
	return "lb-user", nil
}

// as asks as user, decoding the answer into a T.
func as[T any](e *env, method, path, user, pw, body string) (int, T) {
	e.t.Helper()
	var out T
	return e.request(method, path, credentials(user, pw), body, &out), out
}

func TestAScrobbleTargetIsCheckedSavedAndRemoved(t *testing.T) {
	e := newEnv(t)
	status, added := as[ScrobbleTarget](e, http.MethodPost, "/account/scrobbling", member, memberPw,
		`{"kind": "custom", "url": " https://maloja.example/apis/listenbrainz/1/submit-listens ", "token": "good"}`)
	if status != http.StatusOK {
		t.Fatalf("%d", status)
	}
	if added.URL != "https://maloja.example/apis/listenbrainz" || added.RemoteUser != "lb-user" || added.Kind != "custom" {
		t.Errorf("saved %+v", added)
	}
	status, lb := as[ScrobbleTarget](e, http.MethodPost, "/account/scrobbling", member, memberPw,
		`{"kind": "listenbrainz", "token": "good"}`)
	if status != http.StatusOK || lb.URL != scrobbling.ListenBrainzURL {
		t.Fatalf("%d %+v", status, lb)
	}

	// Each account sees its own.
	if _, got := as[[]ScrobbleTarget](e, http.MethodGet, "/account/scrobbling", member, memberPw, ""); len(got) != 2 {
		t.Errorf("member's targets %+v", got)
	}
	if _, got := as[[]ScrobbleTarget](e, http.MethodGet, "/account/scrobbling", admin, adminPw, ""); len(got) != 0 {
		t.Errorf("admin sees %+v", got)
	}
	if status, _ := as[Error](e, http.MethodDelete, "/account/scrobbling/"+added.ID, admin, adminPw, ""); status != http.StatusNotFound {
		t.Errorf("another account removed it: %d", status)
	}
	if status, _ := as[Error](e, http.MethodDelete, "/account/scrobbling/"+added.ID, member, memberPw, ""); status != http.StatusOK {
		t.Errorf("remove: %d", status)
	}
	if _, got := as[[]ScrobbleTarget](e, http.MethodGet, "/account/scrobbling", member, memberPw, ""); len(got) != 1 || got[0].Kind != "listenbrainz" {
		t.Errorf("after removing %+v", got)
	}
}

func TestATargetIsSavedOnlyOnceItsServiceTakesTheToken(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct{ body, key string }{
		{`{"kind": "listenbrainz", "token": "wrong"}`, KeyScrobbleToken},
		{`{"kind": "custom", "url": "https://nothing.example", "token": "good"}`, KeyScrobbleUnreachable},
		{`{"kind": "custom", "url": "https://web.example", "token": "good"}`, KeyScrobbleNotListenBrainz},
		{`{"kind": "custom", "url": "https://busy.example", "token": "good"}`, KeyScrobbleBusy},
		{`{"kind": "custom", "url": "ftp://maloja.example", "token": "good"}`, KeyScrobbleAddress},
		{`{"kind": "custom", "url": "https://user:pw@maloja.example", "token": "good"}`, KeyScrobbleAddress},
		{`{"kind": "custom", "url": "", "token": "good"}`, KeyScrobbleAddress},
		{`{"kind": "lastfm", "token": "good"}`, KeyBadBody},
		{`{"kind": "listenbrainz", "token": "  "}`, KeyBadBody},
	} {
		status, refused := as[Error](e, http.MethodPost, "/account/scrobbling", member, memberPw, c.body)
		if status < 400 || refused.Key != c.key {
			t.Errorf("%s: %d %+v, want %s", c.body, status, refused, c.key)
		}
	}
	if _, got := as[[]ScrobbleTarget](e, http.MethodGet, "/account/scrobbling", member, memberPw, ""); len(got) != 0 {
		t.Errorf("saved anyway: %+v", got)
	}
}

func TestANewTokenForTheSameAddressReplacesTheOld(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u, _ := e.store.UserByName(ctx, member)
	first, err := e.store.SaveScrobbleTarget(ctx, u.ID, "listenbrainz", scrobbling.ListenBrainzURL, "old", "")
	if err != nil {
		t.Fatal(err)
	}
	e.store.NoteScrobbleResult(ctx, first.ID, "token")
	_, again := as[ScrobbleTarget](e, http.MethodPost, "/account/scrobbling", member, memberPw,
		`{"kind": "listenbrainz", "token": "good"}`)
	if again.ID != first.ID || again.Problem != "" {
		t.Errorf("again %+v", again)
	}
	targets, _ := e.store.UserScrobbleTargets(ctx, u.ID)
	if len(targets) != 1 || targets[0].Token != "good" || targets[0].LastError != "" {
		t.Errorf("targets %+v", targets)
	}
}

func TestATokenThatNoLongerOpensShowsAsATokenProblem(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u, _ := e.store.UserByName(ctx, member)
	if _, err := e.store.SaveScrobbleTarget(ctx, u.ID, "listenbrainz", scrobbling.ListenBrainzURL, "tok", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.DB().Exec(`UPDATE scrobble_target SET sealed_token = 'sealed elsewhere'`); err != nil {
		t.Fatal(err)
	}
	if _, got := as[[]ScrobbleTarget](e, http.MethodGet, "/account/scrobbling", member, memberPw, ""); len(got) != 1 || got[0].Problem != "token" {
		t.Errorf("listed as %+v", got)
	}
}

func TestAnAdministratorSwitchesAskingOtherServicesOffAndOn(t *testing.T) {
	e := newEnv(t)
	if _, got := as[Settings](e, http.MethodGet, "/settings", admin, adminPw, ""); !got.ExternalInfo {
		t.Error("off by default")
	}
	if _, got := as[Settings](e, http.MethodPatch, "/settings", admin, adminPw, `{"externalInfo": false}`); got.ExternalInfo {
		t.Error("not switched off")
	}
	if e.store.ExternalInfoOn(context.Background()) {
		t.Error("not kept")
	}
	// Leaving it out leaves it as it is.
	if _, got := as[Settings](e, http.MethodPatch, "/settings", admin, adminPw, `{}`); got.ExternalInfo {
		t.Error("changed by an empty change")
	}
	if _, got := as[Settings](e, http.MethodPatch, "/settings", admin, adminPw, `{"externalInfo": true}`); !got.ExternalInfo {
		t.Error("not switched on again")
	}
	if status, _ := as[Error](e, http.MethodPatch, "/settings", member, memberPw, `{"externalInfo": true}`); status != http.StatusForbidden {
		t.Errorf("a member changed it: %d", status)
	}
}
