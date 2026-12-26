package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// The kinds of file put aside.
const (
	TrashDeleted   = "deleted"
	TrashDuplicate = "duplicate"
)

// ErrNotDeletable refuses a deletion of a song no longer there as it was:
// gone missing, or deleted, since it was picked.
var ErrNotDeletable = errors.New("store: a song is no longer there")

// TrashSong is a song to delete, as the trash job needs it.
type TrashSong struct {
	ID          string
	LibraryID   int64
	LibraryName string
	LibraryPath string
	Path        string
}

// DeleteCandidates are the present songs among songs, and of albums.
func (s *Store) DeleteCandidates(ctx context.Context, songs, albums []string) ([]TrashSong, error) {
	ids, err := json.Marshal(songs)
	if err != nil {
		return nil, err
	}
	albumIDs, err := json.Marshal(albums)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.library_id, l.name, l.path, s.path
		FROM song s JOIN library l ON l.id = s.library_id
		WHERE s.missing = 0 AND (s.id IN (SELECT value FROM json_each(?1))
			OR s.album_id IN (SELECT value FROM json_each(?2)))
		ORDER BY s.library_id, s.path`, string(ids), string(albumIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrashSong
	for rows.Next() {
		var t TrashSong
		if err := rows.Scan(&t.ID, &t.LibraryID, &t.LibraryName, &t.LibraryPath, &t.Path); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// HeldBy is what the accounts keep about the given songs, over all of
// them: a playlist holding several counts once.
func (s *Store) HeldBy(ctx context.Context, ids []string) (Held, error) {
	var h Held
	list, err := json.Marshal(ids)
	if err != nil {
		return h, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT
		COALESCE(sum(`+songFavourites+`), 0), COALESCE(sum(`+songRatings+`), 0), COALESCE(sum(`+songPlays+`), 0),
		(SELECT count(DISTINCT ps.playlist_id) FROM playlist_song ps WHERE ps.song_id IN (SELECT value FROM json_each(?1)))
		FROM song s WHERE s.id IN (SELECT value FROM json_each(?1))`, string(list)).
		Scan(&h.Favourites, &h.Ratings, &h.Plays, &h.Playlists)
	return h, err
}

// TrashMove is a file about to move into the trash or back, both paths on
// disk in full.
type TrashMove struct {
	From string
	To   string
}

