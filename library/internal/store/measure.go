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

// Coverage is how far a library is measured, in present songs.
type Coverage struct {
	Songs int
	// In a format the measuring writes (the suffixes asked with).
	Writable int
	Loudness CoverageCount
	Tempo    CoverageCount
}

// CoverageCount is one kind of value, each song in one of them or in
// none. Done have it, in any format. Open lack it in a format that is
// written and were not measured at the file's state: what a run without
// overwriting takes on. Partial were measured and got a track gain but
// no album gain (their album was mixed, or a song of it could not be
// measured); never for tempo. Unsure were measured and got no value:
// too short for a loudness, no tempo to be sure of, a tag not written.
// The rest lack it in a format that is not written.
type CoverageCount struct {
	Done    int
	Open    int
	Partial int
	Unsure  int
}

// Coverage counts per library id; a library without songs is not in it.
// A song has a loudness with both gains, as a run without overwriting
// measures it otherwise. A song measured is always in a written format.
func (s *Store) Coverage(ctx context.Context, suffixes []string) (map[int64]Coverage, error) {
	// The suffix list goes in three times, once per `in` below.
	args := make([]any, 0, 3*len(suffixes))
	for range 3 {
		for _, x := range suffixes {
			args = append(args, x)
		}
	}
	in := "suffix IN (" + placeholders(len(suffixes)) + ")"
	if len(suffixes) == 0 {
		in = "0"
	}
	const loud = `(rg_track_gain IS NOT NULL AND rg_album_gain IS NOT NULL)`
	rows, err := s.db.QueryContext(ctx, `SELECT library_id, count(*), sum(`+in+`),
		sum(`+loud+`),
		sum(NOT `+loud+` AND loudness_checked_mtime != mtime AND `+in+`),
		sum(NOT `+loud+` AND loudness_checked_mtime = mtime AND rg_track_gain IS NOT NULL),
		sum(NOT `+loud+` AND loudness_checked_mtime = mtime AND rg_track_gain IS NULL),
		sum(bpm > 0),
		sum(bpm = 0 AND tempo_checked_mtime != mtime AND `+in+`),
		sum(bpm = 0 AND tempo_checked_mtime = mtime)
		FROM song WHERE missing = 0 GROUP BY library_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Coverage{}
	for rows.Next() {
		var id int64
		var c Coverage
		if err := rows.Scan(&id, &c.Songs, &c.Writable,
			&c.Loudness.Done, &c.Loudness.Open, &c.Loudness.Partial, &c.Loudness.Unsure,
			&c.Tempo.Done, &c.Tempo.Open, &c.Tempo.Unsure); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}
