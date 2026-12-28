package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Sound is what AcoustID knows a song's sound as: nothing without ID.
type Sound struct {
	ID    string          `json:"id"`
	Sure  bool            `json:"sure"`
	Songs json.RawMessage `json:"songs"`
}

// HeardSong is a song with what was heard in it.
type HeardSong struct {
	ID       string
	Duration float64
	Sound    Sound
}

// SaveSounds keeps what was heard. Nothing is kept of a sound AcoustID does
// not know: it may learn it.
func (s *Store) SaveSounds(ctx context.Context, songs []HeardSong) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, song := range songs {
		if err := saveSound(ctx, tx, song); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func saveSound(ctx context.Context, tx *sql.Tx, song HeardSong) error {
	if song.Sound.ID == "" {
		_, err := tx.ExecContext(ctx, `DELETE FROM song_sound WHERE song_id = ?`, song.ID)
		return err
	}
	recordings := string(song.Sound.Songs)
	if recordings == "" {
		recordings = "[]"
	}
	// From the song, which may have been deleted meanwhile, or be one of the
	// import folder.
	_, err := tx.ExecContext(ctx, `INSERT INTO song_sound (song_id, duration, acoustid, sure, songs, heard_at)
		SELECT id, ?, ?, ?, ?, ? FROM song WHERE id = ?
		ON CONFLICT (song_id) DO UPDATE SET duration = excluded.duration, acoustid = excluded.acoustid,
			sure = excluded.sure, songs = excluded.songs, heard_at = excluded.heard_at`,
		song.Duration, song.Sound.ID, song.Sound.Sure, recordings, time.Now().Unix(), song.ID)
	return err
}

// Sounds are what was heard in songs, by their ids.
func (s *Store) Sounds(ctx context.Context, songs []string) (map[string]Sound, error) {
	return s.sounds(ctx, `SELECT s.id, h.acoustid, h.sure, h.songs FROM song_sound h JOIN song s ON s.id = h.song_id
		WHERE s.id IN (SELECT value FROM json_each(?)) AND abs(h.duration - s.duration) < 1`, songs)
}

// SoundsAsTagged are those of the songs whose tags were found to name what is
// heard.
func (s *Store) SoundsAsTagged(ctx context.Context, songs []string) (map[string]Sound, error) {
	return s.sounds(ctx, `SELECT s.id, h.acoustid, h.sure, h.songs FROM song_sound h JOIN song s ON s.id = h.song_id
		JOIN sound_check c ON c.song_id = s.id
		WHERE s.id IN (SELECT value FROM json_each(?)) AND abs(h.duration - s.duration) < 1
			AND h.sure AND c.verdict = 'same' AND `+judged+` AND NOT `+soundsOther, songs)
}

func (s *Store) sounds(ctx context.Context, query string, songs []string) (map[string]Sound, error) {
	rows, err := s.db.QueryContext(ctx, query, jsonList(songs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Sound{}
	for rows.Next() {
		var id, recordings string
		var sound Sound
		if err := rows.Scan(&id, &sound.ID, &sound.Sure, &recordings); err != nil {
			return nil, err
		}
		sound.Songs = json.RawMessage(recordings)
		out[id] = sound
	}
	return out, rows.Err()
}
