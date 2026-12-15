package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/takein"
)

// Songs taken in from a linked server as files. connect reads what was
// asked for there (an artist, an album, songs) and sends the songs; the
// library checks them against what it has and works through them in the
// background (takein.Job). Administrators only.

// WithTakeIn gives the API the job; without one, the routes answer that
// taking in is not available.
func (s *Server) WithTakeIn(j *takein.Job) *Server {
	s.takeIn = j
	return s
}

// The keys of a take-in refused.
const (
	KeyUnavailable = "unavailable"
	KeyNoSpace     = "no_space"
)

// maxTakeIn bounds one request: an artist's every song, some hundred bytes
// each.
const maxTakeIn = 8 << 20

// TakeInRequest is POST /take-in and its check.
type TakeInRequest struct {
	Library    int64              `json:"library"`
	Server     string             `json:"server"`
	ServerName string             `json:"serverName"`
	Songs      []store.TakeInSong `json:"songs"`
}

// TakeInCheck says what taking these songs in would do.
type TakeInCheck struct {
	Songs int `json:"songs"`
	// There are the songs the library has already, which are not fetched.
	There int `json:"there"`
	// Bytes is what the others announce; Free the space left there.
	Bytes    int64  `json:"bytes"`
	Free     uint64 `json:"free"`
	Fits     bool   `json:"fits"`
	Writable bool   `json:"writable"`
}

// TakeInStatus is GET /take-in.
type TakeInStatus struct {
	Available bool               `json:"available"`
	Counts    map[string]int     `json:"counts"`
	Current   *store.TakeInItem  `json:"current"`
	Failed    []store.TakeInItem `json:"failed"`
	Recent    []store.TakeInItem `json:"recent"`
}

// listed is how many failed and recent songs the status lists.
const listed = 50

func (s *Server) takeInStatus(r *http.Request, _ *caller) (any, error) {
	out := TakeInStatus{Available: s.takeIn.Available(), Counts: map[string]int{},
		Failed: []store.TakeInItem{}, Recent: []store.TakeInItem{}}
	counts, err := s.store.TakeInCounts(r.Context())
	if err != nil {
		return nil, err
	}
	out.Counts = counts
	if s.takeIn != nil {
		out.Current = s.takeIn.Current()
	}
	if out.Failed, err = s.store.TakeInInState(r.Context(), listed, store.TakeInFailed); err != nil {
		return nil, err
	}
	if out.Recent, err = s.store.TakeInInState(r.Context(), listed, store.TakeInDone, store.TakeInThere); err != nil {
		return nil, err
	}
	if out.Failed == nil {
		out.Failed = []store.TakeInItem{}
	}
	if out.Recent == nil {
		out.Recent = []store.TakeInItem{}
	}
	return out, nil
}

func (s *Server) takeInCheck(r *http.Request, c *caller) (any, error) {
	req, lib, err := s.takeInRequest(r)
	if err != nil {
		return nil, err
	}
	check, _, err := s.checkTakeIn(r, req, lib)
	return check, err
}

func (s *Server) takeInStart(r *http.Request, c *caller) (any, error) {
	req, lib, err := s.takeInRequest(r)
	if err != nil {
		return nil, err
	}
	check, there, err := s.checkTakeIn(r, req, lib)
	if err != nil {
		return nil, err
	}
	if !check.Writable {
		return nil, &Error{Status: http.StatusConflict, Key: KeyReadOnly}
	}
	if !check.Fits {
		return nil, &Error{Status: http.StatusConflict, Key: KeyNoSpace}
	}
	if _, err := s.store.QueueTakeIn(r.Context(), lib.ID, c.user.ID, req.Server, req.ServerName,
		req.Songs, there, time.Now()); err != nil {
		return nil, err
	}
	s.takeIn.Wake()
	return check, nil
}

func (s *Server) takeInStop(r *http.Request, c *caller) (any, error) {
	if s.takeIn != nil {
		if _, err := s.takeIn.Stop(r.Context()); err != nil {
			return nil, err
		}
	}
	return s.takeInStatus(r, c)
}

func (s *Server) takeInClear(r *http.Request, c *caller) (any, error) {
	if err := s.store.ClearTakeIn(r.Context()); err != nil {
		return nil, err
	}
	return s.takeInStatus(r, c)
}

func (s *Server) takeInRequest(r *http.Request) (TakeInRequest, store.Library, error) {
	var req TakeInRequest
	if !s.takeIn.Available() {
		return req, store.Library{}, &Error{Status: http.StatusServiceUnavailable, Key: KeyUnavailable}
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxTakeIn))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, store.Library{}, badBody(err.Error())
	}
	if strings.TrimSpace(req.Server) == "" || len(req.Songs) == 0 {
		return req, store.Library{}, badBody("a server and songs are needed")
	}
	for _, song := range req.Songs {
		if song.Ref == "" {
			return req, store.Library{}, badBody("a song without its id there")
		}
	}
	libs, err := s.store.Libraries(r.Context())
	if err != nil {
		return req, store.Library{}, err
	}
	for _, l := range libs {
		if l.ID == req.Library {
			return req, l, nil
		}
	}
	return req, store.Library{}, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
}

// checkTakeIn matches the songs against the library and adds up what the
// others take. there is the path of each song found, "" for the others.
func (s *Server) checkTakeIn(r *http.Request, req TakeInRequest, lib store.Library) (TakeInCheck, []string, error) {
	songs := make([]store.MoveInSong, len(req.Songs))
	for i, song := range req.Songs {
		songs[i] = song.MoveInSong
	}
	there, err := s.store.TakeInMatch(r.Context(), lib.ID, songs)
	if err != nil {
		return TakeInCheck{}, nil, err
	}
	out := TakeInCheck{Songs: len(req.Songs)}
	for i, p := range there {
		if p != "" {
			out.There++
		} else {
			out.Bytes += max(req.Songs[i].Size, 0)
		}
	}
	// What is still waiting for the same disk counts too.
	waiting, err := s.store.TakeInWaitingBytes(r.Context(), lib.ID)
	if err != nil {
		return TakeInCheck{}, nil, err
	}
	ro, err := tagwrite.ReadOnly(lib.Path)
	out.Writable = err == nil && !ro
	free, err := s.takeIn.Free(lib.Path)
	if err != nil {
		// Not known: not held against it. Each song is checked again
		// before it is fetched.
		s.log.Warn("free space not known", "library", lib.Name, "err", err)
		out.Fits = out.Writable
		return out, there, nil
	}
	out.Free = free
	out.Fits = takein.Fits(free, out.Bytes+waiting)
	return out, there, nil
}
