package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

// ErrOverlap: a library's folder lies inside another's, or holds one. A
// song would then be in both, with two ids.
var ErrOverlap = errors.New("the folder overlaps another library")

// LibraryInfo is a library as the admin manages it: who sees it, and how
// many songs it has found.
type LibraryInfo struct {
	Library
	Songs int
	Users []string
}

// ErrUnknownUser: a library was to be shown to an account there is not.
var ErrUnknownUser = errors.New("no such account")

// ErrUnknownLibrary: an account was to see a library there is not.
var ErrUnknownLibrary = errors.New("no such library")

// Within says whether path is dir or lies below it: two libraries overlap
// when either is within the other.
func Within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// CreateLibrary adds a library for the folder at path, seen by users.
func (s *Store) CreateLibrary(ctx context.Context, name, path string, users []string) (Library, error) {
	path = filepath.Clean(path)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Library{}, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT path FROM library`)
	if err != nil {
		return Library{}, err
	}
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			rows.Close()
			return Library{}, err
		}
		if Within(path, other) || Within(other, path) {
			rows.Close()
			return Library{}, ErrOverlap
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Library{}, err
	}
	// Libraries that all name their files alike are set as one: a new one
	// joins them rather than starting from the default.
	var pattern string
	if err := tx.QueryRowContext(ctx, `SELECT iif(count(DISTINCT path_pattern) = 1, max(path_pattern), '') FROM library`).
		Scan(&pattern); err != nil {
		return Library{}, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO library (name, path, created_at, path_pattern) VALUES (?, ?, ?, ?)`,
		name, path, time.Now().Unix(), pattern)
	if err != nil {
		return Library{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Library{}, err
	}
	if err := setLibraryUsers(ctx, tx, id, users); err != nil {
		return Library{}, err
	}
	if err := tx.Commit(); err != nil {
		return Library{}, err
	}
	return Library{ID: id, Name: name, Path: path, Pattern: pattern}, nil
}

// setLibraryUsers makes users exactly the accounts that see the library.
func setLibraryUsers(ctx context.Context, tx *sql.Tx, libraryID int64, users []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_library WHERE library_id = ?`, libraryID); err != nil {
		return err
	}
	for _, u := range users {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_library (user_id, library_id)
			SELECT id, ? FROM user WHERE id = ?`, libraryID, u)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user WHERE id = ?)`, u).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrUnknownUser
			}
		}
	}
	return nil
}

// setUserLibraries makes libs exactly the libraries the account sees, the
// other way round from setLibraryUsers.
func setUserLibraries(ctx context.Context, tx *sql.Tx, userID string, libs []int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_library WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, lib := range libs {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_library (user_id, library_id)
			SELECT ?, id FROM library WHERE id = ?`, userID, lib)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM library WHERE id = ?)`, lib).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrUnknownLibrary
			}
		}
	}
	return nil
}

// UsersLibraries are the libraries each account sees, by account id.
func (s *Store) UsersLibraries(ctx context.Context) (map[string][]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, library_id FROM user_library ORDER BY user_id, library_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]int64{}
	for rows.Next() {
		var user string
		var lib int64
		if err := rows.Scan(&user, &lib); err != nil {
			return nil, err
		}
		out[user] = append(out[user], lib)
	}
	return out, rows.Err()
}

// LibraryChange is what ChangeLibrary sets; nil leaves it.
type LibraryChange struct {
	Name  *string
	Users []string
	// SetUsers says Users is meant, even when empty.
	SetUsers bool
	// Pattern is how its files are named, checked by the caller.
	Pattern *string
}

// ChangeLibrary renames a library or sets who sees it, all at once.
func (s *Store) ChangeLibrary(ctx context.Context, id int64, c LibraryChange) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM library WHERE id = ?)`, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	if c.Name != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE library SET name = ? WHERE id = ?`, *c.Name, id); err != nil {
			return err
		}
	}
	if c.Pattern != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE library SET path_pattern = ? WHERE id = ?`, *c.Pattern, id); err != nil {
			return err
		}
	}
	if c.SetUsers {
		if err := setLibraryUsers(ctx, tx, id, c.Users); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteLibrary forgets a library and what was read from it, with what
// accounts kept about its songs and albums: a song's id is new when its
// folder is added again, so favourites, ratings and playlist entries could
// never find it back. The files stay as they are.
func (s *Store) DeleteLibrary(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM annotation WHERE item_type = 'song' AND item_id IN (SELECT id FROM song WHERE library_id = ?1)`,
		`DELETE FROM annotation WHERE item_type = 'album' AND item_id IN (SELECT id FROM album WHERE library_id = ?1)`,
		`DELETE FROM playlist_song WHERE song_id IN (SELECT id FROM song WHERE library_id = ?1)`,
		`DELETE FROM play_queue_song WHERE song_id IN (SELECT id FROM song WHERE library_id = ?1)`,
		`DELETE FROM bookmark WHERE song_id IN (SELECT id FROM song WHERE library_id = ?1)`,
		`DELETE FROM song_fts WHERE rowid IN (SELECT rowid FROM song WHERE library_id = ?1)`,
		`DELETE FROM album_fts WHERE rowid IN (SELECT rowid FROM album WHERE library_id = ?1)`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM library WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := deleteOrphanArtists(ctx, tx); err != nil {
		return err
	}
	// Artist marks only for artists that went with it.
	if _, err := tx.ExecContext(ctx, `DELETE FROM annotation WHERE item_type = 'artist'
		AND item_id NOT IN (SELECT id FROM artist)`); err != nil {
		return err
	}
	return tx.Commit()
}

// LibraryInfos lists every library with its accounts and song count.
func (s *Store) LibraryInfos(ctx context.Context) ([]LibraryInfo, error) {
	libs, err := s.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]LibraryInfo, len(libs))
	index := map[int64]int{}
	for i, l := range libs {
		out[i] = LibraryInfo{Library: l, Users: []string{}}
		index[l.ID] = i
	}
	rows, err := s.db.QueryContext(ctx, `SELECT library_id, user_id FROM user_library ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var lib int64
		var user string
		if err := rows.Scan(&lib, &user); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := index[lib]; ok {
			out[i].Users = append(out[i].Users, user)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT library_id, count(*) FROM song WHERE missing = 0 GROUP BY library_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var lib int64
		var n int
		if err := rows.Scan(&lib, &n); err != nil {
			return nil, err
		}
		if i, ok := index[lib]; ok {
			out[i].Songs = n
		}
	}
	return out, rows.Err()
}
