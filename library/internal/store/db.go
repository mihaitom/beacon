// Package store owns library.db: opening it, its migrations, and every
// query. Nothing else in the service writes SQL.
package store

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNewerSchema means the database was written by a newer version of the
// library: an image that was downgraded. Starting anyway would write into a
// schema this code does not know.
var ErrNewerSchema = errors.New("library.db was written by a newer version of Beacon's library")

// Store is the database. Safe for concurrent use.
type Store struct {
	db *sql.DB

	// seal opens and seals generated passwords (UseKey).
	seal cipher.AEAD
	// signKey signs what the library hands out to come back to it.
	signKey []byte
	used    usedNotes
}

// Open opens (and creates) the database and brings its schema up to date.
//
// No WAL: data directories may sit on a network share, where WAL's shared
// memory does not work, and a scan's writes did not stall browsing without
// it (measured in phase 1, docs/plans/own-library.md).
func Open(ctx context.Context, path string) (*Store, error) {
	// A URI, so the path is escaped: SQLite decodes %xx in it, and a ? or #
	// in a folder name would end the path early.
	dsn := "file:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath() +
		"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(ctx, path); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB is the handle, for tests.
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate(ctx context.Context, path string) error {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)

	var current int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	if current > len(files) {
		return fmt.Errorf("%w (schema %d, this version knows %d)", ErrNewerSchema, current, len(files))
	}
	if current > 0 && current < len(files) {
		if err := s.backupBeforeMigrating(ctx, path, current); err != nil {
			return fmt.Errorf("backing up before the schema changes: %w", err)
		}
	}
	for i, name := range files {
		version := i + 1
		if version <= current {
			continue
		}
		if !strings.HasPrefix(filepath.Base(name), fmt.Sprintf("%04d_", version)) {
			return fmt.Errorf("migration %s is out of sequence", name)
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(version)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

const idAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// NewID is a random id: 22 characters of base62, as long as Navidrome's.
func NewID() string {
	b := make([]byte, 22)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		// 256 % 62 leaves a slight bias, of no consequence for an id.
		b[i] = idAlphabet[int(b[i])%len(idAlphabet)]
	}
	return string(b)
}
