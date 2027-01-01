// Package subsonic is the library's Subsonic API: what Beacon's frontend,
// through connect, and other apps ask.
package subsonic

import (
	"context"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/audiomuse"
	"github.com/mihaitom/beacon/library/internal/loginlimit"
	"github.com/mihaitom/beacon/library/internal/loudness"
	"github.com/mihaitom/beacon/library/internal/onlinelyrics"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/similar"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Server answers /rest/.
type Server struct {
	store   *store.Store
	scanner *scanner.Scanner
	covers  *artwork.Service
	similar *similar.Service
	sonic   *audiomuse.Service
	lyrics  *onlinelyrics.Client
	version string
	log     *slog.Logger
	plays   *nowPlaying

	onPlays      func(fromBeacon bool)
	onNowPlaying func(userID, songID string)
	onRequest    func(Answered)
	// ffmpeg transcodes for other apps (FFMPEG_PATH).
	ffmpeg           string
	firstByteTimeout time.Duration
	timeNow          func() time.Time
	// Wrong passwords from outside, per address.
	logins *loginlimit.Limiter
	// The ffmpegs running per account.
	transcodes transcodes
}

// Wrong passwords let through per address in the window, as connect lets
// through for its own sign-in. Not per account: only generated passwords
// sign in here, too long to guess, and an account's limit would let anyone
// keep its apps out.
const (
	loginFailures = 10
	loginWindow   = 5 * time.Minute
)

// New builds the API.
func New(s *store.Store, sc *scanner.Scanner, covers *artwork.Service, version string, log *slog.Logger) *Server {
	return &Server{store: s, scanner: sc, covers: covers, version: version, log: log, plays: newNowPlaying(),
		ffmpeg: loudness.FFmpeg(), timeNow: time.Now, firstByteTimeout: firstByteTimeout,
		logins: loginlimit.New(loginFailures, loginWindow)}
}

type request struct {
	*http.Request
	w     http.ResponseWriter
	user  *store.User
	login *store.AppPassword // the password the request signed in with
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
		"tokenInfo":                 s.tokenInfo,
		"getMusicFolders":           s.getMusicFolders,
		"getArtists":                s.getArtists,
		"getIndexes":                s.getIndexes,
		"getMusicDirectory":         s.getMusicDirectory,
		"getAlbumList":              s.getAlbumList,
		"search2":                   s.search2,
		"getStarred":                s.getStarred,
		"getArtist":                 s.getArtist,
		"getAlbum":                  s.getAlbum,
		"getSong":                   s.getSong,
		"getGenres":                 s.getGenres,
		"getArtistInfo":             s.getArtistInfo(false),
		"getArtistInfo2":            s.getArtistInfo(true),
		"getAlbumInfo":              s.getAlbumInfo,
		"getAlbumInfo2":             s.getAlbumInfo,
		"getSimilarSongs":           s.getSimilarSongs(func(r *Response, v *Songs) { r.SimilarSongs = v }),
		"getSimilarSongs2":          s.getSimilarSongs(func(r *Response, v *Songs) { r.SimilarSongs2 = v }),
		"getTopSongs":               s.getTopSongs,
		"getSonicSimilarTracks":     s.getSonicSimilarTracks,
		"findSonicPath":             s.findSonicPath,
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
		"getBookmarks":              s.getBookmarks,
		"getPlayQueueByIndex":       s.getPlayQueueByIndex,
		"getInternetRadioStations":  s.getInternetRadioStations,
		"scrobble":                  s.scrobble,
		"getTranscodeDecision":      s.getTranscodeDecision,
		"getTranscodeStream":        s.getTranscodeStream,
		"reportPlayback":            s.reportPlayback,
		"getAvatar":                 s.getAvatar,
		"getPlaylist":               s.getPlaylist,

		"star":                       s.star(true),
		"unstar":                     s.star(false),
		"setRating":                  s.setRating,
		"createBookmark":             s.createBookmark,
		"deleteBookmark":             s.deleteBookmark,
		"createPlaylist":             s.createPlaylist,
		"updatePlaylist":             s.updatePlaylist,
		"deletePlaylist":             s.deletePlaylist,
		"savePlayQueue":              s.savePlayQueue(false),
		"savePlayQueueByIndex":       s.savePlayQueue(true),
		"createInternetRadioStation": s.createInternetRadioStation,
		"updateInternetRadioStation": s.updateInternetRadioStation,
		"deleteInternetRadioStation": s.deleteInternetRadioStation,
	}
}

