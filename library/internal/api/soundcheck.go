package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mihaitom/beacon/library/internal/soundcheck"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Whether songs sound like what their tags say (soundcheck.Job).
// Administrators only.

// maxOthers is how many songs one answer lists; their number is in the
// status.
const maxOthers = 1000

// maxChoice is far more than an album's and a song's names take.
const maxChoice = 16 << 10

// SoundCheckStatus is how the check stands. The counts are of songs.
type SoundCheckStatus struct {
	Running    bool   `json:"running"`
	Waiting    bool   `json:"waiting"`
	KeyNeeded  bool   `json:"keyNeeded"`
	Failure    string `json:"failure"`
	Songs      int    `json:"songs"`
	Checked    int    `json:"checked"`
	Other      int    `json:"other"`
	Unknown    int    `json:"unknown"`
	Unreadable int    `json:"unreadable"`
}

// OtherSong is a song that sounds like another one.
type OtherSong struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	AlbumID     string  `json:"albumId"`
	Album       string  `json:"album"`
	Path        string  `json:"path"`
	Duration    float64 `json:"duration"`
	HeardTitle  string  `json:"heardTitle"`
	HeardArtist string  `json:"heardArtist"`
	CoverArt    string  `json:"coverArt"` // its album's
	// What soundChoose was told, absent for nothing.
	Choice json.RawMessage `json:"choice,omitempty"`
	// The other file with its tags, absent for one that sounds like another
	// song.
	Rival *store.SoundRival `json:"rival,omitempty"`
}

// WithSoundCheck gives the API the job.
func (s *Server) WithSoundCheck(j *soundcheck.Job) *Server {
	s.sounds = j
	return s
}

func (s *Server) soundStatus(r *http.Request, _ *caller) (any, error) {
	st, err := s.sounds.Status(r.Context())
	return SoundCheckStatus{Running: st.Running, Waiting: st.Waiting, KeyNeeded: st.KeyNeeded, Failure: st.Failure, Songs: st.Songs,
		Checked: st.Checked, Other: st.Other, Unknown: st.Unknown, Unreadable: st.Unreadable}, err
}

func (s *Server) soundOthers(r *http.Request, _ *caller) (any, error) {
	songs, err := s.store.OtherSongs(r.Context(), maxOthers)
	out := make([]OtherSong, len(songs))
	for i, song := range songs {
		out[i] = OtherSong(song)
	}
	return map[string]any{"songs": out}, err
}

func (s *Server) soundStart(r *http.Request, c *caller) (any, error) {
	var req struct {
		Again bool `json:"again"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	err := s.sounds.Start(r.Context(), req.Again)
	if errors.Is(err, soundcheck.ErrUnavailable) {
		return nil, &Error{Status: http.StatusServiceUnavailable, Key: "acoustid_unreachable"}
	}
	if err != nil {
		return nil, err
	}
	return s.soundStatus(r, c)
}

func (s *Server) soundStop(r *http.Request, c *caller) (any, error) {
	if err := s.sounds.Stop(r.Context()); err != nil {
		return nil, err
	}
	return s.soundStatus(r, c)
}

// soundChoose keeps what is to be done with a song until it is written. What
// it means is the page's business; null takes it back.
func (s *Server) soundChoose(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Song   string          `json:"song"`
		Choice json.RawMessage `json:"choice"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	choice := string(req.Choice)
	if choice == "null" {
		choice = ""
	}
	if len(choice) > maxChoice {
		return nil, badBody("too long a choice")
	}
	return map[string]any{}, s.store.ChooseForSound(r.Context(), req.Song, choice)
}

func (s *Server) soundAccept(r *http.Request, c *caller) (any, error) {
	var req struct {
		Songs    []string `json:"songs"`
		Accepted bool     `json:"accepted"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Songs) > maxOthers {
		return nil, badBody("too many songs")
	}
	if err := s.acceptSound(r.Context(), req.Songs, req.Accepted); err != nil {
		return nil, err
	}
	return s.soundStatus(r, c)
}

func (s *Server) acceptSound(ctx context.Context, songs []string, accepted bool) error {
	err := s.store.AcceptSound(ctx, songs, accepted)
	if err == nil && s.sounds != nil {
		s.sounds.Accepted()
	}
	return err
}
