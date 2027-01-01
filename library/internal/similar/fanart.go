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

	"github.com/mihaitom/beacon/library/internal/store"
)

// connect's routes: an artist's picture at Fanart.tv, the MusicBrainz id of an
// artist called just that, and MusicBrainz' words on which artist one is.
const (
	FanartPath     = "/library-artist-picture"
	ArtistIDPath   = "/library-artist-id"
	ArtistNotePath = "/library-artist-note"
)

// Fanart asks Fanart.tv through connect, which has the keys and finds the
// MusicBrainz id of an artist whose files name none.
type Fanart struct {
	URL, Token string
	Client     *http.Client
}

// NewFanart asks the connect at connectURL.
func NewFanart(connectURL, token string) *Fanart {
	return &Fanart{URL: strings.TrimRight(connectURL, "/"), Token: token,
		// MusicBrainz lets connect ask once a second, everybody together.
		Client: &http.Client{Timeout: time.Minute}}
}

// Picture is what connect found: the address of the artist's picture, "" for
// none, with its credit if it needs one.
type Picture struct {
	URL    string               `json:"url"`
	Credit *store.PictureCredit `json:"credit"`
	// Unknown says MusicBrainz has nobody called that.
	Unknown bool `json:"unknown"`
}

// Picture is Fanart.tv's, or Wikimedia Commons' where that has none. An error
// is one of them or MusicBrainz not answering, which says nothing about it.
func (f *Fanart) Picture(ctx context.Context, name, mbid string) (Picture, error) {
	var found Picture
	err := f.get(ctx, FanartPath, url.Values{"name": {name}, "mbid": {mbid}}, &found)
	return found, err
}

// ArtistID is the MusicBrainz id of the artist called name, ErrNotFound for
// one MusicBrainz does not know. Any other error means it was not asked.
func (f *Fanart) ArtistID(ctx context.Context, name string) (string, error) {
	var found struct {
		MBID string `json:"mbid"`
	}
	if err := f.get(ctx, ArtistIDPath, url.Values{"name": {name}}, &found); err != nil {
		return "", err
	}
	if found.MBID == "" {
		return "", ErrNotFound
	}
	return found.MBID, nil
}

// ArtistNote is what MusicBrainz adds to a name several artists have, "" for
// nothing. An error means it was not asked.
func (f *Fanart) ArtistNote(ctx context.Context, mbid string) (string, error) {
	var found struct {
		Note string `json:"note"`
	}
	err := f.get(ctx, ArtistNotePath, url.Values{"mbid": {mbid}}, &found)
	return found.Note, err
}

func (f *Fanart) get(ctx context.Context, path string, q url.Values, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Library-Token", f.Token)
	resp, err := f.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= http.StatusInternalServerError:
		return fmt.Errorf("%w: connect answered %d", ErrAway, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("connect answered %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(into)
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

// When an artist is asked about again: after a picture, without one, when
// MusicBrainz knows nobody of that name (mostly several artists in one), and
// when nobody answered.
const (
	againWithPicture = 30 * 24 * time.Hour
	againWithout     = 7 * 24 * time.Hour
	againUnknown     = 90 * 24 * time.Hour
	againUnanswered  = time.Hour
)

// idsPause is how long MusicBrainz is left alone once it was too busy to
// answer. Artists whose files name their id go on meanwhile.
const idsPause = 3 * time.Minute

// findPictures asks for one batch and says when to look again.
func (s *Service) findPictures(ctx context.Context) time.Duration {
	const later = 10 * time.Minute
	if s.Fanart == nil || !s.on(ctx) {
		return later
	}
	artists, err := s.Store.ArtistsWithoutPicture(ctx, time.Now(), time.Now().Before(s.idsPaused), 20)
	if err != nil {
		s.Log.Error("artists without a picture not read", "err", err)
		return later
	}
	if len(artists) == 0 {
		if left := time.Until(s.idsPaused); left > 0 {
			return left
		}
		return later
	}
	answered, paused := 0, false
	for _, a := range artists {
		if paused && a.MBID == "" {
			continue
		}
		picture, err := s.Fanart.Picture(ctx, a.Name, a.MBID)
		if ctx.Err() != nil {
			return later
		}
		if err != nil {
			s.Log.Debug("artist picture not asked at Fanart.tv", "artist", a.Name, "err", err)
			if err := s.Store.PostponeFanart(ctx, a.ID, time.Now().Add(againUnanswered)); err != nil {
				s.Log.Error("artist picture not postponed", "artist", a.Name, "err", err)
				return later
			}
			if a.MBID == "" {
				paused = true
				s.idsPaused = time.Now().Add(idsPause)
				s.Log.Info("MusicBrainz is busy: artist pictures that need it pause", "for", idsPause)
			}
			continue
		}
		again := againWithout
		switch {
		case picture.URL != "":
			again = againWithPicture
		case picture.Unknown:
			again = againUnknown
		}
		now := time.Now()
		if err := s.Store.SaveFanart(ctx, a.ID, picture.URL, picture.Credit, now, now.Add(again)); err != nil {
			s.Log.Error("artist picture not kept", "artist", a.Name, "err", err)
			return later
		}
		answered++
	}
	if answered == 0 && !paused {
		return later
	}
	return time.Second
}
