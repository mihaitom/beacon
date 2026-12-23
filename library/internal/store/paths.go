package store

import (
	"cmp"
	"context"
	"encoding/json"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// NamedSong is a present song as its path is made (internal/naming). The
// album's values are those of the album it is grouped into, so that all of
// its songs go into one folder.
type NamedSong struct {
	ID, Path, Title     string
	Artist, AlbumArtist string
	Album, Version      string
	Compilation         bool
	Year, OriginalYear  int
	Disc, Track         int
	Genre, ReleaseType  string
	Suffix              string
	GroupedArtist       string // the album's, as Beacon shows it
	MainArtist          string // the first of those, tags.MainArtist
	AlbumID             string
	Bitrate             int
	Size                int64
	// Untitled: the file has no title, Title is made from its name.
	Untitled bool
}

const namedSong = `SELECT s.id, s.path, s.title, s.artist, s.album_artist, s.album, s.album_version, s.compilation,
		coalesce(a.year, s.year), coalesce(a.original_year, s.original_year), s.disc, s.track,
		coalesce(a.genre, ''), coalesce(json_extract(s.release_types, '$[0]'), ''), s.suffix, coalesce(a.album_artist, ''), s.untitled,
		coalesce(s.album_id, ''), s.bitrate, s.size
	FROM song s LEFT JOIN album a ON a.id = s.album_id
	WHERE s.missing = 0 AND s.library_id = ?1`

func (s *Store) namedSongs(ctx context.Context, query string, args ...any) ([]NamedSong, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NamedSong
	for rows.Next() {
		var n NamedSong
		if err := rows.Scan(&n.ID, &n.Path, &n.Title, &n.Artist, &n.AlbumArtist, &n.Album, &n.Version, &n.Compilation,
			&n.Year, &n.OriginalYear, &n.Disc, &n.Track, &n.Genre, &n.ReleaseType, &n.Suffix, &n.GroupedArtist, &n.Untitled,
			&n.AlbumID, &n.Bitrate, &n.Size); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.nameMainArtists(ctx, out)
}

// nameMainArtists fills in MainArtist. Every song of an album counts for it,
// also those that are not among these.
func (s *Store) nameMainArtists(ctx context.Context, songs []NamedSong) error {
	credits := map[string]string{} // by album
	var ids []string
	for _, n := range songs {
		if _, known := credits[n.AlbumID]; !known && n.AlbumID != "" {
			credits[n.AlbumID] = n.GroupedArtist
			ids = append(ids, n.AlbumID)
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT album_id, artists, album_artist, album_artists, album_artist_by_id FROM song
		WHERE missing = 0 AND album_id IN (SELECT value FROM json_each(?)) ORDER BY album_id, artists, album_artists, album_artist_by_id`, jsonList(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	type names struct {
		byID  string
		own   []string
		songs [][]string
	}
	of := map[string]*names{}
	for rows.Next() {
		var id, credit, artists, own, byID string
		if err := rows.Scan(&id, &artists, &credit, &own, &byID); err != nil {
			return err
		}
		if of[id] == nil {
			of[id] = &names{}
		}
		a := of[id]
		a.songs = append(a.songs, creditNames(artists))
		if credit == credits[id] {
			a.byID = cmp.Or(a.byID, byID)
			if a.own == nil {
				a.own = creditNames(own)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	main := make(map[string]string, len(of))
	for id, a := range of {
		main[id] = tags.MainArtist(credits[id], a.byID, a.own, a.songs)
	}
	for i := range songs {
		songs[i].MainArtist = main[songs[i].AlbumID]
	}
	return nil
}

// creditNames are the names in a stored list of credits.
func creditNames(stored string) []string {
	var cs []storedCredit
	_ = json.Unmarshal([]byte(stored), &cs)
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Name
	}
	return out
}

// SongsToName are a library's present songs, or those of albums only, in
// the order albums list them.
func (s *Store) SongsToName(ctx context.Context, libraryID int64, albums []string) ([]NamedSong, error) {
	return s.namedSongs(ctx, namedSong+` AND (?2 = '[]' OR s.album_id IN (SELECT value FROM json_each(?2)))
		ORDER BY s.album_id, s.disc, s.track, s.path`, libraryID, jsonList(albums))
}

// SongsForExample are up to three songs of a library that show what a
// pattern does: one of a compilation, one from a second disc, one of
// neither, always the same ones.
func (s *Store) SongsForExample(ctx context.Context, libraryID int64) ([]NamedSong, error) {
	var out []NamedSong
	seen := map[string]bool{}
	for _, which := range []string{
		`s.compilation = 0 AND s.disc < 2 AND s.album != '' AND s.track > 0`, `s.disc > 1`, `s.compilation = 1`, `1`} {
		found, err := s.namedSongs(ctx, namedSong+` AND `+which+` ORDER BY a.order_album_artist, s.album_id, s.disc, s.track, s.id LIMIT 1`, libraryID)
		if err != nil {
			return nil, err
		}
		for _, n := range found {
			if !seen[n.ID] && (which != `1` || len(out) == 0) {
				seen[n.ID] = true
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// SongsAt are all songs of a library by path, missing ones included: a
// path belongs to one song.
func (s *Store) SongsAt(ctx context.Context, libraryID int64) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, id FROM song WHERE library_id = ?`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var path, id string
		if err := rows.Scan(&path, &id); err != nil {
			return nil, err
		}
		out[path] = id
	}
	return out, rows.Err()
}

// FileMoved records that a file of a change is at its new path, in the
// change and wherever else the old one was kept: the song's, and the
// history of an album folder's image.
func (s *Store) FileMoved(ctx context.Context, id string, f TagChangeFile) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if f.SongID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE song SET path = ? WHERE id = ? AND library_id = ? AND path = ?`,
			f.ToPath, f.SongID, f.LibraryID, f.Path); err != nil {
			return err
		}
	} else if _, err := tx.ExecContext(ctx, `UPDATE tag_change_file SET path = ?1
			WHERE library_id = ?2 AND path = ?3 AND song_id IS NULL AND cover = 1`,
		f.ToPath, f.LibraryID, f.Path); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tag_change_file SET written = 1 WHERE change_id = ? AND position = ?`,
		id, f.Position); err != nil {
		return err
	}
	return tx.Commit()
}

// TagFileSkipped records why a renaming left one of its files where it is.
func (s *Store) TagFileSkipped(ctx context.Context, id string, position int, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tag_change_file SET skipped = ? WHERE change_id = ? AND position = ?`,
		jsonList([]string{reason}), id, position)
	return err
}

// LeftBehind is a file beside the songs that a renaming was to move and
// did not get to.
type LeftBehind struct{ Path, To string }

// LeftBehind are a library's, unless a later renaming moved something from
// there or the one that left it was undone.
func (s *Store) LeftBehind(ctx context.Context, libraryID int64) ([]LeftBehind, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.path, f.to_path, f.written = 0 AND c.undone = 0
		FROM tag_change_file f JOIN tag_change c ON c.id = f.change_id
		WHERE f.library_id = ? AND c.what = 'paths' AND f.song_id IS NULL AND f.to_path != ''
		ORDER BY c.created_at DESC, c.rowid DESC, f.position`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LeftBehind
	seen := map[string]bool{}
	for rows.Next() {
		var l LeftBehind
		var left bool
		if err := rows.Scan(&l.Path, &l.To, &left); err != nil {
			return nil, err
		}
		if left && !seen[l.Path] {
			out = append(out, l)
		}
		seen[l.Path] = true
	}
	return out, rows.Err()
}
