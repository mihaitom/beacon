package store

import (
	"context"
	"database/sql"
	"slices"
	"time"
)

// goneKept is how long an album or artist that is gone is remembered, and
// which songs left it: as long as a change to tags can be undone.
const goneKept = 30 * 24 * time.Hour

func goneSince() int64 { return time.Now().Add(-goneKept).Unix() }

// remembered are the ids of what is gone, by key: a library's albums, or
// with 0 the artists, which are every library's.
func (s *Store) remembered(ctx context.Context, itemType string, libraryID int64) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, item_id FROM mark_gone
		WHERE item_type = ? AND coalesce(library_id, 0) = ? AND gone_at > ? AND item_id NOT IN (SELECT id FROM `+itemType+`)`,
		itemType, libraryID, goneSince())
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

// leaving is a song that left an album or artist.
type leaving struct{ item, song, into string }

// songsLeft are the present songs that left these items earlier.
func (s *Store) songsLeft(ctx context.Context, itemType string, items []string) ([]leaving, error) {
	if len(items) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT l.item_id, l.song_id, l.into_id FROM mark_left l JOIN song s ON s.id = l.song_id
		WHERE l.item_type = ? AND l.item_id IN (SELECT value FROM json_each(?)) AND l.left_at > ? AND s.missing = 0`,
		itemType, mustJSON(items), goneSince())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []leaving
	for rows.Next() {
		var l leaving
		if err := rows.Scan(&l.item, &l.song, &l.into); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// returning are those of the remembered that get back a song which left
// them: these are what they were, while another of the same key may only be
// called alike. songs has a key's songs.
func (s *Store) returning(ctx context.Context, itemType string, remembered map[string]string,
	existing func(key string) string, songs map[string][]string) (map[string]string, error) {
	keyOf := map[string]string{}
	var items []string
	for key, id := range remembered {
		if len(songs[key]) > 0 && existing(key) == "" {
			keyOf[id] = key
			items = append(items, id)
		}
	}
	left, err := s.songsLeft(ctx, itemType, items)
	if err != nil {
		return nil, err
	}
	leftIt := map[leaving]bool{}
	for _, l := range left {
		leftIt[leaving{item: l.item, song: l.song}] = true
	}
	out := map[string]string{}
	for id, key := range keyOf {
		if slices.ContainsFunc(songs[key], func(song string) bool { return leftIt[leaving{item: id, song: song}] }) {
			out[key] = id
		}
	}
	return out, nil
}

// noteLeft records which songs left an album or artist, and forgets it of
// those that are back.
func noteLeft(ctx context.Context, tx *sql.Tx, itemType string, left, back []leaving) error {
	for _, l := range back {
		if _, err := tx.ExecContext(ctx, `DELETE FROM mark_left WHERE item_type = ? AND item_id = ? AND song_id = ?`,
			itemType, l.item, l.song); err != nil {
			return err
		}
	}
	now := time.Now().Unix()
	for _, l := range left {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO mark_left (item_type, item_id, song_id, into_id, left_at)
			VALUES (?, ?, ?, ?, ?)`, itemType, l.item, l.song, l.into, now); err != nil {
			return err
		}
	}
	return nil
}

// forgetGone drops what is past its time.
func forgetGone(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{
		`DELETE FROM mark_gone WHERE gone_at <= ?`,
		`DELETE FROM mark_left WHERE left_at <= ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, goneSince()); err != nil {
			return err
		}
	}
	return nil
}

// rememberGone keeps an item's key and marks before they go to another, if
// they do. libraryID is 0 for an artist.
func rememberGone(ctx context.Context, tx *sql.Tx, itemType string, libraryID int64, key string, m markMove) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM mark_gone WHERE item_type = ?1
		AND (item_id = ?2 OR (coalesce(library_id, 0) = ?3 AND key = ?4))`,
		itemType, m.from, libraryID, key); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO mark_gone (item_type, item_id, library_id, key, into_id, gone_at)
		VALUES (?, ?, nullif(?, 0), ?, ?, ?)`,
		itemType, m.from, libraryID, key, m.to, time.Now().Unix()); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO mark_gone_by (item_type, item_id, user_id, starred_at, rating, play_count, played_at,
			into_starred_at, into_rating, into_played_at)
		SELECT a.item_type, a.item_id, a.user_id, a.starred_at, a.rating, a.play_count, a.played_at,
			b.starred_at, coalesce(b.rating, 0), b.played_at
		FROM annotation a LEFT JOIN annotation b ON b.user_id = a.user_id AND b.item_type = a.item_type AND b.item_id = ?3
		WHERE a.item_type = ?1 AND a.item_id = ?2`, itemType, m.from, m.to)
	return err
}

// bringBack gives an album or artist that is there again its marks, and takes
// from the one they went to what it had only from this one. What an account
// has said about that one since stays.
func bringBack(ctx context.Context, tx *sql.Tx, itemType, id string) error {
	for _, q := range []string{
		`UPDATE annotation SET
			starred_at = CASE WHEN annotation.starred_at = g.starred_at THEN g.into_starred_at ELSE annotation.starred_at END,
			rating = CASE WHEN g.into_rating = 0 AND annotation.rating = g.rating THEN 0 ELSE annotation.rating END,
			play_count = max(annotation.play_count - g.play_count, 0),
			played_at = CASE WHEN annotation.played_at = g.played_at THEN g.into_played_at ELSE annotation.played_at END
		FROM mark_gone_by g JOIN mark_gone o ON o.item_type = g.item_type AND o.item_id = g.item_id
		WHERE g.item_type = ?1 AND g.item_id = ?2 AND annotation.item_type = ?1 AND annotation.item_id = o.into_id
			AND annotation.user_id = g.user_id`,
		`INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating, play_count, played_at)
		SELECT user_id, item_type, item_id, starred_at, rating, play_count, played_at FROM mark_gone_by
		WHERE item_type = ?1 AND item_id = ?2
		ON CONFLICT (user_id, item_type, item_id) DO NOTHING`,
		`DELETE FROM mark_gone WHERE item_type = ?1 AND item_id = ?2`,
	} {
		if _, err := tx.ExecContext(ctx, q, itemType, id); err != nil {
			return err
		}
	}
	return nil
}
