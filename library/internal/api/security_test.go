package api

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// signedIn is a sign-in to Beacon of the account, as the login makes one.
func (e *env) signedIn(user string) (id, password string) {
	e.t.Helper()
	u, err := e.store.UserByName(context.Background(), user)
	if err != nil {
		e.t.Fatal(err)
	}
	p, pw, err := e.store.CreateAppPassword(context.Background(), u.ID, store.KindSignIn, "Beacon")
	if err != nil {
		e.t.Fatal(err)
	}
	return p.ID, pw
}

// appPassword is one made for another app.
func (e *env) appPassword(user string) string {
	e.t.Helper()
	_, pw, err := e.store.CreateAppPassword(context.Background(), e.userID(user), store.KindApp, "phone")
	if err != nil {
		e.t.Fatal(err)
	}
	return pw
}

// An app password opens the music, never the account: one that leaks, or
// an app that misuses it, makes itself no password, revokes none of
// Beacon's and replaces none of the account's marks - from outside or
// through connect.
func TestAnAppPasswordOpensOnlyTheMusic(t *testing.T) {
	e := newEnv(t)
	app := credentials(member, e.appPassword(member))
	adminApp := credentials(admin, e.appPassword(admin))
	for _, c := range []struct {
		method, path string
		creds        map[string][]string
		body         string
	}{
		{"GET", "/account", app, ""},
		{"GET", "/account/passwords", app, ""},
		{"POST", "/account/passwords", app, `{"name": "mine now"}`},
		{"DELETE", "/account/passwords/x", app, ""},
		{"POST", "/account/scrobbling", app, `{"kind": "listenbrainz", "token": "t"}`},
		{"POST", "/account/move-in", app, `{}`},
		{"POST", "/playlists", app, `{"name": "x", "rules": {"all": [{"is": {"loved": true}}]}}`},
		{"PATCH", "/account", app, `{"currentPassword": "", "password": "x"}`},
		{"GET", "/users", adminApp, ""},
		{"GET", "/settings", adminApp, ""},
	} {
		code, out := e.do(c.method, c.path, c.creds, c.body)
		if code != http.StatusForbidden || out["error"] != KeyAppPassword {
			t.Errorf("%s %s through connect: %d %v", c.method, c.path, code, out)
		}
		if fromOutside[c.method+" "+c.path] {
			code, out := e.fromOutside("192.0.2.1", c.method, c.path, c.creds, c.body)
			if code != http.StatusForbidden || out["error"] != KeyAppPassword {
				t.Errorf("%s %s from outside: %d %v", c.method, c.path, code, out)
			}
		}
	}
	// None of it happened.
	if list, _ := e.store.AppPasswords(context.Background(), e.userID(member)); len(list) != 2 {
		t.Errorf("passwords: %+v", list)
	}
	// A sign-in to Beacon reaches them, and an app may still ask to sign
	// out, which leaves its password as it was.
	_, pw := e.signedIn(member)
	if code, out := e.do("GET", "/account", credentials(member, pw), ""); code != http.StatusOK {
		t.Errorf("a sign-in: %d %v", code, out)
	}
	if code, out := e.do("POST", "/sign-out", app, ""); code != http.StatusOK {
		t.Errorf("an app signing out: %d %v", code, out)
	}
	if list, _ := e.store.AppPasswords(context.Background(), e.userID(member)); len(list) != 3 {
		t.Errorf("after the app's sign-out: %+v", list)
	}
}

