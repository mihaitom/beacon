// Package playreport hands the plays other apps reported to Beacon's play
// history in connect, which hears of Beacon's own from Beacon itself. The
// library keeps each play until connect has taken it, so a connect that is
// away (restarting, or not started yet) costs a later delivery, never the
// play (docs/plans/own-library.md, "Scrobbling and play history").
package playreport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// Path is connect's route for them.
const Path = "/library-plays"

// TokenHeader carries the token start.sh hands both processes. Not
// CONNECT_INTERNAL_TOKEN: nginx adds that one to every request from
// outside, and only the library may file plays under any account.
const TokenHeader = "X-Library-Token"

// batch is how many plays go in one request.
const batch = 200

// The wait after a failed delivery doubles from retryFirst up to retryMax;
// every catches what a missed wake-up left behind.
const (
	retryFirst = 30 * time.Second
	retryMax   = 30 * time.Minute
	every      = 10 * time.Minute
)

// Reporter delivers. Wake after counting plays.
type Reporter struct {
	Store *store.Store
	// URL is connect's address, Token the shared one.
	URL, Token string
	Client     *http.Client
	Log        *slog.Logger
	wake       chan struct{}
}

// New builds a reporter for connect at url.
func New(st *store.Store, url, token string, log *slog.Logger) *Reporter {
	return &Reporter{Store: st, URL: url, Token: token, Client: &http.Client{Timeout: 30 * time.Second},
		Log: log, wake: make(chan struct{}, 1)}
}

// Wake asks for a delivery soon; never blocks.
func (r *Reporter) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run delivers until ctx ends: at the start, when woken, and every few
// minutes, waiting longer after each failure.
func (r *Reporter) Run(ctx context.Context) {
	wait := retryFirst
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-r.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		if err := r.DeliverAll(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			r.Log.Warn("plays of other apps not handed to Beacon's play history yet", "err", err, "retry", wait)
			timer.Reset(wait)
			wait = min(wait*2, retryMax)
			continue
		}
		wait = retryFirst
		timer.Reset(every)
	}
}

// wirePlay is connect's listen, with whose it is.
type wirePlay struct {
	ID         string  `json:"id"`
	Username   string  `json:"username"`
	TS         int64   `json:"ts"`
	SongID     string  `json:"song_id"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	ArtistID   string  `json:"artist_id"`
	Album      string  `json:"album"`
	AlbumID    string  `json:"album_id"`
	CoverArtID string  `json:"cover_art_id"`
	Genre      string  `json:"genre"`
	Duration   float64 `json:"duration"`
}

// DeliverAll hands over every waiting play, a batch at a time.
func (r *Reporter) DeliverAll(ctx context.Context) error {
	for {
		plays, err := r.Store.ConnectPlays(ctx, batch)
		if err != nil {
			return err
		}
		if len(plays) == 0 {
			return nil
		}
		if err := r.deliver(ctx, plays); err != nil {
			return err
		}
		ids := make([]string, len(plays))
		for i, p := range plays {
			ids[i] = p.ID
		}
		if err := r.Store.ConnectPlaysTaken(ctx, ids); err != nil {
			return err
		}
		r.Log.Debug("plays of other apps handed to Beacon's play history", "plays", len(plays))
		if len(plays) < batch {
			return nil
		}
	}
}

func (r *Reporter) deliver(ctx context.Context, plays []store.ConnectPlay) error {
	wire := make([]wirePlay, len(plays))
	for i, p := range plays {
		wire[i] = wirePlay{
			ID: p.ID, Username: p.Username, TS: p.PlayedAt / 1000, SongID: p.SongID,
			Title: p.Title, Artist: p.Artist, ArtistID: p.ArtistID, Album: p.Album, AlbumID: p.AlbumID,
			CoverArtID: p.CoverArtID, Genre: p.Genre, Duration: p.Duration,
		}
	}
	body, err := json.Marshal(map[string]any{"plays": wire})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL+Path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(TokenHeader, r.Token)
	resp, err := r.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("connect answered %d", resp.StatusCode)
	}
	return nil
}
