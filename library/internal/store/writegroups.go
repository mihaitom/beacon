package store

import (
	"context"
	"database/sql"
	"slices"
	"time"
)

type groupChange struct {
	libraryID      int64
	songs          []*groupSong
	oldAlbums      []*albumRow
	newAlbums      map[string]*albumRow
	oldArtists     map[string]*artistRow
	newArtists     []artistRow
	songAlbum      map[string]string   // present song -> album id
	songArtists    map[string][]string // present song -> artist ids, in order
	oldSongArtists map[string][]string
	albumMarks     []markMove
	artistMarks    []markMove
	albumsBack     []string // ids of albums that were part of another
}

// writeGroups writes a regroup's result in one transaction, touching only
// the rows that differ: most scans change nothing, and rewriting every
// link would hold the write lock for the whole library each time.
func (s *Store) writeGroups(ctx context.Context, c groupChange) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()

	// Artists first: albums and songs link to them.
	for _, a := range c.newArtists {
		old, ok := c.oldArtists[a.id]
		switch {
		case !ok:
			if _, err := tx.ExecContext(ctx, `INSERT INTO artist
				(id, key, name, sort_name, order_name, mbz_artist_id, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				a.id, a.key, a.name, a.sortName, a.orderName, a.mbid, now, now); err != nil {
				return err
			}
		case old.key != a.key || old.name != a.name || old.sortName != a.sortName ||
			old.orderName != a.orderName || old.mbid != a.mbid:
			if _, err := tx.ExecContext(ctx, `UPDATE artist SET key = ?, name = ?, sort_name = ?,
				order_name = ?, mbz_artist_id = ?, updated_at = ? WHERE id = ?`,
				a.key, a.name, a.sortName, a.orderName, a.mbid, now, a.id); err != nil {
				return err
			}
			// What was looked up by the old name or id is asked again.
			if old.name != a.name || old.mbid != a.mbid {
				for _, table := range []string{"artist_info", "artist_fanart"} {
					if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE artist_id = ?`, a.id); err != nil {
						return err
					}
				}
			}
		default:
			continue
		}
		if err := writeFTS(ctx, tx, "artist", a.id, `INSERT INTO artist_fts (rowid, name) VALUES (?, ?)`, a.name); err != nil {
			return err
		}
	}

	oldAlbumByID := map[string]*albumRow{}
	for _, a := range c.oldAlbums {
		oldAlbumByID[a.id] = a
	}
	for id, a := range c.newAlbums {
		old, ok := oldAlbumByID[id]
		if !ok {
			args := append([]any{a.id, c.libraryID}, albumValues(a)...)
			if _, err := tx.ExecContext(ctx, insertAlbum, append(args, addedAt(a.created, now), now)...); err != nil {
				return err
			}
		} else if !sameAlbum(old, a) {
			if _, err := tx.ExecContext(ctx, updateAlbum, append(albumValues(a), now, a.id)...); err != nil {
				return err
			}
		}
		if !ok || old.name != a.name || old.albumArtist != a.albumArtist || old.searchText != a.searchText {
			if err := writeFTS(ctx, tx, "album", a.id, `INSERT INTO album_fts (rowid, name, artist) VALUES (?, ?, ?)`,
				a.name+" "+a.searchText, a.albumArtist); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE album SET search_text = ? WHERE id = ?`, a.searchText, a.id); err != nil {
				return err
			}
		}
		if !ok || !slices.Equal(old.artistIDs, a.artistIDs) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM album_artist WHERE album_id = ?`, a.id); err != nil {
				return err
			}
			for pos, artistID := range a.artistIDs {
				if _, err := tx.ExecContext(ctx, `INSERT INTO album_artist (album_id, artist_id, position)
					VALUES (?, ?, ?)`, a.id, artistID, pos); err != nil {
					return err
				}
			}
		}
	}

	for _, sg := range c.songs {
		if id := c.songAlbum[sg.id]; id != sg.albumID {
			if _, err := tx.ExecContext(ctx, `UPDATE song SET album_id = ? WHERE id = ?`, id, sg.id); err != nil {
				return err
			}
		}
		if ids := c.songArtists[sg.id]; !slices.Equal(ids, c.oldSongArtists[sg.id]) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM song_artist WHERE song_id = ?`, sg.id); err != nil {
				return err
			}
			for pos, artistID := range ids {
				if _, err := tx.ExecContext(ctx, `INSERT INTO song_artist (song_id, artist_id, position)
					VALUES (?, ?, ?)`, sg.id, artistID, pos); err != nil {
					return err
				}
			}
		}
	}

	// Albums no present song belongs to: kept, marked missing, while a
	// missing song still points at them (it may come back, and favourites
	// hang on them); gone otherwise.
	for _, old := range c.oldAlbums {
		if _, ok := c.newAlbums[old.id]; ok {
			continue
		}
		var held int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM song WHERE album_id = ?`, old.id).Scan(&held); err != nil {
			return err
		}
		if held > 0 {
			if !old.missing {
				if _, err := tx.ExecContext(ctx, `UPDATE album SET missing = 1, updated_at = ? WHERE id = ?`, now, old.id); err != nil {
					return err
				}
			}
			continue
		}
		if err := deleteFTS(ctx, tx, "album", old.id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM album WHERE id = ?`, old.id); err != nil {
			return err
		}
	}

	if err := deleteOrphanArtists(ctx, tx); err != nil {
		return err
	}
	// Last, when it shows what is still there: that keeps its marks.
	for _, id := range c.albumsBack {
		if err := bringBack(ctx, tx, id); err != nil {
			return err
		}
	}
	for _, m := range c.albumMarks {
		if _, still := c.newAlbums[m.from]; still {
			continue
		}
		if err := rememberGone(ctx, tx, c.libraryID, oldAlbumByID[m.from].key, m); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM album_gone WHERE gone_at <= ?`, time.Now().Add(-goneKept).Unix()); err != nil {
		return err
	}
	if err := followMarks(ctx, tx, ItemAlbum, c.albumMarks); err != nil {
		return err
	}
	if err := followMarks(ctx, tx, ItemArtist, c.artistMarks); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Fresh statistics for the query planner once the tables have grown;
	// cheap when nothing changed much.
	_, err = s.db.ExecContext(ctx, `PRAGMA optimize`)
	return err
}

