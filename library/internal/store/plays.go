package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Play is one play an app reported.
type Play struct {
	SongID string
	At     time.Time
}

// RecordPlays counts an account's plays as Navidrome does: the song's and
// its album's count go up by one, and their latest play moves to the
// play's time unless a later one is there already (an app sending plays
// it kept while offline). Every play is logged and waits for each of the
// account's scrobble targets; forConnect marks those Beacon's play history
// has still to hear of. A song the account may not
// see is left out. Answers how many were counted.
func (s *Store) RecordPlays(ctx context.Context, userID string, plays []Play, client string, forConnect bool, libs Libraries) (int, error) {
	in, libArgs := libs.clause("library_id")
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	counted := 0
	for _, p := range plays {
		var albumID string
		err := tx.QueryRowContext(ctx, `SELECT album_id FROM song WHERE id = ? AND missing = 0 AND `+in,
			append([]any{p.SongID}, libArgs...)...).Scan(&albumID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		at := p.At.UnixMilli()
		if err := countPlay(ctx, tx, userID, ItemSong, p.SongID, at); err != nil {
			return 0, err
		}
		if albumID != "" {
			if err := countPlay(ctx, tx, userID, ItemAlbum, albumID, at); err != nil {
				return 0, err
			}
		}
		playID := NewID()
		if _, err := tx.ExecContext(ctx, `INSERT INTO play (id, user_id, song_id, played_at, client, for_connect)
			VALUES (?, ?, ?, ?, ?, ?)`, playID, userID, p.SongID, at, client, forConnect); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO scrobble_queue (target_id, play_id)
			SELECT id, ? FROM scrobble_target WHERE user_id = ?`, playID, userID); err != nil {
			return 0, err
		}
		counted++
	}
	return counted, tx.Commit()
}

func countPlay(ctx context.Context, tx *sql.Tx, userID, itemType, id string, at int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO annotation (user_id, item_type, item_id, play_count, played_at)
		VALUES (?, ?, ?, 1, ?)
		ON CONFLICT DO UPDATE SET play_count = play_count + 1,
			played_at = max(coalesce(played_at, 0), excluded.played_at)`, userID, itemType, id, at)
	return err
}

// ConnectPlay is a play from another app, with what Beacon's play history
// shows of the song (connect's listens).
type ConnectPlay struct {
	ID, Username, SongID           string
	PlayedAt                       int64 // Unix milliseconds
	Title, Artist, ArtistID, Album string
	AlbumID, CoverArtID, Genre     string
	Duration                       float64
}

// ConnectPlays are the plays Beacon's play history has not taken yet,
// oldest first, at most limit. A song gone since is sent as it was last
// scanned; one no longer in the database at all, by its id alone.
func (s *Store) ConnectPlays(ctx context.Context, limit int) ([]ConnectPlay, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, u.username, p.song_id, p.played_at FROM play p
		JOIN user u ON u.id = p.user_id WHERE p.for_connect = 1 ORDER BY p.played_at, p.id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	var out []ConnectPlay
	for rows.Next() {
		var p ConnectPlay
		if err := rows.Scan(&p.ID, &p.Username, &p.SongID, &p.PlayedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	ids := map[string]bool{}
	args := []any{}
	for _, p := range out {
		if !ids[p.SongID] {
			ids[p.SongID] = true
			args = append(args, p.SongID)
		}
	}
	songs, err := s.songs(ctx, `s.id IN (`+placeholders(len(args))+`)`, args...)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*Song, len(songs))
	for _, song := range songs {
		byID[song.ID] = song
	}
	for i := range out {
		song := byID[out[i].SongID]
		if song == nil {
			continue
		}
		p := &out[i]
		p.Title, p.Artist, p.Album, p.AlbumID = song.Title, song.Artist, song.Album, song.AlbumID
		p.CoverArtID, p.Duration = song.CoverArt, song.Duration
		if len(song.Artists) > 0 {
			p.ArtistID = song.Artists[0].ID
		}
		if len(song.Genres) > 0 {
			p.Genre = song.Genres[0]
		}
	}
	return out, nil
}

// ConnectPlaysTaken marks plays as in Beacon's play history.
func (s *Store) ConnectPlaysTaken(ctx context.Context, ids []string) error {
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		args := make([]any, 0, end-start)
		for _, id := range ids[start:end] {
			args = append(args, id)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE play SET for_connect = 0
			WHERE id IN (`+placeholders(end-start)+`)`, args...); err != nil {
			return err
		}
	}
	return nil
}
