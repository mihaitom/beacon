package similar

import (
	"context"
	"time"
)

// RunNotes finds, in the background, what tells artists of one name apart.
func (s *Service) RunNotes(ctx context.Context) {
	for {
		wait := s.findNotes(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// againNote is when an artist's note is asked for again: it hardly changes.
const againNote = 90 * 24 * time.Hour

// findNotes asks for one batch and says when to look again.
func (s *Service) findNotes(ctx context.Context) time.Duration {
	const later = 10 * time.Minute
	if s.Fanart == nil || !s.on(ctx) {
		return later
	}
	artists, err := s.Store.ArtistsWithoutNote(ctx, time.Now(), 20)
	if err != nil {
		s.Log.Error("artists without a note not read", "err", err)
		return later
	}
	for _, a := range artists {
		note, err := s.Fanart.ArtistNote(ctx, a.MBID)
		if ctx.Err() != nil {
			return later
		}
		if err != nil {
			// Nothing is kept, so it comes first again after the pause.
			s.Log.Debug("artist note not asked at MusicBrainz", "artist", a.Name, "err", err)
			return idsPause
		}
		if err := s.Store.SaveArtistNote(ctx, a.ID, note, time.Now().Add(againNote)); err != nil {
			s.Log.Error("artist note not kept", "artist", a.Name, "err", err)
			return later
		}
	}
	if len(artists) == 0 {
		return later
	}
	return time.Second
}
