package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// Library is one scanned folder.
type Library struct {
	ID         int64
	Name       string
	Path       string
	LastScanAt int64
	// The tags.ReadVersion every file was last read with.
	ReadVersion int
	// Pattern is how its files are named (internal/naming), "" for the
	// default.
	Pattern string
}

// EnsureLibrary returns the library for a path, creating it on first use,
// for tests: a running library has its libraries made in the settings.
func (s *Store) EnsureLibrary(ctx context.Context, name, path string) (Library, error) {
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO library (name, path, created_at) VALUES (?, ?, ?)
		 ON CONFLICT (path) DO UPDATE SET name = excluded.name`, name, path, now)
	if err != nil {
		return Library{}, err
	}
	var l Library
	err = s.db.QueryRowContext(ctx,
		`SELECT id, name, path, last_scan_at, read_version, path_pattern FROM library WHERE path = ?`, path).
		Scan(&l.ID, &l.Name, &l.Path, &l.LastScanAt, &l.ReadVersion, &l.Pattern)
	return l, err
}

// Libraries lists every library.
func (s *Store) Libraries(ctx context.Context) ([]Library, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, path, last_scan_at, read_version, path_pattern FROM library ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Library
	for rows.Next() {
		var l Library
		if err := rows.Scan(&l.ID, &l.Name, &l.Path, &l.LastScanAt, &l.ReadVersion, &l.Pattern); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// MarkScanned records when a library was last scanned in full, and with
// which tags.ReadVersion all of its files have now been read.
func (s *Store) MarkScanned(ctx context.Context, libraryID int64, at time.Time, readVersion int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE library SET last_scan_at = ?, read_version = ? WHERE id = ?`,
		at.Unix(), readVersion, libraryID)
	return err
}

// KnownFile is what the scanner compares a file on disk with.
type KnownFile struct {
	ID      string
	Path    string
	Mtime   int64
	Size    int64
	Missing bool
	// Deleted by an administrator: its file went into the trash on
	// purpose, so it is never taken for a file moved elsewhere.
	Deleted bool

	// For recognising a moved or replaced file (scanner/match.go).
	ReleaseTrackID string
	Title          string
	Artist         string
	Album          string
	Duration       float64
}

// KnownFiles lists every song of a library, missing ones included.
func (s *Store) KnownFiles(ctx context.Context, libraryID int64) ([]KnownFile, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, path, mtime, size, missing, deleted_at != 0, mbz_release_track_id, title, artist, album, duration
		 FROM song WHERE library_id = ?`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KnownFile
	for rows.Next() {
		var f KnownFile
		if err := rows.Scan(&f.ID, &f.Path, &f.Mtime, &f.Size, &f.Missing, &f.Deleted,
			&f.ReleaseTrackID, &f.Title, &f.Artist, &f.Album, &f.Duration); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SongWrite is one file as read: a new song, a changed one, or a known one
// found again at a new path.
type SongWrite struct {
	ID        string // empty for a new song
	LibraryID int64
	Path      string
	Mtime     int64
	Size      int64
	Suffix    string
	Track     tags.Track
	Props     tags.Properties
	// For a new song, when it counts as added; zero for now. See
	// Scanner.scanLibrary.
	Added int64
}

// WriteSongs stores a batch of read files in one transaction, and returns
// the ids they got.
func (s *Store) WriteSongs(ctx context.Context, batch []SongWrite) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	genreIDs := map[string]int64{}
	ids := make([]string, len(batch))
	now := time.Now().Unix()
	for i, w := range batch {
		id := w.ID
		isNew := id == ""
		if isNew {
			id = NewID()
		}
		ids[i] = id
		t := w.Track
		title := t.Title
		if title == "" {
			title = fileTitle(w.Path)
		}
		rg := t.ReplayGain
		args := []any{
			w.LibraryID, w.Path, w.Mtime, w.Size,
			title, t.SortTitle, tags.OrderName(title, t.SortTitle),
			t.DisplayArtist, credits(t.Artists), t.Album, t.SortAlbum,
			t.DisplayAlbumArtist, credits(t.AlbumArtists), t.AlbumVersion,
			t.Track, t.Disc, t.DiscSubtitle,
			t.Year, t.Date, t.OriginalYear, t.OriginalDate, t.ReleaseYear, t.ReleaseDate,
			list(t.Genres), t.Compilation, t.Comment, t.Lyrics, t.BPM,
			list(t.ISRC), list(t.Labels), list(t.ReleaseTypes), list(t.Moods), t.ExplicitStatus,
			t.MBReleaseTrackID, t.MBRecordingID, t.MBAlbumID, t.MBReleaseGroupID,
			rg.TrackGain, rg.TrackPeak, rg.AlbumGain, rg.AlbumPeak,
			w.Props.Duration, w.Props.BitRate, w.Props.SampleRate, w.Props.BitDepth, w.Props.Channels,
			w.Suffix, w.Props.HasPicture, t.Title == "", t.TrackSide, t.AlbumArtistByID(), now,
		}
		if isNew {
			_, err = tx.ExecContext(ctx, `INSERT INTO song (
				library_id, path, mtime, size,
				title, sort_title, order_title,
				artist, artists, album, sort_album,
				album_artist, album_artists, album_version,
				track, disc, disc_subtitle,
				year, date, original_year, original_date, release_year, release_date,
				genres, compilation, comment, lyrics, bpm,
				isrc, labels, release_types, moods, explicit_status,
				mbz_release_track_id, mbz_recording_id, mbz_album_id, mbz_release_group_id,
				rg_track_gain, rg_track_peak, rg_album_gain, rg_album_peak,
				duration, bitrate, sample_rate, bit_depth, channels,
				suffix, has_picture, untitled, track_side, album_artist_by_id, updated_at, id, created_at
			) VALUES (`+placeholders(len(args)+2)+`)`, append(args, id, addedAt(w.Added, now))...)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE song SET
				library_id = ?, path = ?, mtime = ?, size = ?,
				title = ?, sort_title = ?, order_title = ?,
				artist = ?, artists = ?, album = ?, sort_album = ?,
				album_artist = ?, album_artists = ?, album_version = ?,
				track = ?, disc = ?, disc_subtitle = ?,
				year = ?, date = ?, original_year = ?, original_date = ?, release_year = ?, release_date = ?,
				genres = ?, compilation = ?, comment = ?, lyrics = ?, bpm = ?,
				isrc = ?, labels = ?, release_types = ?, moods = ?, explicit_status = ?,
				mbz_release_track_id = ?, mbz_recording_id = ?, mbz_album_id = ?, mbz_release_group_id = ?,
				rg_track_gain = ?, rg_track_peak = ?, rg_album_gain = ?, rg_album_peak = ?,
				duration = ?, bitrate = ?, sample_rate = ?, bit_depth = ?, channels = ?,
				suffix = ?, has_picture = ?, untitled = ?, track_side = ?, album_artist_by_id = ?, updated_at = ?,
				missing = 0, missing_since = 0, deleted_at = 0
				WHERE id = ?`, append(args, id)...)
		}
		if err != nil {
			return nil, fmt.Errorf("song %s: %w", w.Path, err)
		}
		if err := writeGenres(ctx, tx, id, t.Genres, genreIDs); err != nil {
			return nil, err
		}
		if err := writeSongFTS(ctx, tx, id, title, t.DisplayArtist, t.Album); err != nil {
			return nil, err
		}
	}
	return ids, tx.Commit()
}

