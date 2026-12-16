package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mihaitom/beacon/library/internal/loginlimit"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/transcode"
)

// SignInRequest is POST /library/v1/sign-in: the account password, given
// once for a generated password this sign-in uses from then on.
type SignInRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// What the sign-in is listed as, say "Beacon on Firefox".
	Name string `json:"name"`
}

// SignIn is the answer: the name as the account spells it, and the
// password to build the Subsonic credential from. The id tells an account
// from one of the same name in a library set up anew at the same address.
type SignIn struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Password string `json:"password"`
	Admin    bool   `json:"admin"`
}

const defaultSignInName = "Beacon"

func (s *Server) signIn(r *http.Request, _ *caller) (any, error) {
	var req SignInRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Username == "" || req.Password == "" {
		return nil, badBody("username and password are needed")
	}
	keys := s.passwordKeys(r, req.Username)
	if !loginlimit.FromOutside(r) {
		// Apart from the account's count: guessing from outside must not
		// keep it out of Beacon's own login.
		keys = []string{"sign-in " + keys[0]}
	}
	if err := s.pastLimit(r, req.Username, keys); err != nil {
		return nil, err
	}
	refused := func() error {
		s.wrongPassword(r, req.Username, keys)
		return &Error{Status: http.StatusUnauthorized, Key: KeyLogin}
	}
	user, err := s.store.UserByName(r.Context(), req.Username)
	switch {
	case errors.Is(err, store.ErrNotFound):
		// As slow as a wrong password, so the time does not tell which
		// names exist.
		store.SpendPasswordCheck(req.Password)
		return nil, refused()
	case err != nil:
		return nil, err
	}
	if !user.CheckPassword(req.Password) {
		return nil, refused()
	}
	return s.newSignIn(r, user, req.Name)
}

// passwordKeys are what a wrong account password counts against: from
// outside its address and the account, inside the account alone. Inside
// too, though connect limits its own sign-in: whatever shares the host's
// network reaches the library on loopback just as connect does, and a
// session could otherwise try one current password after another.
func (s *Server) passwordKeys(r *http.Request, username string) []string {
	account := "account:" + store.FoldName(username)
	if loginlimit.FromOutside(r) {
		return []string{"address:" + s.auth.ClientAddress(r), account}
	}
	return []string{account}
}

// pastLimit refuses unchecked once any key is past its wrong passwords.
// The refusal is not counted, or a guesser would never be let go.
func (s *Server) pastLimit(r *http.Request, username string, keys []string) error {
	if !s.signIns.Exceeded(keys...) {
		return nil
	}
	s.auth.LoginFailed(r, username)
	return &Error{Status: http.StatusTooManyRequests, Key: KeyTooMany}
}

func (s *Server) wrongPassword(r *http.Request, username string, keys []string) {
	s.auth.LoginFailed(r, username)
	s.signIns.Hit(keys...)
}

// newSignIn makes the password of one sign-in to Beacon.
func (s *Server) newSignIn(r *http.Request, user *store.User, name string) (any, error) {
	name = cleanName(name, defaultSignInName)
	_, secret, err := s.store.CreateAppPassword(r.Context(), user.ID, store.KindSignIn, name)
	if err != nil {
		return nil, err
	}
	s.log.Info("signed in", "user", user.Username, "as", name)
	return SignIn{ID: user.ID, Username: user.Username, Password: secret, Admin: user.IsAdmin}, nil
}

// signOut revokes the sign-in's own password. One made for an app stays:
// an app that asks to sign out has not asked to lose its password.
func (s *Server) signOut(r *http.Request, c *caller) (any, error) {
	if c.login.Kind != store.KindSignIn {
		return struct{}{}, nil
	}
	if err := s.store.RevokeAppPassword(r.Context(), c.user.ID, c.login.ID); err != nil &&
		!errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	return struct{}{}, nil
}

// Account is GET /library/v1/account.
type Account struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
}

func (s *Server) account(_ *http.Request, c *caller) (any, error) {
	return Account{ID: c.user.ID, Username: c.user.Username, Admin: c.user.IsAdmin}, nil
}

