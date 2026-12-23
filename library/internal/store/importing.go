package store

import (
	"context"
	"path"
	"slices"
	"strings"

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

// OnAlbum is Match for a song about to be filed with its album: the path of
// the same song on the same album. On another one it is no copy, or a
// best-of would lose what the albums have.
func (x *TakeInIndex) OnAlbum(song MoveInSong) string {
	if strings.TrimSpace(song.Title) == "" && normMBID(song.Recording) == "" {
		return ""
	}
	id := x.m.song(song)
	if id == "" {
		return ""
	}
	have := x.m.songs[x.m.byID[id]]
	if song.Album != "" && tags.Fold(have.album) != tags.Fold(song.Album) {
		return ""
	}
	other := func(a, b int) bool { return a > 0 && b > 0 && a != b }
	if other(have.track, song.Track) || other(have.disc, song.Disc) {
		return ""
	}
	return path.Clean(have.path)
}
