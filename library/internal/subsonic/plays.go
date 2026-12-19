package subsonic

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/loginlimit"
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
	// "starting", "playing" or "paused" (reportPlayback); only a playing
	// position moves.
	state           string
	rate            float64
	reported, until time.Time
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

// set lists p for a player and says whether its song is new there. A
// rate of 0 keeps the one the player last reported for the song.
func (n *nowPlaying) set(key string, p playing, duration float64) (newSong bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.timeNow()
	n.prune(now)
	before, had := n.byPlayer[key]
	newSong = !had || before.songID != p.songID
	// Players send starting and playing in either order; a late starting
	// would stop the position moving, as in Navidrome.
	if p.state == "starting" && !newSong && before.state == "playing" {
		return false
	}
	if p.state == "" {
		p.state = "playing"
	}
	if p.rate == 0 {
		p.rate = 1
		if !newSong {
			p.rate = before.rate
		}
	}
	p.reported = now
	p.until = now.Add(nowPlayingUnknown)
	// A paused song stays listed as long as one of unknown length.
	if duration > 0 && p.state != "paused" {
		left := time.Duration(max((duration*1000-float64(p.positionMs))/p.rate, 0)) * time.Millisecond
		p.until = now.Add(left + nowPlayingGrace)
	}
	n.byPlayer[key] = p
	return newSong
}

func (n *nowPlaying) stop(key string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.byPlayer, key)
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
	return s.envelope(), s.recordPlays(ctx, r, plays)
}

func (s *Server) recordPlays(ctx context.Context, r *request, plays []store.Play) error {
	// The Beacon beside the library writes its own plays into its play
	// history itself; those of any other app go there from here, and so do
	// those of a Beacon signed in from outside (a desktop app, another
	// Beacon), whose history is its own. A paired desktop also sends its
	// plays there, which takes the same play only once (receive_listens).
	// Only Beacon's sign-in makes sign-in passwords: one copied into another
	// app would count as Beacon and its plays would not reach the history.
	// connect relies on this split, see play_history.record.
	fromBeacon := r.login != nil && r.login.Kind == store.KindSignIn &&
		!loginlimit.FromOutside(r.Request)
	n, err := s.store.RecordPlays(ctx, r.user.ID, plays, r.str("c"), !fromBeacon, r.libs)
	if err != nil {
		return err
	}
	s.log.Debug("scrobbled", "user", r.user.Username, "client", r.str("c"), "plays", n, "of", len(plays))
	if n > 0 && s.onPlays != nil {
		s.onPlays(fromBeacon)
	}
	return nil
}

func playerKey(r *request) string {
	return r.user.ID + "\x00" + r.str("c") + "\x00" + r.UserAgent()
}

// playCountsAt is how far into a song a stop counts as a play: half of
// it, at most four minutes, as Navidrome and Last.fm count.
func playCountsAt(duration float64) int64 {
	return int64(min(duration/2, 240) * 1000)
}

// maxPlaybackRate is far above any player's fastest; a larger rate would
// only overflow the position it moves.
const maxPlaybackRate = 16

// reportPlayback is OpenSubsonic's playbackReport: a player says where it
// is in a song. starting and playing list it as such, paused holds its
// place, stopped takes it off and counts a play when it got far enough.
func (s *Server) reportPlayback(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("mediaId")
	if err != nil {
		return nil, err
	}
	mediaType, err := r.required("mediaType")
	if err != nil {
		return nil, err
	}
	state, err := r.required("state")
	if err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"starting", "playing", "paused", "stopped"}, state) {
		return nil, fail(ErrGeneric, "Invalid state: "+state)
	}
	raw, err := r.required("positionMs")
	if err != nil {
		return nil, err
	}
	position, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || position < 0 {
		return nil, fail(ErrGeneric, "positionMs must be non-negative")
	}
	// 0 keeps the rate last reported: a pause usually comes without one.
	rate := 0.0
	if v := r.str("playbackRate"); v != "" {
		rate, err = strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(rate) || rate <= 0 || rate > maxPlaybackRate {
			return nil, fail(ErrGeneric, "playbackRate must be above 0 and at most 16")
		}
	}
	// The library has songs only; anything else is ignored, as Navidrome
	// warns and goes on.
	if mediaType != "song" {
		return s.envelope(), nil
	}
	// A song the account may not see is ignored, as for scrobble.
	song, err := s.store.Song(ctx, id, r.libs)
	if errors.Is(err, store.ErrNotFound) {
		return s.envelope(), nil
	}
	if err != nil {
		return nil, err
	}
	key := playerKey(r)
	if state == "stopped" {
		s.plays.stop(key)
		if r.boolOr("ignoreScrobble", false) || song.Duration <= 0 || position < playCountsAt(song.Duration) {
			return s.envelope(), nil
		}
		return s.envelope(), s.recordPlays(ctx, r, []store.Play{{SongID: song.ID, At: s.plays.timeNow()}})
	}
	newSong := s.plays.set(key, playing{
		userID: r.user.ID, username: r.user.Username, songID: song.ID, player: r.str("c"),
		positionMs: position, state: state, rate: rate,
	}, song.Duration)
	// Told once a song, not at every report a player makes.
	if newSong && s.onNowPlaying != nil {
		s.onNowPlaying(r.user.ID, song.ID)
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
	newSong := s.plays.set(playerKey(r), playing{
		userID: r.user.ID, username: r.user.Username, songID: song.ID, player: r.str("c"),
		positionMs: int64(max(r.intOr("position", 0), 0)) * 1000,
	}, song.Duration)
	// Told once a song, as for reportPlayback: apps resend it.
	if newSong && s.onNowPlaying != nil {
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
		position := p.positionMs
		if p.state == "playing" {
			position += int64(float64(now.Sub(p.reported).Milliseconds()) * p.rate)
		}
		if song.Duration > 0 {
			position = min(position, int64(song.Duration*1000))
		}
		position = max(position, 0)
		resp.NowPlaying.Entry = append(resp.NowPlaying.Entry, NowPlayingEntry{
			Child:        child(song),
			Username:     p.username,
			MinutesAgo:   int(now.Sub(p.reported).Minutes()),
			PlayerID:     len(resp.NowPlaying.Entry) + 1,
			PlayerName:   p.player,
			State:        p.state,
			PositionMs:   position,
			PlaybackRate: p.rate,
		})
	}
	return resp, nil
}
