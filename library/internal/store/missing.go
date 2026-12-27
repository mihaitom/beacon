package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// MissingSong is a song whose file a scan no longer found. It keeps its
// id, marks and places until it comes back, or until an administrator
// removes it for good.
type MissingSong struct {
	ID, Path, Title, Artist, Album string
	LibraryID                      int64
	Library                        string
	Size                           int64
	MissingSince                   int64 // Unix seconds
	// Waiting is a song with plays not yet sent on (to Beacon's play
	// history or a scrobbling service): removing it would send them
	// without a title, so it is kept until they went.
	Waiting bool
	Held    Held
}

// Held is what the accounts keep about songs, over all of them: what a
// removal takes along.
type Held struct {
	Favourites int
	Ratings    int
	Plays      int
	Playlists  int
}

// MissingPage is a page of missing songs and what holds for all of them.
type MissingPage struct {
	Songs []MissingSong
	Total int
	// Of Total, the songs that wait for their plays to be sent on.
	Waiting int
	// Over the songs a removal of all would take, the waiting ones left out.
	Removable Held
}

// waitingPlay is a condition on song s: a play of it is still to be sent.
const waitingPlay = `EXISTS (SELECT 1 FROM play p WHERE p.song_id = s.id
	AND (p.for_connect = 1 OR p.id IN (SELECT play_id FROM scrobble_queue)))`

// setAsideSong is a condition on song s: it was a duplicate or lost to a
// better copy, and its file waits in the duplicates folder. It counts as
// missing so that nothing plays it, but nobody has to look for it.
const setAsideSong = `s.path LIKE '` + DuplicatesFolder + `/%'`

// lostSong is a condition on song s: missing, and not because Beacon moved
// its file away.
const lostSong = `s.missing = 1 AND s.deleted_at = 0 AND NOT ` + setAsideSong