// withoutLogin are answered to anyone, as Navidrome answers them: an app
// asks what the server can do before it signs in.
var withoutLogin = map[string]struct{}{"getOpenSubsonicExtensions": {}}

// Handler serves /rest/<method> and /rest/<method>.view, by GET and by
// POST form.
func (s *Server) Handler() http.Handler {
	routes := s.routes()
	return http.HandlerFunc(func(w http.ResponseWriter, hr *http.Request) {
		started := time.Now()
		noDocument(w.Header())
		method := strings.TrimSuffix(strings.TrimPrefix(hr.URL.Path, "/rest/"), ".view")
		rec := &recorder{ResponseWriter: w, subsonic: -1}
		w = rec
		r := &request{Request: hr, w: w}
		if s.onRequest != nil {
			defer func() {
				endpoint := method
				if _, known := routes[method]; !known {
					endpoint = ""
				}
				s.onRequest(rec.answered(endpoint, r, time.Since(started)))
			}()
		}
		if err := hr.ParseForm(); err != nil {
			s.write(w, hr, nil, fail(ErrGeneric, "malformed request"))
			return
		}
		h, ok := routes[method]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			s.write(w, hr, nil, fail(ErrGeneric, "unknown method "+method))
			return
		}
		if _, open := withoutLogin[method]; !open {
			if err := s.limitedLogin(hr.Context(), r, "rest"); err != nil {
				s.write(w, hr, nil, err)
				return
			}
		}
		resp, err := h(hr.Context(), r)
		if errors.Is(err, errAnswered) {
			return
		}
		// Marks are an account's; a route open without a login has none.
		if err == nil && resp != nil && r.user != nil {
			err = s.annotate(hr.Context(), r, resp)
		}
		if err == nil && resp != nil {
			forClient(resp, r.FormValue("c"))
		}
		s.write(w, hr, resp, err)
		user := ""
		if r.user != nil {
			user = r.user.Username
		}
		s.log.Debug("request", "method", method, "user", user, "took", time.Since(started))
	})
}

// noDocument keeps a browser from running any answer as a page: /rest/ is
// served at Beacon's own address, next to the app and its login, and
// answers with what is in the music (covers, tags, lyrics).
func noDocument(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
}

// ErrLogin is a request's credentials refused or missing.
var ErrLogin = errors.New("wrong or missing credentials")

// Authenticate checks the credentials a request carries the Subsonic way
// (u with p, or with t and s), for the service's own API: one place that
// checks a password, with the same logging. It returns the password the
// request signed in with too.
func (s *Server) Authenticate(hr *http.Request) (*store.User, *store.AppPassword, error) {
	if err := hr.ParseForm(); err != nil {
		return nil, nil, ErrLogin
	}
	r := &request{Request: hr}
	// Counted apart from /rest/: a desktop app's stale sign-in asking the
	// API must not keep the address's other apps out of their music.
	if err := s.limitedLogin(hr.Context(), r, "library"); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.msg == tooManyLogins {
			return nil, nil, loginlimit.ErrTooMany
		}
		if errors.As(err, &ae) {
			return nil, nil, fmt.Errorf("%w: %s", ErrLogin, ae.msg)
		}
		return nil, nil, err
	}
	return r.user, r.login, nil
}

// wrongLogin says what another app needs, since the account password that
// works in Beacon is refused here. The same words for every refusal, so they
// tell nothing about which names exist.
const wrongLogin = "wrong username or password - Beacon's library takes an app password " +
	"made in Beacon's settings (Connections), not the account password"

// authenticate takes generated passwords only, never the account password
// (docs/plans/own-library.md, "Accounts and passwords"): a token login
// needs the password itself, and the account password is kept only as a
// hash. Checking one is no slower than a lookup, so an unknown name is
// answered as fast as a wrong password.
func (s *Server) authenticate(ctx context.Context, r *request) error {
	username := r.Form.Get("u")
	// An empty apiKey is no key, as in Navidrome: some apps send every
	// optional field.
	if r.Form.Get("apiKey") != "" {
		return s.authenticateKey(ctx, r)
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
			s.loginFailed(r, username)
			return fail(ErrWrongLogin, wrongLogin)
		}
		password = string(b)
	}
	user, err := s.store.UserByName(ctx, username)
	if errors.Is(err, store.ErrNotFound) {
		s.loginFailed(r, username)
		return fail(ErrWrongLogin, wrongLogin)
	}
	if err != nil {
		return err
	}
	matches := func(secret string) bool {
		return subtle.ConstantTimeCompare([]byte(secret), []byte(password)) == 1
	}
	if password == "" {
		token = strings.ToLower(token)
		matches = func(secret string) bool {
			sum := md5.Sum([]byte(secret + salt))
			return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(token)) == 1
		}
	}
	login, err := s.store.MatchAppPassword(ctx, user.ID, matches)
	if errors.Is(err, store.ErrNotFound) {
		s.loginFailed(r, username)
		return fail(ErrWrongLogin, wrongLogin)
	}
	if err != nil {
		return err
	}
	libs, err := s.store.UserLibraries(ctx, user.ID)
	if err != nil {
		return err
	}
	r.user, r.login, r.libs = user, login, libs
	return nil
}

