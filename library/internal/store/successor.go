package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// ErrSuccessorGone refuses a takeover by a song that is not there (any
// more): unknown, or missing itself.
var ErrSuccessorGone = errors.New("store: the successor is not there")

// MissingCandidate is a missing song as the duplicate search would see it,
// and since when it is missing (Unix seconds). ErrNotFound when it is
// unknown or there again.
func (s *Store) MissingCandidate(ctx context.Context, id string) (DuplicateCandidate, int64, error) {
	var c DuplicateCandidate
	var since int64
	err := s.db.QueryRowContext(ctx, `SELECT s.id, s.library_id, l.path, s.path, s.suffix, s.bitrate,
		s.size, s.mtime, s.duration, s.artist, s.title, s.mbz_recording_id, s.missing_since
		FROM song s JOIN library l ON l.id = s.library_id WHERE s.id = ? AND `+lostSong, id).
		Scan(&c.ID, &c.LibraryID, &c.LibraryPath, &c.Path, &c.Suffix, &c.Bitrate, &c.Size, &c.Mtime,
			&c.Duration, &c.Artist, &c.Title, &c.Recording, &since)
	if errors.Is(err, sql.ErrNoRows) {
		return c, 0, ErrNotFound
	}
	return c, since, err
}

// MissingCandidates are every missing song as the duplicate search would
// see it, for the fingerprints it keeps of them.
func (s *Store) MissingCandidates(ctx context.Context) ([]DuplicateCandidate, error) {
	return s.candidates(ctx, lostSong)
}

// SongsAddedSince are the present songs first scanned at or after since
// (Unix seconds).
func (s *Store) SongsAddedSince(ctx context.Context, since int64) ([]DuplicateCandidate, error) {
	return s.candidates(ctx, `s.missing = 0 AND s.created_at >= ?`, since)
}

// CandidatesOf are these songs, to compare their quality.
func (s *Store) CandidatesOf(ctx context.Context, songs []string) ([]DuplicateCandidate, error) {
	return s.candidates(ctx, `s.id IN (SELECT value FROM json_each(?))`, jsonList(songs))
}

func (s *Store) candidates(ctx context.Context, where string, args ...any) ([]DuplicateCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.library_id, l.path, s.path, s.suffix, s.bitrate,
		s.size, s.mtime, s.duration, s.artist, s.title, s.mbz_recording_id, COALESCE(h.acoustid, '')
		FROM song s JOIN library l ON l.id = s.library_id
		LEFT JOIN song_sound h ON h.song_id = s.id AND h.sure AND abs(h.duration - s.duration) < 1 WHERE `+where+` ORDER BY s.library_id, s.path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DuplicateCandidate
	for rows.Next() {
		var c DuplicateCandidate
		if err := rows.Scan(&c.ID, &c.LibraryID, &c.LibraryPath, &c.Path, &c.Suffix, &c.Bitrate,
			&c.Size, &c.Mtime, &c.Duration, &c.Artist, &c.Title, &c.Recording, &c.Sound); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// PresentSongs are the given songs that are there, in the order given,
// with what the accounts keep about each.
func (s *Store) PresentSongs(ctx context.Context, ids []string) ([]DuplicateSong, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	return scanDuplicateSongs(s.db.QueryContext(ctx, `SELECT `+duplicateSongColumns+`
		FROM json_each(?) j JOIN song s ON s.id = j.value JOIN library l ON l.id = s.library_id
		WHERE s.missing = 0 ORDER BY j.key`, string(list)))
}

// FindPresentSongs are at most limit present songs with each word in their
// title, artist, album or path, ordered by artist, album and title.
func (s *Store) FindPresentSongs(ctx context.Context, words []string, limit int) ([]DuplicateSong, error) {
	where := []string{`s.missing = 0`}
	var args []any
	for _, w := range words {
		where = append(where, `(s.title LIKE ? ESCAPE '\' OR s.artist LIKE ? ESCAPE '\'
			OR s.album LIKE ? ESCAPE '\' OR s.path LIKE ? ESCAPE '\')`)
		like := "%" + likeEscape(w) + "%"
		args = append(args, like, like, like, like)
	}
	return scanDuplicateSongs(s.db.QueryContext(ctx, `SELECT `+duplicateSongColumns+`
		FROM song s JOIN library l ON l.id = s.library_id WHERE `+strings.Join(where, " AND ")+`
		ORDER BY s.artist, s.album, s.disc, s.track, s.title, s.id LIMIT ?`, append(args, limit)...))
}

// LosingReach are the accounts, by name, that can see a song of library
// from but none of library to: the history a song of from hands to one of
// to is out of their reach.
func (s *Store) LosingReach(ctx context.Context, from, to int64) ([]string, error) {
	if from == to {
		return []string{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT u.username FROM user u
		JOIN user_library a ON a.user_id = u.id AND a.library_id = ?
		WHERE NOT EXISTS (SELECT 1 FROM user_library b WHERE b.user_id = u.id AND b.library_id = ?)
		ORDER BY u.username COLLATE NOCASE`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// TakeOver hands a missing song's history to a present song, as resolving
// duplicates does, for a file the scan could not recognise as the same
// (moved and re-encoded or re-tagged at once). In one transaction: every
// account's favourites, ratings, plays, bookmarks, playlist and queue
// places go to it, the marks of an album left with no song there go to
// its album, the missing song is removed, and the decision is kept for
// connect to carry its own plays. Unlike RemoveMissing it does not wait for
// plays still to be sent: they go over too, and are sent as plays of the
// new file, with its tags, as a resolved duplicate's are.
func (s *Store) TakeOver(ctx context.Context, missingID string, successor DuplicateSong) error {
	// Read before the transaction, which holds the writer.
	shown, err := s.resolutionTags(ctx, successor.ID)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var missing bool
	err = tx.QueryRowContext(ctx, `SELECT missing AND deleted_at = 0 FROM song WHERE id = ?`, missingID).Scan(&missing)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !missing) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT missing FROM song WHERE id = ?`, successor.ID).Scan(&missing)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && missing) {
		return ErrSuccessorGone
	}
	if err != nil {
		return err
	}
	var moving bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM duplicate_move WHERE song_id IN (?, ?))`,
		missingID, successor.ID).Scan(&moving); err != nil {
		return err
	}
	if moving {
		return ErrMoving
	}
	var emptied []string
	if successor.AlbumID != "" {
		if emptied, err = albumsLeftEmpty(ctx, tx, []string{missingID}, successor.AlbumID); err != nil {
			return err
		}
	}
	if err := carrySong(ctx, tx, missingID, successor.ID); err != nil {
		return err
	}
	for _, album := range emptied {
		if err := carryAnnotations(ctx, tx, "album", album, successor.AlbumID); err != nil {
			return err
		}
	}
	if err := recordResolution(ctx, tx, successor, shown, []string{missingID}); err != nil {
		return err
	}
	if err := removeSongs(ctx, tx, []string{missingID}); err != nil {
		return err
	}
	return tx.Commit()
}
