package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// The kinds of item an account marks.
const (
	ItemSong   = "song"
	ItemAlbum  = "album"
	ItemArtist = "artist"
)

// Annotation is what one account has marked an item with.
type Annotation struct {
	// StarredAt is Unix milliseconds; 0 when not a favourite.
	StarredAt int64
	// Rating is 1 to 5; 0 for none.
	Rating int
	// AverageRating is every account's rating averaged, to two places, as
	// Navidrome; 0 when nobody rated it.
	AverageRating float64
	// PlayCount is how often it was played, PlayedAt the latest play in
	// Unix milliseconds; 0 for never.
	PlayCount int64
	PlayedAt  int64
}

// ItemType says what an id is: a song, album or artist the user may see.
func (s *Store) ItemType(ctx context.Context, id string, libs Libraries) (string, error) {
	if _, err := s.Song(ctx, id, libs); err == nil {
		return ItemSong, nil
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	in, args := libs.clause("library_id")
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM album WHERE id = ? AND missing = 0 AND `+in,
		append([]any{id}, args...)...).Scan(&n); err != nil {
		return "", err
	}
	if n > 0 {
		return ItemAlbum, nil
	}
	if _, _, err := s.Artist(ctx, id, libs); err == nil {
		return ItemArtist, nil
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	return "", ErrNotFound
}

// Star marks items as favourites, or takes the mark away. A favourite
// starred again keeps the time it was first starred.
func (s *Store) Star(ctx context.Context, userID, itemType string, ids []string, on bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	for _, id := range ids {
		if on {
			_, err = tx.ExecContext(ctx, `INSERT INTO annotation (user_id, item_type, item_id, starred_at) VALUES (?, ?, ?, ?)
				ON CONFLICT DO UPDATE SET starred_at = COALESCE(starred_at, excluded.starred_at)`, userID, itemType, id, now)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE annotation SET starred_at = NULL
				WHERE user_id = ? AND item_type = ? AND item_id = ?`, userID, itemType, id)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetRating rates an item, 1 to 5; 0 takes the rating away.
func (s *Store) SetRating(ctx context.Context, userID, itemType, id string, rating int) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO annotation (user_id, item_type, item_id, rating) VALUES (?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET rating = excluded.rating`, userID, itemType, id, rating)
	return err
}

// ArtistRoles says per artist whether it is an album artist and whether
// songs credit it, in the libraries given and among what is not missing.
func (s *Store) ArtistRoles(ctx context.Context, ids []string, libs Libraries) (map[string][2]bool, error) {
	out := map[string][2]bool{}
	inAlbums, albumArgs := libs.clause("al.library_id")
	inSongs, songArgs := libs.clause("s.library_id")
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		args := append(append([]any{}, albumArgs...), songArgs...)
		for _, id := range ids[start:end] {
			args = append(args, id)
		}
		rows, err := s.db.QueryContext(ctx, `SELECT ar.id,
			EXISTS (SELECT 1 FROM album_artist aa JOIN album al ON al.id = aa.album_id
				WHERE aa.artist_id = ar.id AND al.missing = 0 AND `+inAlbums+`),
			EXISTS (SELECT 1 FROM song_artist sa JOIN song s ON s.id = sa.song_id
				WHERE sa.artist_id = ar.id AND s.missing = 0 AND `+inSongs+`)
			FROM artist ar WHERE ar.id IN (`+placeholders(end-start)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var roles [2]bool
			if err := rows.Scan(&id, &roles[0], &roles[1]); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = roles
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// annotationsQuery reads n items' rows of every account, through
// annotation_by_item: the account's own marks and everyone's average.
func annotationsQuery(n int) string {
	return `SELECT item_id,
		max(CASE WHEN user_id = ? THEN starred_at END),
		coalesce(max(CASE WHEN user_id = ? THEN rating END), 0),
		coalesce(max(CASE WHEN user_id = ? THEN play_count END), 0),
		max(CASE WHEN user_id = ? THEN played_at END),
		coalesce(round(avg(CASE WHEN rating > 0 THEN rating END), 2), 0)
		FROM annotation WHERE item_type = ? AND item_id IN (` + placeholders(n) + `)
		GROUP BY item_id`
}

// Annotations are an account's marks on the items, and their average
// rating, by id; an item without any is not in the map.
func (s *Store) Annotations(ctx context.Context, userID, itemType string, ids []string) (map[string]Annotation, error) {
	out := map[string]Annotation{}
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		args := []any{userID, userID, userID, userID, itemType}
		for _, id := range ids[start:end] {
			args = append(args, id)
		}
		rows, err := s.db.QueryContext(ctx, annotationsQuery(end-start), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var starred, played sql.NullInt64
			var a Annotation
			if err := rows.Scan(&id, &starred, &a.Rating, &a.PlayCount, &played, &a.AverageRating); err != nil {
				rows.Close()
				return nil, err
			}
			a.StarredAt, a.PlayedAt = starred.Int64, played.Int64
			if a != (Annotation{}) {
				out[id] = a
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// starredFilter narrows a query to an account's favourites of a kind, the
// latest first; column is the item's id.
func starredFilter(column, userID, itemType string) (where, order string, args []any) {
	where = column + ` IN (SELECT item_id FROM annotation WHERE user_id = ? AND item_type = ? AND starred_at IS NOT NULL)`
	order = `(SELECT starred_at FROM annotation WHERE user_id = ? AND item_type = ? AND item_id = ` + column + `) DESC`
	return where, order, []any{userID, itemType}
}

// StarredSongs are an account's favourite songs it may see, the latest
// first.
func (s *Store) StarredSongs(ctx context.Context, userID string, libs Libraries) ([]*Song, error) {
	in, args := libs.clause("s.library_id")
	where, order, a := starredFilter("s.id", userID, ItemSong)
	args = append(append(args, a...), a...)
	return s.songs(ctx, `s.missing = 0 AND `+in+` AND `+where+` ORDER BY `+order+`, s.id`, args...)
}

// StarredArtists are an account's favourite artists it may see, the latest
// first.
func (s *Store) StarredArtists(ctx context.Context, userID string, libs Libraries) ([]*Artist, error) {
	in, args := libs.clause("al.library_id")
	where, order, a := starredFilter("ar.id", userID, ItemArtist)
	args = append(append(args, a...), a...)
	artists, err := s.artists(ctx, `SELECT ar.id, ar.name, ar.sort_name, ar.order_name, ar.mbz_artist_id, count(*), ''
		FROM artist ar JOIN album_artist aa ON aa.artist_id = ar.id JOIN album al ON al.id = aa.album_id
		WHERE al.missing = 0 AND `+in+` AND `+where+` GROUP BY ar.id ORDER BY `+order+`, ar.id`, args...)
	if err != nil {
		return nil, err
	}
	return artists, s.artistCovers(ctx, artists, libs)
}
