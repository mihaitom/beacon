package subsonic

import (
	"context"
	"errors"
	"net/http"

	"github.com/mihaitom/beacon/library/internal/audiomuse"
)

// Ask AudioMuse for a few more than the app wants: songs of libraries the
// account may not see, or gone since the analysis, are dropped here. Where
// that still leaves too few, it is asked again for twice as many, up to
// maxSonicAsk.
const (
	sonicHeadroom = 10
	maxSonicAsk   = 2000
)

// The most songs one answer holds. AudioMuse's longest path is 200 songs
// (its PATH_MAX_LENGTH).
const (
	maxSonicSimilar = 500
	maxSonicPath    = 200
)

// WithSonic answers OpenSubsonic's sonicSimilarity through AudioMuse-AI;
// without it, or while AudioMuse is not set up in Beacon, its endpoints
// are not there, as in a Navidrome without the plugin.
func (s *Server) WithSonic(svc *audiomuse.Service) *Server {
	s.sonic = svc
	return s
}

func (s *Server) sonicAvailable(ctx context.Context) bool {
	return s.sonic != nil && s.sonic.Available(ctx)
}

// sonicMissing answers as Navidrome does without a sonic similarity
// plugin: a 404 with an empty body.
func sonicMissing(r *request) error {
	r.w.WriteHeader(http.StatusNotFound)
	return errAnswered
}

func (s *Server) getSonicSimilarTracks(ctx context.Context, r *request) (*Response, error) {
	if !s.sonicAvailable(ctx) {
		return nil, sonicMissing(r)
	}
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	if _, err := s.store.Song(ctx, id, r.libs); err != nil {
		return nil, err
	}
	count := clamp(r.intOr("count", 10), 0, maxSonicSimilar)
	if count == 0 {
		return s.sonicResponse(nil), nil
	}
	var found []SonicMatch
	for ask := count + sonicHeadroom; ; ask = min(2*ask, maxSonicAsk) {
		matches, err := s.sonic.Similar(ctx, id, ask)
		if err != nil {
			return nil, s.sonicFailed(r, err)
		}
		if found, err = s.sonicSongs(ctx, r, matches); err != nil {
			return nil, err
		}
		// Fewer than asked for: AudioMuse has no more to give.
		if len(found) >= count || len(matches) < ask || ask == maxSonicAsk {
			break
		}
	}
	return s.sonicResponse(found[:min(len(found), count)]), nil
}

// findSonicPath begins with the start song and ends with the end song, as
// the extension asks, even where AudioMuse's path left one of them out.
func (s *Server) findSonicPath(ctx context.Context, r *request) (*Response, error) {
	if !s.sonicAvailable(ctx) {
		return nil, sonicMissing(r)
	}
	startID, err := r.required("startSongId")
	if err != nil {
		return nil, err
	}
	endID, err := r.required("endSongId")
	if err != nil {
		return nil, err
	}
	start, err := s.store.Song(ctx, startID, r.libs)
	if err != nil {
		return nil, err
	}
	end, err := s.store.Song(ctx, endID, r.libs)
	if err != nil {
		return nil, err
	}
	count := clamp(r.intOr("count", 25), 2, maxSonicPath)
	matches, err := s.sonic.Path(ctx, startID, endID, count)
	if err != nil {
		return nil, s.sonicFailed(r, err)
	}
	found, err := s.sonicSongs(ctx, r, matches)
	if err != nil {
		return nil, err
	}
	var between []SonicMatch
	for _, m := range found {
		if m.Entry.ID != startID && m.Entry.ID != endID {
			between = append(between, m)
		}
	}
	between = between[:min(len(between), count-2)]
	path := append([]SonicMatch{{Entry: child(start), Similarity: -1}}, between...)
	if endID != startID {
		path = append(path, SonicMatch{Entry: child(end), Similarity: -1})
	}
	return s.sonicResponse(path), nil
}

// sonicSongs are the matches the account may see, in AudioMuse's order,
// each once.
func (s *Server) sonicSongs(ctx context.Context, r *request, matches []audiomuse.Match) ([]SonicMatch, error) {
	ids := make([]string, len(matches))
	for i, m := range matches {
		ids[i] = m.ID
	}
	songs, err := s.store.SongsByIDs(ctx, ids, r.libs)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Child, len(songs))
	for _, song := range songs {
		byID[song.ID] = child(song)
	}
	out := make([]SonicMatch, 0, len(matches))
	for _, m := range matches {
		if c, ok := byID[m.ID]; ok {
			out = append(out, SonicMatch{Entry: c, Similarity: m.Similarity})
			delete(byID, m.ID)
		}
	}
	return out, nil
}

func (s *Server) sonicResponse(matches []SonicMatch) *Response {
	resp := s.envelope()
	// An empty list is sent as one, as Navidrome sends it.
	list := append(make([]SonicMatch, 0, len(matches)), matches...)
	resp.SonicMatches = &list
	return resp
}

// sonicFailed says what went wrong with AudioMuse without logging it as
// the library's own failure: a song not analysed yet is an everyday answer.
func (s *Server) sonicFailed(r *request, err error) error {
	var ae *audiomuse.Error
	if errors.As(err, &ae) {
		s.log.Info("AudioMuse-AI did not answer an app", "method", r.URL.Path, "reason", ae.Msg)
		return fail(ErrGeneric, ae.Error())
	}
	if errors.Is(err, audiomuse.ErrNotConfigured) {
		return sonicMissing(r)
	}
	return err
}
