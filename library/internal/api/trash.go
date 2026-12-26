package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/trash"
)

// The keys of a refused deletion or restore.
const (
	KeyNothing   = "nothing"
	KeyReadOnly  = "read_only"
	KeyOccupied  = "occupied"
	KeyTrashGone = "trash_gone"
	deletedPage  = 200
)

// WithTrash gives the API deleting songs.
func (s *Server) WithTrash(j *trash.Job) *Server {
	s.trash = j
	return s
}

// DeleteRequest is the body of POST /songs/delete and its preview: songs,
// and albums with all their songs.
type DeleteRequest struct {
	Songs  []string `json:"songs"`
	Albums []string `json:"albums"`
	// State is the preview's that was agreed to.
	State string `json:"state"`
}

// DeletePreview says what a deletion would take before it is asked for.
type DeletePreview struct {
	Songs int  `json:"songs"`
	Held  Held `json:"held"`
	// Libraries of the songs that are mounted read-only: nothing of them
	// can be deleted.
	ReadOnly []string `json:"readOnly"`
	// How long the files stay in the trash.
	KeptDays int `json:"keptDays"`
	// State stands for the songs, for DeleteRequest.
	State string `json:"state"`
}

func deleteRequest(r *http.Request) (DeleteRequest, error) {
	var req DeleteRequest
	if err := decode(r, &req); err != nil {
		return req, err
	}
	if len(req.Songs) == 0 && len(req.Albums) == 0 {
		return req, badBody("no songs or albums")
	}
	return req, nil
}

func (s *Server) deletePreview(r *http.Request, _ *caller) (any, error) {
	req, err := deleteRequest(r)
	if err != nil {
		return nil, err
	}
	songs, err := s.store.DeleteCandidates(r.Context(), req.Songs, req.Albums)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(songs))
	readOnly := map[string]bool{}
	out := DeletePreview{Songs: len(songs), ReadOnly: []string{}, KeptDays: int(trash.Kept / (24 * time.Hour))}
	for i, t := range songs {
		ids[i] = t.ID
		if _, seen := readOnly[t.LibraryName]; seen {
			continue
		}
		ro, err := tagwrite.ReadOnly(t.LibraryPath)
		readOnly[t.LibraryName] = err != nil || ro
		if readOnly[t.LibraryName] {
			out.ReadOnly = append(out.ReadOnly, t.LibraryName)
		}
	}
	held, err := s.store.HeldBy(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	out.Held, out.State = heldOf(held), stateOf(ids)
	return out, nil
}

// Deletion answers POST /songs/delete.
type Deletion struct {
	Songs int `json:"songs"`
	Files int `json:"files"`
}

// deleteSongs moves songs into their library's trash: never beside a scan,
// an album being measured, a duplicate search or a decision, and refused as
// a whole when a library is read-only or a file cannot be moved.
//
// An album's songs are the ones it has when it is asked for: one that comes
// into it while this waits was in nobody's question. Where they lie is read
// when it begins.
func (s *Server) deleteSongs(r *http.Request, _ *caller) (any, error) {
	req, err := deleteRequest(r)
	if err != nil {
		return nil, err
	}
	var ids []string
	settle := func() error {
		songs, err := s.store.DeleteCandidates(s.ctx, req.Songs, req.Albums)
		if err != nil {
			return err
		}
		for _, t := range songs {
			ids = append(ids, t.ID)
		}
		return stillAgreed(req.State, ids)
	}
	return s.settledInTurn(r, s.tagGuard, trashRefusal, settle, func(_ context.Context, guard tagging.Guard) (any, error) {
		var done trash.Deleted
		err := guard(func() error {
			songs, err := s.store.DeleteCandidates(s.ctx, ids, nil)
			if err != nil {
				return err
			}
			done, err = s.trash.Delete(s.ctx, songs)
			return err
		})
		if err != nil {
			return nil, err
		}
		// The albums the songs leave are regrouped by a scan, once the
		// deleting stops.
		s.scanSoon()
		return Deletion{Songs: done.Songs, Files: done.Files}, nil
	})
}

