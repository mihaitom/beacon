package store

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// SetupKind is what a setup code is for.
type SetupKind string

const (
	// SetupFirst sets up the first account, while there is none.
	SetupFirst SetupKind = "first"
	// SetupReset gives an administrator a new password.
	SetupReset SetupKind = "reset"
)

// ResetCodeLifetime is how long a code from setup-code works: long enough
// to get from the terminal to the login page, short enough not to lie
// around.
const ResetCodeLifetime = time.Hour

// hashCode is a plain hash: the code is 100 random bits, so nothing about
// it can be guessed from the hash the way a chosen password could.
func hashCode(code string) string {
	sum := sha256.Sum256([]byte(normalizeCode(code)))
	return hex.EncodeToString(sum[:])
}

// normalizeCode forgives what typing a code off a log tends to get wrong:
// case, spaces and the dashes.
func normalizeCode(code string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '-' || r == ' ' || r == '\t':
			return -1
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		}
		return r
	}, code)
}

// NewSetupCode replaces any code there is with a new one and returns it.
func (s *Store) NewSetupCode(ctx context.Context, kind SetupKind) (string, error) {
	code, err := newPassword()
	if err != nil {
		return "", err
	}
	var expires int64
	if kind == SetupReset {
		expires = time.Now().Add(ResetCodeLifetime).Unix()
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO setup_code (id, kind, code_hash, expires_at) VALUES (1, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET kind = excluded.kind, code_hash = excluded.code_hash,
		expires_at = excluded.expires_at`, kind, hashCode(code), expires)
	return code, err
}

// SetupState is the kind of the code waiting to be used, "" for none.
func (s *Store) SetupState(ctx context.Context) (SetupKind, error) {
	var kind SetupKind
	var expires int64
	err := s.db.QueryRowContext(ctx, `SELECT kind, expires_at FROM setup_code WHERE id = 1`).Scan(&kind, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if expires > 0 && time.Now().Unix() >= expires {
		return "", nil
	}
	return kind, nil
}

// CheckSetupCode says whether code is the one waiting for kind.
func (s *Store) CheckSetupCode(ctx context.Context, kind SetupKind, code string) (bool, error) {
	if state, err := s.SetupState(ctx); err != nil || state != kind {
		return false, err
	}
	var want string
	if err := s.db.QueryRowContext(ctx, `SELECT code_hash FROM setup_code WHERE id = 1`).Scan(&want); err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare([]byte(hashCode(code)), []byte(want)) == 1, nil
}

// ClearSetupCode throws the code away, used or not.
func (s *Store) ClearSetupCode(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM setup_code`)
	return err
}

// HasUsers says whether any account exists.
func (s *Store) HasUsers(ctx context.Context) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user)`).Scan(&has)
	return has, err
}

// NewLibrary is a library the setup makes.
type NewLibrary struct{ Name, Path string }

// SetUpFirst makes the first administrator and the first libraries, all at
// once and only while there is no account: two forms sent at the same
// moment make one administrator, not two. The administrator sees them all.
func (s *Store) SetUpFirst(ctx context.Context, username, password string, libs []NewLibrary) (*User, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var has bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user)`).Scan(&has); err != nil {
		return nil, err
	}
	if has {
		return nil, ErrUserExists
	}
	id, now := NewID(), time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `INSERT INTO user (id, username, password_hash, is_admin, created_at)
		VALUES (?, ?, ?, 1, ?)`, id, username, hash, now); err != nil {
		return nil, err
	}
	for _, lib := range libs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO library (name, path, created_at) VALUES (?, ?, ?)
			ON CONFLICT (path) DO UPDATE SET name = excluded.name`, lib.Name, lib.Path, now); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_library (user_id, library_id)
			SELECT ?, id FROM library WHERE path = ?`, id, lib.Path); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM setup_code`); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}
