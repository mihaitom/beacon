// Package api is the library's own API under /library/v1/: what Beacon,
// through connect, needs and Subsonic has no call for. Plain JSON and
// HTTP status codes. Signed in to as Subsonic is (u with p, or with t and
// s), so connect passes on the credential its session already holds; the
// sign-in that gets that credential is the one route open to anyone. The
// image never routes it to the outside, but it is as safe alone as /rest/.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/loginlimit"
	"github.com/mihaitom/beacon/library/internal/measure"
	"github.com/mihaitom/beacon/library/internal/sorting"
	"github.com/mihaitom/beacon/library/internal/soundcheck"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagbulk"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/takein"
	"github.com/mihaitom/beacon/library/internal/trash"
)

// Prefix is where the API is served.
const Prefix = "/library/v1"

// Authenticator checks a request's credentials (subsonic.Server).
type Authenticator interface {
	Authenticate(r *http.Request) (*store.User, *store.AppPassword, error)
	LoginFailed(r *http.Request, username string)
	// ClientAddress is who sent the request, as the failed logins name it.
	ClientAddress(r *http.Request) string
}

// Server is the API.
type Server struct {
	ctx     context.Context
	auth    Authenticator
	store   *store.Store
	measure *measure.Job
	// duplicates is nil until WithDuplicates.
	duplicates *duplicates.Job
	// trash is nil until WithTrash.
	trash *trash.Job
	// tagging is nil until WithTagging.
	tagging *tagging.Job
	// begun is when the service started: it knows no call from before.
	begun time.Time
	// patient are the calls that take longer than one answer may.
	patient patient
	// turns are the calls that wait for the files to be free.
	turns turns
	// changing counts what runs in whileIdle.
	changing atomic.Int32
	// plans are the last renamings shown, for their full lists.
	plans plans
	names namesCount
	// takeIn is nil until WithTakeIn.
	takeIn  *takein.Job
	imports *importing.Job
	bulk    *tagbulk.Job
	sounds  *soundcheck.Job
	sorting *sorting.Job
	version string
	log     *slog.Logger
	setup   Setup
	gate    setupGate
	// scrobbleTokens is nil until WithScrobbling.
	scrobbleTokens TokenValidator

	settingsChanged func()
	// Wrong account passwords from outside, per address and per account.
	signIns *loginlimit.Limiter
	// App passwords chosen, per account (createPassword).
	chosen *loginlimit.Limiter
}

// Wrong account passwords let through from outside in the window, per
// address and per account, as connect lets through for its own sign-in.
// The account's limit is what stops a guesser that changes address: the
// account password is chosen by a person, unlike the generated ones.
const (
	signInFailures = 10
	signInWindow   = 5 * time.Minute
)

// Chosen app passwords per account in the window. Each is compared with
// the account password, and a stolen sign-in must not turn that into a
// way to guess it; nobody sets up more apps than this in an hour.
const (
	chosenPasswords      = 10
	chosenPasswordWindow = time.Hour
)

// fromOutside are the routes nginx lets in from outside, for a desktop app
// signed in to this library from afar: signing in and out, the account's
// own settings and smart playlists, as an app signed in to a Navidrome
// has them. The setup is only for the login page beside it, and the
// administration and the tools stay with the browser for now.
var fromOutside = map[string]bool{
	"POST /sign-in":                   true,
	"POST /sign-out":                  true,
	"GET /account":                    true,
	"PATCH /account":                  true,
	"GET /account/passwords":          true,
	"POST /account/passwords":         true,
	"DELETE /account/passwords/{id}":  true,
	"PATCH /account/passwords/{id}":   true,
	"GET /account/scrobbling":         true,
	"POST /account/scrobbling":        true,
	"DELETE /account/scrobbling/{id}": true,
	"GET /playlists/{id}":             true,
	"POST /playlists":                 true,
	"PATCH /playlists/{id}":           true,
	"GET /account/move-in":            true,
	"GET /account/move-in/plays":      true,
	"POST /account/move-in/check":     true,
	"POST /account/move-in":           true,
}

