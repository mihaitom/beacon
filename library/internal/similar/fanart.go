package similar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// FanartPath is connect's route for an artist's picture at Fanart.tv.
const FanartPath = "/library-artist-picture"

// Fanart asks Fanart.tv through connect, which has the keys and finds the
// MusicBrainz id of an artist whose files name none.
type Fanart struct {
	URL, Token string
	Client     *http.Client
}

// NewFanart asks the connect at connectURL.
func NewFanart(connectURL, token string) *Fanart {
	return &Fanart{URL: strings.TrimRight(connectURL, "/") + FanartPath, Token: token,
		// MusicBrainz lets connect ask once a second, everybody together.
		Client: &http.Client{Timeout: time.Minute}}
}

// Picture is the address of the artist's picture, "" for none. An error
// is Fanart.tv or MusicBrainz not answering, which says nothing about it.
func (f *Fanart) Picture(ctx context.Context, name, mbid string) (string, error) {
	q := url.Values{"name": {name}, "mbid": {mbid}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-Library-Token", f.Token)
	resp, err := f.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("connect answered %d", resp.StatusCode)
	}
	var found struct {
		URL string `json:"url"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&found)
	return found.URL, err
}

// RunPictures finds, in the background, pictures at Fanart.tv for the
// artists Deezer has none of. Nothing waits for it: until then an artist
// has an album's cover.
func (s *Service) RunPictures(ctx context.Context) {
	for {
		wait := s.findPictures(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// findPictures asks for one batch and says when to look again.
func (s *Service) findPictures(ctx context.Context) time.Duration {
	const later = 10 * time.Minute
	if s.Fanart == nil || !s.on(ctx) {
		return later
	}
	artists, err := s.Store.ArtistsWithoutPicture(ctx, time.Now(), 20)
	if err != nil {
		s.Log.Error("artists without a picture not read", "err", err)
		return later
	}
	answered := 0
	for _, a := range artists {
		picture, err := s.Fanart.Picture(ctx, a.Name, a.MBID)
		if ctx.Err() != nil {
			return later
		}
		if err != nil {
			s.Log.Debug("artist picture not asked at Fanart.tv", "artist", a.Name, "err", err)
			continue
		}
		if err := s.Store.SaveFanart(ctx, a.ID, picture, time.Now()); err != nil {
			s.Log.Error("artist picture not kept", "artist", a.Name, "err", err)
			return later
		}
		answered++
	}
	if answered == 0 {
		return later
	}
	return time.Second
}
