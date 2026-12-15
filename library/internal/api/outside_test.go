package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/loginlimit"
)

// fromOutside is a request as nginx passes it in, from address.
func (e *env) fromOutside(address, method, path string, creds url.Values, body string) (int, map[string]any) {
	e.t.Helper()
	u := e.srv.URL + Prefix + path
	if creds != nil {
		u += "?" + creds.Encode()
	}
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Real-IP", address)
	req.Header.Set(loginlimit.OutsideHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// What a desktop app signed in from afar may reach, written down: a route
// added is not let in from outside until it is listed here too.
func TestOnlyTheRoutesForADesktopAppAnswerFromOutside(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	want := map[string]bool{
		"POST /sign-in": true, "POST /sign-out": true,
		"GET /account": true, "PATCH /account": true,
		"GET /account/passwords": true, "POST /account/passwords": true,
		"DELETE /account/passwords/{id}": true, "PATCH /account/passwords/{id}": true,
		"GET /account/scrobbling": true, "POST /account/scrobbling": true,
		"DELETE /account/scrobbling/{id}": true,
		"GET /playlists/{id}":             true, "POST /playlists": true, "PATCH /playlists/{id}": true,
		// Moving in from a server the desktop app is linked to.
		"GET /account/move-in": true, "GET /account/move-in/plays": true, "POST /account/move-in/check": true, "POST /account/move-in": true,
	}
	for route := range e.own.routes() {
		if fromOutside[route] != want[route] {
			t.Errorf("%s from outside: %v, written down %v", route, fromOutside[route], want[route])
		}
		if fromOutside[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = strings.ReplaceAll(strings.ReplaceAll(path, "{id}", "x"), "{$}", "")
		if code, out := e.fromOutside("192.0.2.1", method, path, as, "{}"); code != http.StatusNotFound {
			t.Errorf("%s answered from outside: %d %v", route, code, out)
		}
	}
	// And they still answer through connect.
	if code, out := e.do("GET", "/settings", as, ""); code != http.StatusOK {
		t.Errorf("through connect: %d %v", code, out)
	}
	if code, out := e.fromOutside("192.0.2.1", "GET", "/account", as, ""); code != http.StatusOK {
		t.Errorf("the account from outside: %d %v", code, out)
	}
}

func TestWrongAccountPasswordsFromOutsideStopTheAddressAndTheAccount(t *testing.T) {
	e := newEnv(t)
	now := time.Unix(1_000_000, 0)
	e.own.signIns = loginlimit.New(signInFailures, signInWindow).WithClock(func() time.Time { return now })
	signIn := func(address, user, pw string) int {
		code, _ := e.fromOutside(address, "POST", "/sign-in", nil,
			`{"username": "`+user+`", "password": "`+pw+`"}`)
		return code
	}
	for i := range signInFailures {
		// The account in any case, from changing addresses.
		user := admin
		if i%2 == 1 {
			user = strings.ToUpper(admin)
		}
		if code := signIn("192.0.2."+string(rune('1'+i%9)), user, "wrong"); code != http.StatusUnauthorized {
			t.Fatalf("a wrong password: %d", code)
		}
	}
	if code := signIn("198.51.100.7", admin, adminAccountPw); code != http.StatusTooManyRequests {
		t.Errorf("the account let through: %d", code)
	}
	if code := signIn("198.51.100.7", member, memberAccountPw); code != http.StatusOK {
		t.Errorf("another account: %d", code)
	}
	// connect's way in is counted apart (TestWrongAccountPasswordsCountInsideToo).
	if code, out := e.do("POST", "/sign-in", nil, `{"username": "`+admin+`", "password": "`+adminAccountPw+`"}`); code != http.StatusOK {
		t.Errorf("through connect: %d %v", code, out)
	}

	for range signInFailures {
		signIn("203.0.113.5", "nobody", "wrong")
	}
	if code := signIn("203.0.113.5", member, memberAccountPw); code != http.StatusTooManyRequests {
		t.Errorf("the address let through: %d", code)
	}
	// Refusals do not count: once the wrong ones are older than the
	// window, a sign-in goes through again.
	now = now.Add(signInWindow - time.Minute)
	for range signInFailures {
		signIn("203.0.113.5", member, "wrong")
	}
	now = now.Add(time.Minute + time.Second)
	if code := signIn("203.0.113.5", member, memberAccountPw); code != http.StatusOK {
		t.Errorf("still refused after the window: %d", code)
	}
}

// The routes let in answer a wrong password like any other, and a second
// app at the address is let go of by /rest/'s count: the API counts apart.
func TestARouteLetInRefusesWrongPasswordsAndThenTooMany(t *testing.T) {
	e := newEnv(t)
	wrong := credentials(admin, "wrong")
	for range 10 {
		if code, out := e.fromOutside("192.0.2.1", "GET", "/account", wrong, ""); code != http.StatusUnauthorized {
			t.Fatalf("a wrong password: %d %v", code, out)
		}
	}
	if code, out := e.fromOutside("192.0.2.1", "GET", "/account", credentials(admin, adminPw), ""); code != http.StatusTooManyRequests || out["error"] != KeyTooMany {
		t.Errorf("past the limit: %d %v", code, out)
	}
	// Through connect nothing was counted.
	if code, out := e.do("GET", "/account", credentials(admin, adminPw), ""); code != http.StatusOK {
		t.Errorf("through connect: %d %v", code, out)
	}
}

// Changing the password asks for the current one: tried again and again,
// it is limited like the sign-in, through connect too.
func TestTheCurrentPasswordIsNotTriedWithoutEnd(t *testing.T) {
	for _, outside := range []bool{true, false} {
		e := newEnv(t)
		change := func(current string) (int, map[string]any) {
			body := `{"currentPassword": "` + current + `", "password": "` + adminAccountPw + `"}`
			if outside {
				return e.fromOutside("192.0.2.1", "PATCH", "/account", credentials(admin, adminPw), body)
			}
			return e.do("PATCH", "/account", credentials(admin, adminPw), body)
		}
		for range signInFailures {
			if code, out := change("wrong"); code != http.StatusForbidden {
				t.Fatalf("outside %v, a wrong password: %d %v", outside, code, out)
			}
		}
		if code, out := change(adminAccountPw); code != http.StatusTooManyRequests {
			t.Errorf("outside %v, past the limit: %d %v", outside, code, out)
		}
		// The account's sign-in counts the same tries.
		if code, _ := e.fromOutside("198.51.100.7", "POST", "/sign-in", nil,
			`{"username": "`+admin+`", "password": "`+adminAccountPw+`"}`); code != http.StatusTooManyRequests {
			t.Errorf("outside %v, the sign-in after: %d", outside, code)
		}
	}
}