// forApps are the routes an app password may call besides a sign-in to
// Beacon: an app asking to sign out keeps its password (signOut).
var forApps = map[string]bool{"POST /sign-out": true}

// New builds the API. ctx is the service's: a measuring started through
// it runs until the service stops, not until the request ends.
func New(ctx context.Context, auth Authenticator, s *store.Store, m *measure.Job, version string, log *slog.Logger) *Server {
	return &Server{ctx: ctx, begun: time.Now(), auth: auth, store: s, measure: m, version: version, log: log,
		signIns: loginlimit.New(signInFailures, signInWindow),
		chosen:  loginlimit.New(chosenPasswords, chosenPasswordWindow)}
}

// WithSetup gives the API what the first start and a reset need.
func (s *Server) WithSetup(setup Setup) *Server {
	s.setup = setup
	return s
}

// access is who may call a route.
type access int

const (
	anyone     access = iota // the sign-in and the setup
	anyAccount               // any account, about itself
	adminOnly
)

// caller is who signed in, and with which password; nil for a public
// route.
type caller struct {
	user  *store.User
	login *store.AppPassword
}

type handler func(r *http.Request, c *caller) (any, error)

type route struct {
	access access
	h      handler
}

// routes are every route, by ServeMux pattern below Prefix.
func (s *Server) routes() map[string]route {
	return map[string]route{
		"POST /sign-in":       {anyone, s.signIn},
		"GET /setup":          {anyone, s.setupState},
		"POST /setup":         {anyone, s.setUpFirst},
		"POST /setup/folders": {anyone, s.setupFolders},
		"POST /setup/reset":   {anyone, s.resetAdmin},
		"POST /sign-out":      {anyAccount, s.signOut},

		"GET /account":                    {anyAccount, s.account},
		"PATCH /account":                  {anyAccount, s.changeAccount},
		"GET /account/passwords":          {anyAccount, s.passwords},
		"POST /account/passwords":         {anyAccount, s.createPassword},
		"DELETE /account/passwords/{id}":  {anyAccount, s.revokePassword},
		"PATCH /account/passwords/{id}":   {anyAccount, s.setAppStream},
		"GET /account/scrobbling":         {anyAccount, s.scrobbleTargets},
		"POST /account/scrobbling":        {anyAccount, s.createScrobbleTarget},
		"DELETE /account/scrobbling/{id}": {anyAccount, s.deleteScrobbleTarget},
		"GET /playlists/{id}":             {anyAccount, s.playlist},
		"POST /playlists":                 {anyAccount, s.createPlaylist},
		"PATCH /playlists/{id}":           {anyAccount, s.changePlaylist},
		"GET /account/move-in":            {anyAccount, s.moveInLast},
		"GET /account/move-in/plays":      {anyAccount, s.moveInPlays},
		"POST /account/move-in/check":     {anyAccount, s.moveInCheck},
		"POST /account/move-in":           {anyAccount, s.moveInDo},

		"GET /users":                   {adminOnly, s.users},
		"POST /users":                  {adminOnly, s.createUser},
		"PATCH /users/{id}":            {adminOnly, s.changeUser},
		"DELETE /users/{id}":           {adminOnly, s.deleteUser},
		"GET /libraries":               {adminOnly, s.libraries},
		"GET /libraries/folders":       {adminOnly, s.libraryFolders},
		"POST /libraries":              {adminOnly, s.createLibrary},
		"PATCH /libraries/{id}":        {adminOnly, s.changeLibrary},
		"DELETE /libraries/{id}":       {adminOnly, s.deleteLibrary},
		"GET /{$}":                     {adminOnly, s.info},
		"GET /settings":                {adminOnly, s.settings},
		"PATCH /settings":              {adminOnly, s.changeSettings},
		"GET /measure":                 {adminOnly, s.measureStatus},
		"POST /measure":                {adminOnly, s.measureStart},
		"POST /measure/pause":          {adminOnly, s.measurePause},
		"POST /measure/resume":         {adminOnly, s.measureResume},
		"POST /measure/stop":           {adminOnly, s.measureStop},
		"GET /missing":                 {adminOnly, s.missingList},
		"POST /missing/remove":         {adminOnly, s.missingRemove},
		"GET /missing/{id}/successors": {adminOnly, s.missingSuccessors},
		"POST /songs/delete/preview":   {adminOnly, s.deletePreview},
		"POST /songs/delete":           {adminOnly, s.deleteSongs},
		"GET /deleted":                 {adminOnly, s.deletedList},
		"POST /deleted/{id}/restore":   {adminOnly, s.deletedRestore},
		"POST /deleted/empty":          {adminOnly, s.deletedEmpty},
		"POST /missing/{id}/successor": {adminOnly, s.missingTakeOver},

		"GET /duplicates":                     {adminOnly, s.duplicateList},
		"GET /duplicates/search":              {adminOnly, s.duplicateSearch},
		"POST /duplicates/search":             {adminOnly, s.duplicateSearchStart},
		"POST /duplicates/search/stop":        {adminOnly, s.duplicateSearchStop},
		"POST /duplicates/keep":               {adminOnly, s.duplicateKeep},
		"POST /duplicates/{id}/resolve":       {adminOnly, s.duplicateResolve},
		"POST /duplicates/{id}/apart":         {adminOnly, s.duplicateApart},
		"DELETE /duplicates/apart":            {adminOnly, s.duplicateApartForget},
		"GET /duplicates/resolutions":         {adminOnly, s.duplicateResolutions},
		"DELETE /duplicates/resolutions/{id}": {adminOnly, s.duplicateResolutionDone},

		"POST /tagging/read":              {adminOnly, s.tagsRead},
		"POST /tagging/preview":           {adminOnly, s.tagsPreview},
		"POST /tagging/save":              {adminOnly, s.tagsSave},
		"POST /tagging/covers":            {adminOnly, s.tagsCover},
		"POST /tagging/fingerprints":      {adminOnly, s.tagsFingerprints},
		"POST /tagging/sounds":            {adminOnly, s.tagsSounds},
		"POST /tagging/editions":          {adminOnly, s.tagsEditions},
		"POST /tagging/editions/songs":    {adminOnly, s.tagsEditionSongs},
		"POST /tagging/heard":             {adminOnly, s.tagsHeardThere},
		"POST /tagging/libraries":         {adminOnly, s.tagsLibraries},
		"POST /tagging/paths/example":     {adminOnly, s.pathsExample},
		"POST /tagging/paths/preview":     {adminOnly, s.pathsPreview},
		"POST /tagging/paths/rename":      {adminOnly, s.pathsRename},
		"GET /tagging/albums":             {adminOnly, s.albumGaps},
		"GET /tagging/steps":              {adminOnly, s.tidySteps},
		"POST /tagging/steps":             {adminOnly, s.tidyChange},
		"POST /tagging/steps/leave":       {adminOnly, s.tidyLeave},
		"GET /tagging/steps/artists":      {adminOnly, s.tidyArtistsNamed},
		"GET /tagging/steps/{step}/left":  {adminOnly, s.tidyLeft},
		"GET /tagging/steps/versions":     {adminOnly, s.tidyVersions},
		"GET /tagging/changes":            {adminOnly, s.tagChanges},
		"GET /tagging/changes/{id}":       {adminOnly, s.tagChange},
		"DELETE /tagging/calls/{id}":      {adminOnly, s.callCancel},
		"GET /tagging/changes/{id}/files": {adminOnly, s.tagChangeFiles},
		"GET /tagging/paths/plans/{list}": {adminOnly, s.pathsPlanned},
		"POST /tagging/changes/{id}/undo": {adminOnly, s.tagUndo},

		"GET /tagging/bulk":             {adminOnly, s.bulkStatus},
		"DELETE /tagging/bulk":          {adminOnly, s.bulkDiscard},
		"POST /tagging/bulk/search":     {adminOnly, s.bulkSearch},
		"POST /tagging/bulk/stop":       {adminOnly, s.bulkStop},
		"POST /tagging/bulk/resume":     {adminOnly, s.bulkResume},
		"POST /tagging/bulk/write":      {adminOnly, s.bulkWrite},
		"POST /tagging/bulk/undo":       {adminOnly, s.bulkUndo},
		"POST /tagging/bulk/hardlinks":  {adminOnly, s.bulkHardlinks},
		"POST /tagging/bulk/done":       {adminOnly, s.bulkDone},
		"POST /tagging/bulk/split":      {adminOnly, s.bulkSplit},
		"GET /tagging/bulk/albums/{id}": {adminOnly, s.bulkAlbum},

		"GET /import":                  {adminOnly, s.importStatus},
		"GET /import/albums/{id}":      {adminOnly, s.importAlbum},
		"GET /import/songs/{id}/audio": {adminOnly, s.importAudio},
		"POST /import/take":            {adminOnly, s.importTake},
		"POST /import/stop":            {adminOnly, s.importStop},
		"POST /import/join":            {adminOnly, s.importJoin},
		"POST /import/apart":           {adminOnly, s.importApart},
		"POST /import/split":           {adminOnly, s.importSplit},

		"GET /sound-check":         {adminOnly, s.soundStatus},
		"GET /sound-check/songs":   {adminOnly, s.soundOthers},
		"POST /sound-check/start":  {adminOnly, s.soundStart},
		"POST /sound-check/stop":   {adminOnly, s.soundStop},
		"POST /sound-check/accept": {adminOnly, s.soundAccept},
		"POST /sound-check/choose": {adminOnly, s.soundChoose},
		"GET /tasks":               {adminOnly, s.tasks},

		"GET /sorting":          {adminOnly, s.sortingStatus},
		"DELETE /sorting":       {adminOnly, s.sortingDiscard},
		"POST /sorting/start":   {adminOnly, s.sortingStart},
		"POST /sorting/options": {adminOnly, s.sortingOptions},
		"POST /sorting/choose":  {adminOnly, s.sortingChoose},
		"POST /sorting/stop":    {adminOnly, s.sortingStop},
		"POST /sorting/resume":  {adminOnly, s.sortingResume},
		"POST /sorting/write":   {adminOnly, s.sortingWrite},
		"POST /sorting/undo":    {adminOnly, s.sortingUndo},

		"POST /take-in":     {adminOnly, s.takeInStart},
		"GET /take-in/{id}": {adminOnly, s.takeInDownload},
	}
}

