package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// SortSong is a song that may belong on another album.
type SortSong struct {
	ID        string
	Library   int64
	Title     string
	Artist    string
	AlbumID   string
	Album     string
	CoverArt  string // its album's
	Duration  float64
	Release   string // these at MusicBrainz
	Recording string
	// Other: it sounds like another song than its tags say.
	Other bool
	// Sound is only what the tags say too.
	Sound *Sound
}

// SongsToSort are the songs on albums of the artists, and with elsewhere those
// by them on compilations of others.
func (s *Store) SongsToSort(ctx context.Context, artists []string, elsewhere bool) ([]SortSong, error) {
	return s.sortSongs(ctx, `s.album_id IN (SELECT album_id FROM album_artist WHERE artist_id IN (SELECT value FROM json_each(?1)))
		OR ?2 AND a.compilation AND s.id IN (SELECT song_id FROM song_artist WHERE position = 0 AND artist_id IN (SELECT value FROM json_each(?1)))`,
		jsonList(artists), elsewhere)
}

// SortedFor says for which of the artists each of their songs is sorted: those
// of its album, the first one first, or on a compilation of others its own.
func (s *Store) SortedFor(ctx context.Context, artists []string) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, aa.artist_id, 0 AS way, aa.position AS position
				FROM album_artist aa JOIN song s ON s.album_id = aa.album_id WHERE aa.artist_id IN (SELECT value FROM json_each(?1))
			UNION ALL SELECT song_id, artist_id, 1, 0 FROM song_artist
				WHERE position = 0 AND artist_id IN (SELECT value FROM json_each(?1))
		ORDER BY way, position`, jsonList(artists))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var song, artist string
		var way, position int
		if err := rows.Scan(&song, &artist, &way, &position); err != nil {
			return nil, err
		}
		if way == 0 || out[song] == nil {
			out[song] = append(out[song], artist)
		}
	}
	return out, rows.Err()
}

// SortSongs are those named, as they are now.
func (s *Store) SortSongs(ctx context.Context, ids []string) ([]SortSong, error) {
	return s.sortSongs(ctx, `s.id IN (SELECT value FROM json_each(?1))`, jsonList(ids))
}

func (s *Store) sortSongs(ctx context.Context, which string, args ...any) ([]SortSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.library_id, s.title, s.artist, s.album_id, s.album, a.cover_version, s.duration,
			lower(s.mbz_album_id), lower(s.mbz_recording_id), coalesce(`+soundsOther+`, 0)
		FROM song s JOIN album a ON a.id = s.album_id LEFT JOIN sound_check c ON c.song_id = s.id
		WHERE s.missing = 0 AND (`+which+`)
		ORDER BY a.order_name, s.album_id, s.disc, s.track, s.path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SortSong
	var ids []string
	for rows.Next() {
		var song SortSong
		var version string
		if err := rows.Scan(&song.ID, &song.Library, &song.Title, &song.Artist, &song.AlbumID, &song.Album, &version, &song.Duration,
			&song.Release, &song.Recording, &song.Other); err != nil {
			return nil, err
		}
		song.CoverArt = albumCoverID(song.AlbumID, version)
		out, ids = append(out, song), append(ids, song.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sounds, err := s.SoundsAsTagged(ctx, ids)
	for i := range out {
		if sound, heard := sounds[out[i].ID]; heard {
			out[i].Sound = &sound
		}
	}
	return out, err
}

// ReleaseTrack is the place a song has on the release it names. Files tagged
// elsewhere often name no track, only its number.
type ReleaseTrack struct {
	Release, Track, Song string
	Disc, Number         int
	Library              int64
}

// ReleaseTracks are those of all songs that name a release, or this one.
func (s *Store) ReleaseTracks(ctx context.Context, release string) ([]ReleaseTrack, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT lower(mbz_album_id), lower(mbz_release_track_id), id, disc, track, library_id FROM song
		WHERE missing = 0 AND mbz_album_id != '' AND (?1 = '' OR lower(mbz_album_id) = lower(?1))`, release)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReleaseTrack{}
	for rows.Next() {
		var r ReleaseTrack
		if err := rows.Scan(&r.Release, &r.Track, &r.Song, &r.Disc, &r.Number, &r.Library); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SongsWithoutRelease are those that name none, with the album they are on.
func (s *Store) SongsWithoutRelease(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, album_id FROM song WHERE missing = 0 AND mbz_album_id = ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var song, album string
		if err := rows.Scan(&song, &album); err != nil {
			return nil, err
		}
		out[song] = album
	}
	return out, rows.Err()
}

