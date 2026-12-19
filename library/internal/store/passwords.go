package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// PasswordKind is what a generated password is for.
type PasswordKind string

const (
	// KindSignIn is one sign-in to Beacon, revoked at its logout.
	KindSignIn PasswordKind = "sign_in"
	// KindApp is another app, made and revoked in Beacon's settings.
	KindApp PasswordKind = "app"
)

// AppPassword is a generated password, without the password.
type AppPassword struct {
	ID       string
	UserID   string
	Kind     PasswordKind
	Name     string
	Created  time.Time
	LastUsed time.Time // zero for never
	// What stream sends this app unless it asks itself: a format ("" for
	// the file) and a highest bit rate (0 for none).
	StreamFormat  string
	StreamMaxKbps int
	// ForBeacon marks one made for a paired Beacon, which gets the file
	// whatever is set.
	ForBeacon bool
}

// ErrNoKey means the store was opened without the key that seals
// generated passwords (UseKey).
var ErrNoKey = errors.New("no key to seal passwords with")

const keySize = 32

// LoadKey reads the key that seals generated passwords, and makes it the
// first time. It lives next to library.db, so a copy of the database alone
// opens none of them.
func LoadKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) != keySize {
			return nil, fmt.Errorf("%s is not a key (%d bytes)", path, len(key))
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key = make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// O_EXCL: two starts at once must not each write a key of their own.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(key); err != nil {
		f.Close()
		return nil, err
	}
	return key, f.Close()
}

// UseKey sets the key generated passwords are sealed with.
func (s *Store) UseKey(key []byte) error {
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	s.seal = aead
	// Its own key for signing, derived: a signature never doubles as
	// anything sealed.
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("beacon-library signing"))
	s.signKey = mac.Sum(nil)
	return nil
}

// Sign signs data with the library's key, so it survives a restart.
func (s *Store) Sign(data []byte) ([]byte, error) {
	if s.signKey == nil {
		return nil, ErrNoKey
	}
	mac := hmac.New(sha256.New, s.signKey)
	mac.Write(data)
	return mac.Sum(nil), nil
}

// Signed tells whether sig is Sign's for data.
func (s *Store) Signed(data, sig []byte) bool {
	want, err := s.Sign(data)
	return err == nil && hmac.Equal(want, sig)
}

func (s *Store) sealSecret(secret, id string) (string, error) {
	if s.seal == nil {
		return "", ErrNoKey
	}
	nonce := make([]byte, s.seal.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	// The id as additional data: a sealed password copied onto another
	// row does not open.
	out := s.seal.Seal(nonce, nonce, []byte(secret), []byte(id))
	return base64.RawStdEncoding.EncodeToString(out), nil
}

func (s *Store) openSecret(sealed, id string) (string, error) {
	if s.seal == nil {
		return "", ErrNoKey
	}
	b, err := base64.RawStdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	n := s.seal.NonceSize()
	if len(b) < n {
		return "", errors.New("sealed password too short")
	}
	plain, err := s.seal.Open(nil, b[:n], b[n:], []byte(id))
	return string(plain), err
}

// passwordAlphabet leaves out l, o, 0 and 1, which read alike. 32 signs, so
// 20 of them are 100 bits.
const passwordAlphabet = "abcdefghijkmnpqrstuvwxyz23456789"

// newPassword is 20 signs in four groups, for typing into a phone.
func newPassword() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	out := make([]byte, 0, 23)
	for i, b := range raw {
		if i > 0 && i%5 == 0 {
			out = append(out, '-')
		}
		out = append(out, passwordAlphabet[b&31])
	}
	return string(out), nil
}

// CreateAppPassword makes a password for the account and returns it: the
// only time it is shown.
func (s *Store) CreateAppPassword(ctx context.Context, userID string, kind PasswordKind, name string) (*AppPassword, string, error) {
	return s.createPassword(ctx, userID, kind, name, false, "")
}

// ErrPasswordTaken means the account already has an app password that is
// the one chosen: a sign-in could not tell the two apps apart.
var ErrPasswordTaken = errors.New("the account has this app password already")

// CreateChosenAppPassword keeps a password the account chose for an app.
// It opens /rest/ like a made one, but is no apiKey (see migration 0027).
func (s *Store) CreateChosenAppPassword(ctx context.Context, userID, name, secret string) (*AppPassword, error) {
	taken, err := s.HasAppPassword(ctx, userID, secret)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, ErrPasswordTaken
	}
	p, _, err := s.createPassword(ctx, userID, KindApp, name, false, secret)
	return p, err
}