// Error is an answer that is not 2xx: a key the frontend words for
// itself, and for the unexpected, the error as it came.
type Error struct {
	Status int    `json:"-"`
	Key    string `json:"error"`
	Detail string `json:"detail,omitempty"`
}

func (e *Error) Error() string { return e.Key }

// The keys of Error.
const (
	KeyLogin         = "login"
	KeyNotAdmin      = "not_admin"
	KeyNotFound      = "not_found"
	KeyBadBody       = "bad_request"
	KeyRunning       = "running"
	KeyInternal      = "internal"
	KeyWrongPassword = "wrong_password"
	KeyUserExists    = "user_exists"
	KeyLastAdmin     = "last_admin"
	KeySelf          = "self"
	KeyTooMany       = "too_many_tries"
	// KeyAppPassword is an app password where only a sign-in to Beacon
	// is taken.
	KeyAppPassword = "app_password"
	// KeyTooManySongs is a sorting of more than one run takes.
	KeyTooManySongs = "too_many_songs"
	// KeyTooManyPasswords is an account with store.MaxAppPasswords.
	KeyTooManyPasswords = "too_many_passwords"
	// KeyAccountPassword is the account password chosen as an app's.
	KeyAccountPassword = "account_password"
	// KeyPasswordTaken is an app password the account has already.
	KeyPasswordTaken = "password_taken"
)

