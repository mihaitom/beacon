// Package subsonic is the library's Subsonic API: what Beacon's frontend,
// through connect, and other apps ask.
package subsonic

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Secrets checks a password a Subsonic request carries. Phase 1 has the one
// account from the environment, whose password the service holds, which
// token logins (md5 of password and salt) need. Phase 3 replaces it with
// generated app passwords (docs/plans/own-library.md, "Accounts and
// passwords").
type Secrets interface {
	// Password is the plain password a token login is checked against,
	// if the service has one for this account.
	Password(username string) (string, bool)
}

// Server answers /rest/.
type Server struct {
	store   *store.Store
	scanner *scanner.Scanner
	covers  *artwork.Service
	secrets Secrets
	version string
	log     *slog.Logger

	verified verifiedPasswords
}

// verifiedPasswords remembers passwords that were checked and right, for a
// few minutes. scrypt takes ~60 ms by design, and an app that sends its
// password with every request (p=) asks for thousands of covers when it
// syncs. Only a hash of user and password is kept, and only in memory.
// Changing a password (phase 3) has to empty it.
type verifiedPasswords struct {
	mu   sync.Mutex
	seen map[[32]byte]time.Time
}

const verifiedFor = 10 * time.Minute

func (s *Server) checkPassword(user *store.User, password string) bool {
	key := sha256.Sum256([]byte(user.ID + "\x00" + password))
	v := &s.verified
	v.mu.Lock()
	at, ok := v.seen[key]
	v.mu.Unlock()
	if ok && time.Since(at) < verifiedFor {
		return true
	}
	if !user.CheckPassword(password) {
		return false
	}
	v.mu.Lock()
	if v.seen == nil || len(v.seen) > 10000 {
		v.seen = map[[32]byte]time.Time{}
	}
	v.seen[key] = time.Now()
	v.mu.Unlock()
	return true
}

// New builds the API.
func New(s *store.Store, sc *scanner.Scanner, covers *artwork.Service, secrets Secrets, version string, log *slog.Logger) *Server {
	return &Server{store: s, scanner: sc, covers: covers, secrets: secrets, version: version, log: log}
}

type request struct {
	*http.Request
	w     http.ResponseWriter
	user  *store.User
	libs  store.Libraries
	jsonp bool
}

type handler func(ctx context.Context, r *request) (*Response, error)

// apiError is a Subsonic error a handler answers with.
type apiError struct {
	code int
	msg  string
}

func (e *apiError) Error() string { return e.msg }

func fail(code int, msg string) error { return &apiError{code: code, msg: msg} }

// errAnswered means the handler wrote the response itself (a stream, a
// cover).
var errAnswered = errors.New("answered")

func (s *Server) routes() map[string]handler {
	return map[string]handler{
		"ping":                      s.ping,
		"getLicense":                s.getLicense,
		"getOpenSubsonicExtensions": s.getOpenSubsonicExtensions,
		"getMusicFolders":           s.getMusicFolders,
		"getArtists":                s.getArtists,
		"getArtist":                 s.getArtist,
		"getAlbum":                  s.getAlbum,
		"getSong":                   s.getSong,
		"getGenres":                 s.getGenres,
		"getArtistInfo2":            s.getArtistInfo2,
		"getAlbumInfo2":             s.getAlbumInfo2,
		"getSimilarSongs2":          s.emptySongs(func(r *Response, v *Songs) { r.SimilarSongs2 = v }),
		"getTopSongs":               s.emptySongs(func(r *Response, v *Songs) { r.TopSongs = v }),
		"getAlbumList2":             s.getAlbumList2,
		"getRandomSongs":            s.getRandomSongs,
		"getSongsByGenre":           s.getSongsByGenre,
		"getStarred2":               s.getStarred2,
		"getNowPlaying":             s.getNowPlaying,
		"search3":                   s.search3,
		"stream":                    s.stream,
		"download":                  s.stream,
		"getCoverArt":               s.getCoverArt,
		"getLyrics":                 s.getLyrics,
		"getLyricsBySongId":         s.getLyricsBySongID,
		"getUser":                   s.getUser,
		"getUsers":                  s.getUsers,
		"getScanStatus":             s.getScanStatus,
		"startScan":                 s.startScan,
		"getPlaylists":              s.getPlaylists,
		"getPlayQueue":              s.getPlayQueue,
		"getPlayQueueByIndex":       s.getPlayQueue,
		"getInternetRadioStations":  s.getInternetRadioStations,
		"scrobble":                  s.scrobble,
		"getPlaylist":               s.getPlaylist,

		// What Beacon writes and this library keeps from phase 3 on.
		// Refused as a Subsonic error, not HTTP 404, so an app shows a
		// plain message; never accepted, since nothing would be kept.
		"star":                       notYet,
		"unstar":                     notYet,
		"setRating":                  notYet,
		"createPlaylist":             notYet,
		"updatePlaylist":             notYet,
		"deletePlaylist":             notYet,
		"savePlayQueue":              notYet,
		"savePlayQueueByIndex":       notYet,
		"createInternetRadioStation": notYet,
		"updateInternetRadioStation": notYet,
		"deleteInternetRadioStation": notYet,
	}
}

