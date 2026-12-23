package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"sync"

	"github.com/mihaitom/beacon/library/internal/naming"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// KeyPattern: a path pattern that cannot be used; the reason is one of
// naming's keys, with what it is about after a space.
const KeyPattern = "pattern"

// A preview lists up to pathsShown files; of more it shows a few folders as
// examples, with up to pathsOfFolder files each, and the full list is asked
// for in pages (pathsPlanned).
const (
	pathsShown    = 50
	pathsExamples = 3
	pathsOfFolder = 16
)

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
	return s.patiently(r, func(ctx context.Context) (any, error) {
		plan, err := s.tagging.PreviewPaths(ctx, req)
		if err != nil {
			return nil, tagRefusal(err)
		}
		shown := pathsShownOf(plan)
		shown["list"] = s.plans.keep(plan)
		return shown, nil
	})
}

func pathMoveOf(m tagging.FileMove) PathMove {
	return PathMove{From: m.From, To: m.To, Song: m.SongID != ""}
}

// PathsReason is how many files stay for one reason.
type PathsReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

func pathsShownOf(plan tagging.PathPlan) map[string]any {
	songs, renamed, folders := 0, 0, map[string]bool{}
	for _, m := range plan.Moves {
		if m.SongID == "" {
			continue
		}
		songs++
		if path.Dir(m.From) == path.Dir(m.To) {
			renamed++
		} else {
			folders[path.Dir(m.To)] = true
		}
	}
	moves := []PathMove{}
	if len(plan.Moves) <= pathsShown {
		for _, m := range plan.Moves {
			moves = append(moves, pathMoveOf(m))
		}
	} else {
		moves = exampleMoves(plan.Moves)
	}
	reasons, stays := []PathsReason{}, []PathStays{}
	for _, st := range plan.Stays {
		i := slices.IndexFunc(reasons, func(r PathsReason) bool { return r.Reason == st.Reason })
		if i < 0 {
			i = len(reasons)
			reasons = append(reasons, PathsReason{Reason: st.Reason})
		}
		reasons[i].Count++
		if len(plan.Stays) <= pathsShown {
			stays = append(stays, PathStays(st))
		}
	}
	slices.SortStableFunc(reasons, func(a, b PathsReason) int { return b.Count - a.Count })
	return map[string]any{"token": plan.Token, "right": plan.Right,
		"songs": songs, "renamed": renamed, "folders": len(folders),
		"moves": moves, "moveCount": len(plan.Moves),
		"stays": stays, "stayCount": len(plan.Stays), "reasons": reasons}
}

// exampleMoves are those of a few folders from all over a plan, for them to
// show different cases: ones shown in full where there are any.
func exampleMoves(all []tagging.FileMove) []PathMove {
	songs := slices.ContainsFunc(all, func(m tagging.FileMove) bool { return m.SongID != "" })
	of := map[string][]PathMove{}
	var folders []string
	for _, m := range all {
		d := path.Dir(m.From)
		// Files left behind by an earlier renaming only when there is nothing else.
		if of[d] == nil && (m.SongID != "" || !songs) {
			folders = append(folders, d)
			of[d] = []PathMove{}
		}
		if of[d] != nil {
			of[d] = append(of[d], pathMoveOf(m))
		}
	}
	whole := slices.DeleteFunc(slices.Clone(folders), func(d string) bool { return len(of[d]) > pathsOfFolder })
	if len(whole) > 0 {
		folders = whole
	}
	moves := []PathMove{}
	n := min(len(folders), pathsExamples)
	for i := range n {
		moves = append(moves, page(of[folders[i*len(folders)/n]], 0, pathsOfFolder)...)
	}
	return moves
}

// plans keeps the last few plans shown, by a name for their lists. Not by
// their token, which says only what moves: plans that move nothing share it.
type plans struct {
	mu   sync.Mutex
	last []plannedList
}

type plannedList struct {
	name string
	tagging.PathPlan
}

const plansKept = 3

func (p *plans) keep(plan tagging.PathPlan) string {
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\n", plan.Token)
	for _, st := range plan.Stays {
		fmt.Fprintf(sum, "%s\x00%s\x00%s\n", st.Path, st.Reason, st.Detail)
	}
	name := hex.EncodeToString(sum.Sum(nil))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = slices.DeleteFunc(p.last, func(o plannedList) bool { return o.name == name })
	p.last = append(p.last, plannedList{name, plan})
	if len(p.last) > plansKept {
		p.last = slices.Delete(p.last, 0, len(p.last)-plansKept)
	}
	return name
}

func (p *plans) get(name string) (tagging.PathPlan, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.IndexFunc(p.last, func(o plannedList) bool { return o.name == name })
	if i < 0 {
		return tagging.PathPlan{}, false
	}
	return p.last[i].PathPlan, true
}

// pathsPlanned is GET /tagging/paths/plans/{list}: a page of a plan shown
// before, its moves or with ?reason= the files that stay for it. One no
// longer kept is refused as changed: it has to be made again.
func (s *Server) pathsPlanned(r *http.Request, _ *caller) (any, error) {
	plan, kept := s.plans.get(r.PathValue("list"))
	if !kept {
		return nil, tagRefusal(tagwrite.ErrChanged)
	}
	offset, limit := pageOf(r)
	reason := r.URL.Query().Get("reason")
	if reason == "" {
		moves := []PathMove{}
		for _, m := range page(plan.Moves, offset, limit) {
			moves = append(moves, pathMoveOf(m))
		}
		return map[string]any{"moves": moves}, nil
	}
	of := slices.DeleteFunc(slices.Clone(plan.Stays), func(st tagging.Stays) bool { return st.Reason != reason })
	stays := []PathStays{}
	for _, st := range page(of, offset, limit) {
		stays = append(stays, PathStays(st))
	}
	return map[string]any{"stays": stays}, nil
}

func page[T any](all []T, offset, limit int) []T {
	offset = min(offset, len(all))
	return all[offset:min(offset+limit, len(all))]
}

func (s *Server) pathsRename(r *http.Request, _ *caller) (any, error) {
	req, err := pathsRequest(r)
	if err != nil {
		return nil, err
	}
	return s.patiently(r, func(asked context.Context) (any, error) {
		// The moving goes on after the answer, the planning does not.
		id, err := s.tagging.MovePaths(s.ctx, asked, s.tagGuard, req)
		if err != nil {
			return nil, tagRefusal(err)
		}
		return TagStarted{ID: id, State: store.TagRunning}, nil
	})
}