// Handler serves everything below Prefix.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for pattern, rt := range s.routes() {
		method, path, _ := strings.Cut(pattern, " ")
		h := s.serve(rt, fromOutside[pattern], forApps[pattern])
		mux.Handle(method+" "+Prefix+path, h)
		if path == "/{$}" {
			mux.Handle(method+" "+Prefix, h)
		}
	}
	// Also for a known path with another method: the frontend gets a key
	// either way.
	notFound := func(w http.ResponseWriter, r *http.Request) {
		s.write(w, nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound})
	}
	mux.HandleFunc(Prefix, notFound)
	mux.HandleFunc(Prefix+"/", notFound)
	return mux
}

func (s *Server) serve(rt route, outside, forApps bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// As if not there, whatever nginx lets through.
		if !outside && loginlimit.FromOutside(r) {
			s.write(w, nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound})
			return
		}
		var c *caller
		if rt.access != anyone {
			user, login, err := s.auth.Authenticate(r)
			if errors.Is(err, loginlimit.ErrTooMany) {
				s.write(w, nil, &Error{Status: http.StatusTooManyRequests, Key: KeyTooMany})
				return
			}
			if err != nil {
				s.write(w, nil, &Error{Status: http.StatusUnauthorized, Key: KeyLogin})
				return
			}
			// An app password is for the music (/rest/), not the account: one
			// that leaks, or an app that misuses it, must not make itself
			// passwords, revoke Beacon's or replace the account's marks.
			if login.Kind != store.KindSignIn && !forApps {
				s.write(w, nil, &Error{Status: http.StatusForbidden, Key: KeyAppPassword})
				return
			}
			if rt.access == adminOnly && !user.IsAdmin {
				s.write(w, nil, &Error{Status: http.StatusForbidden, Key: KeyNotAdmin})
				return
			}
			c = &caller{user: user, login: login}
		}
		body, err := rt.h(r, c)
		if file, is := body.(audioFile); is && err == nil {
			if err = file.serve(w, r); err == nil {
				return
			}
		}
		s.write(w, body, err)
	})
}