func trashRefusal(err error) error {
	switch {
	case err == nil:
		return nil
	case isBusy(err):
		return &Error{Status: http.StatusConflict, Key: KeyBusy}
	case errors.Is(err, store.ErrNotFound):
		return &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	case errors.Is(err, trash.ErrNothing), errors.Is(err, store.ErrNotDeletable):
		return &Error{Status: http.StatusNotFound, Key: KeyNothing}
	case errors.Is(err, trash.ErrReadOnly):
		return &Error{Status: http.StatusConflict, Key: KeyReadOnly, Detail: err.Error()}
	case errors.Is(err, trash.ErrOccupied):
		return &Error{Status: http.StatusConflict, Key: KeyOccupied, Detail: err.Error()}
	case errors.Is(err, trash.ErrTrashGone):
		return &Error{Status: http.StatusConflict, Key: KeyTrashGone, Detail: err.Error()}
	case errors.Is(err, trash.ErrMove):
		return &Error{Status: http.StatusConflict, Key: KeyMoveFailed, Detail: err.Error()}
	}
	return err
}

func (s *Server) scanSoon() {
	if s.setup.ScanSoon != nil {
		s.setup.ScanSoon()
	} else if s.setup.StartScan != nil {
		s.setup.StartScan()
	}
}

// DeletedSong is one song in GET /deleted.
type DeletedSong struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Album     string `json:"album"`
	LibraryID int64  `json:"libraryId"`
	Library   string `json:"library"`
	Size      int64  `json:"size"`
	// Unix seconds: when it was deleted, and when its file goes for good.
	DeletedAt int64 `json:"deletedAt"`
	GoesAt    int64 `json:"goesAt"`
	// Plays of it are still to be sent on: once its file is gone, the
	// song itself waits for them.
	Waiting bool `json:"waiting"`
	// Its file went for good: it cannot be put back, only waits.
	FileGone bool `json:"fileGone"`
	// One of several copies, whose favourites and plays stay with the one kept.
	Duplicate bool `json:"duplicate"`
	Held
}

// DeletedList is GET /deleted, duplicates put aside included, the latest first.
type DeletedList struct {
	Total int           `json:"total"`
	Songs []DeletedSong `json:"songs"`
}

func (s *Server) deletedList(r *http.Request, _ *caller) (any, error) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 || limit > deletedPage {
		limit = deletedPage
	}
	page, err := s.store.DeletedSongs(r.Context(), max(offset, 0), limit)
	if err != nil {
		return nil, err
	}
	out := DeletedList{Total: page.Total, Songs: make([]DeletedSong, len(page.Songs))}
	kept := int64(trash.Kept / time.Second)
	for i, d := range page.Songs {
		out.Songs[i] = DeletedSong{ID: d.ID, Path: d.Path, Title: d.Title, Artist: d.Artist, Album: d.Album,
			LibraryID: d.LibraryID, Library: d.Library, Size: d.Size, DeletedAt: d.DeletedAt,
			GoesAt: d.DeletedAt + kept, Waiting: d.Waiting, FileGone: d.FileGone, Duplicate: d.Duplicate, Held: heldOf(d.Held)}
	}
	return out, nil
}

// deletedRestore puts a song of the trash back, the next scan finding it.
func (s *Server) deletedRestore(r *http.Request, _ *caller) (any, error) {
	id := r.PathValue("id")
	return s.inTurn(r, s.tagGuard, trashRefusal, func(_ context.Context, guard tagging.Guard) (any, error) {
		if err := guard(func() error { return s.trash.Restore(s.ctx, id) }); err != nil {
			return nil, err
		}
		if s.setup.StartScan != nil {
			s.setup.StartScan()
		}
		return map[string]bool{"restored": true}, nil
	})
}

// TrashEmptied answers POST /deleted/empty.
type TrashEmptied struct {
	Files   int `json:"files"`
	Songs   int `json:"songs"`
	Waiting int `json:"waiting"`
	// Files kept for later: their library's folder is out of reach.
	OutOfReach int `json:"outOfReach"`
}

// deletedEmpty deletes every file in the trash now, duplicates included,
// rather than 30 days after each was put there. It does not wait for
// measuring, unlike deleting and restoring: it touches only the trash
// folders, whose files no song measured is in.
func (s *Server) deletedEmpty(r *http.Request, _ *caller) (any, error) {
	// What a change puts there while this waits was not in the question.
	until := time.Now()
	return s.inTurn(r, s.decide, trashRefusal, func(_ context.Context, guard tagging.Guard) (any, error) {
		var done trash.Emptied
		err := guard(func() (err error) {
			done, err = s.trash.Empty(s.ctx, until)
			return err
		})
		if err != nil {
			return nil, err
		}
		return TrashEmptied{Files: done.Files, Songs: done.Songs, Waiting: done.Waiting, OutOfReach: done.OutOfReach}, nil
	})
}
