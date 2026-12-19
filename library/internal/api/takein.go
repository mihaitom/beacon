package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/takein"
)

// Songs downloaded from a linked server as files. connect reads what was
// asked for there (an artist, an album, a song) and sends its songs; the
// library leaves out what it has and fetches the rest in the background
// (takein.Job). Administrators only.

// WithTakeIn gives the API the job; without one, the routes answer that
// downloading is not available.
func (s *Server) WithTakeIn(j *takein.Job) *Server {
	s.takeIn = j
	return s
}

// The keys of a download refused.
const (
	KeyUnavailable = "unavailable"
	KeyNoSpace     = "no_space"
	// The library's folder is empty or gone: its share not mounted.
	KeyUnreachable = "unreachable"
)

// maxTakeIn bounds one request: an artist's every song, some hundred bytes
// each.
const maxTakeIn = 8 << 20

// TakeInRequest is POST /take-in.
type TakeInRequest struct {
	Library    int64              `json:"library"`
	Server     string             `json:"server"`
	ServerName string             `json:"serverName"`
	Songs      []store.TakeInSong `json:"songs"`
}

func (s *Server) takeInStart(r *http.Request, c *caller) (any, error) {
	if !s.takeIn.Available() {
		return nil, &Error{Status: http.StatusServiceUnavailable, Key: KeyUnavailable}
	}
	var req TakeInRequest
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxTakeIn))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, badBody(err.Error())
	}
	if strings.TrimSpace(req.Server) == "" || len(req.Songs) == 0 {
		return nil, badBody("a server and songs are needed")
	}
	for i, song := range req.Songs {
		if song.Ref == "" {
			return nil, badBody("a song without its id there")
		}
		// As the server announces it; no file is larger.
		req.Songs[i].Size = min(max(song.Size, 0), takein.MaxFile)
	}
	libs, err := s.store.Libraries(r.Context())
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == req.Library })
	if i < 0 {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	asked, err := s.takeIn.Queue(r.Context(), takein.Request{Library: libs[i], Username: c.user.Username,
		Server: req.Server, ServerName: req.ServerName, Songs: req.Songs})
	switch {
	case errors.Is(err, takein.ErrReadOnly):
		return nil, &Error{Status: http.StatusConflict, Key: KeyReadOnly}
	case errors.Is(err, takein.ErrNoSpace):
		return nil, &Error{Status: http.StatusConflict, Key: KeyNoSpace}
	case errors.Is(err, takein.ErrOutOfReach):
		return nil, &Error{Status: http.StatusConflict, Key: KeyUnreachable}
	case err != nil:
		return nil, err
	}
	return asked, nil
}

// takeInDownload is how far a download got.
func (s *Server) takeInDownload(r *http.Request, _ *caller) (any, error) {
	if s.takeIn != nil {
		if d, ok := s.takeIn.Download(r.PathValue("id")); ok {
			return d, nil
		}
	}
	return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
}