// HasAppPassword says whether one of the account's passwords is `secret`,
// without noting it as used.
func (s *Store) HasAppPassword(ctx context.Context, userID, secret string) (bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, sealed FROM app_password WHERE user_id = ?`, userID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, sealed string
		if err := rows.Scan(&id, &sealed); err != nil {
			return false, err
		}
		if open, err := s.openSecret(sealed, id); err == nil &&
			subtle.ConstantTimeCompare([]byte(open), []byte(secret)) == 1 {
			return true, nil
		}
	}
	return false, rows.Err()
}

// CreateBeaconKeyPassword is an app password for a paired Beacon.
func (s *Store) CreateBeaconKeyPassword(ctx context.Context, userID, name string) (*AppPassword, string, error) {
	return s.createPassword(ctx, userID, KindApp, name, true, "")
}

// createPassword makes the password, or keeps `chosen` when it is not empty.
func (s *Store) createPassword(ctx context.Context, userID string, kind PasswordKind, name string, forBeacon bool, chosen string) (*AppPassword, string, error) {
	secret := chosen
	if secret == "" {
		made, err := newPassword()
		if err != nil {
			return nil, "", err
		}
		secret = made
	}
	p := &AppPassword{ID: NewID(), UserID: userID, Kind: kind, Name: name, Created: time.Unix(time.Now().Unix(), 0), ForBeacon: forBeacon}
	sealed, err := s.sealSecret(secret, p.ID)
	if err != nil {
		return nil, "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	if kind == KindApp {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM app_password WHERE user_id = ? AND kind = ?`,
			userID, KindApp).Scan(&n); err != nil {
			return nil, "", err
		}
		if n >= MaxAppPasswords {
			return nil, "", ErrTooManyPasswords
		}
	}
	var key any = keyHash(secret)
	if chosen != "" {
		key = nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_password (id, user_id, kind, name, sealed, created_at, key_hash, for_beacon, chosen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, p.ID, userID, kind, name, sealed, p.Created.Unix(), key, forBeacon, chosen != ""); err != nil {
		return nil, "", err
	}
	if kind == KindSignIn {
		// A browser whose storage was cleared, or a login that failed after
		// the sign-in, never logs out: its password would stay for good.
		// The sign-ins used longest ago make way.
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_password WHERE id IN (
			SELECT id FROM app_password WHERE user_id = ? AND kind = ?
			ORDER BY max(last_used_at, created_at) DESC, id DESC LIMIT -1 OFFSET ?)`,
			userID, KindSignIn, MaxSignIns); err != nil {
			return nil, "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return p, secret, nil
}

func keyHash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// HashKeys gives the passwords made before API keys their key_hash, those
// the key opens.
func (s *Store) HashKeys(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id, sealed FROM app_password WHERE key_hash IS NULL AND NOT chosen`)
	if err != nil {
		return err
	}
	hashes := map[string]string{}
	for rows.Next() {
		var id, sealed string
		if err := rows.Scan(&id, &sealed); err != nil {
			rows.Close()
			return err
		}
		if secret, err := s.openSecret(sealed, id); err == nil {
			hashes[id] = keyHash(secret)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, hash := range hashes {
		if _, err := s.db.ExecContext(ctx, `UPDATE app_password SET key_hash = ? WHERE id = ?`, hash, id); err != nil {
			return err
		}
	}
	return nil
}

// AppPasswordByKey is the generated password an OpenSubsonic apiKey is,
// noted as used. ErrNotFound if it is none.
func (s *Store) AppPasswordByKey(ctx context.Context, key string) (*AppPassword, error) {
	var p AppPassword
	var sealed string
	var created, used int64
	err := s.db.QueryRowContext(ctx, `SELECT id, user_id, kind, name, sealed, created_at, last_used_at,
		stream_format, stream_max_kbps, for_beacon FROM app_password WHERE key_hash = ?`, keyHash(key)).
		Scan(&p.ID, &p.UserID, &p.Kind, &p.Name, &sealed, &created, &used, &p.StreamFormat, &p.StreamMaxKbps, &p.ForBeacon)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	// The hash only finds the row: the sealed password decides, so a
	// password whose key is gone opens nothing, as by name.
	secret, err := s.openSecret(sealed, p.ID)
	if err != nil || subtle.ConstantTimeCompare([]byte(secret), []byte(key)) != 1 {
		return nil, ErrNotFound
	}
	p.Created = time.Unix(created, 0)
	if used > 0 {
		p.LastUsed = time.Unix(used, 0)
	}
	s.noteUsed(ctx, p.ID)
	return &p, nil
}

// MaxAppPasswords is how many app passwords an account keeps, apps and
// paired Beacons together: far more than anyone uses, and a sign-in
// checks a password against each of them.
const MaxAppPasswords = 100

// ErrTooManyPasswords means the account has MaxAppPasswords already.
var ErrTooManyPasswords = errors.New("too many app passwords")

// MaxSignIns is how many sign-ins to Beacon an account keeps: one per
// browser and device that is used, with plenty to spare.
const MaxSignIns = 20

// SealedElsewhere counts the generated passwords the key does not open:
// library.db restored without its library-secret.key, or the key lost.
// They sign in nowhere any more and have to be made anew.
func (s *Store) SealedElsewhere(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, sealed FROM app_password`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, sealed string
		if err := rows.Scan(&id, &sealed); err != nil {
			return 0, err
		}
		if _, err := s.openSecret(sealed, id); err != nil {
			n++
		}
	}
	return n, rows.Err()
}

// AppPasswords lists the account's passwords, newest first.
func (s *Store) AppPasswords(ctx context.Context, userID string) ([]AppPassword, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, kind, name, created_at, last_used_at,
		stream_format, stream_max_kbps, for_beacon FROM app_password WHERE user_id = ? ORDER BY created_at DESC, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AppPassword{}
	for rows.Next() {
		var p AppPassword
		var created, used int64
		if err := rows.Scan(&p.ID, &p.UserID, &p.Kind, &p.Name, &created, &used, &p.StreamFormat, &p.StreamMaxKbps, &p.ForBeacon); err != nil {
			return nil, err
		}
		p.Created = time.Unix(created, 0)
		if used > 0 {
			p.LastUsed = time.Unix(used, 0)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetAppStream sets what stream sends an app by default; nil keeps a
// value. Only another app's password has it: Beacon, signed in or paired,
// transcodes in connect. ErrNotFound if the account has no such password.
func (s *Store) SetAppStream(ctx context.Context, userID, id string, format *string, maxKbps *int) error {
	var kbps *int
	if maxKbps != nil {
		kbps = new(max(*maxKbps, 0))
	}
	res, err := s.db.ExecContext(ctx, `UPDATE app_password
		SET stream_format = coalesce(?, stream_format), stream_max_kbps = coalesce(?, stream_max_kbps)
		WHERE id = ? AND user_id = ? AND kind = ? AND NOT for_beacon`, format, kbps, id, userID, KindApp)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeAppPassword deletes one of the account's passwords. ErrNotFound if
// the account has no such password.
func (s *Store) RevokeAppPassword(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM app_password WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MatchAppPassword finds the account's password `matches` accepts, and
// notes that it was used. ErrNotFound if none does.
func (s *Store) MatchAppPassword(ctx context.Context, userID string, matches func(secret string) bool) (*AppPassword, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, name, sealed, created_at, last_used_at,
		stream_format, stream_max_kbps, for_beacon FROM app_password WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	var found *AppPassword
	for rows.Next() {
		var p AppPassword
		var sealed string
		var created, used int64
		if err := rows.Scan(&p.ID, &p.Kind, &p.Name, &sealed, &created, &used, &p.StreamFormat, &p.StreamMaxKbps, &p.ForBeacon); err != nil {
			rows.Close()
			return nil, err
		}
		secret, err := s.openSecret(sealed, p.ID)
		if err != nil {
			// Sealed with another key: that one password does not work, the
			// others do. The start says so once (SealedElsewhere).
			continue
		}
		if matches(secret) {
			p.UserID, p.Created = userID, time.Unix(created, 0)
			if used > 0 {
				p.LastUsed = time.Unix(used, 0)
			}
			found = &p
			break
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if found == nil {
		return nil, ErrNotFound
	}
	s.noteUsed(ctx, found.ID)
	return found, nil
}

// usedNotedEvery keeps an app that fetches a thousand covers from writing
// a thousand times: the list shows the day, not the second.
const usedNotedEvery = 10 * time.Minute

type usedNotes struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (s *Store) noteUsed(ctx context.Context, id string) {
	now := time.Now()
	n := &s.used
	n.mu.Lock()
	if at, ok := n.last[id]; ok && now.Sub(at) < usedNotedEvery {
		n.mu.Unlock()
		return
	}
	if n.last == nil || len(n.last) > 10000 {
		n.last = map[string]time.Time{}
	}
	n.last[id] = now
	n.mu.Unlock()
	// Not worth failing a request over.
	s.db.ExecContext(ctx, `UPDATE app_password SET last_used_at = ? WHERE id = ?`, now.Unix(), id)
}

// ErrUserExists means the user name is taken (names compare without case).
var ErrUserExists = errors.New("user name taken")

// ErrLastAdmin means the change would leave the library without an
// administrator, and nobody could manage it any more.
var ErrLastAdmin = errors.New("the last administrator")

// UserByID finds an account.
func (s *Store) UserByID(ctx context.Context, id string) (*User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT id, username, is_admin, can_download, password_hash FROM user WHERE id = ?`, id).
		Scan(&u.ID, &u.Username, &u.IsAdmin, &u.CanDownload, &u.hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &u, err
}

// CreateUser makes an account. It sees no library until it is given one.
func (s *Store) CreateUser(ctx context.Context, username, password string, admin bool) (*User, error) {
	return s.CreateAccount(ctx, NewAccount{Username: username, Password: password, Admin: admin, Download: true})
}

// NewAccount is what CreateAccount makes.
type NewAccount struct {
	Username, Password string
	Admin, Download    bool
	// The libraries it sees.
	Libraries []int64
}

// CreateAccount is CreateUser with everything an account form sets, all or
// nothing: an unknown library makes no account.
func (s *Store) CreateAccount(ctx context.Context, a NewAccount) (*User, error) {
	username := a.Username
	hash, err := HashPassword(a.Password)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	id := NewID()
	res, err := tx.ExecContext(ctx, `INSERT INTO user (id, username, password_hash, is_admin, can_download, created_at)
		SELECT ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM user WHERE username = ?)`,
		id, username, hash, a.Admin, a.Download, time.Now().Unix(), username)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrUserExists
	}
	if err := setUserLibraries(ctx, tx, id, a.Libraries); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

// UserChange is what ChangeUser changes; nil leaves a field as it is.
type UserChange struct {
	// The marks, playlists and passwords stay with a new name: they belong
	// to the id.
	Username *string
	// A new one ends every sign-in to Beacon but KeepSignIn, the one
	// making the change: whoever knew the old one is signed out. App
	// passwords stay; they never were the account password, and open only
	// the music.
	Password   *string
	KeepSignIn string
	// Never taken from the last administrator.
	Admin *bool
	// Exactly the libraries the account sees.
	Libraries *[]int64
	Download  *bool
}

// ChangeUser changes an account all at once or not at all: a refused field
// leaves the others as they were.
func (s *Store) ChangeUser(ctx context.Context, id string, c UserChange) error {
	var hash string
	if c.Password != nil {
		var err error
		if hash, err = HashPassword(*c.Password); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user WHERE id = ?)`, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	if c.Username != nil {
		res, err := tx.ExecContext(ctx, `UPDATE user SET username = ?
			WHERE id = ? AND NOT EXISTS (SELECT 1 FROM user WHERE username = ? AND id <> ?)`,
			*c.Username, id, *c.Username, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrUserExists
		}
	}
	if c.Admin != nil {
		res, err := tx.ExecContext(ctx, `UPDATE user SET is_admin = ?
			WHERE id = ? AND (? OR NOT is_admin OR (SELECT count(*) FROM user WHERE is_admin) > 1)`,
			*c.Admin, id, *c.Admin)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrLastAdmin
		}
	}
	if c.Password != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE user SET password_hash = ? WHERE id = ?`, hash, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_password WHERE user_id = ? AND kind = ? AND id <> ?`,
			id, KindSignIn, c.KeepSignIn); err != nil {
			return err
		}
	}
	if c.Libraries != nil {
		if err := setUserLibraries(ctx, tx, id, *c.Libraries); err != nil {
			return err
		}
	}
	if c.Download != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE user SET can_download = ? WHERE id = ?`, *c.Download, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteUser deletes an account and all it keeps, never the last
// administrator. Its playlists go too, the public ones included.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM user
		WHERE id = ? AND (NOT is_admin OR (SELECT count(*) FROM user WHERE is_admin) > 1)`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.UserByID(ctx, id); err != nil {
			return err
		}
		return ErrLastAdmin
	}
	return nil
}
