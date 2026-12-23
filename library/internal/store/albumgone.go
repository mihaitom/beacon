package store

import (
	"context"
	"database/sql"
	"time"
)

// goneKept is how long an album that became part of another is remembered:
// as long as a change to tags can be undone.
const goneKept = 30 * 24 * time.Hour

// albumsGone are the ids of a library's albums remembered, by their keys.
func (s *Store) albumsGone(ctx context.Context, libraryID int64) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, album_id FROM album_gone
		WHERE library_id = ? AND gone_at > ? AND album_id NOT IN (SELECT id FROM album)`,
		libraryID, time.Now().Add(-goneKept).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, id string
		if err := rows.Scan(&key, &id); err != nil {
			return nil, err
		}
		out[key] = id
	}
	return out, rows.Err()
}

// rememberGone keeps an album's key and marks before they go to another.
func rememberGone(ctx context.Context, tx *sql.Tx, libraryID int64, key string, m markMove) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM album_gone WHERE album_id = ?1 OR (library_id = ?2 AND key = ?3)`,
		m.from, libraryID, key); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO album_gone (album_id, library_id, key, into_id, gone_at) VALUES (?, ?, ?, ?, ?)`,
		m.from, libraryID, key, m.to, time.Now().Unix()); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO album_gone_mark (album_id, user_id, starred_at, rating, play_count, played_at,
			into_starred_at, into_rating, into_played_at)
		SELECT a.item_id, a.user_id, a.starred_at, a.rating, a.play_count, a.played_at,
			b.starred_at, coalesce(b.rating, 0), b.played_at
		FROM annotation a LEFT JOIN annotation b ON b.user_id = a.user_id AND b.item_type = a.item_type AND b.item_id = ?2
		WHERE a.item_type = 'album' AND a.item_id = ?1`, m.from, m.to)
	return err
}

// bringBack gives an album that is there again its marks, and takes from the
// one it was part of what it had only from this one. What an account has said
// about that one since stays.
func bringBack(ctx context.Context, tx *sql.Tx, id string) error {
	for _, q := range []string{
		`UPDATE annotation SET
			starred_at = CASE WHEN annotation.starred_at = g.starred_at THEN g.into_starred_at ELSE annotation.starred_at END,
			rating = CASE WHEN g.into_rating = 0 AND annotation.rating = g.rating THEN 0 ELSE annotation.rating END,
			play_count = max(annotation.play_count - g.play_count, 0),
			played_at = CASE WHEN annotation.played_at = g.played_at THEN g.into_played_at ELSE annotation.played_at END
		FROM album_gone_mark g JOIN album_gone o ON o.album_id = g.album_id
		WHERE g.album_id = ?1 AND annotation.item_type = 'album' AND annotation.item_id = o.into_id
			AND annotation.user_id = g.user_id`,
		`INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating, play_count, played_at)
		SELECT user_id, 'album', album_id, starred_at, rating, play_count, played_at FROM album_gone_mark WHERE album_id = ?1
		ON CONFLICT (user_id, item_type, item_id) DO NOTHING`,
		`DELETE FROM album_gone WHERE album_id = ?1`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}
