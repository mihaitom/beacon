package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/scrypt"
)

// User is an account.
type User struct {
	ID       string
	Username string
	IsAdmin  bool
	// Subsonic's downloadRole. Not a lock on the files: stream sends
	// the same file untranscoded.
	CanDownload bool
	hash        string
}

// scrypt's recommended interactive parameters.
const scryptN, scryptR, scryptP, scryptLen = 1 << 15, 8, 1, 32

// HashPassword hashes an account password for storage.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := scrypt.Key([]byte(password), salt, scryptN, scryptR, scryptP, scryptLen)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("scrypt$%d$%d$%d$%s$%s", scryptN, scryptR, scryptP, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// SpendPasswordCheck takes as long as checking a password against an
// account, for a name that has none: the time a wrong login takes must not
// tell whether the name exists.
func SpendPasswordCheck(password string) {
	var salt [16]byte
	scrypt.Key([]byte(password), salt[:], scryptN, scryptR, scryptP, scryptLen)
}

// CheckPassword says whether a password matches the user's stored hash.
func (u *User) CheckPassword(password string) bool {
	parts := strings.Split(u.hash, "$")
	if len(parts) != 6 || parts[0] != "scrypt" {
		return false
	}
	var n, r, p int
	if _, err := fmt.Sscanf(parts[1]+" "+parts[2]+" "+parts[3], "%d %d %d", &n, &r, &p); err != nil {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[4])
	want, err2 := enc.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := scrypt.Key([]byte(password), salt, n, r, p, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// EnsureUser makes an account with every library unless it is there, for
// tests. A start never uses it: the settings own the accounts, and an
// account deleted there must stay deleted.
func (s *Store) EnsureUser(ctx context.Context, username, password string, admin bool) (*User, error) {
	if _, err := s.UserByName(ctx, username); errors.Is(err, ErrNotFound) {
		if _, err := s.CreateUser(ctx, username, password, admin); err != nil && !errors.Is(err, ErrUserExists) {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO user_library (user_id, library_id)
		SELECT u.id, l.id FROM user u, library l WHERE u.username = ?`, username); err != nil {
		return nil, err
	}
	return s.UserByName(ctx, username)
}

// FoldName is a user name as the database compares it (NOCASE): ASCII
// letters folded, nothing else, so "Ärger" and "ärger" stay two accounts.
func FoldName(name string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, name)
}

// UserByName finds an account, case-insensitively.
func (s *Store) UserByName(ctx context.Context, username string) (*User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT id, username, is_admin, can_download, password_hash FROM user WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.IsAdmin, &u.CanDownload, &u.hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &u, err
}

// Users lists every account.
func (s *Store) Users(ctx context.Context) ([]*User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, username, is_admin, can_download FROM user ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.IsAdmin, &u.CanDownload); err != nil {
			return nil, err
		}
		out = append(out, &u)
	}
	return out, rows.Err()
}

// UserLibraries are the libraries an account may see.
func (s *Store) UserLibraries(ctx context.Context, userID string) (Libraries, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT library_id FROM user_library WHERE user_id = ? ORDER BY library_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out Libraries
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LibrariesByID lists the given libraries.
func (s *Store) LibrariesByID(ctx context.Context, ids Libraries) ([]Library, error) {
	all, err := s.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var out []Library
	for _, l := range all {
		for _, id := range ids {
			if l.ID == id {
				out = append(out, l)
			}
		}
	}
	return out, nil
}
