// Package datadir is where the library keeps its files: in library/ in
// Beacon's data folder (docs/plans/data-directory.md).
//
//	library/library.db          accounts, favourites, playlists, ids
//	library/library-secret.key  what its passwords are sealed with
//	library/backups/            copies of both
//	library/cache/              covers, made again when missing
//	library/tag-covers/         pictures replaced in files, kept for undoing
//
// They lay beside connect's files at first. Prepare moves them, and has to
// before the database is opened: connect moves its own files itself, and
// either of the two may start first.
package datadir

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/store"
)

const (
	folder   = "library"
	database = "library.db"
	key      = "library-secret.key"
)

// Dir is the library's folder in Beacon's data folder.
type Dir struct{ path string }

func (d Dir) Database() string { return filepath.Join(d.path, database) }
func (d Dir) Key() string      { return filepath.Join(d.path, key) }
func (d Dir) Backups() string  { return filepath.Join(d.path, store.BackupDir) }
func (d Dir) Covers() string   { return filepath.Join(d.path, "cache", "artwork") }

// TagCovers is not in the cache: a replaced picture cannot be made again.
func (d Dir) TagCovers() string { return filepath.Join(d.path, "tag-covers") }

// Prepare makes the library's folder in data and moves the files in that
// lay beside it. Interrupted, the next start goes on.
func Prepare(data string, log *slog.Logger) (Dir, error) {
	d := Dir{filepath.Join(data, folder)}
	if err := os.MkdirAll(d.path, 0o755); err != nil {
		return d, err
	}
	if err := d.moveDatabase(data, log); err != nil {
		return d, fmt.Errorf("moving the library's files into %s: %w", d.path, err)
	}
	// The library runs without these, and they may be volumes of their own,
	// which do not move.
	for from, to := range map[string]string{
		"library-backups": d.Backups(),
		"library-cache":   filepath.Dir(d.Covers()),
	} {
		old := filepath.Join(data, from)
		if moved, err := move(old, to); err != nil {
			log.Warn("an old folder stays where it is", "folder", old, "err", err)
		} else if !moved && exists(old) {
			log.Warn("an old folder stays where it is, there is a new one already", "folder", old)
		}
	}
	return d, nil
}

func (d Dir) moveDatabase(data string, log *slog.Logger) error {
	old := filepath.Join(data, database)
	if exists(d.Database()) {
		// What an older version, started again in between, wrote beside it.
		// Its journal above all must not get next to the new database.
		if exists(old) {
			log.Warn("a second database lies at the old place and is not used", "file", old)
		}
		return nil
	}
	// The database last: until it is there, the next start begins again. Its
	// journal goes before it, since without it the last writes were lost.
	for _, name := range []string{key, database + "-wal", database + "-shm", database + "-journal", database} {
		if _, err := move(filepath.Join(data, name), filepath.Join(d.path, name)); err != nil {
			return err
		}
	}
	return nil
}

// move renames, and answers false where there is nothing to move or the new
// name is taken.
func move(from, to string) (bool, error) {
	if !exists(from) || exists(to) {
		return false, nil
	}
	if err := fsmove.Rename(from, to); err != nil {
		return false, err
	}
	return true, nil
}

// exists says yes when it cannot tell: nothing is moved over it then.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}
