package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
)

// BulkRun is the run of matching many albums (migration 0038).
type BulkRun struct {
	ID        string
	CreatedAt int64
	Searching bool
	// Listen is how it listens to the songs, as internal/tagbulk names it.
	Listen string
	// Hardlinks: files with a second name are written too.
	Hardlinks bool
}

// BulkAlbum is an album of it, both parts as internal/tagbulk writes them.
type BulkAlbum struct {
	AlbumID string
	// Was is the id it is kept under where that is another.
	Was   string
	Shown []byte
	// Found is only written, see BulkFound; nil leaves it as it is.
	Found []byte
}

// ReplaceBulkRun drops the run there is and starts another.
func (s *Store) ReplaceBulkRun(ctx context.Context, r BulkRun, albums []BulkAlbum) error {
	return s.inBulk(ctx, func(tx *sql.Tx) error {
		if err := dropBulk(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tag_bulk (id, created_at, searching, listen, hardlinks) VALUES (?, ?, ?, ?, ?)`,
			r.ID, r.CreatedAt, r.Searching, r.Listen, r.Hardlinks); err != nil {
			return err
		}
		for i, a := range albums {
			if _, err := tx.ExecContext(ctx, `INSERT INTO tag_bulk_album (album_id, position, shown) VALUES (?, ?, ?)`,
				a.AlbumID, i, string(a.Shown)); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetBulkHardlinks says whether the run writes hardlinked files too.
func (s *Store) SetBulkHardlinks(ctx context.Context, on bool) error {
	return s.inBulk(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE tag_bulk SET hardlinks = ?`, on)
		return err
	})
}

// DropBulkRun forgets the run; what it wrote stays in the history.
func (s *Store) DropBulkRun(ctx context.Context) error {
	return s.inBulk(ctx, func(tx *sql.Tx) error { return dropBulk(ctx, tx) })
}

func dropBulk(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM tag_bulk_album; DELETE FROM tag_bulk`)
	return err
}

func (s *Store) inBulk(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// SetBulkSearching notes that the search goes on, or was stopped.
func (s *Store) SetBulkSearching(ctx context.Context, searching bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tag_bulk SET searching = ?`, searching)
	return err
}

// SaveBulkAlbums writes albums of the run, all or none.
func (s *Store) SaveBulkAlbums(ctx context.Context, albums []BulkAlbum) error {
	return s.inBulk(ctx, func(tx *sql.Tx) error {
		for _, a := range albums {
			if err := saveBulkAlbum(ctx, tx, a); err != nil {
				return err
			}
		}
		return nil
	})
}

func saveBulkAlbum(ctx context.Context, tx *sql.Tx, a BulkAlbum) error {
	_, err := tx.ExecContext(ctx, `UPDATE tag_bulk_album SET album_id = ?, shown = ?, found = coalesce(?, found) WHERE album_id = ?`,
		a.AlbumID, string(a.Shown), a.Found, cmp.Or(a.Was, a.AlbumID))
	return err
}

// SwapBulkAlbums puts albums in the place of others of the run, and writes
// more of it that names them.
func (s *Store) SwapBulkAlbums(ctx context.Context, gone []string, added, others []BulkAlbum) error {
	return s.inBulk(ctx, func(tx *sql.Tx) error {
		var position int
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(min(position), 0) FROM tag_bulk_album
			WHERE album_id IN (SELECT value FROM json_each(?))`, jsonList(gone)).Scan(&position); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tag_bulk_album WHERE album_id IN (SELECT value FROM json_each(?))`,
			jsonList(gone)); err != nil {
			return err
		}
		for _, a := range added {
			if _, err := tx.ExecContext(ctx, `INSERT INTO tag_bulk_album (album_id, position, shown, found) VALUES (?, ?, ?, ?)`,
				a.AlbumID, position, string(a.Shown), a.Found); err != nil {
				return err
			}
		}
		for _, a := range others {
			if err := saveBulkAlbum(ctx, tx, a); err != nil {
				return err
			}
		}
		return nil
	})
}

// LoadBulkRun is the run and its albums in order, or nil without one.
func (s *Store) LoadBulkRun(ctx context.Context) (*BulkRun, []BulkAlbum, error) {
	var r BulkRun
	err := s.db.QueryRowContext(ctx, `SELECT id, created_at, searching, listen, hardlinks FROM tag_bulk`).Scan(&r.ID, &r.CreatedAt, &r.Searching, &r.Listen, &r.Hardlinks)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT album_id, shown FROM tag_bulk_album ORDER BY position, rowid`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []BulkAlbum
	for rows.Next() {
		var a BulkAlbum
		if err := rows.Scan(&a.AlbumID, &a.Shown); err != nil {
			return nil, nil, err
		}
		out = append(out, a)
	}
	return &r, out, rows.Err()
}

// BulkFound is what was found for an album, nil for nothing.
func (s *Store) BulkFound(ctx context.Context, album string) ([]byte, error) {
	var found []byte
	err := s.db.QueryRowContext(ctx, `SELECT found FROM tag_bulk_album WHERE album_id = ?`, album).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return found, err
}

// AlbumPicture is the cover art id of an album, and whether there is any
// picture behind it. ErrNotFound for an album that is gone.
func (s *Store) AlbumPicture(ctx context.Context, id string) (string, bool, error) {
	var version string
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT cover_version, cover_path != '' OR cover_song_id != '' FROM album WHERE id = ?`, id).
		Scan(&version, &has)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, ErrNotFound
	}
	return albumCoverID(id, version), has, err
}

// TagChangesUndone are those of ids that were taken back; ids no longer in
// the history are not in it.
func (s *Store) TagChangesUndone(ctx context.Context, ids []string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, undone FROM tag_change WHERE id IN (SELECT value FROM json_each(?))`, jsonList(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		var undone bool
		if err := rows.Scan(&id, &undone); err != nil {
			return nil, err
		}
		out[id] = undone
	}
	return out, rows.Err()
}
