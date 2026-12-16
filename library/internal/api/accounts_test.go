package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

func (e *env) signIn(user, password string) (int, map[string]any) {
	e.t.Helper()
	return e.do("POST", "/sign-in", nil, `{"username": "`+user+`", "password": "`+password+`", "name": "Beacon on Firefox"}`)
}

func TestASignInGetsAPasswordOfItsOwnAndASignOutRevokesIt(t *testing.T) {
	e := newEnv(t)
	code, out := e.signIn("ADMIN", adminAccountPw)
	if code != http.StatusOK || out["username"] != admin || out["admin"] != true {
		t.Fatalf("%d %v", code, out)
	}
	if _, again := e.signIn(admin, adminAccountPw); out["id"] == "" || out["id"] == nil || again["id"] != out["id"] {
		t.Fatalf("account id %v, then %v", out["id"], again["id"])
	}
	pw, _ := out["password"].(string)
	if pw == "" || pw == adminAccountPw {
		t.Fatalf("password %q", pw)
	}
	creds := credentials(admin, pw)
	_, list := e.doList("GET", "/account/passwords", creds)
	var mine map[string]any
	for _, p := range list {
		if p["current"] == true {
			mine = p
		}
	}
	if mine == nil || mine["kind"] != "sign_in" || mine["name"] != "Beacon on Firefox" || mine["password"] != nil {
		t.Fatalf("listed as %v (all: %v)", mine, list)
	}

	if code, _ := e.do("POST", "/sign-out", creds, ""); code != http.StatusOK {
		t.Fatal(code)
	}
	if code, _ := e.do("GET", "/account", creds, ""); code != http.StatusUnauthorized {
		t.Errorf("still signed in after the sign-out: %d", code)
	}
	// An app password survives an app's sign-out.
	_, app, _ := e.store.CreateAppPassword(context.Background(), e.userID(admin), store.KindApp, "phone")
	if code, _ := e.do("POST", "/sign-out", credentials(admin, app), ""); code != http.StatusOK {
		t.Errorf("an app's sign-out: %d", code)
	}
	if p, _ := e.store.MatchAppPassword(context.Background(), e.userID(admin),
		func(s string) bool { return s == app }); p == nil {
		t.Error("an app password was revoked by a sign-out")
	}
}

func TestASignInIsRefusedAlikeForAWrongPasswordAndAnUnknownName(t *testing.T) {
	e := newEnv(t)
	took := func(user, password string) time.Duration {
		started := time.Now()
		if code, out := e.signIn(user, password); code != http.StatusUnauthorized || out["error"] != KeyLogin {
			t.Errorf("%s: %d %v", user, code, out)
		}
		return time.Since(started)
	}
	// A generated password is no account password either.
	took(admin, adminPw)
	// One scrypt is tens of milliseconds; a third leaves room for a busy
	// machine and none for skipping it.
	if unknown, wrong := took("nobody", "x"), took(admin, "x"); unknown < wrong/3 {
		t.Errorf("unknown name %s, wrong password %s", unknown, wrong)
	}
	if code, _ := e.do("POST", "/sign-in", nil, `{"username": "admin"}`); code != http.StatusBadRequest {
		t.Errorf("without a password: %d", code)
	}
}

func TestTheAccountIsChangedWithItsCurrentPasswordOnly(t *testing.T) {
	e := newEnv(t)
	creds := credentials(member, memberPw)
	if code, out := e.do("PATCH", "/account", creds, `{"currentPassword": "wrong", "password": "new"}`); code != http.StatusForbidden || out["error"] != KeyWrongPassword {
		t.Fatalf("wrong current password: %d %v", code, out)
	}
	if code, _ := e.do("PATCH", "/account", creds, `{"currentPassword": "other", "password": ""}`); code != http.StatusBadRequest {
		t.Fatalf("empty password: %d", code)
	}
	// Renaming waits until Beacon can move what it keeps by the name.
	if code, _ := e.do("PATCH", "/account", creds, `{"currentPassword": "other", "password": "new", "username": "x"}`); code != http.StatusBadRequest {
		t.Fatalf("a new name: %d", code)
	}
	if code, _ := e.signIn(member, memberAccountPw); code != http.StatusOK {
		t.Fatal("a refused change changed the password")
	}

	if code, out := e.do("PATCH", "/account", creds, `{"currentPassword": "other", "password": "new"}`); code != http.StatusOK || out["username"] != member {
		t.Fatalf("%d %v", code, out)
	}
	if code, _ := e.signIn(member, memberAccountPw); code != http.StatusUnauthorized {
		t.Error("the old password still signs in")
	}
	if code, _ := e.signIn(member, "new"); code != http.StatusOK {
		t.Error("the new password does not sign in")
	}
	// The generated passwords were never the account password and stay.
	if code, _ := e.do("GET", "/account", creds, ""); code != http.StatusOK {
		t.Errorf("an app password stopped working: %d", code)
	}
}