// authenticateKey takes an OpenSubsonic apiKey: a generated password on its
// own, the account found by it. Anything else sent with it is refused, as
// the extension asks, rather than one of the two chosen.
func (s *Server) authenticateKey(ctx context.Context, r *request) error {
	for _, other := range []string{"u", "p", "t", "s"} {
		if r.Form.Has(other) {
			return fail(ErrConflictingAuth, "Multiple conflicting authentication mechanisms provided")
		}
	}
	login, err := s.store.AppPasswordByKey(ctx, r.Form.Get("apiKey"))
	if errors.Is(err, store.ErrNotFound) {
		s.loginFailed(r, "")
		return fail(ErrInvalidAPIKey, "Invalid API key")
	}
	if err != nil {
		return err
	}
	user, err := s.store.UserByID(ctx, login.UserID)
	if err != nil {
		return err
	}
	libs, err := s.store.UserLibraries(ctx, user.ID)
	if err != nil {
		return err
	}
	r.user, r.login, r.libs = user, login, libs
	return nil
}

// limitedLogin is authenticate behind the limit on wrong passwords from
// outside, counted in bucket. Past it, nothing is checked, a right password neither, until
// the window has room again; those refusals are not counted, or a guesser
// would never be let go.
func (s *Server) limitedLogin(ctx context.Context, r *request, bucket string) error {
	if !loginlimit.FromOutside(r.Request) {
		return s.authenticate(ctx, r)
	}
	keys := []string{bucket + " address:" + clientAddress(r.Request)}
	if s.logins.Exceeded(keys...) {
		s.loginFailed(r, r.Form.Get("u"))
		return fail(ErrWrongLogin, tooManyLogins)
	}
	err := s.authenticate(ctx, r)
	var ae *apiError
	if errors.As(err, &ae) && (ae.code == ErrWrongLogin || ae.code == ErrInvalidAPIKey) {
		s.logins.Hit(keys...)
	}
	return err
}

// connect tells this from a wrong password by the text
// (connect/media/login_errors.py), in released versions too.
const tooManyLogins = "too many wrong passwords - try again in a few minutes"

// loginFailed logs in one fixed form, address included, for CrowdSec or
// fail2ban to act on.
func (s *Server) loginFailed(r *request, username string) {
	s.LoginFailed(r.Request, username)
}

// LoginFailed is loginFailed for the service's own sign-in, in the same
// form. The address comes first: a pattern taking the first "address=" of
// the line must not find one in a user name.
func (s *Server) LoginFailed(r *http.Request, username string) {
	s.log.Warn("login failed", "address", clientAddress(r), "user", username)
}

// ClientAddress is clientAddress for the service's own API.
func (s *Server) ClientAddress(r *http.Request) string { return clientAddress(r) }

func clientAddress(r *http.Request) string { return loginlimit.Address(r) }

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
	// The callback is written into the answer as script: a name, never
	// anything that could run on its own.
	if cb := r.Form.Get("callback"); format == "jsonp" && cb != "" && !jsCallback.MatchString(cb) {
		resp = s.envelope()
		resp.Status = "failed"
		resp.Error = &Error{Code: ErrGeneric, Message: "callback is not a JavaScript name"}
		format = "json"
	}
	if rec, ok := w.(*recorder); ok {
		rec.subsonic = 0
		if resp.Error != nil {
			rec.subsonic = resp.Error.Code
		}
	}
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

// jsCallback is a JavaScript name, dotted for one inside an object.
var jsCallback = regexp.MustCompile(`^[A-Za-z_$][\w$]*(\.[A-Za-z_$][\w$]*)*$`)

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

// boolOr reads a true/false parameter, def when absent or unreadable.
func (r *request) boolOr(name string, def bool) bool {
	v, err := strconv.ParseBool(r.Form.Get(name))
	if err != nil {
		return def
	}
	return v
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }
