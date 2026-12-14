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
				if _, err := tx.ExecContext(ctx, `DELETE FROM artist_info WHERE artist_id = ?`, a.id); err != nil {
					return err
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
			if _, err := tx.ExecContext(ctx, `INSERT INTO album (id, library_id, key, name, sort_name,
				order_name, album_artist, order_album_artist, version, compilation, mbz_album_id,
				mbz_release_group_id, year, original_year, release_year, original_date, release_date, genre,
				release_types, labels, moods, explicit_status, song_count, duration, size, cover_path,
				cover_song_id, cover_version, missing, created_at, updated_at)
				VALUES (?, ?, `+placeholders(29)+`)`,
				append([]any{a.id, c.libraryID}, albumValues(a, addedAt(a.created, now), now)...)...); err != nil {
				return err
			}
		} else if !sameAlbum(old, a) {
			if _, err := tx.ExecContext(ctx, `UPDATE album SET key = ?, name = ?, sort_name = ?,
				order_name = ?, album_artist = ?, order_album_artist = ?, version = ?, compilation = ?,
				mbz_album_id = ?, mbz_release_group_id = ?, year = ?, original_year = ?, release_year = ?,
				original_date = ?, release_date = ?, genre = ?, release_types = ?, labels = ?, moods = ?,
				explicit_status = ?, song_count = ?, duration = ?, size = ?, cover_path = ?,
				cover_song_id = ?, cover_version = ?, missing = ?, updated_at = ?
				WHERE id = ?`, append(albumValues(a, now, 0)[:27], now, a.id)...); err != nil {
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
	// missing song still points at them (it may come back, and phase 3's
	// favourites hang on them); gone otherwise.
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
	if err := tx.Commit(); err != nil {
		return err
	}
	// Fresh statistics for the query planner once the tables have grown;
	// cheap when nothing changed much.
	_, err = s.db.ExecContext(ctx, `PRAGMA optimize`)
	return err
}

// albumValues are an album's columns from key to updated_at, in the order
// both statements above list them.
func albumValues(a *albumRow, created, updated int64) []any {
	return []any{
		a.key, a.name, a.sortName, a.orderName, a.albumArtist, a.orderAlbumArtist, a.version,
		a.compilation, a.mbzAlbumID, a.mbzReleaseGroupID, a.year, a.originalYear, a.releaseYear,
		a.originalDate, a.releaseDate, a.genre, a.releaseTypes, a.labels, a.moods, a.explicitStatus,
		a.songCount, a.duration, a.size, a.coverPath, a.coverSongID, a.coverVersion, a.missing,
		created, updated,
	}
}

func sameAlbum(x, y *albumRow) bool {
	return x.key == y.key && x.name == y.name && x.sortName == y.sortName && x.orderName == y.orderName &&
		x.albumArtist == y.albumArtist && x.orderAlbumArtist == y.orderAlbumArtist && x.version == y.version &&
		x.compilation == y.compilation && x.mbzAlbumID == y.mbzAlbumID &&
		x.mbzReleaseGroupID == y.mbzReleaseGroupID && x.year == y.year && x.originalYear == y.originalYear &&
		x.releaseYear == y.releaseYear && x.originalDate == y.originalDate && x.releaseDate == y.releaseDate &&
		x.genre == y.genre && x.releaseTypes == y.releaseTypes && x.labels == y.labels && x.moods == y.moods &&
		x.explicitStatus == y.explicitStatus && x.songCount == y.songCount && x.duration == y.duration &&
		x.size == y.size && x.coverPath == y.coverPath && x.coverSongID == y.coverSongID &&
		x.coverVersion == y.coverVersion && x.missing == y.missing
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

func (s *Store) idSet(ctx context.Context, query string, args ...any) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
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