// AccountChange is PATCH /library/v1/account: a new password, with the
// current one, since a sign-in left open must not be enough to take the
// account over. No new user name: Beacon keeps settings, play history and
// paired devices by it, and would lose them (docs/plans/own-library.md).
type AccountChange struct {
	CurrentPassword string `json:"currentPassword"`
	Password        string `json:"password"`
}

func (s *Server) changeAccount(r *http.Request, c *caller) (any, error) {
	var req AccountChange
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	keys := s.passwordKeys(r, c.user.Username)
	if err := s.pastLimit(r, c.user.Username, keys); err != nil {
		return nil, err
	}
	if !c.user.CheckPassword(req.CurrentPassword) {
		s.wrongPassword(r, c.user.Username, keys)
		return nil, &Error{Status: http.StatusForbidden, Key: KeyWrongPassword}
	}
	if req.Password == "" {
		return nil, badBody("the password is empty")
	}
	// An app password is kept readable; the account password must not be.
	if taken, err := s.store.HasAppPassword(r.Context(), c.user.ID, req.Password); err != nil {
		return nil, err
	} else if taken {
		return nil, &Error{Status: http.StatusConflict, Key: KeyPasswordTaken}
	}
	change := store.UserChange{Password: &req.Password, KeepSignIn: c.login.ID}
	if err := storeError(s.store.ChangeUser(r.Context(), c.user.ID, change)); err != nil {
		return nil, err
	}
	return Account{ID: c.user.ID, Username: c.user.Username, Admin: c.user.IsAdmin}, nil
}

// Password is one generated password, without the password.
type Password struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Name     string     `json:"name"`
	Created  time.Time  `json:"created"`
	LastUsed *time.Time `json:"lastUsed"`
	// The one this request signed in with: revoking it signs this sign-in
	// out.
	Current bool `json:"current"`
	// What stream sends this app unless it asks itself; apps only.
	StreamFormat  string `json:"streamFormat"`
	StreamMaxKbps int    `json:"streamMaxBitRate"`
	// Made for a paired Beacon: no stream setting, it gets the file.
	ForBeacon bool `json:"forBeacon"`
}

// AppStream is PATCH /library/v1/account/passwords/{id}: an app's format
// ("" for the file) and highest bit rate in kbps (0 for none). A field
// left out keeps its value.
type AppStream struct {
	Format     *string `json:"streamFormat"`
	MaxBitRate *int    `json:"streamMaxBitRate"`
}

func (s *Server) setAppStream(r *http.Request, c *caller) (any, error) {
	var req AppStream
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Format != nil && *req.Format != "" && transcode.Formats[*req.Format].Name == "" {
		return nil, badBody("unknown format " + *req.Format)
	}
	if req.MaxBitRate != nil && (*req.MaxBitRate < 0 || *req.MaxBitRate > maxStreamKbps) {
		return nil, badBody("the bit rate is out of range")
	}
	if err := s.store.SetAppStream(r.Context(), c.user.ID, r.PathValue("id"), req.Format, req.MaxBitRate); err != nil {
		return nil, storeError(err)
	}
	return struct{}{}, nil
}

// maxStreamKbps is above any bit rate a lossy format is sent at.
const maxStreamKbps = 1411

func toPassword(p store.AppPassword, c *caller) Password {
	return Password{
		ID: p.ID, Kind: string(p.Kind), Name: p.Name, Created: p.Created.UTC(),
		LastUsed: timeOrNil(p.LastUsed), Current: c.login != nil && c.login.ID == p.ID,
		StreamFormat: p.StreamFormat, StreamMaxKbps: p.StreamMaxKbps, ForBeacon: p.ForBeacon,
	}
}

func (s *Server) passwords(r *http.Request, c *caller) (any, error) {
	list, err := s.store.AppPasswords(r.Context(), c.user.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Password, 0, len(list))
	for _, p := range list {
		out = append(out, toPassword(p, c))
	}
	return out, nil
}

