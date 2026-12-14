package subsonic

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/loginlimit"
)

// from calls method as the client at address, as nginx passes it in.
func (e *env) from(address, method string, params url.Values) map[string]any {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+"/rest/"+method+"?"+params.Encode(), nil)
	req.Header.Set("X-Real-IP", address)
	req.Header.Set(loginlimit.OutsideHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		e.t.Fatal(err)
	}
	return body["subsonic-response"]
}

func (e *env) clocked() *time.Time {
	now := time.Unix(1_000_000, 0)
	e.api.logins = loginlimit.New(loginFailures, loginWindow).WithClock(func() time.Time { return now })
	return &now
}

func refusedForTries(r map[string]any) bool {
	return errorCode(r) == ErrWrongLogin && refusalMessage(r) == tooManyLogins
}

func TestWrongPasswordsFromOutsideStopTheAddress(t *testing.T) {
	e := newEnv(t)
	now := e.clocked()
	for range loginFailures {
		if r := e.from("192.0.2.1", "ping", auth(owner, "wrong")); errorCode(r) != ErrWrongLogin || refusedForTries(r) {
			t.Fatalf("a wrong password: %v", r)
		}
	}
	// The right password is not even checked now, from there.
	if r := e.from("192.0.2.1", "ping", auth(owner, ownerPw)); !refusedForTries(r) {
		t.Errorf("the address let through: %v", r)
	}
	if r := e.from("192.0.2.1", "ping", auth(stranger, strangPw)); !refusedForTries(r) {
		t.Errorf("another account let through from the address: %v", r)
	}
	// The account's apps elsewhere are not kept out by a guesser: its
	// passwords are generated, too long to guess.
	if r := e.from("198.51.100.7", "ping", auth(owner, ownerPw)); r["status"] != "ok" {
		t.Errorf("the account stopped from another address: %v", r)
	}
	// Refusals later on do not count: the window has room again once the
	// wrong passwords are older than it, however much was tried since.
	*now = now.Add(loginWindow - time.Minute)
	for range loginFailures {
		e.from("192.0.2.1", "ping", auth(owner, "wrong"))
	}
	*now = now.Add(time.Minute + time.Second)
	if r := e.from("192.0.2.1", "ping", auth(owner, ownerPw)); r["status"] != "ok" {
		t.Errorf("still refused after the window: %v", r)
	}
}

// connect asks from one address for everyone and limits its own way in: a
// stale session there must not lock out every account.
func TestWhatComesThroughConnectIsNotCounted(t *testing.T) {
	e := newEnv(t)
	e.clocked()
	for range 2 * loginFailures {
		if r := e.call("ping", auth(owner, "wrong")); errorCode(r) != ErrWrongLogin {
			t.Fatalf("a wrong password: %v", r)
		}
	}
	if r := e.call("ping", auth(owner, ownerPw)); r["status"] != "ok" {
		t.Errorf("connect locked out: %v", r)
	}
	// Nor with the client's address connect passes on for the log.
	for range 2 * loginFailures {
		req, _ := http.NewRequest("GET", e.srv.URL+"/rest/ping?"+auth(owner, "wrong").Encode(), nil)
		req.Header.Set("X-Real-IP", "192.0.2.1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if r := e.from("192.0.2.1", "ping", auth(owner, ownerPw)); r["status"] != "ok" {
		t.Errorf("counted what came through connect: %v", r)
	}
}

func TestAWrongAPIKeyCountsAgainstTheAddress(t *testing.T) {
	e := newEnv(t)
	e.clocked()
	key := url.Values{"apiKey": {"nope"}, "f": {"json"}}
	for range loginFailures {
		if r := e.from("192.0.2.1", "ping", key); errorCode(r) != ErrInvalidAPIKey {
			t.Fatalf("a wrong key: %v", r)
		}
	}
	if r := e.from("192.0.2.1", "ping", auth(owner, ownerPw)); !refusedForTries(r) {
		t.Errorf("the address let through: %v", r)
	}
	if r := e.from("198.51.100.7", "ping", auth(owner, ownerPw)); r["status"] != "ok" {
		t.Errorf("an account stopped by keys that named none: %v", r)
	}
}

// Only a password checked and wrong counts: a request missing one, or
// mixing ways to sign in, is an app's mistake, not a guess.
func TestOnlyAWrongPasswordCounts(t *testing.T) {
	e := newEnv(t)
	e.clocked()
	for range 2 * loginFailures {
		e.from("192.0.2.1", "ping", url.Values{"u": {owner}, "f": {"json"}})
		e.from("192.0.2.1", "ping", url.Values{"u": {owner}, "apiKey": {"x"}, "f": {"json"}})
	}
	if r := e.from("192.0.2.1", "ping", auth(owner, ownerPw)); r["status"] != "ok" {
		t.Errorf("stopped by requests that were no guesses: %v", r)
	}
	// Open methods ask for no password, and none is counted.
	for range 2 * loginFailures {
		e.from("192.0.2.1", "getOpenSubsonicExtensions", auth(owner, "wrong"))
	}
	if r := e.from("192.0.2.1", "ping", auth(owner, ownerPw)); r["status"] != "ok" {
		t.Errorf("stopped by an open method: %v", r)
	}
}

// The service's own API counts its wrong passwords apart from /rest/: a
// desktop app's stale sign-in must not keep the address's apps out.
func TestTheOwnAPICountsApartFromRest(t *testing.T) {
	e := newEnv(t)
	e.clocked()
	for range loginFailures {
		req, _ := http.NewRequest("GET", "/library/v1/account?"+auth(owner, "wrong").Encode(), nil)
		req.Header.Set("X-Real-IP", "192.0.2.1")
		req.Header.Set(loginlimit.OutsideHeader, "1")
		req.RemoteAddr = "127.0.0.1:5000"
		if _, _, err := e.api.Authenticate(req); err == nil {
			t.Fatal("a wrong password let in")
		}
	}
	req, _ := http.NewRequest("GET", "/library/v1/account?"+auth(owner, ownerPw).Encode(), nil)
	req.Header.Set("X-Real-IP", "192.0.2.1")
	req.Header.Set(loginlimit.OutsideHeader, "1")
	req.RemoteAddr = "127.0.0.1:5000"
	if _, _, err := e.api.Authenticate(req); err != loginlimit.ErrTooMany {
		t.Errorf("the API past its limit: %v", err)
	}
	if r := e.from("192.0.2.1", "ping", auth(owner, ownerPw)); r["status"] != "ok" {
		t.Errorf("/rest/ kept out by the API's count: %v", r)
	}
}
