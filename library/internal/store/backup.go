package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// BackupDir is where backups of library.db go, next to it
// (internal/datadir).
const BackupDir = "backups"

// BackupTo writes a consistent copy of the database to path, while it is
// in use: SQLite's VACUUM INTO, which also leaves the copy compact. It
// goes to a temporary name first, so a half-written backup never carries
// the name of a whole one.
func (s *Store) BackupTo(ctx context.Context, path string) error {
	tmp := path + ".part"
	os.Remove(tmp)
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// backupBeforeMigrating keeps the database as it was before a newer
// version changes its schema, so going back to the older image stays
// possible: it refuses a schema newer than it knows.
func (s *Store) backupBeforeMigrating(ctx context.Context, dbPath string, from int) error {
	dir := filepath.Join(filepath.Dir(dbPath), BackupDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("library-schema-%d.db", from))
	if _, err := os.Stat(path); err == nil {
		// From an earlier try at the same migration; that one is older.
		return nil
	}
	return s.BackupTo(ctx, path)
}