// NewPassword is POST /library/v1/account/passwords.
type NewPassword struct {
	Name string `json:"name"`
	// Password is one the account chose; empty for one Beacon makes.
	Password string `json:"password"`
	// ForBeacon is connect asking for a paired Beacon's (a device key).
	ForBeacon bool `json:"forBeacon"`
}

// CreatedPassword is its answer: the only time the password is shown.
type CreatedPassword struct {
	Password
	Secret string `json:"password"`
}

func (s *Server) createPassword(r *http.Request, c *caller) (any, error) {
	var req NewPassword
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	name := cleanName(req.Name, "")
	if name == "" {
		return nil, badBody("the name is empty")
	}
	if req.Password != "" && !req.ForBeacon {
		return s.createChosenPassword(r, c, name, req.Password)
	}
	create := s.store.CreateAppPassword
	if req.ForBeacon {
		create = func(ctx context.Context, userID string, _ store.PasswordKind, name string) (*store.AppPassword, string, error) {
			return s.store.CreateBeaconKeyPassword(ctx, userID, name)
		}
	}
	p, secret, err := create(r.Context(), c.user.ID, store.KindApp, name)
	if err != nil {
		return nil, storeError(err)
	}
	return CreatedPassword{Password: toPassword(*p, c), Secret: secret}, nil
}

// Chosen app passwords are at least this long, in characters: a password
// to remember and type into a phone, guessed only online and against
// the limit of wrong passwords.
const (
	minChosenPassword = 8
	maxChosenPassword = 128
)

func (s *Server) createChosenPassword(r *http.Request, c *caller, name, secret string) (any, error) {
	if err := validChosenPassword(secret); err != nil {
		return nil, err
	}
	key := "account:" + c.user.ID
	if s.chosen.Exceeded(key) {
		return nil, &Error{Status: http.StatusTooManyRequests, Key: KeyTooMany}
	}
	s.chosen.Hit(key)
	// It is kept readable, which the account password must never be.
	if c.user.CheckPassword(secret) {
		return nil, &Error{Status: http.StatusBadRequest, Key: KeyAccountPassword}
	}
	p, err := s.store.CreateChosenAppPassword(r.Context(), c.user.ID, name, secret)
	if err != nil {
		return nil, storeError(err)
	}
	return CreatedPassword{Password: toPassword(*p, c), Secret: secret}, nil
}

// validChosenPassword refuses what another app could not send or a phone
// keyboard would quietly change: control signs, spaces at either end.
func validChosenPassword(secret string) error {
	n := utf8.RuneCountInString(secret)
	switch {
	case !utf8.ValidString(secret):
		return badBody("the password is not UTF-8")
	case n < minChosenPassword:
		return badBody("the password is too short")
	case n > maxChosenPassword:
		return badBody("the password is too long")
	case strings.TrimSpace(secret) != secret:
		return badBody("the password starts or ends with a space")
	case strings.IndexFunc(secret, unicode.IsControl) >= 0:
		return badBody("the password has a control sign")
	}
	return nil
}

func (s *Server) revokePassword(r *http.Request, c *caller) (any, error) {
	if err := s.store.RevokeAppPassword(r.Context(), c.user.ID, r.PathValue("id")); err != nil {
		return nil, storeError(err)
	}
	return struct{}{}, nil
}

// User is one account as an administrator sees it.
type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
	// The libraries it sees, by id; an administrator only those too.
	Libraries []int64 `json:"libraries"`
	// Subsonic's downloadRole.
	Download bool `json:"download"`
}

func (s *Server) users(r *http.Request, _ *caller) (any, error) {
	list, err := s.store.Users(r.Context())
	if err != nil {
		return nil, err
	}
	seen, err := s.store.UsersLibraries(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]User, 0, len(list))
	for _, u := range list {
		out = append(out, userOf(u, seen[u.ID]))
	}
	return out, nil
}

func userOf(u *store.User, libs []int64) User {
	return User{ID: u.ID, Username: u.Username, Admin: u.IsAdmin, Libraries: append([]int64{}, libs...), Download: u.CanDownload}
}

