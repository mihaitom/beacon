package store

import (
	"context"
	"strings"
)

// MeasureSong is a song as the measuring needs it.
type MeasureSong struct {
	ID          string
	LibraryID   int64
	LibraryName string
	LibraryPath string
	Path        string
	Suffix      string
	Mtime       int64
	Size        int64
	Duration    float64
	SampleRate  int
	Channels    int

	HasTrackGain bool
	HasAlbumGain bool
	HasBPM       bool
	// Measured at the file's current state already.
	LoudnessChecked bool
	TempoChecked    bool
}

// AlbumsToMeasure lists the albums with a song in one of these formats
// that still lacks a value and was not measured at its current state;
// with all, every album with a song in one of them.
func (s *Store) AlbumsToMeasure(ctx context.Context, suffixes []string, loudness, tempo, all bool) ([]string, error) {
	if len(suffixes) == 0 || (!loudness && !tempo) {
		return nil, nil
	}
	need := []string{"0"}
	if all {
		need = []string{"1"}
	}
	if loudness && !all {
		need = append(need, `((rg_track_gain IS NULL OR rg_album_gain IS NULL) AND loudness_checked_mtime != mtime)`)
	}
	if tempo && !all {
		need = append(need, `(bpm = 0 AND tempo_checked_mtime != mtime)`)
	}
	args := make([]any, len(suffixes))
	for i, x := range suffixes {
		args[i] = x
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT album_id FROM song
		WHERE missing = 0 AND album_id != '' AND suffix IN (`+placeholders(len(suffixes))+`)
		AND (`+strings.Join(need, " OR ")+`) ORDER BY album_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// MeasureSongs lists an album's present songs.
func (s *Store) MeasureSongs(ctx context.Context, albumID string) ([]MeasureSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.library_id, l.name, l.path, s.path, s.suffix, s.mtime, s.size,
		s.duration, s.sample_rate, s.channels,
		s.rg_track_gain IS NOT NULL, s.rg_album_gain IS NOT NULL, s.bpm > 0,
		s.loudness_checked_mtime = s.mtime, s.tempo_checked_mtime = s.mtime
		FROM song s JOIN library l ON l.id = s.library_id
		WHERE s.album_id = ? AND s.missing = 0 ORDER BY s.disc, s.track, s.path`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MeasureSong
	for rows.Next() {
		var m MeasureSong
		if err := rows.Scan(&m.ID, &m.LibraryID, &m.LibraryName, &m.LibraryPath, &m.Path, &m.Suffix, &m.Mtime, &m.Size,
			&m.Duration, &m.SampleRate, &m.Channels,
			&m.HasTrackGain, &m.HasAlbumGain, &m.HasBPM,
			&m.LoudnessChecked, &m.TempoChecked); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MarkMeasured records that a song was measured at this file state.
func (s *Store) MarkMeasured(ctx context.Context, songID string, mtime int64, loudness, tempo bool) error {
	if loudness {
		if _, err := s.db.ExecContext(ctx, `UPDATE song SET loudness_checked_mtime = ? WHERE id = ?`, mtime, songID); err != nil {
			return err
		}
	}
	if tempo {
		if _, err := s.db.ExecContext(ctx, `UPDATE song SET tempo_checked_mtime = ? WHERE id = ?`, mtime, songID); err != nil {
			return err
		}
	}
	return nil
}
