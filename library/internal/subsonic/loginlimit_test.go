package subsonic

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/loginlimit"
)

// from calls method as the client at address, as nginx tells it.
func (e *env) from(address, method string, params url.Values) map[string]any {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+"/rest/"+method+"?"+params.Encode(), nil)
	req.Header.Set("X-Real-IP", address)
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

func TestWrongPasswordsStopAnAddressAndAnAccount(t *testing.T) {
	e := newEnv(t)
	now := e.clocked()
	for range loginFailures {
		if r := e.from("192.0.2.1", "ping", auth(owner, "wrong")); errorCode(r) != ErrWrongLogin || refusedForTries(r) {
			t.Fatalf("a wrong password: %v", r)
		}
	}
	// The right password is not even checked now, from there or for that
	// account from anywhere.
	if r := e.from("192.0.2.1", "ping", auth(owner, ownerPw)); !refusedForTries(r) {
		t.Errorf("the address let through: %v", r)
	}
	if r := e.from("198.51.100.7", "ping", auth(owner, ownerPw)); !refusedForTries(r) {
		t.Errorf("the account let through from another address: %v", r)
	}
	if r := e.from("192.0.2.1", "ping", auth(stranger, strangPw)); !refusedForTries(r) {
		t.Errorf("another account let through from the address: %v", r)
	}
	if r := e.from("198.51.100.7", "ping", auth(stranger, strangPw)); r["status"] != "ok" {
		t.Errorf("another account from another address: %v", r)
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

// An account's name in another case is the same account.
func TestTheAccountIsCountedWhateverItsCase(t *testing.T) {
	e := newEnv(t)
	e.clocked()
	for i := range loginFailures {
		address := "192.0.2." + string(rune('1'+i%9))
		name := owner
		if i%2 == 1 {
			name = strings.ToUpper(owner)
		}
		e.from(address, "ping", auth(name, "wrong"))
	}
	if r := e.from("198.51.100.7", "ping", auth(owner, ownerPw)); !refusedForTries(r) {
		t.Errorf("the account let through: %v", r)
	}
}
