package store

import "context"

// EditionThere is an album of the library by its release at MusicBrainz.
type EditionThere struct {
	Release string `json:"release"` // in lower case
	Album   string `json:"album"`   // its id
	// The tracks it has, two files of one counted once.
	Songs int `json:"songs"`
}

// EditionsThere are the albums that name one of the releases, or another of
// one of the release groups, without the songs named: those with the most
// first.
func (s *Store) EditionsThere(ctx context.Context, releases, groups, without []string) ([]EditionThere, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT lower(mbz_album_id), album_id,
			count(DISTINCT CASE WHEN track > 0 THEN max(disc, 1) || '-' || track ELSE id END) AS songs
		FROM song WHERE missing = 0 AND mbz_album_id != ''
			AND (lower(mbz_album_id) IN (SELECT lower(value) FROM json_each(?))
				OR mbz_release_group_id != '' AND lower(mbz_release_group_id) IN (SELECT lower(value) FROM json_each(?)))
			AND id NOT IN (SELECT value FROM json_each(?) WHERE value IS NOT NULL)
		GROUP BY 1 ORDER BY songs DESC, 1`, mustJSON(releases), mustJSON(groups), mustJSON(without))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EditionThere{}
	for rows.Next() {
		var e EditionThere
		if err := rows.Scan(&e.Release, &e.Album, &e.Songs); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EditionSong is a song of an album there, to tell which track it is.
type EditionSong struct {
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	Path         string  `json:"path"`
	Disc         int     `json:"disc"`
	Track        int     `json:"track"`
	ReleaseTrack string  `json:"releaseTrack"` // its id at MusicBrainz
	Duration     float64 `json:"duration"`
}

// EditionSongs are the songs that name the release, without those named.
func (s *Store) EditionSongs(ctx context.Context, release string, without []string) ([]EditionSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, path, disc, track, lower(mbz_release_track_id), duration
		FROM song WHERE missing = 0 AND mbz_album_id != '' AND lower(mbz_album_id) = lower(?)
			AND id NOT IN (SELECT value FROM json_each(?) WHERE value IS NOT NULL)
		ORDER BY disc, track, path`, release, mustJSON(without))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EditionSong{}
	for rows.Next() {
		var e EditionSong
		if err := rows.Scan(&e.ID, &e.Title, &e.Path, &e.Disc, &e.Track, &e.ReleaseTrack, &e.Duration); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