// ReleaseGroups are those of the releases songs name, by the release.
func (s *Store) ReleaseGroups(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT lower(mbz_album_id), max(lower(mbz_release_group_id)) FROM song
		WHERE missing = 0 AND mbz_album_id != '' AND mbz_release_group_id != '' GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var release, group string
		if err := rows.Scan(&release, &group); err != nil {
			return nil, err
		}
		out[release] = group
	}
	return out, rows.Err()
}

// TagChangesOf are the last changes of a batch that wrote each of these
// songs and were not taken back, by the song.
func (s *Store) TagChangesOf(ctx context.Context, batch string, songs []string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.song_id, c.id FROM tag_change c JOIN tag_change_file f ON f.change_id = c.id
		WHERE c.batch = ? AND c.kind = ? AND c.undone = 0 AND f.written = 1
			AND f.song_id IN (SELECT value FROM json_each(?))
		ORDER BY c.created_at, c.rowid`, batch, TagSave, jsonList(songs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var song, change string
		if err := rows.Scan(&song, &change); err != nil {
			return nil, err
		}
		out[song] = change
	}
	return out, rows.Err()
}

// SortRun is a run of internal/sorting as it is kept; Songs are by their id,
// in the order listed.
type SortRun struct {
	ID        string
	CreatedAt int64
	Shown     json.RawMessage
}

type SortRunSong struct {
	ID    string
	Shown json.RawMessage
}

// ReplaceSortRun forgets the one before; a nil run leaves none.
func (s *Store) ReplaceSortRun(ctx context.Context, r *SortRun, songs []SortRunSong) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM artist_sort_song; DELETE FROM artist_sort`); err != nil {
		return err
	}
	if r != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO artist_sort (id, created_at, shown) VALUES (?, ?, ?)`,
			r.ID, r.CreatedAt, string(r.Shown)); err != nil {
			return err
		}
	}
	for i, song := range songs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO artist_sort_song (song_id, position, shown) VALUES (?, ?, ?)`,
			song.ID, i, string(song.Shown)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SaveSortRun keeps the run and those of its songs that changed.
func (s *Store) SaveSortRun(ctx context.Context, r SortRun, songs []SortRunSong) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE artist_sort SET shown = ? WHERE id = ?`, string(r.Shown), r.ID); err != nil {
		return err
	}
	for _, song := range songs {
		if _, err := tx.ExecContext(ctx, `UPDATE artist_sort_song SET shown = ? WHERE song_id = ?`, string(song.Shown), song.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LoadSortRun is nil without one.
func (s *Store) LoadSortRun(ctx context.Context) (*SortRun, []SortRunSong, error) {
	var r SortRun
	var shown string
	err := s.db.QueryRowContext(ctx, `SELECT id, created_at, shown FROM artist_sort`).Scan(&r.ID, &r.CreatedAt, &shown)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	r.Shown = json.RawMessage(shown)
	rows, err := s.db.QueryContext(ctx, `SELECT song_id, shown FROM artist_sort_song ORDER BY position`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var songs []SortRunSong
	for rows.Next() {
		var song SortRunSong
		if err := rows.Scan(&song.ID, &shown); err != nil {
			return nil, nil, err
		}
		song.Shown = json.RawMessage(shown)
		songs = append(songs, song)
	}
	return &r, songs, rows.Err()
}

// ArtistName is ErrNotFound for none.
func (s *Store) ArtistName(ctx context.Context, id string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT name FROM artist WHERE id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

// SortPlace is a song and the release it was suggested for.
type SortPlace struct{ Song, Release string }

// LeaveSorted remembers of songs whether they are to be left where they are
// instead of going to that release.
func (s *Store) LeaveSorted(ctx context.Context, places []SortPlace, left bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := `DELETE FROM sort_left WHERE song_id = ? AND release = ?`
	if left {
		query = `INSERT OR IGNORE INTO sort_left (song_id, release) VALUES (?, ?)`
	}
	for _, p := range places {
		if _, err := tx.ExecContext(ctx, query, p.Song, p.Release); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SortedLeft are all of them.
func (s *Store) SortedLeft(ctx context.Context) (map[SortPlace]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT song_id, release FROM sort_left`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[SortPlace]bool{}
	for rows.Next() {
		var p SortPlace
		if err := rows.Scan(&p.Song, &p.Release); err != nil {
			return nil, err
		}
		out[p] = true
	}
	return out, rows.Err()
}
