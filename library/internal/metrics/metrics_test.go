package metrics

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func scrape(t *testing.T, m *Metrics, user, password string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	// As Prometheus asks: OpenMetrics names counters with `_total`.
	req.Header.Set("Accept", "application/openmetrics-text;version=1.0.0")
	if user != "" {
		req.SetBasicAuth(user, password)
	}
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Body)
	return rec.Code, string(body)
}

func counts(context.Context) (map[string]int, error) {
	return map[string]int{"media": 12, "album": 3, "artist": 2, "user": 1}, nil
}

func TestScrapeNeedsThePassword(t *testing.T) {
	m := New("1.2.3", "secret", counts, slog.New(slog.DiscardHandler))
	for _, c := range []struct{ user, password string }{{"", ""}, {User, "wrong"}, {"navidrome", "secret"}} {
		if code, _ := scrape(t, m, c.user, c.password); code != http.StatusUnauthorized {
			t.Errorf("%q/%q: %d", c.user, c.password, code)
		}
	}
	if code, _ := scrape(t, m, User, "secret"); code != http.StatusOK {
		t.Fatalf("right password: %d", code)
	}
}

// Navidrome's names and labels, which its Grafana dashboards query. Its
// counters carry no `_total`: the names predate the convention, and the
// client library then leaves their type unknown (Navidrome's does the same).
func TestNavidromesNamesAndLabels(t *testing.T) {
	m := New("1.2.3", "secret", counts, slog.New(slog.DiscardHandler))
	m.Request("/rest/ping", "GET", "Amperfy", 0, 25*time.Millisecond)
	m.Request("/rest/ping", "GET", "Amperfy", 0, 35*time.Millisecond)
	m.Request("/rest/getSong", "GET", "Amperfy", 70, time.Millisecond)
	m.Scanned(true)
	_, body := scrape(t, m, User, "secret")
	for _, want := range []string{
		`navidrome_info{version="1.2.3"} 1`,
		`db_model_totals{model="media"} 12`,
		`db_model_totals{model="album"} 3`,
		`db_model_totals{model="artist"} 2`,
		`db_model_totals{model="user"} 1`,
		`http_request_count{client="Amperfy",endpoint="/rest/ping",method="GET",status="0"} 2.0`,
		`http_request_count{client="Amperfy",endpoint="/rest/getSong",method="GET",status="70"} 1.0`,
		`http_request_latency_sum{client="Amperfy",endpoint="/rest/ping",method="GET"} 60`,
		`http_request_latency{client="Amperfy",endpoint="/rest/ping",method="GET",quantile="0.99"}`,
		`media_scans{success="true"} 1.0`,
		`media_scan_last{success="true"} `,
		"go_goroutines ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
}

// A count that fails leaves the totals out instead of failing the scrape.
func TestTotalsThatFailAreLeftOut(t *testing.T) {
	m := New("1.2.3", "secret", func(context.Context) (map[string]int, error) {
		return nil, errors.New("database is locked")
	}, slog.New(slog.DiscardHandler))
	code, body := scrape(t, m, User, "secret")
	if code != http.StatusOK || strings.Contains(body, "db_model_totals{") || !strings.Contains(body, "navidrome_info") {
		t.Fatalf("%d\n%s", code, body)
	}
}

// The password is chosen by a person and /metrics answers anyone reaching
// Beacon: ten wrong ones from an address stop it answering there, the
// right one too, until the window has room again. A scrape without a
// password, as Prometheus asks first, is no guess.
func TestWrongPasswordsStopAnAddress(t *testing.T) {
	var logged strings.Builder
	m := New("1.2.3", "secret", counts, slog.New(slog.NewTextHandler(&logged, nil)))
	from := func(address, password string) int {
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		req.Header.Set("X-Real-IP", address)
		if password != "" {
			req.SetBasicAuth(User, password)
		}
		rec := httptest.NewRecorder()
		m.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	for range 20 {
		from("192.0.2.1", "")
	}
	for range loginFailures {
		if code := from("192.0.2.1", "guess"); code != http.StatusUnauthorized {
			t.Fatalf("a wrong one: %d", code)
		}
	}
	if code := from("192.0.2.1", "secret"); code != http.StatusTooManyRequests {
		t.Errorf("past the limit: %d", code)
	}
	if code := from("192.0.2.2", "secret"); code != http.StatusOK {
		t.Errorf("another address: %d", code)
	}
	if !strings.Contains(logged.String(), "address=192.0.2.1") {
		t.Errorf("not logged: %s", logged.String())
	}
}