func TestAnAppPasswordIsShownOnceAndRevokedByItsAccountOnly(t *testing.T) {
	e := newEnv(t)
	code, out := e.do("POST", "/account/passwords", credentials(member, memberPw), `{"name": "  Phone  "}`)
	secret, _ := out["password"].(string)
	id, _ := out["id"].(string)
	if code != http.StatusOK || secret == "" || out["name"] != "Phone" || out["kind"] != "app" {
		t.Fatalf("%d %v", code, out)
	}
	// It signs in to the music (/rest/), not here.
	if p, _ := e.store.MatchAppPassword(context.Background(), e.userID(member),
		func(s string) bool { return s == secret }); p == nil || p.ID != id {
		t.Fatalf("the new password does not sign in: %v", p)
	}
	_, list := e.doList("GET", "/account/passwords", credentials(member, memberPw))
	for _, p := range list {
		if p["password"] != nil {
			t.Errorf("the list shows a password: %v", p)
		}
	}
	if code, _ := e.do("POST", "/account/passwords", credentials(member, memberPw), `{"name": " "}`); code != http.StatusBadRequest {
		t.Errorf("without a name: %d", code)
	}

	if code, _ := e.do("DELETE", "/account/passwords/"+id, credentials(admin, adminPw), ""); code != http.StatusNotFound {
		t.Errorf("another account revoked it: %d", code)
	}
	if code, _ := e.do("DELETE", "/account/passwords/"+id, credentials(member, memberPw), ""); code != http.StatusOK {
		t.Fatal(code)
	}
	if code, _ := e.do("GET", "/account", credentials(member, secret), ""); code != http.StatusUnauthorized {
		t.Errorf("a revoked password works: %d", code)
	}
}

func TestAnAdministratorManagesTheAccounts(t *testing.T) {
	e := newEnv(t)
	creds := credentials(admin, adminPw)
	code, out := e.do("POST", "/users", creds, `{"username": "guest", "password": "pw"}`)
	if code != http.StatusOK || out["admin"] != false {
		t.Fatalf("%d %v", code, out)
	}
	guest := out["id"].(string)
	if code, out := e.do("POST", "/users", creds, `{"username": "GUEST", "password": "pw"}`); code != http.StatusConflict || out["error"] != KeyUserExists {
		t.Errorf("taken name: %d %v", code, out)
	}
	if libs, _ := e.store.UserLibraries(context.Background(), guest); len(libs) != 0 {
		t.Errorf("a new account sees libraries before it is given any: %v", libs)
	}
	_, list := e.doList("GET", "/users", creds)
	if len(list) != 3 {
		t.Errorf("users %v", list)
	}

	// Who forgot their password gets a new one without the old.
	if code, _ := e.do("PATCH", "/users/"+guest, creds, `{"password": "fresh"}`); code != http.StatusOK {
		t.Fatal(code)
	}
	code, out = e.signIn("guest", "fresh")
	if code != http.StatusOK {
		t.Fatalf("the new password: %d", code)
	}
	guestPw := out["password"].(string)

	adminID := e.userID(admin)
	if code, out := e.do("PATCH", "/users/"+adminID, creds, `{"admin": false}`); code != http.StatusConflict || out["error"] != KeyLastAdmin {
		t.Errorf("the last administrator stepped down: %d %v", code, out)
	}
	if code, out := e.do("DELETE", "/users/"+adminID, creds, ""); code != http.StatusConflict || out["error"] != KeySelf {
		t.Errorf("deleted itself: %d %v", code, out)
	}
	if code, _ := e.do("PATCH", "/users/nobody", creds, `{"admin": true}`); code != http.StatusNotFound {
		t.Errorf("no such account: %d", code)
	}
	if code, _ := e.do("PATCH", "/users/"+guest, creds, `{"username": "x"}`); code != http.StatusBadRequest {
		t.Errorf("renamed: %d", code)
	}

	if code, _ := e.do("DELETE", "/users/"+guest, creds, ""); code != http.StatusOK {
		t.Fatal(code)
	}
	if code, _ := e.do("GET", "/account", credentials("guest", guestPw), ""); code != http.StatusUnauthorized {
		t.Errorf("a deleted account's password works: %d", code)
	}
}

