package artwork

import (
	"context"
	"log/slog"
	"os"
	"time"
)

const (
	keepEvery = 10 * time.Minute
	// keepSpace is between two downloads, to go easy on the other side.
	keepSpace = 250 * time.Millisecond
	// keepRetry is how long a picture that could not be had is left alone.
	keepRetry = 24 * time.Hour
	// keepGivesUp ends a round after this many failures in a row: the other
	// side is away, and not these pictures.
	keepGivesUp = 5
)

// KeepPictures downloads, in the background, the artist pictures known only
// by their address at Deezer. Otherwise one is fetched when somebody first
// looks at the artist, which may be after Deezer stopped giving them out:
// its public API is announced to end in January 2027. The cover cache never
// deletes, so a picture kept once stays.
func (s *Service) KeepPictures(ctx context.Context, log *slog.Logger) {
	failed := map[string]time.Time{}
	for {
		s.keepRound(ctx, log, failed, keepSpace)
		select {
		case <-ctx.Done():
			return
		case <-time.After(keepEvery):
		}
	}
}

// keepRound downloads what is missing now, and says how many it was.
func (s *Service) keepRound(ctx context.Context, log *slog.Logger, failed map[string]time.Time, space time.Duration) int {
	if s.Fetch == nil || !s.store.ExternalInfoOn(ctx) {
		return 0
	}
	urls, err := s.store.DeezerPictures(ctx)
	if err != nil {
		log.Error("artist pictures to keep not read", "err", err)
		return 0
	}
	kept, inARow := 0, 0
	for _, url := range urls {
		if at, ok := failed[url]; ok && time.Since(at) < keepRetry {
			continue
		}
		if _, err := os.Stat(s.cachePath(pictureKey(url, 0))); err == nil {
			continue
		}
		one, cancel := context.WithTimeout(ctx, loadFor)
		_, err := s.fetchPicture(one, url)
		cancel()
		if ctx.Err() != nil {
			return kept
		}
		if err != nil {
			log.Debug("artist picture not kept", "url", url, "err", err)
			if inARow++; inARow >= keepGivesUp {
				break
			}
			failed[url] = time.Now()
		} else {
			delete(failed, url)
			kept, inARow = kept+1, 0
		}
		select {
		case <-ctx.Done():
			return kept
		case <-time.After(space):
		}
	}
	if kept > 0 {
		log.Info("artist pictures kept", "pictures", kept)
	}
	return kept
}
