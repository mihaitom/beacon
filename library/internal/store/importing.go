package store

import (
	"context"
	"slices"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// The states of an ImportFile (migration 0036).
const (
	ImportPlacing = "placing"
	ImportPlaced  = "placed"
	ImportKept    = "kept"
)

// ImportFile is a file of the import folder that is, or is being put, in a
// library.
type ImportFile struct {
	Path      string // below the import folder, as the disk writes it
	Size      int64
	MtimeNS   int64
	LibraryID int64
	State     string
	ToPath    string // below the library, as the disk writes it
	ToSize    int64
	ToSHA256  string
}

// ImportFiles are all of them.
func (s *Store) ImportFiles(ctx context.Context) ([]ImportFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, size, mtime_ns, library_id, state, to_path, to_size, to_sha256
		FROM import_file ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImportFile
	for rows.Next() {
		var f ImportFile
		if err := rows.Scan(&f.Path, &f.Size, &f.MtimeNS, &f.LibraryID, &f.State, &f.ToPath, &f.ToSize, &f.ToSHA256); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SaveImportFile notes one, in place of what was known of its path.
func (s *Store) SaveImportFile(ctx context.Context, f ImportFile) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO import_file
		(path, size, mtime_ns, library_id, state, to_path, to_size, to_sha256) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		f.Path, f.Size, f.MtimeNS, f.LibraryID, f.State, f.ToPath, f.ToSize, f.ToSHA256)
	return err
}

// SetImportState moves files on, all at once.
func (s *Store) SetImportState(ctx context.Context, state string, paths ...string) error {
	return s.eachImportFile(ctx, `UPDATE import_file SET state = ? WHERE path = ?`, []any{state}, paths)
}

// ForgetImportFiles drops them.
func (s *Store) ForgetImportFiles(ctx context.Context, paths ...string) error {
	return s.eachImportFile(ctx, `DELETE FROM import_file WHERE path = ?`, nil, paths)
}

func (s *Store) eachImportFile(ctx context.Context, query string, args []any, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range paths {
		if _, err := tx.ExecContext(ctx, query, append(slices.Clone(args), p)...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AlbumAt is the album of the song at a path, "" before a scan read it.
func (s *Store) AlbumAt(ctx context.Context, libraryID int64, song string) (string, error) {
	ids, err := s.strings(ctx, `SELECT coalesce(album_id, '') FROM song WHERE library_id = ? AND path = ? AND missing = 0`,
		libraryID, song)
	if err != nil || len(ids) == 0 {
		return "", err
	}
	return ids[0], nil
}

// AlbumSong is a song with its place on its album.
type AlbumSong struct {
	DuplicateCandidate
	Album string
	Track int
	Disc  int
	// Untitled: its title is the file's name.
	Untitled bool
	// Key is the album's it would be grouped into (AlbumKey), only for a song
	// that is not in the library yet.
	Key string
}

// AlbumKey tells albums apart as the next regroup would, "" for tags that
// name none.
func AlbumKey(t tags.Track) string {
	if t.Album == "" && t.MBAlbumID == "" {
		return ""
	}
	return albumKey((&groupSong{}).withTags(t))
}

// AlbumName is an album's name, and what its songs are grouped by.
type AlbumName struct{ Name, Key string }

// AlbumNames are a library's albums by their ids.
func (s *Store) AlbumNames(ctx context.Context, libraryID int64) (map[string]AlbumName, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, key FROM album WHERE library_id = ? AND missing = 0`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]AlbumName{}
	for rows.Next() {
		var id string
		var a AlbumName
		if err := rows.Scan(&id, &a.Name, &a.Key); err != nil {
			return nil, err
		}
		out[id] = a
	}
	return out, rows.Err()
}

// AlbumSongs are the present songs of these albums.
func (s *Store) AlbumSongs(ctx context.Context, albums []string) ([]AlbumSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.library_id, l.path, s.path, s.suffix, s.bitrate,
		s.size, s.mtime, s.duration, s.artist, s.title, s.mbz_recording_id, s.album, s.track, s.disc, s.untitled
		FROM json_each(?) j JOIN song s ON s.album_id = j.value JOIN library l ON l.id = s.library_id
		WHERE s.missing = 0 ORDER BY s.path`, mustJSON(albums))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlbumSong
	for rows.Next() {
		var c AlbumSong
		if err := rows.Scan(&c.ID, &c.LibraryID, &c.LibraryPath, &c.Path, &c.Suffix, &c.Bitrate, &c.Size, &c.Mtime,
			&c.Duration, &c.Artist, &c.Title, &c.Recording, &c.Album, &c.Track, &c.Disc, &c.Untitled); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Editions are the MusicBrainz releases of a release group each library has
// albums of, by its id, those with the most songs first.
func (s *Store) Editions(ctx context.Context, releaseGroup string) (map[int64][]string, error) {
	if releaseGroup == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT library_id, lower(mbz_album_id) FROM album
		WHERE missing = 0 AND lower(mbz_release_group_id) = lower(?) AND mbz_album_id != ''
		GROUP BY 1, 2 ORDER BY sum(song_count) DESC, 2`, releaseGroup)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var library int64
		var release string
		if err := rows.Scan(&library, &release); err != nil {
			return nil, err
		}
		out[library] = append(out[library], release)
	}
	return out, rows.Err()
}

// ImportReplacement is a song in place that is to take over an old one's.
type ImportReplacement struct {
	LibraryID int64
	Path      string
	OldSongID string
}

// ImportReplacementSong is the id of the song at r.Path, "" before a scan has read it.
func (s *Store) ImportReplacementSong(ctx context.Context, r ImportReplacement) (string, error) {
	ids, err := s.strings(ctx, `SELECT id FROM song WHERE library_id = ? AND path = ? AND missing = 0`, r.LibraryID, r.Path)
	if err != nil || len(ids) == 0 {
		return "", err
	}
	return ids[0], nil
}

// ImportReplacements are those still to be made.
func (s *Store) ImportReplacements(ctx context.Context) ([]ImportReplacement, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT library_id, path, old_song_id FROM import_replace ORDER BY library_id, path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImportReplacement
	for rows.Next() {
		var r ImportReplacement
		if err := rows.Scan(&r.LibraryID, &r.Path, &r.OldSongID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveImportReplacement notes one.
func (s *Store) SaveImportReplacement(ctx context.Context, r ImportReplacement) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO import_replace (library_id, path, old_song_id) VALUES (?, ?, ?)`,
		r.LibraryID, r.Path, r.OldSongID)
	return err
}

// ForgetImportReplacement drops one.
func (s *Store) ForgetImportReplacement(ctx context.Context, r ImportReplacement) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM import_replace WHERE library_id = ? AND path = ?`, r.LibraryID, r.Path)
	return err
}

// SongMoved gives a song the path its file was moved to.
func (s *Store) SongMoved(ctx context.Context, id, to string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE song SET path = ? WHERE id = ?`, to, id)
	return err
}

// ImportJoin is what somebody said about two albums of the import folder:
// Joined, or else taken apart.
type ImportJoin struct {
	A, B             string // ids, A the lesser
	FolderA, FolderB string // below the import folder, as the disk writes them
	Joined           bool
}

// ImportJoins are all of them.
func (s *Store) ImportJoins(ctx context.Context) ([]ImportJoin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a, b, folder_a, folder_b, joined FROM import_join ORDER BY a, b`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImportJoin
	for rows.Next() {
		var i ImportJoin
		if err := rows.Scan(&i.A, &i.B, &i.FolderA, &i.FolderB, &i.Joined); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// SaveImportJoins notes them all, in place of what was said of the same two.
func (s *Store) SaveImportJoins(ctx context.Context, joins ...ImportJoin) error {
	return s.eachImportJoin(ctx, joins, func(i ImportJoin) (string, []any) {
		return `INSERT OR REPLACE INTO import_join (a, b, folder_a, folder_b, joined) VALUES (?, ?, ?, ?, ?)`,
			[]any{i.A, i.B, i.FolderA, i.FolderB, i.Joined}
	})
}

// ForgetImportJoins drops them.
func (s *Store) ForgetImportJoins(ctx context.Context, joins ...ImportJoin) error {
	return s.eachImportJoin(ctx, joins, func(i ImportJoin) (string, []any) {
		return `DELETE FROM import_join WHERE a = ? AND b = ?`, []any{i.A, i.B}
	})
}

func (s *Store) eachImportJoin(ctx context.Context, joins []ImportJoin, query func(ImportJoin) (string, []any)) error {
	if len(joins) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, i := range joins {
		q, args := query(i)
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
