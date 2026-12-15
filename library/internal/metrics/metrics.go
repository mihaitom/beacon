// Package metrics is the library's Prometheus endpoint. Its metrics carry
// Navidrome's names and labels, so dashboards made for Navidrome read it
// unchanged; that is also why the version is `navidrome_info`.
package metrics

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/mihaitom/beacon/library/internal/loginlimit"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// User is the name the endpoint's basic auth takes with the password.
const User = "beacon"

// Wrong passwords let through per address in the window, as /rest/ lets
// through.
const (
	loginFailures = 10
	loginWindow   = 5 * time.Minute
)

// Totals counts what `db_model_totals` reports, by Navidrome's model names:
// album, artist, media, user.
type Totals func(ctx context.Context) (map[string]int, error)

// Metrics is collected while the library runs and answered at /metrics.
type Metrics struct {
	registry *prometheus.Registry
	password string
	log      *slog.Logger
	// Wrong passwords per address: the password is chosen by a person and
	// the endpoint answers anyone reaching Beacon.
	logins   *loginlimit.Limiter
	requests *prometheus.CounterVec
	latency  *prometheus.SummaryVec
	lastScan *prometheus.GaugeVec
	scans    *prometheus.CounterVec
}

// New registers the metrics. password guards the endpoint; it is required,
// since the endpoint is reachable wherever Beacon is.
func New(version, password string, totals Totals, log *slog.Logger) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		password: password,
		log:      log,
		logins:   loginlimit.New(loginFailures, loginWindow),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_request_count",
			Help: "Request types by status",
		}, []string{"endpoint", "method", "client", "status"}),
		latency: prometheus.NewSummaryVec(prometheus.SummaryOpts{
			Name:       "http_request_latency",
			Help:       "Latency (in ms) of HTTP requests",
			Objectives: map[float64]float64{0.5: 0.05, 0.75: 0.025, 0.9: 0.01, 0.99: 0.001},
		}, []string{"endpoint", "method", "client"}),
		lastScan: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "media_scan_last",
			Help: "Last media scan timestamp by success",
		}, []string{"success"}),
		scans: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "media_scans",
			Help: "Total success media scans by success",
		}, []string{"success"}),
	}
	info := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "navidrome_info",
		Help: "Information about Navidrome version",
	}, []string{"version"})
	info.WithLabelValues(version).Set(1)
	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		info, m.requests, m.latency, m.lastScan, m.scans,
		&totalsCollector{totals: totals, log: log},
	)
	return m
}

// Request records one /rest/ request. status is the Subsonic error code, 0
// for an answer that succeeded, or the HTTP status for one that is no
// Subsonic answer (a stream, a cover); took is reported in milliseconds.
func (m *Metrics) Request(endpoint, method, client string, status int, took time.Duration) {
	m.requests.WithLabelValues(endpoint, method, client, strconv.Itoa(status)).Inc()
	m.latency.WithLabelValues(endpoint, method, client).Observe(float64(took.Milliseconds()))
}

// Scanned records a finished scan.
func (m *Metrics) Scanned(success bool) {
	label := strconv.FormatBool(success)
	m.lastScan.WithLabelValues(label).SetToCurrentTime()
	m.scans.WithLabelValues(label).Inc()
}

// Handler answers the scrape, behind basic auth.
func (m *Metrics) Handler() http.Handler {
	scrape := promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{
		EnableOpenMetrics:                   true,
		EnableOpenMetricsTextCreatedSamples: true,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		address := loginlimit.Address(r)
		key := "metrics address:" + address
		if m.logins.Exceeded(key) {
			m.log.Warn("login failed", "address", address, "user", User)
			http.Error(w, "too many wrong passwords", http.StatusTooManyRequests)
			return
		}
		user, password, ok := r.BasicAuth()
		if !ok || user != User || subtle.ConstantTimeCompare([]byte(password), []byte(m.password)) != 1 {
			// A scraper's first ask, without a password, is no guess.
			if ok {
				m.logins.Hit(key)
				m.log.Warn("login failed", "address", address, "user", user)
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="metrics"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		scrape.ServeHTTP(w, r)
	})
}

// totalsCollector counts at scrape time: users change outside scans, and a
// count of each table takes milliseconds.
type totalsCollector struct {
	totals Totals
	log    *slog.Logger
}

var totalsDesc = prometheus.NewDesc("db_model_totals", "Total number of DB items per model", []string{"model"}, nil)

func (c *totalsCollector) Describe(ch chan<- *prometheus.Desc) { ch <- totalsDesc }

func (c *totalsCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	counts, err := c.totals(ctx)
	if err != nil {
		c.log.Warn("counting for the metrics", "err", err)
		return
	}
	for model, n := range counts {
		ch <- prometheus.MustNewConstMetric(totalsDesc, prometheus.GaugeValue, float64(n), model)
	}
}
