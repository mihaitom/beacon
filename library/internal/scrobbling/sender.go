package scrobbling

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// batch is how many plays go in one submission: well under ListenBrainz's
// 1000, so a backlog goes in a few requests without one growing large.
const batch = 100

// The wait after a failed delivery doubles from retryFirst up to retryMax,
// unless the service asked for another; every catches what a missed
// wake-up left behind.
const (
	retryFirst = 30 * time.Second
	retryMax   = 30 * time.Minute
	every      = 10 * time.Minute
	// nowPlayingTimeout bounds saying what plays: it is not tried again.
	nowPlayingTimeout = 15 * time.Second
)

// The problems the settings show for a target, besides ErrToken,
// ErrNotListenBrainz and ErrUnreachable.
const (
	ProblemBusy   = "busy"   // rate limited, or the service failed itself
	ProblemFailed = "failed" // anything else
)

// Sender delivers every account's plays.
type Sender struct {
	ctx    context.Context
	Store  *store.Store
	Client *Client
	Log    *slog.Logger
	wake   chan struct{}

	// playing holds, per account, the song still to be said while one is
	// being said, so a player reporting often opens one connection at a
	// time and the last song wins.
	playingMu sync.Mutex
	playing   map[string]*string
}

// New builds a sender; ctx bounds what it sends on its own.
func New(ctx context.Context, st *store.Store, version string, log *slog.Logger) *Sender {
	return &Sender{ctx: ctx, Store: st, Log: log, wake: make(chan struct{}, 1),
		playing: map[string]*string{}, Client: &Client{HTTP: NewHTTP(), Version: version}}
}

// Wake asks for a delivery soon; never blocks.
func (s *Sender) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run delivers until ctx ends: at the start, when woken, every few
// minutes, and after a failure at a growing interval.
func (s *Sender) Run(ctx context.Context) {
	wait := retryFirst
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-s.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		retryIn, failed := s.SendAll(ctx)
		if ctx.Err() != nil {
			return
		}
		if !failed {
			wait = retryFirst
			timer.Reset(every)
			continue
		}
		timer.Reset(max(wait, retryIn))
		wait = min(wait*2, retryMax)
	}
}

// SendAll delivers what waits for every target, each as far as it goes.
// failed says one did not get through, retryIn the longest wait a service
// asked for.
func (s *Sender) SendAll(ctx context.Context) (retryIn time.Duration, failed bool) {
	targets, err := s.Store.ScrobbleTargetsToSend(ctx)
	if err != nil {
		s.Log.Error("scrobble targets not read", "err", err)
		return 0, true
	}
	for _, t := range targets {
		if t.Sealed {
			// Nothing to try until the token is entered again.
			if err := s.Store.NoteScrobbleResult(ctx, t.ID, ErrToken.Error()); err != nil {
				s.Log.Error("scrobble result not noted", "err", err)
			}
			continue
		}
		err := s.sendTarget(ctx, t)
		problem := ""
		if err != nil {
			failed = true
			problem = Problem(err)
			var se *SendError
			if errors.As(err, &se) {
				retryIn = max(retryIn, se.RetryIn)
			}
			s.Log.Warn("plays not scrobbled yet", "target", t.URL, "err", err)
		}
		if err == nil || ctx.Err() == nil {
			if noteErr := s.Store.NoteScrobbleResult(ctx, t.ID, problem); noteErr != nil {
				s.Log.Error("scrobble result not noted", "err", noteErr)
			}
		}
	}
	return retryIn, failed
}

// Problem is the key the settings word a failure with.
func Problem(err error) string {
	for _, known := range []error{ErrToken, ErrNotListenBrainz, ErrUnreachable, ErrBusy} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	var se *SendError
	if errors.As(err, &se) && (se.Status == http.StatusTooManyRequests || se.Status >= 500) {
		return ProblemBusy
	}
	return ProblemFailed
}

func (s *Sender) sendTarget(ctx context.Context, t store.ScrobbleTarget) error {
	for {
		listens, err := s.Store.ScrobbleQueue(ctx, t.ID, batch)
		if err != nil {
			return err
		}
		if len(listens) == 0 {
			return nil
		}
		// A song gone from the database has nothing to say about it.
		var send []store.ScrobbleListen
		var unknown []string
		for _, l := range listens {
			if l.Title == "" {
				unknown = append(unknown, l.PlayID)
			} else {
				send = append(send, l)
			}
		}
		dropped, err := s.Store.ScrobblesTaken(ctx, t.ID, unknown)
		if err != nil {
			return err
		}
		taken, err := s.submit(ctx, t, send)
		removed, takenErr := s.Store.ScrobblesTaken(ctx, t.ID, taken)
		if takenErr != nil {
			return takenErr
		}
		if err != nil {
			return err
		}
		// Sent but still waiting would be sent again and again: better a
		// failure the settings show than plays counted twice.
		if dropped+removed < len(listens) {
			return errNotTaken
		}
		if len(listens) < batch {
			return nil
		}
	}
}

var errNotTaken = errors.New("plays sent stayed in the queue")

// submit sends a batch. One the service refuses is sent again play by play,
// so only the play it cannot read is dropped. Answers the plays the queue
// is done with.
func (s *Sender) submit(ctx context.Context, t store.ScrobbleTarget, listens []store.ScrobbleListen) ([]string, error) {
	if len(listens) == 0 {
		return nil, nil
	}
	err := s.Client.Submit(ctx, t.URL, t.Token, listens, false)
	var se *SendError
	switch {
	case err == nil:
		return playIDs(listens), nil
	case !errors.As(err, &se) || !se.Refused():
		return nil, err
	case len(listens) == 1:
		s.Log.Warn("a play the scrobble service refuses is dropped", "target", t.URL,
			"title", listens[0].Title, "artist", listens[0].Artist, "err", err)
		return playIDs(listens), nil
	}
	var done []string
	for _, l := range listens {
		taken, err := s.submit(ctx, t, []store.ScrobbleListen{l})
		done = append(done, taken...)
		if err != nil {
			return done, err
		}
	}
	return done, nil
}

func playIDs(listens []store.ScrobbleListen) []string {
	out := make([]string, len(listens))
	for i, l := range listens {
		out[i] = l.PlayID
	}
	return out
}

// NowPlaying tells the account's services what it plays, in the
// background, once. While one is being said, only the latest song waits.
func (s *Sender) NowPlaying(userID, songID string) {
	s.playingMu.Lock()
	defer s.playingMu.Unlock()
	if next, busy := s.playing[userID]; busy {
		*next = songID
		return
	}
	next := ""
	s.playing[userID] = &next
	go func() {
		for {
			s.sayPlaying(userID, songID)
			s.playingMu.Lock()
			if next == "" {
				delete(s.playing, userID)
				s.playingMu.Unlock()
				return
			}
			songID, next = next, ""
			s.playingMu.Unlock()
		}
	}()
}

func (s *Sender) sayPlaying(userID, songID string) {
	ctx, cancel := context.WithTimeout(s.ctx, nowPlayingTimeout)
	defer cancel()
	targets, err := s.Store.UserScrobbleTargets(ctx, userID)
	if err != nil || len(targets) == 0 {
		return
	}
	song, err := s.Store.ScrobbleSong(ctx, songID)
	if err != nil {
		return
	}
	for _, t := range targets {
		if t.Sealed {
			continue
		}
		if err := s.Client.Submit(ctx, t.URL, t.Token, []store.ScrobbleListen{*song}, true); err != nil {
			s.Log.Debug("playing now not said", "target", t.URL, "err", err)
		}
	}
}
