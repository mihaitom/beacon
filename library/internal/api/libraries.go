package api

import (
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mihaitom/beacon/library/internal/naming"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
)

// The keys of a refused library change.
const (
	KeyOverlap = "overlap"
	KeyBusy    = "busy"
	// KeyUnknownLibrary: an account was to see a library there is not,
	// usually one deleted while the form was open.
	KeyUnknownLibrary = "unknown_library"
	// KeyUnknownUser: the other way round, an account deleted meanwhile.
	KeyUnknownUser = "unknown_user"
)

// LibraryEntry is one library in GET /library/v1/libraries.
type LibraryEntry struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Below the music root, with slashes; "" for all of it.
	Folder string `json:"folder"`
	Songs  int    `json:"songs"`
	// False until a scan has read it once: till then Songs says nothing.
	Read bool `json:"read"`
	// Its folder was missing or unreadable at the last scan.
	Unavailable bool     `json:"unavailable"`
	Users       []string `json:"users"`
	// How its files are named (internal/naming), the default written out.
	Pattern string `json:"pattern"`
}

func (s *Server) folderOf(path string) string {
	rel, err := filepath.Rel(filepath.Clean(s.setup.MusicRoot), path)
	if err != nil || rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

func (s *Server) entryOf(l store.LibraryInfo) LibraryEntry {
	return LibraryEntry{ID: l.ID, Name: l.Name, Folder: s.folderOf(l.Path), Songs: l.Songs,
		Read: l.LastScanAt > 0, Unavailable: s.setup.Unavailable != nil && s.setup.Unavailable(l.ID),
		Users: l.Users, Pattern: patternOf(l.Library)}
}

func (s *Server) libraries(r *http.Request, _ *caller) (any, error) {
	infos, err := s.store.LibraryInfos(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]LibraryEntry, len(infos))
	for i, l := range infos {
		out[i] = s.entryOf(l)
	}
	return out, nil
}

// LibraryFolder is a folder a library can be made of, in GET
// /library/v1/libraries/folders. Free is false where it overlaps one.
type LibraryFolder struct {
	Folder string `json:"folder"`
	Free   bool   `json:"free"`
}

func (s *Server) libraryFolders(r *http.Request, _ *caller) (any, error) {
	names, err := s.musicFolders()
	if err != nil {
		return nil, err
	}
	libs, err := s.store.Libraries(r.Context())
	if err != nil {
		return nil, err
	}
	root := filepath.Clean(s.setup.MusicRoot)
	free := func(path string) bool {
		for _, l := range libs {
			if store.Within(path, l.Path) || store.Within(l.Path, path) {
				return false
			}
		}
		return true
	}
	out := []LibraryFolder{{Folder: "", Free: free(root)}}
	for _, n := range names {
		out = append(out, LibraryFolder{Folder: n, Free: free(filepath.Join(root, n))})
	}
	return out, nil
}

// NewLibrary is POST /library/v1/libraries.
type NewLibrary struct {
	Name   string   `json:"name"`
	Folder string   `json:"folder"`
	Users  []string `json:"users"`
}

func (s *Server) createLibrary(r *http.Request, _ *caller) (any, error) {
	var req NewLibrary
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	path, err := s.libraryFolder(req.Folder)
	if err != nil {
		return nil, err
	}
	name := cleanName(req.Name, filepath.Base(path))
	lib, err := s.store.CreateLibrary(r.Context(), name, path, req.Users)
	if err != nil {
		return nil, libraryError(err)
	}
	s.log.Info("library added", "name", name, "folder", path)
	if s.setup.StartScan != nil {
		s.setup.StartScan()
	}
	return LibraryEntry{ID: lib.ID, Name: lib.Name, Folder: s.folderOf(lib.Path), Users: nonNil(req.Users),
		Pattern: patternOf(lib)}, nil
}

func nonNil(users []string) []string {
	if users == nil {
		return []string{}
	}
	return users
}

// LibraryUpdate is PATCH /library/v1/libraries/{id}: a new name, who sees
// it, how its files are named. Its folder stays: another folder is another library.
type LibraryUpdate struct {
	Name  *string   `json:"name"`
	Users *[]string `json:"users"`
	// The default when empty. Files there stay as they are named until an
	// administrator has them renamed.
	Pattern *string `json:"pattern"`
}

func (s *Server) changeLibrary(r *http.Request, _ *caller) (any, error) {
	id, err := libraryID(r)
	if err != nil {
		return nil, err
	}
	var req LibraryUpdate
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	change := store.LibraryChange{}
	if req.Name != nil {
		name := cleanName(*req.Name, "")
		if name == "" {
			return nil, badBody("the name is empty")
		}
		change.Name = &name
	}
	if req.Users != nil {
		change.Users, change.SetUsers = *req.Users, true
	}
	if req.Pattern != nil {
		pattern := strings.TrimSpace(*req.Pattern)
		if _, err := naming.Parse(pattern); err != nil {
			return nil, patternError(err)
		}
		if pattern == naming.Default {
			pattern = "" // a default that changes some day changes for it too
		}
		change.Pattern = &pattern
	}
	if err := s.store.ChangeLibrary(r.Context(), id, change); err != nil {
		return nil, libraryError(err)
	}
	return s.libraryEntry(r, id)
}

func (s *Server) libraryEntry(r *http.Request, id int64) (any, error) {
	infos, err := s.store.LibraryInfos(r.Context())
	if err != nil {
		return nil, err
	}
	for _, l := range infos {
		if l.ID == id {
			return s.entryOf(l), nil
		}
	}
	return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
}

func (s *Server) deleteLibrary(r *http.Request, _ *caller) (any, error) {
	id, err := libraryID(r)
	if err != nil {
		return nil, err
	}
	// A measuring run writes into its files; one that starts meanwhile
	// waits for the scanner, which WhileIdle holds.
	if s.measure.Status().Running {
		return nil, &Error{Status: http.StatusConflict, Key: KeyBusy}
	}
	del := func() error { return s.store.DeleteLibrary(r.Context(), id) }
	if s.setup.WhileIdle != nil {
		err = s.setup.WhileIdle(del)
	} else {
		err = del()
	}
	if errors.Is(err, scanner.ErrBusy) {
		return nil, &Error{Status: http.StatusConflict, Key: KeyBusy}
	}
	if err != nil {
		return nil, libraryError(err)
	}
	s.log.Info("library removed", "id", id)
	return map[string]bool{"deleted": true}, nil
}

func libraryID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	return id, nil
}

func libraryError(err error) error {
	switch {
	case errors.Is(err, store.ErrOverlap):
		return &Error{Status: http.StatusConflict, Key: KeyOverlap}
	case errors.Is(err, store.ErrUnknownUser):
		return &Error{Status: http.StatusBadRequest, Key: KeyUnknownUser}
	case errors.Is(err, store.ErrNotFound):
		return &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	return err
}