func (s *Server) write(w http.ResponseWriter, body any, err error) {
	status := http.StatusOK
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			s.log.Error("request failed", "err", err)
			e = &Error{Status: http.StatusInternalServerError, Key: KeyInternal}
		}
		status, body = e.Status, e
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		s.log.Debug("answer not sent", "err", err)
	}
}

// decode reads a JSON body into v, refusing fields it does not know.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badBody(err.Error())
	}
	return nil
}

func badBody(detail string) error {
	return &Error{Status: http.StatusBadRequest, Key: KeyBadBody, Detail: detail}
}

// Info is GET /library/v1.
type Info struct {
	Name      string        `json:"name"`
	Version   string        `json:"version"`
	Libraries []LibraryInfo `json:"libraries"`
}

// LibraryInfo is one library as the tools page needs it: whether
// measuring can write into it, and how far it is measured
// (store.Coverage).
type LibraryInfo struct {
	ID            int64         `json:"id"`
	Name          string        `json:"name"`
	Writable      bool          `json:"writable"`
	Songs         int           `json:"songs"`
	WritableSongs int           `json:"writableSongs"`
	Loudness      CoverageCount `json:"loudness"`
	Tempo         CoverageCount `json:"tempo"`
}

// CoverageCount is store.CoverageCount.
type CoverageCount struct {
	Done    int `json:"done"`
	Open    int `json:"open"`
	Partial int `json:"partial"`
	Unsure  int `json:"unsure"`
}

