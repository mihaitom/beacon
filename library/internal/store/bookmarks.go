package store

import (
	"context"
	"time"
)

// Bookmark is a position an account keeps in a song.
type Bookmark struct {
	Song      *Song
	Position  int64 // milliseconds
	Comment   string
	ChangedBy string
	Created   int64 // Unix milliseconds
	Changed   int64
}

// SetBookmark keeps a position in a song the account may see, replacing
// one it had there.
func (s *Store) SetBookmark(ctx context.Context, userID, songID string, position int64, comment, changedBy string, libs Libraries) error {
	if _, err := s.Song(ctx, songID, libs); err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(ctx, `INSERT INTO bookmark (user_id, song_id, position, comment, changed_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, song_id) DO UPDATE SET position = excluded.position, comment = excluded.comment,
			changed_by = excluded.changed_by, updated_at = excluded.updated_at`,
		userID, songID, max(position, 0), comment, changedBy, now, now)
	return err
}

// DeleteBookmark takes the account's bookmark in a song away; none there
// is no error, as in Navidrome.
func (s *Store) DeleteBookmark(ctx context.Context, userID, songID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM bookmark WHERE user_id = ? AND song_id = ?`, userID, songID)
	return err
}

// Bookmarks are the account's bookmarks in songs it may see now, the
// latest changed first. One in a song gone missing stays, for when it
// comes back.
func (s *Store) Bookmarks(ctx context.Context, userID string, libs Libraries) ([]Bookmark, error) {
	cond, args := visibleSongs(libs)
	songs, err := s.songs(ctx, `s.id IN (SELECT song_id FROM bookmark WHERE user_id = ?) AND `+cond,
		append([]any{userID}, args...)...)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*Song, len(songs))
	for _, song := range songs {
		byID[song.ID] = song
	}
	rows, err := s.db.QueryContext(ctx, `SELECT song_id, position, comment, changed_by, created_at, updated_at
		FROM bookmark WHERE user_id = ? ORDER BY updated_at DESC, song_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bookmark{}
	for rows.Next() {
		var b Bookmark
		var id string
		if err := rows.Scan(&id, &b.Position, &b.Comment, &b.ChangedBy, &b.Created, &b.Changed); err != nil {
			return nil, err
		}
		if b.Song = byID[id]; b.Song != nil {
			out = append(out, b)
		}
	}
	return out, rows.Err()
}

// BookmarkPositions are the account's bookmark positions in the given
// songs, for their bookmarkPosition.
func (s *Store) BookmarkPositions(ctx context.Context, userID string, ids []string) (map[string]int64, error) {
	out := map[string]int64{}
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		args := []any{userID}
		for _, id := range ids[start:end] {
			args = append(args, id)
		}
		rows, err := s.db.QueryContext(ctx, `SELECT song_id, position FROM bookmark
			WHERE user_id = ? AND song_id IN (`+placeholders(end-start)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var position int64
			if err := rows.Scan(&id, &position); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = position
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