func addedAt(added, now int64) int64 {
	if added > 0 && added < now {
		return added
	}
	return now
}

// MarkMissing flags songs whose file is gone. They are never deleted by a
// scan: an unmounted drive looks exactly like an emptied library.
func (s *Store) MarkMissing(ctx context.Context, ids []string, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`UPDATE song SET missing = 1, missing_since = ? WHERE id = ? AND missing = 0`, at.Unix(), id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func writeGenres(ctx context.Context, tx *sql.Tx, songID string, genres []string, cache map[string]int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM song_genre WHERE song_id = ?`, songID); err != nil {
		return err
	}
	for pos, name := range genres {
		key := strings.ToLower(name)
		id, ok := cache[key]
		if !ok {
			if _, err := tx.ExecContext(ctx, `INSERT INTO genre (name) VALUES (?) ON CONFLICT DO NOTHING`, name); err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx, `SELECT id FROM genre WHERE name = ?`, name).Scan(&id); err != nil {
				return err
			}
			cache[key] = id
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO song_genre (song_id, genre_id, position) VALUES (?, ?, ?)`, songID, id, pos); err != nil {
			return err
		}
	}
	return nil
}

func writeSongFTS(ctx context.Context, tx *sql.Tx, songID, title, artist, album string) error {
	var rowid int64
	if err := tx.QueryRowContext(ctx, `SELECT rowid FROM song WHERE id = ?`, songID).Scan(&rowid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM song_fts WHERE rowid = ?`, rowid); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO song_fts (rowid, title, artist, album) VALUES (?, ?, ?, ?)`,
		rowid, title, artist, album)
	return err
}

// storedCredit is how a song keeps its artist credits (the artists and
// album_artists columns), so a regroup needs no file.
type storedCredit struct {
	Name string `json:"name"`
	Sort string `json:"sort,omitempty"`
	MBID string `json:"mbid,omitempty"`
}

func credits(cs []tags.Credit) string {
	out := make([]storedCredit, len(cs))
	for i, c := range cs {
		out[i] = storedCredit{Name: c.Name, Sort: c.Sort, MBID: c.MBID}
	}
	return mustJSON(out)
}

func list(values []string) string {
	if values == nil {
		values = []string{}
	}
	return mustJSON(values)
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// fileTitle is the title of a file without one: its name without the
// extension.
func fileTitle(path string) string {
	name := path
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	return name
}
