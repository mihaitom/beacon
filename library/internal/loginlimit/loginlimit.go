// Package loginlimit counts wrong passwords per key (an address, an
// account) in a sliding window, as connect's RateLimiter does for its own
// sign-in.
package loginlimit

import (
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

// OutsideHeader marks a request nginx passed in from outside
// (ng.library.conf.template), overwriting whatever the client sent. connect
// calls the library directly and never sends it: what comes through
// connect is limited there, and connect's own address is everyone's, so
// counting it here would let one stale session lock everyone out.
const OutsideHeader = "X-Beacon-Outside"

// ErrTooMany is a sign-in past its limit, not checked at all.
var ErrTooMany = errors.New("too many wrong passwords")

// FromOutside says whether a request came from outside: marked by nginx,
// or from anywhere but this machine. Only connect beside the library,
// on loopback and unmarked, counts as inside, so a library made to listen
// on another address (-listen) does not hand out what only connect gets.
func FromOutside(r *http.Request) bool {
	if r.Header.Get(OutsideHeader) != "" {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

// Address is who sent the request: the address nginx puts in X-Real-IP,
// the client's also behind a proxy it trusts, or the connection's own.
func Address(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Keys kept at most: past it, a new key pushes out the one least recently
// hit, so guessing from many addresses cannot grow the map without end.
const maxKeys = 10000

// Limiter is safe for concurrent use.
type Limiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu   sync.Mutex
	hits map[string][]time.Time
}

// New lets `limit` failures through per key within `window`.
func New(limit int, window time.Duration) *Limiter {
	return &Limiter{limit: limit, window: window, now: time.Now, hits: map[string][]time.Time{}}
}

// WithClock has the limiter read the time from now, for tests.
func (l *Limiter) WithClock(now func() time.Time) *Limiter {
	l.now = now
	return l
}

// Exceeded says whether any of the keys has used up its failures.
func (l *Limiter) Exceeded(keys ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	since := l.now().Add(-l.window)
	for _, key := range keys {
		if len(recent(l.hits[key], since)) >= l.limit {
			return true
		}
	}
	return false
}

// Hit counts a failure against each of the keys.
func (l *Limiter) Hit(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	since := now.Add(-l.window)
	for _, key := range keys {
		if _, known := l.hits[key]; !known && len(l.hits) >= maxKeys {
			l.prune(since)
		}
		l.hits[key] = append(recent(l.hits[key], since), now)
	}
}

// prune drops keys with nothing left in the window, then, still full, the
// one hit longest ago.
func (l *Limiter) prune(since time.Time) {
	var oldest string
	var at time.Time
	for key, times := range l.hits {
		if len(recent(times, since)) == 0 {
			delete(l.hits, key)
			continue
		}
		if last := times[len(times)-1]; oldest == "" || last.Before(at) {
			oldest, at = key, last
		}
	}
	if len(l.hits) >= maxKeys {
		delete(l.hits, oldest)
	}
}

func recent(times []time.Time, since time.Time) []time.Time {
	i := 0
	for i < len(times) && !times[i].After(since) {
		i++
	}
	return times[i:]
}
