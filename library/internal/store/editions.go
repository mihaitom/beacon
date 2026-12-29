package store

import "context"

// EditionThere is an album of the library by its release at MusicBrainz.
type EditionThere struct {
	Release string `json:"release"` // in lower case
	Album   string `json:"album"`   // its id
	// The tracks it has, two files of one counted once.
	Songs int `json:"songs"`
}

// Beside are songs to be tagged, and the library they go to where they are not
// in one yet, 0 for not known. An album is never of two.
type Beside struct {
	Songs   []string
	Library int64
}

const besideSongs = `(library_id IN (SELECT library_id FROM song WHERE id IN (SELECT value FROM json_each(?1)))
	OR (?2 IN (0, library_id) AND NOT EXISTS (SELECT 1 FROM song WHERE id IN (SELECT value FROM json_each(?1)))))`

// EditionsThere are the albums that name one of the releases, or another of
// one of the release groups, in the library of the songs they are for and without
// the songs named: those with the most first.
func (s *Store) EditionsThere(ctx context.Context, songs Beside, releases, groups, without []string) ([]EditionThere, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT lower(mbz_album_id), album_id,
			count(DISTINCT CASE WHEN track > 0 THEN max(disc, 1) || '-' || track ELSE id END) AS songs
		FROM song WHERE missing = 0 AND mbz_album_id != ''
			AND (lower(mbz_album_id) IN (SELECT lower(value) FROM json_each(?3))
				OR mbz_release_group_id != '' AND lower(mbz_release_group_id) IN (SELECT lower(value) FROM json_each(?4)))
			AND id NOT IN (SELECT value FROM json_each(?5) WHERE value IS NOT NULL) AND `+besideSongs+`
		GROUP BY 1 ORDER BY songs DESC, 1`, jsonList(songs.Songs), songs.Library, mustJSON(releases), mustJSON(groups), mustJSON(without))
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

// EditionSongs are the songs that name the release, in the library of the songs
// it is for and without those named.
func (s *Store) EditionSongs(ctx context.Context, songs Beside, release string, without []string) ([]EditionSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, path, disc, track, lower(mbz_release_track_id), duration
		FROM song WHERE missing = 0 AND mbz_album_id != '' AND lower(mbz_album_id) = lower(?3)
			AND id NOT IN (SELECT value FROM json_each(?4) WHERE value IS NOT NULL) AND `+besideSongs+`
		ORDER BY disc, track, path`, jsonList(songs.Songs), songs.Library, release, mustJSON(without))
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