// writeFTS replaces a row's search entry; table is "album" or "artist".
func writeFTS(ctx context.Context, tx *sql.Tx, table, id, insert string, values ...any) error {
	if err := deleteFTS(ctx, tx, table, id); err != nil {
		return err
	}
	var rowid int64
	if err := tx.QueryRowContext(ctx, `SELECT rowid FROM `+table+` WHERE id = ?`, id).Scan(&rowid); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, insert, append([]any{rowid}, values...)...)
	return err
}

func deleteFTS(ctx context.Context, tx *sql.Tx, table, id string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM `+table+`_fts WHERE rowid = (SELECT rowid FROM `+table+` WHERE id = ?)`, id)
	return err
}

// followMarks gives the marks of albums or artists to those that took their
// place. One that is gone hands over everything. One still there, for a
// missing song or another library, shares its favourites and ratings and
// keeps all it has: its plays were counted there, and adding them here too
// would count them twice once the two become one.
func followMarks(ctx context.Context, tx *sql.Tx, itemType string, moves []markMove) error {
	for _, m := range moves {
		var there bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM `+itemType+` WHERE id = ?)`, m.from).Scan(&there); err != nil {
			return err
		}
		if there {
			if err := shareMarks(ctx, tx, itemType, m); err != nil {
				return err
			}
			continue
		}
		if err := carryAnnotations(ctx, tx, itemType, m.from, m.to); err != nil {
			return err
		}
		// What an account moved in from another server stands for the new
		// one from now on, or moving in again would count its plays twice.
		if _, err := tx.ExecContext(ctx, `UPDATE move_in_taken SET item_id = ? WHERE kind = ? AND item_id = ?`,
			m.to, itemType, m.from); err != nil {
			return err
		}
	}
	return nil
}

// shareMarks copies every account's favourite and rating, merged as
// carryAnnotations does.
func shareMarks(ctx context.Context, tx *sql.Tx, itemType string, m markMove) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating)
		SELECT user_id, item_type, ?3, starred_at, rating FROM annotation
		WHERE item_type = ?1 AND item_id = ?2 AND (starred_at IS NOT NULL OR rating > 0)
		ON CONFLICT (user_id, item_type, item_id) DO UPDATE SET
			starred_at = min(coalesce(annotation.starred_at, excluded.starred_at),
				coalesce(excluded.starred_at, annotation.starred_at)),
			rating = CASE WHEN annotation.rating > 0 THEN annotation.rating ELSE excluded.rating END`,
		itemType, m.from, m.to)
	return err
}

// deleteOrphanArtists removes the artists nothing credits any more.
func deleteOrphanArtists(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT rowid FROM artist WHERE
		id NOT IN (SELECT artist_id FROM song_artist) AND id NOT IN (SELECT artist_id FROM album_artist)`)
	if err != nil {
		return err
	}
	var orphans []int64
	for rows.Next() {
		var rowid int64
		if err := rows.Scan(&rowid); err != nil {
			rows.Close()
			return err
		}
		orphans = append(orphans, rowid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, rowid := range orphans {
		if _, err := tx.ExecContext(ctx, `DELETE FROM artist_fts WHERE rowid = ?`, rowid); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM artist WHERE rowid = ?`, rowid); err != nil {
			return err
		}
	}
	return nil
}