// userAnswer is one account as the list has it, after a change.
func (s *Server) userAnswer(r *http.Request, id string) (any, error) {
	u, err := s.store.UserByID(r.Context(), id)
	if err != nil {
		return nil, storeError(err)
	}
	libs, err := s.store.UserLibraries(r.Context(), id)
	if err != nil {
		return nil, err
	}
	return userOf(u, libs), nil
}

// NewUser is POST /library/v1/users.
type NewUser struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Admin    bool   `json:"admin"`
	// The libraries it sees. Left out, none: Beacon's form sends every
	// library ticked unless unticked, the API itself gives nothing unasked.
	Libraries []int64 `json:"libraries"`
	// Left out, allowed, as for every account before there was a choice.
	Download *bool `json:"download"`
}

func (s *Server) createUser(r *http.Request, _ *caller) (any, error) {
	var req NewUser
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
	u, err := s.store.CreateAccount(r.Context(), store.NewAccount{
		Username: name, Password: req.Password, Admin: req.Admin,
		Download: req.Download == nil || *req.Download, Libraries: req.Libraries,
	})
	if err != nil {
		return nil, storeError(err)
	}
	return s.userAnswer(r, u.ID)
}

// UserChange is PATCH /library/v1/users/{id}: any of them, all at once or
// none. An administrator sets a password without knowing the old one, for
// whoever forgot theirs. No new user name, as for AccountChange.
type UserChange struct {
	Password  *string  `json:"password"`
	Admin     *bool    `json:"admin"`
	Libraries *[]int64 `json:"libraries"`
	Download  *bool    `json:"download"`
}

func (s *Server) changeUser(r *http.Request, c *caller) (any, error) {
	var req UserChange
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	if req.Password != nil && *req.Password == "" {
		return nil, badBody("the password is empty")
	}
	change := store.UserChange{Password: req.Password, Admin: req.Admin, Libraries: req.Libraries, Download: req.Download}
	if id == c.user.ID {
		change.KeepSignIn = c.login.ID
	}
	if err := storeError(s.store.ChangeUser(r.Context(), id, change)); err != nil {
		return nil, err
	}
	return s.userAnswer(r, id)
}

// deleteUser refuses the caller's own account: deleting it would end the
// sign-in doing it halfway through.
func (s *Server) deleteUser(r *http.Request, c *caller) (any, error) {
	id := r.PathValue("id")
	if id == c.user.ID {
		return nil, &Error{Status: http.StatusConflict, Key: KeySelf}
	}
	if err := s.store.DeleteUser(r.Context(), id); err != nil {
		return nil, storeError(err)
	}
	return struct{}{}, nil
}

func storeError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrNotFound):
		return &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	case errors.Is(err, store.ErrUserExists):
		return &Error{Status: http.StatusConflict, Key: KeyUserExists}
	case errors.Is(err, store.ErrLastAdmin):
		return &Error{Status: http.StatusConflict, Key: KeyLastAdmin}
	case errors.Is(err, store.ErrPasswordTaken):
		return &Error{Status: http.StatusConflict, Key: KeyPasswordTaken}
	case errors.Is(err, store.ErrTooManyPasswords):
		return &Error{Status: http.StatusConflict, Key: KeyTooManyPasswords}
	case errors.Is(err, store.ErrUnknownLibrary):
		return &Error{Status: http.StatusBadRequest, Key: KeyUnknownLibrary}
	}
	return err
}

const maxNameLength = 64

// validUsername trims the name and refuses one other apps would choke on:
// empty, too long, or with control signs. Colons too, since HTTP Basic
// auth splits at the first one.
func validUsername(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", badBody("the user name is empty")
	case utf8.RuneCountInString(name) > maxNameLength:
		return "", badBody("the user name is too long")
	case strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || r == ':' }):
		return "", badBody("the user name has signs that are not allowed")
	}
	return name, nil
}

// cleanName is what a password is listed as: trimmed, shortened, and
// def where nothing is left.
func cleanName(name, def string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if utf8.RuneCountInString(name) > 100 {
		name = string([]rune(name)[:100])
	}
	if name == "" {
		return def
	}
	return name
}