// PlanTrashMoves writes moves down before any is made, so a crash before
// the change is recorded can be undone at the next start.
func (s *Store) PlanTrashMoves(ctx context.Context, moves []TrashMove) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range moves {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO trash_move (from_path, to_path) VALUES (?, ?)`,
			m.From, m.To); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PendingTrashMoves are the moves of changes that never committed.
func (s *Store) PendingTrashMoves(ctx context.Context) ([]TrashMove, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT from_path, to_path FROM trash_move`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrashMove
	for rows.Next() {
		var m TrashMove
		if err := rows.Scan(&m.From, &m.To); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ForgetTrashMoves removes moves undone, or never made, by their from.
func (s *Store) ForgetTrashMoves(ctx context.Context, froms []string) error {
	for _, from := range froms {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM trash_move WHERE from_path = ?`, from); err != nil {
			return err
		}
	}
	return nil
}

// TrashFile is a file put aside, as recorded.
type TrashFile struct {
	Path        string
	From        string
	LibraryID   int64
	LibraryPath string
	Kind        string
	Batch       string
	SongID      string
	Main        bool
	MovedAt     int64
}

// RecordDeletion marks songs deleted once their files were moved (the
// moves planned with PlanTrashMoves), in one transaction: the songs count
// as missing from now and are listed as deleted, the files moved are
// recorded for emptying, and the moves' journal rows go. ErrNotDeletable
// when a song is no longer there.
func (s *Store) RecordDeletion(ctx context.Context, songs []string, files []TrashFile, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range songs {
		res, err := tx.ExecContext(ctx, `UPDATE song SET missing = 1, missing_since = ?1, deleted_at = ?1
			WHERE id = ?2 AND missing = 0`, at.Unix(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotDeletable
		}
	}
	if err := recordTrashFiles(ctx, tx, files, at); err != nil {
		return err
	}
	// An album left with no song is gone from the listings now rather than
	// at the regrouping scan a minute later; that scan, or a restore's,
	// sets it again from the songs there.
	ids, _ := json.Marshal(songs)
	if _, err := tx.ExecContext(ctx, `UPDATE album SET missing = 1
		WHERE id IN (SELECT album_id FROM song WHERE id IN (SELECT value FROM json_each(?)))
		AND NOT EXISTS (SELECT 1 FROM song s WHERE s.album_id = album.id AND s.missing = 0)`, string(ids)); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordBeside records one file put aside after its song.
func (s *Store) RecordBeside(ctx context.Context, f TrashFile) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	f.Batch = NewID()
	if err := recordTrashFiles(ctx, tx, []TrashFile{f}, time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

func recordTrashFiles(ctx context.Context, tx *sql.Tx, files []TrashFile, at time.Time) error {
	for _, f := range files {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO trash_file (path, from_path, library_id, kind,
			batch, song_id, main, moved_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			f.Path, f.From, f.LibraryID, f.Kind, f.Batch, f.SongID, f.Main, at.Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM trash_move WHERE from_path = ?`, f.From); err != nil {
			return err
		}
	}
	return nil
}

// DeletedSong is a deleted song as the tools page lists it.
type DeletedSong struct {
	ID, Path, Title, Artist, Album string
	LibraryID                      int64
	Library                        string
	Size                           int64
	DeletedAt                      int64 // Unix seconds
	Waiting                        bool
	// Its file went for good already: it only waits for its plays.
	FileGone bool
	Held     Held
	// It was one too many, and what the accounts kept about it went to the
	// copy that stayed.
	Duplicate bool
}

// inTrash is a condition on song s: it was deleted, or its file is among the
// duplicates put aside.
const inTrash = `(s.deleted_at != 0 OR (s.missing = 1 AND EXISTS (SELECT 1 FROM trash_file t
	WHERE t.song_id = s.id AND t.main AND t.kind = '` + TrashDuplicate + `')))`

// DeletedPage is a page of deleted songs, latest first.
type DeletedPage struct {
	Songs []DeletedSong
	Total int
}

// DeletedSongs lists the songs in the trash, the latest first.
func (s *Store) DeletedSongs(ctx context.Context, offset, limit int) (DeletedPage, error) {
	page := DeletedPage{Songs: []DeletedSong{}}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM song s WHERE `+inTrash).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.path, s.title, s.artist, COALESCE(al.name, s.album),
		s.library_id, l.name, s.size, s.deleted_at = 0,
		CASE WHEN s.deleted_at != 0 THEN s.deleted_at
			ELSE (SELECT max(t.moved_at) FROM trash_file t WHERE t.song_id = s.id AND t.main) END AS put_at, `+waitingPlay+`,
		NOT EXISTS (SELECT 1 FROM trash_file t WHERE t.song_id = s.id AND t.main),
		`+songFavourites+`, `+songRatings+`, `+songPlays+`, `+songPlaylists+`
		FROM song s JOIN library l ON l.id = s.library_id LEFT JOIN album al ON al.id = s.album_id
		WHERE `+inTrash+` ORDER BY put_at DESC, s.path, s.id LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var d DeletedSong
		if err := rows.Scan(&d.ID, &d.Path, &d.Title, &d.Artist, &d.Album, &d.LibraryID, &d.Library, &d.Size,
			&d.Duplicate, &d.DeletedAt, &d.Waiting, &d.FileGone, &d.Held.Favourites, &d.Held.Ratings, &d.Held.Plays, &d.Held.Playlists); err != nil {
			return page, err
		}
		if d.Duplicate {
			d.Path = strings.TrimPrefix(d.Path, DuplicatesFolder+"/")
		}
		page.Songs = append(page.Songs, d)
	}
	return page, rows.Err()
}

const trashFileColumns = `t.path, t.from_path, t.library_id, l.path, t.kind, t.batch, t.song_id, t.main, t.moved_at`

func scanTrashFiles(rows *sql.Rows, err error) ([]TrashFile, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrashFile
	for rows.Next() {
		var f TrashFile
		if err := rows.Scan(&f.Path, &f.From, &f.LibraryID, &f.LibraryPath, &f.Kind, &f.Batch, &f.SongID,
			&f.Main, &f.MovedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// DeletedSongFiles are a deleted song's files in the trash, and the ones
// left in its folder when that went whole (a cover), which go back with
// it: those of the same deletion from the same folder, as one deletion
// can take several. ErrNotFound when the song is not deleted.
func (s *Store) DeletedSongFiles(ctx context.Context, id string) ([]TrashFile, error) {
	var there bool
	err := s.db.QueryRowContext(ctx, `SELECT `+inTrash+` FROM song s WHERE s.id = ?`, id).Scan(&there)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !there) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	files, err := scanTrashFiles(s.db.QueryContext(ctx, `SELECT `+trashFileColumns+`
		FROM trash_file t JOIN library l ON l.id = t.library_id
		WHERE t.song_id = ?1 OR (t.song_id = '' AND t.batch IN (SELECT batch FROM trash_file WHERE song_id = ?1 AND main))
		ORDER BY t.main DESC, t.path`, id))
	if err != nil || len(files) == 0 || !files[0].Main {
		return files, err
	}
	dir := filepath.Dir(files[0].From)
	own := files[:0]
	for _, f := range files {
		if f.SongID != "" || filepath.Dir(f.From) == dir {
			own = append(own, f)
		}
	}
	return own, nil
}

// RecordRestore takes a song's deletion back once the files restored are
// at their old place again (moves planned with PlanTrashMoves): its mark
// goes, and so do the files' records. It stays missing until the next scan
// finds it, which reads it in again as any song come back.
func (s *Store) RecordRestore(ctx context.Context, id string, restored []TrashFile) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE song SET deleted_at = 0 WHERE id = ?`, id); err != nil {
		return err
	}
	for _, f := range restored {
		if f.Main {
			if err := backInPlace(ctx, tx, id, f); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM trash_file WHERE path = ?`, f.Path); err != nil {
			return err
		}
		// The journal row of a move back is from the trash.
		if _, err := tx.ExecContext(ctx, `DELETE FROM trash_move WHERE from_path = ?`, f.Path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// backInPlace has a song be where its file is again: a duplicate's went along
// with it (setAside).
// Another missing song of that path gives it up: the file there is this one's.
// It stays a missing song, so its new path is none in the trash (setAsideSong).
func backInPlace(ctx context.Context, tx *sql.Tx, id string, f TrashFile) error {
	rel, err := filepath.Rel(f.LibraryPath, f.From)
	if err != nil {
		return err
	}
	at := tags.NFC(filepath.ToSlash(rel))
	if _, err := tx.ExecContext(ctx, `UPDATE song SET path = path || '.' || id
		WHERE library_id = ? AND path = ? AND id != ? AND missing = 1`, f.LibraryID, at, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE song SET path = ? WHERE id = ?`, at, id)
	return err
}

// DueTrash are the files put aside at or before before; all of them with
// all.
func (s *Store) DueTrash(ctx context.Context, before int64, all bool) ([]TrashFile, error) {
	return scanTrashFiles(s.db.QueryContext(ctx, `SELECT `+trashFileColumns+`
		FROM trash_file t JOIN library l ON l.id = t.library_id
		WHERE ?1 OR t.moved_at <= ?2 ORDER BY t.path`, all, before))
}

// ForgetTrashFiles drops the records of files deleted, or found gone.
func (s *Store) ForgetTrashFiles(ctx context.Context, paths []string) error {
	for _, p := range paths {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM trash_file WHERE path = ?`, p); err != nil {
			return err
		}
	}
	return nil
}

// RemoveEmptiedDeleted forgets for good the deleted songs whose files are
// gone from the trash: deleted at or before before, or any with all; and
// the duplicates whose files are, which have no history left. Like
// RemoveMissing it leaves a song with plays still to be sent, and answers
// how many went and how many wait.
func (s *Store) RemoveEmptiedDeleted(ctx context.Context, before int64, all bool) (removed, waiting int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	where := `((s.deleted_at != 0 AND (?1 OR s.deleted_at <= ?2))
			OR (s.missing = 1 AND ` + setAsideSong + `))
		AND NOT EXISTS (SELECT 1 FROM trash_file t WHERE t.song_id = s.id)`
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM song s WHERE `+where+` AND `+waitingPlay,
		all, before).Scan(&waiting); err != nil {
		return 0, 0, err
	}
	gone, err := stringColumn(ctx, tx, `SELECT s.id FROM song s WHERE `+where+` AND NOT `+waitingPlay, all, before)
	if err != nil || len(gone) == 0 {
		return 0, waiting, err
	}
	if err := removeSongs(ctx, tx, gone); err != nil {
		return 0, 0, err
	}
	return len(gone), waiting, tx.Commit()
}

// TrashSummary is how many files of a kind wait in the trash, and when the
// earliest of them was put there (Unix seconds, 0 for none).
func (s *Store) TrashSummary(ctx context.Context, kind string) (files int, earliest int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), COALESCE(min(moved_at), 0) FROM trash_file WHERE kind = ?`, kind).
		Scan(&files, &earliest)
	return files, earliest, err
}
