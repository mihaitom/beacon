package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// Setup is what the first start and a reset need besides the store: where
// the music is mounted, and a way to start reading it.
type Setup struct {
	// MusicRoot is the folder libraries are made from, never above it.
	MusicRoot string
	// StartScan reads the libraries, again after a running scan if one is.
	StartScan func()
	// WhileIdle runs a change no scan may write over, or refuses it with
	// scanner.ErrBusy (Scanner.WhileIdle).
	WhileIdle func(func() error) error
	// Unavailable says whether the last scan could not read a library's
	// folder (Scanner.Unavailable).
	Unavailable func(libraryID int64) bool
}

// setupGate lets one setup request through at a time, and holds a wrong
// code for a second: a guess a second at most, against 100 bits.
type setupGate struct{ mu sync.Mutex }

var wrongCodeDelay = time.Second

// The keys of a refused setup.
const (
	KeyWrongCode   = "wrong_code"
	KeySetUp       = "set_up"
	KeyNoSuchAdmin = "no_such_admin"
	KeyBadFolder   = "bad_folder"
)

// SetupState is GET /library/v1/setup: "first" while there is no account,
// "reset" while a code from reset-admin waits, "" otherwise. Open to
// anyone: the login page asks before anyone has signed in.
type SetupState struct {
	State string `json:"state"`
}

func (s *Server) setupState(r *http.Request, _ *caller) (any, error) {
	state, err := s.store.SetupState(r.Context())
	return SetupState{State: string(state)}, err
}

// checkCode runs the request with the gate held, once the code is right.
func (s *Server) checkCode(r *http.Request, kind store.SetupKind, code string, then func() (any, error)) (any, error) {
	s.gate.mu.Lock()
	defer s.gate.mu.Unlock()
	ok, err := s.store.CheckSetupCode(r.Context(), kind, code)
	if err != nil {
		return nil, err
	}
	if !ok {
		s.auth.LoginFailed(r, "setup code")
		time.Sleep(wrongCodeDelay)
		return nil, &Error{Status: http.StatusForbidden, Key: KeyWrongCode}
	}
	return then()
}

// SetupFolders is POST /library/v1/setup/folders: the folders the first
// library can be, once the code is known. "" is the whole of the root.
type SetupFolders struct {
	Folders []string `json:"folders"`
}

type codeOnly struct {
	Code string `json:"code"`
}

func (s *Server) setupFolders(r *http.Request, _ *caller) (any, error) {
	var req codeOnly
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.checkCode(r, store.SetupFirst, req.Code, func() (any, error) {
		folders, err := s.musicFolders()
		if err != nil {
			return nil, err
		}
		out := SetupFolders{Folders: []string{""}}
		for _, f := range folders {
			out.Folders = append(out.Folders, f)
		}
		return out, nil
	})
}

// musicFolders are the folders right below the music root, by name.
func (s *Server) musicFolders() ([]string, error) {
	entries, err := os.ReadDir(s.setup.MusicRoot)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// FirstSetup is POST /library/v1/setup: the first administrator and the
// first library. The answer is a sign-in, as from /sign-in.
type FirstSetup struct {
	Code        string `json:"code"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	LibraryName string `json:"libraryName"`
	// Below the music root; "" for all of it.
	Folder string `json:"folder"`
	// What the sign-in is listed as.
	Name string `json:"name"`
}

func (s *Server) setUpFirst(r *http.Request, _ *caller) (any, error) {
	var req FirstSetup
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	name, err := validUsername(req.Username)
	if err != nil {
		return nil, err
	}
	if req.Password == "" {
		return nil, badBody("the password is empty")
	}
	return s.checkCode(r, store.SetupFirst, req.Code, func() (any, error) {
		path, err := s.libraryFolder(req.Folder)
		if err != nil {
			return nil, err
		}
		libraryName := cleanName(req.LibraryName, "Music")
		user, err := s.store.SetUpFirst(r.Context(), name, req.Password, libraryName, path)
		if errors.Is(err, store.ErrUserExists) {
			return nil, &Error{Status: http.StatusConflict, Key: KeySetUp}
		}
		if err != nil {
			return nil, err
		}
		s.log.Info("set up", "admin", user.Username, "library", path)
		if s.setup.StartScan != nil {
			s.setup.StartScan()
		}
		return s.newSignIn(r, user, req.Name)
	})
}

// libraryFolder is the folder a library is made of: the music root
// itself ("") or a folder right below it, as musicFolders offers them.
// Not deeper, and not a symlink, which the scanner would not follow, so
// the library would stay empty; and never outside the root.
func (s *Server) libraryFolder(folder string) (string, error) {
	root := filepath.Clean(s.setup.MusicRoot)
	if folder == "" {
		return root, nil
	}
	bad := &Error{Status: http.StatusBadRequest, Key: KeyBadFolder}
	if folder == "." || folder == ".." || strings.ContainsAny(folder, `/\`) || strings.HasPrefix(folder, ".") {
		return "", bad
	}
	path := filepath.Join(root, folder)
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		return "", bad
	}
	return path, nil
}

// AdminReset is POST /library/v1/setup/reset: a new password for an
// administrator, with the code reset-admin wrote. The answer is a sign-in.
type AdminReset struct {
	Code     string `json:"code"`
	Username string `json:"username"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

func (s *Server) resetAdmin(r *http.Request, _ *caller) (any, error) {
	var req AdminReset
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Password == "" {
		return nil, badBody("the password is empty")
	}
	return s.checkCode(r, store.SetupReset, req.Code, func() (any, error) {
		user, err := s.store.UserByName(r.Context(), strings.TrimSpace(req.Username))
		if errors.Is(err, store.ErrNotFound) || (err == nil && !user.IsAdmin) {
			return nil, &Error{Status: http.StatusBadRequest, Key: KeyNoSuchAdmin}
		}
		if err != nil {
			return nil, err
		}
		if err := s.store.ChangeUser(r.Context(), user.ID, store.UserChange{Password: &req.Password}); err != nil {
			return nil, err
		}
		if err := s.store.ClearSetupCode(r.Context()); err != nil {
			return nil, err
		}
		s.log.Info("administrator password reset", "admin", user.Username)
		return s.newSignIn(r, user, req.Name)
	})
}