func (s *Server) info(r *http.Request, _ *caller) (any, error) {
	libs, err := s.store.Libraries(r.Context())
	if err != nil {
		return nil, err
	}
	coverage, err := s.store.Coverage(r.Context(), tagwrite.Suffixes())
	if err != nil {
		return nil, err
	}
	out := Info{Name: "beacon-library", Version: s.version, Libraries: []LibraryInfo{}}
	for _, l := range libs {
		ro, err := tagwrite.ReadOnly(l.Path)
		c := coverage[l.ID]
		out.Libraries = append(out.Libraries, LibraryInfo{ID: l.ID, Name: l.Name, Writable: err == nil && !ro,
			Songs: c.Songs, WritableSongs: c.Writable,
			Loudness: CoverageCount(c.Loudness), Tempo: CoverageCount(c.Tempo)})
	}
	return out, nil
}

// MeasureRequest is POST /library/v1/measure (measure.Request).
type MeasureRequest struct {
	Albums    []string `json:"albums"`
	Loudness  bool     `json:"loudness"`
	Tempo     bool     `json:"tempo"`
	Overwrite bool     `json:"overwrite"`
	Hardlinks bool     `json:"hardlinks"`
}

// MeasureStatus is a run's progress (measure.Status).
type MeasureStatus struct {
	Running      bool       `json:"running"`
	Paused       bool       `json:"paused"`
	Albums       int        `json:"albums"`
	AlbumsDone   int        `json:"albumsDone"`
	Written      int        `json:"written"`
	Unchanged    int        `json:"unchanged"`
	ReadOnly     []string   `json:"readOnly"`
	Problems     []Problem  `json:"problems"`
	ProblemCount int        `json:"problemCount"`
	Error        string     `json:"error,omitempty"`
	Started      *time.Time `json:"started"`
	Finished     *time.Time `json:"finished"`
}

// Problem is a song a run left as it was (measure.Problem).
type Problem struct {
	Library string `json:"library"`
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Detail  string `json:"detail,omitempty"`
}

func (s *Server) measurePause(r *http.Request, c *caller) (any, error) {
	s.measure.Pause()
	return s.measureStatus(r, c)
}

func (s *Server) measureResume(r *http.Request, c *caller) (any, error) {
	s.measure.Resume()
	return s.measureStatus(r, c)
}

func (s *Server) measureStop(r *http.Request, c *caller) (any, error) {
	s.measure.Stop()
	return s.measureStatus(r, c)
}

func (s *Server) measureStatus(*http.Request, *caller) (any, error) {
	st := s.measure.Status()
	out := MeasureStatus{
		Running: st.Running, Paused: st.Paused, Albums: st.Albums, AlbumsDone: st.AlbumsDone,
		Written: st.Written, Unchanged: st.Unchanged, ReadOnly: append([]string{}, st.ReadOnly...),
		Problems: []Problem{}, ProblemCount: st.ProblemCount, Error: st.Err,
		Started: timeOrNil(st.Started), Finished: timeOrNil(st.Finished),
	}
	for _, p := range st.Problems {
		out.Problems = append(out.Problems, Problem(p))
	}
	return out, nil
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func (s *Server) measureStart(r *http.Request, c *caller) (any, error) {
	var req MeasureRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if !req.Loudness && !req.Tempo {
		return nil, badBody("nothing to measure")
	}
	// Beside a change to the files, its first album waits.
	err := s.measure.Start(s.ctx, measure.Request{
		AlbumIDs: req.Albums, Loudness: req.Loudness, Tempo: req.Tempo,
		Overwrite: req.Overwrite, Hardlinks: req.Hardlinks,
	})
	if errors.Is(err, measure.ErrRunning) {
		return nil, &Error{Status: http.StatusConflict, Key: KeyRunning}
	}
	if err != nil {
		return nil, err
	}
	return s.measureStatus(r, c)
}