func (e *env) userID(name string) string {
	e.t.Helper()
	u, err := e.store.UserByName(context.Background(), name)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.ID
}

func TestAUserNameOtherAppsChokeOnIsRefused(t *testing.T) {
	for _, name := range []string{"", "  ", "a:b", "tab\there", string(make([]rune, 65))} {
		if _, err := validUsername(name); err == nil {
			t.Errorf("%q accepted", name)
		}
	}
	if got, err := validUsername("  Zoë  "); err != nil || got != "Zoë" {
		t.Errorf("%q %v", got, err)
	}
}

func TestAnAccountChoosesAnAppPasswordOfItsOwn(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const accountPw = "long account password"
	if _, err := e.store.EnsureUser(ctx, "guest", accountPw, false); err != nil {
		t.Fatal(err)
	}
	_, in := e.signIn("guest", accountPw)
	creds := credentials("guest", in["password"].(string))

	code, out := e.do("POST", "/account/passwords", creds, `{"name": "Phone", "password": "handy-musik"}`)
	if code != http.StatusOK || out["password"] != "handy-musik" || out["kind"] != "app" {
		t.Fatalf("%d %v", code, out)
	}
	if p, _ := e.store.MatchAppPassword(ctx, e.userID("guest"),
		func(s string) bool { return s == "handy-musik" }); p == nil || p.ID != out["id"] {
		t.Fatalf("the chosen password does not sign in: %v", p)
	}
	// A key comes without a user name: one short enough to remember would
	// be guessed across all accounts at once.
	if _, err := e.store.AppPasswordByKey(ctx, "handy-musik"); err != store.ErrNotFound {
		t.Errorf("a chosen password works as an apiKey: %v", err)
	}

	refused := map[string]string{
		`"short"`:             KeyBadBody,
		`" handy-musik2"`:     KeyBadBody,
		`"tab\there-it-is"`:   KeyBadBody,
		`"handy-musik"`:       KeyPasswordTaken,
		`"` + accountPw + `"`: KeyAccountPassword,
	}
	for pw, key := range refused {
		code, out := e.do("POST", "/account/passwords", creds, `{"name": "Tablet", "password": `+pw+`}`)
		if code < 400 || out["error"] != key {
			t.Errorf("%s: %d %v, want %s", pw, code, out, key)
		}
	}
	// The other way round: an app's password does not become the account's.
	code, out = e.do("PATCH", "/account", creds,
		`{"currentPassword": "`+accountPw+`", "password": "handy-musik"}`)
	if code != http.StatusConflict || out["error"] != KeyPasswordTaken {
		t.Errorf("account password set to an app's: %d %v", code, out)
	}
}

func TestChosenAppPasswordsHaveALimitPerHour(t *testing.T) {
	// Each is compared with the account password: a stolen sign-in must not
	// make that a way to guess it.
	e := newEnv(t)
	creds := credentials(member, memberPw)
	for i := range chosenPasswords {
		body := fmt.Sprintf(`{"name": "App %d", "password": "guess-number-%d"}`, i, i)
		if code, out := e.do("POST", "/account/passwords", creds, body); code != http.StatusOK {
			t.Fatalf("%d: %d %v", i, code, out)
		}
	}
	code, out := e.do("POST", "/account/passwords", creds, `{"name": "One more", "password": "guess-number-x"}`)
	if code != http.StatusTooManyRequests || out["error"] != KeyTooMany {
		t.Errorf("past the limit: %d %v", code, out)
	}
	// A made one is not compared with anything and stays possible.
	if code, _ := e.do("POST", "/account/passwords", creds, `{"name": "Made"}`); code != http.StatusOK {
		t.Errorf("a made one past the limit: %d", code)
	}
}
