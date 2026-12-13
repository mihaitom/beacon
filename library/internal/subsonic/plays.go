package subsonic

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// What is played: scrobble counts a play or says what is playing,
// getNowPlaying lists the latter, as in Navidrome (core/scrobbler).

// nowPlayingGrace keeps a song listed a little past its end, so a player
// that sends its next song late does not drop out in between; Navidrome's.
const nowPlayingGrace = 5 * time.Second

// nowPlayingUnknown is how long a song without a known length is listed.
const nowPlayingUnknown = 30 * time.Minute

type playing struct {
	userID, username, songID, player string
	positionMs                       int64
	reported, until                  time.Time
}

// nowPlaying is in memory only, as Navidrome's: it lasts a song.
type nowPlaying struct {
	mu       sync.Mutex
	byPlayer map[string]playing
	timeNow  func() time.Time
}

func newNowPlaying() *nowPlaying {
	return &nowPlaying{byPlayer: map[string]playing{}, timeNow: time.Now}
}

func (n *nowPlaying) set(key string, p playing, duration float64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.timeNow()
	p.reported = now
	p.until = now.Add(nowPlayingUnknown)
	if duration > 0 {
		left := time.Duration(max(duration*1000-float64(p.positionMs), 0)) * time.Millisecond
		p.until = now.Add(left + nowPlayingGrace)
	}
	n.byPlayer[key] = p
	n.prune(now)
}

func (n *nowPlaying) list() ([]playing, time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.timeNow()
	n.prune(now)
	out := make([]playing, 0, len(n.byPlayer))
	for _, p := range n.byPlayer {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b playing) int { return b.reported.Compare(a.reported) })
	return out, now
}

func (n *nowPlaying) prune(now time.Time) {
	for k, p := range n.byPlayer {
		if now.After(p.until) {
			delete(n.byPlayer, k)
		}
	}
}

// OnPlays is called after plays were counted, for them to be sent on;
// fromBeacon says Beacon reported them, which writes its play history
// itself.
func (s *Server) OnPlays(f func(fromBeacon bool)) { s.onPlays = f }

// OnNowPlaying is called when an account starts a song.
func (s *Server) OnNowPlaying(f func(userID, songID string)) { s.onNowPlaying = f }

func (s *Server) scrobble(ctx context.Context, r *request) (*Response, error) {
	ids := r.Form["id"]
	if len(ids) == 0 {
		return nil, fail(ErrMissingParam, "required parameter id is missing")
	}
	times := r.Form["time"]
	if len(times) > 0 && len(times) != len(ids) {
		return nil, fail(ErrGeneric, fmt.Sprintf("wrong number of times: %d, should be %d", len(times), len(ids)))
	}
	submission := true
	if v := r.str("submission"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fail(ErrGeneric, "submission must be true or false")
		}
		submission = b
	}
	if !submission {
		return s.envelope(), s.nowPlaying(ctx, r, ids[0])
	}
	now := s.plays.timeNow()
	plays := make([]store.Play, len(ids))
	for i, id := range ids {
		plays[i] = store.Play{SongID: id, At: now}
		if len(times) == 0 {
			continue
		}
		ms, err := strconv.ParseInt(times[i], 10, 64)
		if err != nil {
			return nil, fail(ErrGeneric, "time must be milliseconds since 1970")
		}
		// A clock ahead is no reason to date a play in the future.
		if at := time.UnixMilli(ms); at.Before(now) {
			plays[i].At = at
		}
	}
	// Beacon writes its own plays into its play history itself; those of
	// any other app, a paired desktop's too, go there from here. Only
	// Beacon's sign-in makes sign-in passwords: one copied into another app
	// would count as Beacon and its plays would not reach the history.
	// connect relies on this split, see play_history.record.
	fromBeacon := r.login != nil && r.login.Kind == store.KindSignIn
	n, err := s.store.RecordPlays(ctx, r.user.ID, plays, r.str("c"), !fromBeacon, r.libs)
	if err != nil {
		return nil, err
	}
	s.log.Debug("scrobbled", "user", r.user.Username, "client", r.str("c"), "plays", n, "of", len(ids))
	if n > 0 && s.onPlays != nil {
		s.onPlays(fromBeacon)
	}
	return s.envelope(), nil
}

// nowPlaying lists a song as playing for this player until it ends. A song
// the account may not see is ignored, as Navidrome logs and ignores it.
func (s *Server) nowPlaying(ctx context.Context, r *request, id string) error {
	song, err := s.store.Song(ctx, id, r.libs)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	player := r.str("c")
	key := r.user.ID + "\x00" + player + "\x00" + r.UserAgent()
	s.plays.set(key, playing{
		userID: r.user.ID, username: r.user.Username, songID: song.ID, player: player,
		positionMs: int64(max(r.intOr("position", 0), 0)) * 1000,
	}, song.Duration)
	if s.onNowPlaying != nil {
		s.onNowPlaying(r.user.ID, song.ID)
	}
	return nil
}

// getNowPlaying lists every account's playing songs that this account may
// see, the latest first.
func (s *Server) getNowPlaying(ctx context.Context, r *request) (*Response, error) {
	list, now := s.plays.list()
	resp := s.envelope()
	resp.NowPlaying = &NowPlaying{}
	for _, p := range list {
		song, err := s.store.Song(ctx, p.songID, r.libs)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		position := p.positionMs + now.Sub(p.reported).Milliseconds()
		if song.Duration > 0 {
			position = min(position, int64(song.Duration*1000))
		}
		resp.NowPlaying.Entry = append(resp.NowPlaying.Entry, NowPlayingEntry{
			Child:        child(song),
			Username:     p.username,
			MinutesAgo:   int(now.Sub(p.reported).Minutes()),
			PlayerID:     len(resp.NowPlaying.Entry) + 1,
			PlayerName:   p.player,
			State:        "playing",
			PositionMs:   position,
			PlaybackRate: 1,
		})
	}
	return resp, nil
}