func notYet(context.Context, *request) (*Response, error) {
	return nil, fail(ErrGeneric, "Beacon's library does not keep this yet")
}

// Handler serves /rest/<method> and /rest/<method>.view, by GET and by
// POST form.
func (s *Server) Handler() http.Handler {
	routes := s.routes()
	return http.HandlerFunc(func(w http.ResponseWriter, hr *http.Request) {
		started := time.Now()
		method := strings.TrimSuffix(strings.TrimPrefix(hr.URL.Path, "/rest/"), ".view")
		if err := hr.ParseForm(); err != nil {
			s.write(w, hr, nil, fail(ErrGeneric, "malformed request"))
			return
		}
		r := &request{Request: hr, w: w}
		h, ok := routes[method]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			s.write(w, hr, nil, fail(ErrGeneric, "unknown method "+method))
			return
		}
		if err := s.authenticate(hr.Context(), r); err != nil {
			s.write(w, hr, nil, err)
			return
		}
		resp, err := h(hr.Context(), r)
		if errors.Is(err, errAnswered) {
			return
		}
		s.write(w, hr, resp, err)
		s.log.Debug("request", "method", method, "user", r.user.Username, "took", time.Since(started))
	})
}

// ErrLogin is a request's credentials refused or missing.
var ErrLogin = errors.New("wrong or missing credentials")

// Authenticate checks the credentials a request carries the Subsonic way
// (u with p, or with t and s), for the service's own API: one place that
// checks a password, with the same slowing down and logging.
func (s *Server) Authenticate(hr *http.Request) (*store.User, error) {
	if err := hr.ParseForm(); err != nil {
		return nil, ErrLogin
	}
	r := &request{Request: hr}
	if err := s.authenticate(hr.Context(), r); err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			return nil, fmt.Errorf("%w: %s", ErrLogin, ae.msg)
		}
		return nil, err
	}
	return r.user, nil
}