// MissingSongs lists the missing songs, longest gone first, at most limit
// from offset. library 0 is every one.
func (s *Store) MissingSongs(ctx context.Context, library int64, offset, limit int) (MissingPage, error) {
	page := MissingPage{Songs: []MissingSong{}}
	where, args := lostSong, []any{}
	if library != 0 {
		where += ` AND s.library_id = ?`
		args = append(args, library)
	}
	removable := `CASE WHEN ` + waitingPlay + ` THEN 0 ELSE %s END`
	r := &page.Removable
	if err := s.db.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(`+waitingPlay+`), 0),
		COALESCE(sum(`+fmt.Sprintf(removable, songFavourites)+`), 0),
		COALESCE(sum(`+fmt.Sprintf(removable, songRatings)+`), 0),
		COALESCE(sum(`+fmt.Sprintf(removable, songPlays)+`), 0)
		FROM song s WHERE `+where, args...).
		Scan(&page.Total, &page.Waiting, &r.Favourites, &r.Ratings, &r.Plays); err != nil {
		return page, err
	}
	// A playlist holding several of them is one playlist.
	if err := s.db.QueryRowContext(ctx, `SELECT count(DISTINCT ps.playlist_id) FROM playlist_song ps
		JOIN song s ON s.id = ps.song_id WHERE `+where+` AND NOT `+waitingPlay, args...).Scan(&r.Playlists); err != nil {
		return page, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.path, s.title, s.artist, COALESCE(al.name, s.album),
		s.library_id, l.name, s.size, s.missing_since, `+waitingPlay+`,
		`+songFavourites+`, `+songRatings+`, `+songPlays+`, `+songPlaylists+`
		FROM song s JOIN library l ON l.id = s.library_id LEFT JOIN album al ON al.id = s.album_id
		WHERE `+where+` ORDER BY s.missing_since, s.path, s.id LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var m MissingSong
		if err := rows.Scan(&m.ID, &m.Path, &m.Title, &m.Artist, &m.Album, &m.LibraryID, &m.Library,
			&m.Size, &m.MissingSince, &m.Waiting,
			&m.Held.Favourites, &m.Held.Ratings, &m.Held.Plays, &m.Held.Playlists); err != nil {
			return page, err
		}
		page.Songs = append(page.Songs, m)
	}
	return page, rows.Err()
}

// MissingIDs are all missing songs, of one library unless it is 0.
func (s *Store) MissingIDs(ctx context.Context, library int64) ([]string, error) {
	return stringColumn(ctx, s.db, `SELECT s.id FROM song s WHERE `+lostSong+` AND (?1 = 0 OR s.library_id = ?1)`, library)
}

// ErrMoving refuses a removal while the duplicates resolver moves one of
// the songs: it is about to carry their history over.
var ErrMoving = errors.New("store: a song is being moved")

// RemoveMissing forgets missing songs for good: the given ones, or with
// all every one (of library, unless 0); no ids without all is none.
// Their favourites, ratings and plays go, they leave playlists and
// queues, and an album or artist left with no song at all goes too, with
// its marks. A song that is there again, or that has plays still to be
// sent, is left alone. It answers how many went and how many wait.
func (s *Store) RemoveMissing(ctx context.Context, ids []string, all bool, library int64) (removed, waiting int, err error) {
	if len(ids) == 0 && !all {
		return 0, 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	where, args := lostSong, []any{}
	if !all {
		// One JSON value rather than a placeholder each: any number of ids.
		list, err := json.Marshal(ids)
		if err != nil {
			return 0, 0, err
		}
		where += ` AND s.id IN (SELECT value FROM json_each(?))`
		args = append(args, string(list))
	}
	if library != 0 {
		where += ` AND s.library_id = ?`
		args = append(args, library)
	}
	var moving bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM song s WHERE `+where+`
		AND s.id IN (SELECT song_id FROM duplicate_move))`, args...).Scan(&moving); err != nil {
		return 0, 0, err
	}
	if moving {
		return 0, 0, ErrMoving
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM song s WHERE `+where+` AND `+waitingPlay, args...).Scan(&waiting); err != nil {
		return 0, 0, err
	}
	gone, err := stringColumn(ctx, tx, `SELECT s.id FROM song s WHERE `+where+` AND NOT `+waitingPlay, args...)
	if err != nil || len(gone) == 0 {
		return 0, waiting, err
	}
	if err := removeSongs(ctx, tx, gone); err != nil {
		return 0, 0, err
	}
	return len(gone), waiting, tx.Commit()
}

// removeSongs forgets songs for good: their favourites, ratings, plays
// and bookmarks go, they leave playlists, queues and duplicate groups, and
// an album or artist left with no song at all goes too, with its marks.
func removeSongs(ctx context.Context, tx *sql.Tx, gone []string) error {
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS removed_song (id TEXT PRIMARY KEY)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM removed_song`); err != nil {
		return err
	}
	for _, id := range gone {
		if _, err := tx.ExecContext(ctx, `INSERT INTO removed_song (id) VALUES (?)`, id); err != nil {
			return err
		}
	}
	if err := dropFromQueues(ctx, tx); err != nil {
		return err
	}
	albums, err := stringColumn(ctx, tx, `SELECT DISTINCT album_id FROM song WHERE id IN (SELECT id FROM removed_song) AND album_id != ''`)
	if err != nil {
		return err
	}
	// Clients cache a playlist by when it changed.
	if _, err := tx.ExecContext(ctx, `UPDATE playlist SET updated_at = ? WHERE id IN
		(SELECT playlist_id FROM playlist_song WHERE song_id IN (SELECT id FROM removed_song))`, time.Now().Unix()); err != nil {
		return err
	}
	for _, q := range []string{
		`DELETE FROM annotation WHERE item_type = 'song' AND item_id IN (SELECT id FROM removed_song)`,
		`DELETE FROM playlist_song WHERE song_id IN (SELECT id FROM removed_song)`,
		`DELETE FROM bookmark WHERE song_id IN (SELECT id FROM removed_song)`,
		`DELETE FROM play WHERE song_id IN (SELECT id FROM removed_song)`,
		// A group a removed song leaves with fewer than two, or without
		// the copy it suggests, is searched for again.
		`DELETE FROM duplicate_group WHERE id IN (SELECT group_id FROM duplicate_song WHERE song_id IN (SELECT id FROM removed_song))
			AND ((SELECT count(*) FROM duplicate_song d WHERE d.group_id = duplicate_group.id
				AND d.song_id NOT IN (SELECT id FROM removed_song)) < 2
			OR suggested IN (SELECT id FROM removed_song))`,
		`DELETE FROM duplicate_song WHERE song_id IN (SELECT id FROM removed_song)`,
		`DELETE FROM duplicate_apart WHERE song_a IN (SELECT id FROM removed_song) OR song_b IN (SELECT id FROM removed_song)`,
		`DELETE FROM song_fts WHERE rowid IN (SELECT rowid FROM song WHERE id IN (SELECT id FROM removed_song))`,
		`DELETE FROM song WHERE id IN (SELECT id FROM removed_song)`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	// Albums with no song left at all, present or missing.
	for _, album := range albums {
		var held int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM song WHERE album_id = ?`, album).Scan(&held); err != nil {
			return err
		}
		if held > 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM annotation WHERE item_type = 'album' AND item_id = ?`, album); err != nil {
			return err
		}
		if err := deleteFTS(ctx, tx, "album", album); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM album WHERE id = ?`, album); err != nil {
			return err
		}
	}
	if _, err := deleteOrphanArtists(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM annotation WHERE item_type = 'artist'
		AND item_id NOT IN (SELECT id FROM artist)`); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM removed_song`)
	return err
}

// dropFromQueues takes the removed songs out of every queue, numbering
// what is left again: a queue's current song is an index into it, and
// keeps pointing at the same song, or the one after a removed current.
func dropFromQueues(ctx context.Context, tx *sql.Tx) error {
	users, err := stringColumn(ctx, tx, `SELECT DISTINCT user_id FROM play_queue_song WHERE song_id IN (SELECT id FROM removed_song)`)
	if err != nil {
		return err
	}
	for _, user := range users {
		var current int
		if err := tx.QueryRowContext(ctx, `SELECT current FROM play_queue WHERE user_id = ?`, user).Scan(&current); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT song_id, song_id IN (SELECT id FROM removed_song)
			FROM play_queue_song WHERE user_id = ? ORDER BY position`, user)
		if err != nil {
			return err
		}
		var kept []string
		newCurrent, currentGone := 0, false
		for i := 0; rows.Next(); i++ {
			var id string
			var gone bool
			if err := rows.Scan(&id, &gone); err != nil {
				rows.Close()
				return err
			}
			if i < current && !gone {
				newCurrent++
			}
			if i == current {
				currentGone = gone
			}
			if !gone {
				kept = append(kept, id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM play_queue_song WHERE user_id = ?`, user); err != nil {
			return err
		}
		if len(kept) == 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM play_queue WHERE user_id = ?`, user); err != nil {
				return err
			}
			continue
		}
		for i, id := range kept {
			if _, err := tx.ExecContext(ctx, `INSERT INTO play_queue_song (user_id, position, song_id) VALUES (?, ?, ?)`, user, i, id); err != nil {
				return err
			}
		}
		// Past the end only when the songs after a removed last one are
		// gone too: the last one then.
		newCurrent = min(newCurrent, len(kept)-1)
		// The position is into the current song: a new one starts at 0.
		if _, err := tx.ExecContext(ctx, `UPDATE play_queue SET current = ?,
			position = CASE WHEN ? THEN 0 ELSE position END, changed_at = ? WHERE user_id = ?`,
			newCurrent, currentGone, time.Now().UnixMilli(), user); err != nil {
			return err
		}
	}
	return nil
}

func stringColumn(ctx context.Context, tx interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, q string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