// A new password signs the account out everywhere else, so whoever knew
// the old one is out too; the browser making the change stays, and so do
// app passwords, which never were the account password.
func TestANewPasswordSignsOutEverywhereElse(t *testing.T) {
	e := newEnv(t)
	works := func(pw string) bool {
		code, _ := e.do("GET", "/account", credentials(member, pw), "")
		return code == http.StatusOK
	}
	_, here := e.signedIn(member)
	_, elsewhere := e.signedIn(member)
	app := e.appPassword(member)
	code, out := e.do("PATCH", "/account", credentials(member, here),
		`{"currentPassword": "`+memberAccountPw+`", "password": "new one"}`)
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	if !works(here) || works(elsewhere) {
		t.Errorf("the changing browser %v, another %v", works(here), works(elsewhere))
	}
	if kept, _ := e.store.MatchAppPassword(context.Background(), e.userID(member),
		func(s string) bool { return s == app }); kept == nil {
		t.Error("the app password went too")
	}

	// An administrator setting it signs the account out everywhere, and
	// keeps only their own sign-in when it is their own account.
	_, adminHere := e.signedIn(admin)
	_, adminOther := e.signedIn(admin)
	as := credentials(admin, adminHere)
	if code, out := e.do("PATCH", "/users/"+e.userID(member), as, `{"password": "set"}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	if works(here) {
		t.Error("the member's sign-in outlived the administrator's new password")
	}
	if code, out := e.do("PATCH", "/users/"+e.userID(admin), as, `{"password": "mine"}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	if c, _ := e.do("GET", "/account", as, ""); c != http.StatusOK {
		t.Error("the administrator signed themselves out")
	}
	if c, _ := e.do("GET", "/account", credentials(admin, adminOther), ""); c == http.StatusOK {
		t.Error("their other sign-in stayed")
	}
}

// A reset with the code from the container's log signs every browser out
// of the account.
func TestAResetSignsTheAccountOutEverywhere(t *testing.T) {
	e := newSetupEnv(t)
	ctx := context.Background()
	boss, _ := e.store.CreateUser(ctx, "boss", "forgotten", true)
	_, old, _ := e.store.CreateAppPassword(ctx, boss.ID, store.KindSignIn, "stolen laptop")
	code := e.code(store.SetupReset)
	c, out := e.do("POST", "/setup/reset", nil, `{"code": "`+code+`", "username": "boss", "password": "new"}`)
	if c != http.StatusOK {
		t.Fatalf("%d %v", c, out)
	}
	if c, _ := e.do("GET", "/account", credentials("boss", old), ""); c == http.StatusOK {
		t.Error("the old sign-in still works")
	}
	if c, _ := e.do("GET", "/account", credentials("boss", out["password"].(string)), ""); c != http.StatusOK {
		t.Errorf("the reset's own sign-in: %d", c)
	}
}

// An account keeps a bounded number of app passwords: each is checked at
// every sign-in to it.
func TestAppPasswordsHaveALimit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := e.userID(member)
	for range store.MaxAppPasswords {
		if _, _, err := e.store.CreateAppPassword(ctx, id, store.KindApp, "x"); err != nil {
			t.Fatal(err)
		}
	}
	_, pw := e.signedIn(member)
	as := credentials(member, pw)
	if code, out := e.do("POST", "/account/passwords", as, `{"name": "one more"}`); code != http.StatusConflict ||
		out["error"] != KeyTooManyPasswords {
		t.Errorf("past the limit: %d %v", code, out)
	}
	// Sign-ins are not counted with them.
	if _, _, err := e.store.CreateAppPassword(ctx, id, store.KindSignIn, "browser"); err != nil {
		t.Errorf("a sign-in: %v", err)
	}
	if code, _ := e.do("DELETE", "/account/passwords/"+firstApp(t, e, id), as, ""); code != http.StatusOK {
		t.Fatal("not revoked")
	}
	if code, out := e.do("POST", "/account/passwords", as, `{"name": "one more"}`); code != http.StatusOK {
		t.Errorf("after revoking one: %d %v", code, out)
	}
}

func firstApp(t *testing.T, e *env, userID string) string {
	list, err := e.store.AppPasswords(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.Kind == store.KindApp {
			return p.ID
		}
	}
	t.Fatal("no app password")
	return ""
}

// Wrong account passwords count against the account on loopback too:
// whatever shares the host's network reaches the library there as connect
// does, and must not guess without end.
func TestWrongAccountPasswordsCountInsideToo(t *testing.T) {
	e := newEnv(t)
	for range signInFailures {
		if code, _ := e.signIn(member, "wrong"); code != http.StatusUnauthorized {
			t.Fatalf("a wrong password: %d", code)
		}
	}
	if code, out := e.signIn(member, memberAccountPw); code != http.StatusTooManyRequests {
		t.Errorf("past the limit: %d %v", code, out)
	}
	if code, _ := e.signIn(admin, adminAccountPw); code != http.StatusOK {
		t.Errorf("another account: %d", code)
	}
}

// A wrong setup code waits its second without holding the gate: wrong
// codes sent side by side do not keep the right one waiting.
func TestWrongSetupCodesDoNotHoldUpTheRightOne(t *testing.T) {
	e := newSetupEnv(t)
	wrongCodeDelay = 2 * time.Second
	t.Cleanup(func() { wrongCodeDelay = time.Millisecond })
	code := e.code(store.SetupFirst)
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			e.do("POST", "/setup/folders", nil, `{"code": "wrong"}`)
		})
	}
	time.Sleep(100 * time.Millisecond)
	started := time.Now()
	c, out := e.do("POST", "/setup/folders", nil, `{"code": "`+code+`"}`)
	if c != http.StatusOK || time.Since(started) > time.Second {
		t.Errorf("the right code: %d %v after %s", c, out, time.Since(started))
	}
	wg.Wait()
}

// Names count as the database tells accounts apart: wrong passwords for
// "Ärger" do not keep "ärger", another account, out.
func TestAccountsTheDatabaseTellsApartCountApart(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, name := range []string{"Ärger", "ärger"} {
		if _, err := e.store.CreateUser(ctx, name, "pw "+name, false); err != nil {
			t.Fatal(err)
		}
	}
	for range signInFailures {
		e.fromOutside("192.0.2.1", "POST", "/sign-in", nil, `{"username": "Ärger", "password": "wrong"}`)
	}
	if code, out := e.fromOutside("198.51.100.7", "POST", "/sign-in", nil, `{"username": "ärger", "password": "pw ärger"}`); code != http.StatusOK {
		t.Errorf("the other account: %d %v", code, out)
	}
	if code, _ := e.fromOutside("198.51.100.7", "POST", "/sign-in", nil, `{"username": "ÄRGER", "password": "pw Ärger"}`); code != http.StatusTooManyRequests {
		t.Errorf("the same account by another case: %d", code)
	}
}
