package api

import (
	"errors"
	"net/http"

	"github.com/mihaitom/beacon/library/internal/naming"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
)

// KeyPattern: a path pattern that cannot be used; the reason is one of
// naming's keys, with what it is about after a space.
const KeyPattern = "pattern"

// pathsShown is how many files a preview lists; the rest are counted.
const pathsShown = 500

func patternOf(l store.Library) string {
	if l.Pattern == "" {
		return naming.Default
	}
	return l.Pattern
}

func patternError(err error) error {
	var wrong *naming.Error
	if !errors.As(err, &wrong) {
		return err
	}
	detail := wrong.Key
	if wrong.Detail != "" {
		detail += " " + wrong.Detail
	}
	return &Error{Status: http.StatusBadRequest, Key: KeyPattern, Detail: detail}
}

// sampleSong stands in for a library that has none yet.
var sampleSong = store.NamedSong{Path: "a.flac", Title: "Title", Artist: "Artist", AlbumArtist: "Album Artist",
	Album: "Album", Year: 2001, OriginalYear: 2001, Disc: 1, Track: 1, Genre: "Pop", ReleaseType: "album", Suffix: "flac"}

// pathsExample answers what a pattern makes of a few of a library's songs,
// while it is being typed.
func (s *Server) pathsExample(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Library int64  `json:"library"`
		Pattern string `json:"pattern"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	pattern, err := naming.Parse(req.Pattern)
	if err != nil {
		return nil, patternError(err)
	}
	songs, err := s.store.SongsForExample(r.Context(), req.Library)
	if err != nil {
		return nil, err
	}
	if len(songs) == 0 {
		songs = []store.NamedSong{sampleSong}
	}
	out := make([]string, len(songs))
	for i, song := range songs {
		out[i] = pattern.PathAnyway(tagging.ValuesOf(song)) + "." + song.Suffix
	}
	return map[string]any{"examples": out}, nil
}

// PathsRequest is the body of POST /tagging/paths/preview and /rename: all
// of a library, or albums.
type PathsRequest struct {
	Library int64    `json:"library"`
	Albums  []string `json:"albums"`
	Name    string   `json:"name"`
	Token   string   `json:"token"`
}

func pathsRequest(r *http.Request) (tagging.Naming, error) {
	var req PathsRequest
	if err := decode(r, &req); err != nil {
		return tagging.Naming{}, err
	}
	// Both empty would be every library.
	if (req.Library == 0) == (len(req.Albums) == 0) {
		return tagging.Naming{}, badBody("either a library or albums")
	}
	return tagging.Naming{LibraryID: req.Library, Albums: req.Albums, Name: req.Name, Token: req.Token}, nil
}

// PathMove is a file that gets another path, below its library.
type PathMove struct {
	From string `json:"from"`
	To   string `json:"to"`
	// A song's file, not one beside it.
	Song bool `json:"song"`
}

// PathStays is a file that stays though the pattern has another place for
// it, and why (tagging.Stays).
type PathStays struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

func (s *Server) pathsPreview(r *http.Request, _ *caller) (any, error) {
	req, err := pathsRequest(r)
	if err != nil {
		return nil, err
	}
	plan, err := s.tagging.PreviewPaths(r.Context(), req)
	if err != nil {
		return nil, tagRefusal(err)
	}
	moves, stays, songs := []PathMove{}, []PathStays{}, 0
	for _, m := range plan.Moves {
		if m.SongID != "" {
			songs++
		}
		if len(moves) < pathsShown {
			moves = append(moves, PathMove{From: m.From, To: m.To, Song: m.SongID != ""})
		}
	}
	for _, st := range plan.Stays[:min(len(plan.Stays), pathsShown)] {
		stays = append(stays, PathStays(st))
	}
	return map[string]any{"token": plan.Token, "right": plan.Right, "songs": songs,
		"moves": moves, "moveCount": len(plan.Moves), "stays": stays, "stayCount": len(plan.Stays)}, nil
}

func (s *Server) pathsRename(r *http.Request, _ *caller) (any, error) {
	req, err := pathsRequest(r)
	if err != nil {
		return nil, err
	}
	id, err := s.tagging.MovePaths(s.ctx, s.tagGuard, req)
	if err != nil {
		return nil, tagRefusal(err)
	}
	return TagStarted{ID: id, State: store.TagRunning}, nil
}