func (s *Server) authenticate(ctx context.Context, r *request) error {
	username := r.Form.Get("u")
	if r.Form.Get("apiKey") != "" {
		return fail(ErrNotSupported, "API keys come in a later version of Beacon's library")
	}
	if username == "" {
		return fail(ErrMissingParam, "required parameter u is missing")
	}
	password, token, salt := r.Form.Get("p"), r.Form.Get("t"), r.Form.Get("s")
	// Before the name is looked up: answered differently for a known name
	// than for an unknown one, it would tell which accounts exist.
	if password == "" && (token == "" || salt == "") {
		return fail(ErrMissingParam, "a password (p) or token and salt (t, s) is required")
	}
	if hexed, isHex := strings.CutPrefix(password, "enc:"); isHex {
		b, err := hex.DecodeString(hexed)
		if err != nil {
			// Hashed all the same, for the same reason as an unknown name.
			store.SpendPasswordCheck(password)
			s.loginFailed(r, username)
			return fail(ErrWrongLogin, "wrong username or password")
		}
		password = string(b)
	}
	user, err := s.store.UserByName(ctx, username)
	if errors.Is(err, store.ErrNotFound) {
		// A password is hashed for a real account; an unknown name answering
		// at once would give the account names away.
		if password != "" {
			store.SpendPasswordCheck(password)
		}
		s.loginFailed(r, username)
		return fail(ErrWrongLogin, "wrong username or password")
	}
	if err != nil {
		return err
	}
	ok := false
	if password != "" {
		ok = s.checkPassword(user, password)
	} else if secret, has := s.secrets.Password(user.Username); has {
		sum := md5.Sum([]byte(secret + salt))
		want := hex.EncodeToString(sum[:])
		ok = subtle.ConstantTimeCompare([]byte(want), []byte(strings.ToLower(token))) == 1
	}
	if !ok {
		s.loginFailed(r, username)
		return fail(ErrWrongLogin, "wrong username or password")
	}
	libs, err := s.store.UserLibraries(ctx, user.ID)
	if err != nil {
		return err
	}
	r.user, r.libs = user, libs
	return nil
}

// loginFailed logs in one fixed form, address included, for CrowdSec or
// fail2ban to act on.
func (s *Server) loginFailed(r *request, username string) {
	s.log.Warn("login failed", "user", username, "address", clientAddress(r.Request))
}

func clientAddress(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	host := r.RemoteAddr
	if i := strings.LastIndexByte(host, ':'); i > 0 {
		host = host[:i]
	}
	return strings.Trim(host, "[]")
}

func (s *Server) envelope() *Response {
	return &Response{Status: "ok", Version: APIVersion, Type: ServerType, ServerVersion: s.version, OpenSubsonic: true}
}

func (s *Server) write(w http.ResponseWriter, r *http.Request, resp *Response, err error) {
	if resp == nil {
		resp = s.envelope()
	}
	if err != nil {
		var ae *apiError
		if !errors.As(err, &ae) {
			if errors.Is(err, store.ErrNotFound) {
				ae = &apiError{code: ErrNotFound, msg: "not found"}
			} else if !errors.Is(err, context.Canceled) {
				s.log.Error("request failed", "path", r.URL.Path, "err", err)
				ae = &apiError{code: ErrGeneric, msg: "internal error"}
			} else {
				return
			}
		}
		resp = s.envelope()
		resp.Status = "failed"
		resp.Error = &Error{Code: ae.code, Message: ae.msg}
	}
	format := r.Form.Get("f")
	switch format {
	case "json", "jsonp":
		body, err := json.Marshal(map[string]*Response{"subsonic-response": resp})
		if err != nil {
			s.log.Error("encoding failed", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if cb := r.Form.Get("callback"); format == "jsonp" && cb != "" {
			w.Header().Set("Content-Type", "application/javascript")
			w.Write([]byte(cb + "("))
			w.Write(body)
			w.Write([]byte(");"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	default:
		body, err := xml.Marshal(resp)
		if err != nil {
			s.log.Error("encoding failed", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.Write([]byte(xml.Header))
		w.Write(body)
	}
}

// Parameter helpers.

func (r *request) str(name string) string { return r.Form.Get(name) }

func (r *request) required(name string) (string, error) {
	v := r.Form.Get(name)
	if v == "" {
		return "", fail(ErrMissingParam, "required parameter "+name+" is missing")
	}
	return v, nil
}

func (r *request) intOr(name string, def int) int {
	v, err := strconv.Atoi(r.Form.Get(name))
	if err != nil {
		return def
	}
	return v
}

// folders reads musicFolderId, which may be repeated, narrowed to what the
// user may see.
func (r *request) folders() store.Libraries {
	var asked []int64
	for _, v := range r.Form["musicFolderId"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			asked = append(asked, id)
		}
	}
	return r.libs.Narrow(asked)
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }
