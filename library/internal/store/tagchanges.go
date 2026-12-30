package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// The kinds and states of a TagChange.
const (
	TagSave = "save"
	TagUndo = "undo"

	// What a change is of: tags, or where files are.
	ChangeTags  = "tags"
	ChangePaths = "paths"

	TagRunning = "running"
	TagDone    = "done"
	TagPartial = "partial"
	TagFailed  = "failed"
)

// TagSong is a present song as the tag editor needs it.
type TagSong struct {
	ID, AlbumID, Title, Album string
	LibraryID                 int64
	LibraryName, LibraryPath  string
	Path                      string
	Mtime, Size               int64
	Duration                  float64
	LoudnessChecked           bool
	TempoChecked              bool
}

// TagSongs are the present songs among songs, and of albums, in the order
// an album lists them.
func (s *Store) TagSongs(ctx context.Context, songs, albums []string) ([]TagSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.album_id, s.title, s.album, s.library_id, l.name, l.path,
			s.path, s.mtime, s.size, s.duration,
			s.loudness_checked_mtime = s.mtime, s.tempo_checked_mtime = s.mtime
		FROM song s JOIN library l ON l.id = s.library_id
		WHERE s.missing = 0 AND (s.id IN (SELECT value FROM json_each(?1))
			OR s.album_id IN (SELECT value FROM json_each(?2)))
		ORDER BY s.library_id, s.album_id, s.disc, s.track, s.path`, jsonList(songs), jsonList(albums))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagSong
	for rows.Next() {
		var t TagSong
		var album sql.NullString
		if err := rows.Scan(&t.ID, &album, &t.Title, &t.Album, &t.LibraryID, &t.LibraryName, &t.LibraryPath,
			&t.Path, &t.Mtime, &t.Size, &t.Duration, &t.LoudnessChecked, &t.TempoChecked); err != nil {
			return nil, err
		}
		t.AlbumID = album.String
		out = append(out, t)
	}
	return out, rows.Err()
}

// tagsJSON is tags by key, never null.
func tagsJSON(t map[string][]string) string {
	if t == nil {
		return "{}"
	}
	return mustJSON(t)
}

// jsonList is a list for json_each, never null.
func jsonList(values []string) string {
	if values == nil {
		values = []string{}
	}
	return mustJSON(values)
}

// SongFoldersShared are the folders among dirs that hold a present song of
// a library that is not among songs.
func (s *Store) SongFoldersShared(ctx context.Context, libraryID int64, dirs, songs []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, dir := range dirs {
		prefix := dir + "/"
		if dir == "." {
			prefix = ""
		}
		var shared bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM song
			WHERE library_id = ?1 AND missing = 0 AND substr(path, 1, length(?2)) = ?2
				AND instr(substr(path, length(?2) + 1), '/') = 0
				AND id NOT IN (SELECT value FROM json_each(?3)))`,
			libraryID, prefix, jsonList(songs)).Scan(&shared); err != nil {
			return nil, err
		}
		out[dir] = shared
	}
	return out, nil
}

// AlbumCovers are the image files a library's albums show, as the last
// regroup found them.
func (s *Store) AlbumCovers(ctx context.Context, libraryID int64) ([]Cover, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT cover_path, cover_version FROM album WHERE library_id = ? AND cover_path != ''`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Cover
	for rows.Next() {
		var c Cover
		if err := rows.Scan(&c.Path, &c.Version); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TagChange is one saving of tags or renaming of files, or the undoing of
// one.
type TagChange struct {
	ID, Kind, TargetID, Name string
	What                     string // ChangeTags when left empty
	CreatedAt                int64
	State, Error, Detail     string
	Undone                   bool
	// Rest: undone but for values changed since, which can be put back once
	// that is undone too.
	Rest bool
	// Batch is the run of many albums it belongs to, "" for one made singly.
	Batch string
	// How many files it is about, and how many were written.
	Files, Written int
	// The cover of the album its first song is in now, "" for a renaming.
	CoverArt string
}

// TagChangeFile is what a change did to one file.
type TagChangeFile struct {
	Position  int
	SongID    string // "" for a file beside the songs, or a song gone since
	LibraryID int64
	Path      string
	// ToPath is where a renaming puts it, "" for a file it leaves alone.
	ToPath string
	Title  string
	// By TagLib key, only those that changed; an empty list is a key the
	// file did not have.
	Before, After           map[string][]string
	Cover                   bool
	CoverBefore, CoverAfter string
	// CoverMore are the pictures that went, or came back, with the cover.
	CoverMore []CoverPicture
	Skipped   []string
	Written   bool
}

// CoverPicture is a kept picture and what it is called in its file.
type CoverPicture struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

// BeginTagChange records that a change has started; its files follow with
// PlanTagChange.
func (s *Store) BeginTagChange(ctx context.Context, c TagChange) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO tag_change (id, kind, target_id, name, created_at, state, what, batch)
		VALUES (?, ?, nullif(?, ''), ?, ?, ?, coalesce(nullif(?, ''), 'tags'), ?)`,
		c.ID, c.Kind, c.TargetID, c.Name, c.CreatedAt, TagRunning, c.What, c.Batch)
	return err
}

// PlanTagChange records what a change is about to do to its files, before
// the first of them is replaced, so a crash halfway can still be undone.
func (s *Store) PlanTagChange(ctx context.Context, id string, files []TagChangeFile) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, f := range files {
		if f.CoverMore == nil {
			f.CoverMore = []CoverPicture{}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tag_change_file (change_id, position, song_id, library_id, path,
				title, before, after, cover, cover_before, cover_after, cover_more, skipped, to_path)
			VALUES (?, ?, nullif(?, ''), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, i, f.SongID, f.LibraryID, f.Path, f.Title, tagsJSON(f.Before), tagsJSON(f.After),
			f.Cover, f.CoverBefore, f.CoverAfter, mustJSON(f.CoverMore), jsonList(f.Skipped), f.ToPath); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TagFileWritten marks one file of a change as written.
func (s *Store) TagFileWritten(ctx context.Context, id string, position int) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE tag_change_file SET written = 1 WHERE change_id = ? AND position = ?`, id, position)
	return err
}

// EndTagChange records how a change ended. An undo that is done marks its
// target undone, and taking back an undo makes what it had undone count
// again. One that got halfway marks nothing: it can simply be tried again.
func (s *Store) EndTagChange(ctx context.Context, id, state, key, detail string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE tag_change SET state = ?, error = ?, detail = ? WHERE id = ?`,
		state, key, detail, id); err != nil {
		return err
	}
	if state == TagDone {
		if _, err := tx.ExecContext(ctx, `UPDATE tag_change SET undone = 1
			WHERE id = (SELECT target_id FROM tag_change WHERE id = ?)`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tag_change SET undone = 0
			WHERE id = (SELECT t.target_id FROM tag_change c JOIN tag_change t ON t.id = c.target_id
				WHERE c.id = ? AND t.kind = 'undo')`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const tagChangeColumns = `c.id, c.kind, coalesce(c.target_id, ''), c.name, c.created_at, c.state, c.error, c.detail,
	c.what, c.undone, c.undone AND c.what = 'tags' AND EXISTS (SELECT 1 FROM tag_change_file f
		WHERE f.skipped NOT IN ('[]', '["song"]') AND f.change_id = (SELECT u.id FROM tag_change u
			WHERE u.target_id = c.id AND u.state = 'done' AND u.undone = 0 ORDER BY u.created_at DESC, u.rowid DESC LIMIT 1)),
	c.batch, (SELECT count(*) FROM tag_change_file f WHERE f.change_id = c.id),
	(SELECT count(*) FROM tag_change_file f WHERE f.change_id = c.id AND f.written = 1),
	coalesce((SELECT 'al-' || al.id || iif(al.cover_version = '', '', '_' || al.cover_version)
		FROM tag_change_file f JOIN song s ON s.id = f.song_id JOIN album al ON al.id = s.album_id
		WHERE f.change_id = c.id AND c.what = 'tags' ORDER BY f.position LIMIT 1), '')`

func scanTagChange(scan func(...any) error) (TagChange, error) {
	var c TagChange
	err := scan(&c.ID, &c.Kind, &c.TargetID, &c.Name, &c.CreatedAt, &c.State, &c.Error, &c.Detail,
		&c.What, &c.Undone, &c.Rest, &c.Batch, &c.Files, &c.Written, &c.CoverArt)
	return c, err
}

// TagChangeByID is one change, or ErrNotFound.
func (s *Store) TagChangeByID(ctx context.Context, id string) (TagChange, error) {
	c, err := scanTagChange(s.db.QueryRowContext(ctx,
		`SELECT `+tagChangeColumns+` FROM tag_change c WHERE c.id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// TagChangeFiles are a change's files, in the order it wrote them.
func (s *Store) TagChangeFiles(ctx context.Context, id string) ([]TagChangeFile, error) {
	return s.TagChangeFilePage(ctx, id, 0, -1)
}

// TagChangeSkipped is how many files a change left alone, all or in part.
func (s *Store) TagChangeSkipped(ctx context.Context, id string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM tag_change_file WHERE change_id = ? AND skipped != '[]'`, id).Scan(&n)
	return n, err
}

// TagChangeFilePage are limit of a change's files from offset, all from
// there with -1.
func (s *Store) TagChangeFilePage(ctx context.Context, id string, offset, limit int) ([]TagChangeFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT position, coalesce(song_id, ''), library_id, path, title, before, after,
			cover, cover_before, cover_after, cover_more, skipped, written, to_path
		FROM tag_change_file WHERE change_id = ? ORDER BY position LIMIT ? OFFSET ?`, id, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagChangeFile
	for rows.Next() {
		var f TagChangeFile
		var before, after, more, skipped string
		if err := rows.Scan(&f.Position, &f.SongID, &f.LibraryID, &f.Path, &f.Title, &before, &after,
			&f.Cover, &f.CoverBefore, &f.CoverAfter, &more, &skipped, &f.Written, &f.ToPath); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(before), &f.Before), json.Unmarshal([]byte(after), &f.After),
			json.Unmarshal([]byte(more), &f.CoverMore), json.Unmarshal([]byte(skipped), &f.Skipped)); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// TagChangeFilter narrows TagChanges to an album's or a song's, or to the
// saves or undos of a batch.
type TagChangeFilter struct {
	Album, Song   string
	Batch, Kind   string
	Failed        bool // only those not written, or not in full
	Offset, Limit int
}

// TagChanges lists changes, the latest first, and how many there are.
func (s *Store) TagChanges(ctx context.Context, f TagChangeFilter) ([]TagChange, int, error) {
	where, args := []string{"1"}, []any{}
	if f.Album != "" {
		where = append(where, `EXISTS (SELECT 1 FROM tag_change_file t JOIN song s ON s.id = t.song_id
			WHERE t.change_id = c.id AND s.album_id = ?)`)
		args = append(args, f.Album)
	}
	if f.Song != "" {
		where = append(where, `EXISTS (SELECT 1 FROM tag_change_file t WHERE t.change_id = c.id AND t.song_id = ?)`)
		args = append(args, f.Song)
	}
	if f.Batch != "" {
		where = append(where, `c.batch = ? AND c.kind = ?`)
		args = append(args, f.Batch, f.Kind)
	}
	if f.Failed {
		where = append(where, `c.state IN ('failed', 'partial')`)
	}
	from := ` FROM tag_change c WHERE ` + strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+tagChangeColumns+from+
		` ORDER BY c.created_at DESC, c.rowid DESC LIMIT ? OFFSET ?`, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []TagChange{}
	for rows.Next() {
		c, err := scanTagChange(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// TagHistoryEntry is a change, or all saves or all undos of one batch. Of a
// batch only what a change of many albums has is set: Kind, Batch, State,
// Undone, and CreatedAt of the latest.
type TagHistoryEntry struct {
	TagChange
	// Albums is how many albums a batch wrote, 0 for a single change; Failed
	// how often it did not, or not in full.
	Albums, Failed int
	// Since is when the first change of a batch was made.
	Since int64
}

// TagHistory lists changes with those of a batch as one, the latest first,
// and how many entries there are.
func (s *Store) TagHistory(ctx context.Context, offset, limit int) ([]TagHistoryEntry, int, error) {
	const grouped = ` FROM tag_change GROUP BY iif(batch = '', id, batch || ' ' || kind)`
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1`+grouped+`)`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT min(id), count(*), batch, kind, max(created_at), min(created_at),
			sum(state IN ('done', 'partial')), sum(state IN ('failed', 'partial')), max(state = 'running'),
			min(undone OR state = 'failed') AND max(undone)`+grouped+`
		ORDER BY max(created_at) DESC, max(rowid) DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []TagHistoryEntry{}
	single := map[string]int{}
	for rows.Next() {
		var e TagHistoryEntry
		var id string
		var n int
		var running bool
		if err := rows.Scan(&id, &n, &e.Batch, &e.Kind, &e.CreatedAt, &e.Since, &e.Albums, &e.Failed, &running, &e.Undone); err != nil {
			return nil, 0, err
		}
		if n == 1 {
			single[id] = len(out)
		}
		e.ID, e.What = e.Batch+"-"+e.Kind, ChangeTags
		switch {
		case running:
			e.State = TagRunning
		case e.Albums == 0:
			e.State = TagFailed
		case e.Failed > 0:
			e.State = TagPartial
		default:
			e.State = TagDone
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	for id, i := range single {
		c, err := s.TagChangeByID(ctx, id)
		if err != nil {
			return nil, 0, err
		}
		out[i] = TagHistoryEntry{TagChange: c}
	}
	return out, total, nil
}

// UnfinishedTagChanges are those a stop cut off.
func (s *Store) UnfinishedTagChanges(ctx context.Context) ([]string, error) {
	return s.strings(ctx, `SELECT id FROM tag_change WHERE state = ?`, TagRunning)
}

// NotMoved is a file a renaming did not move, though it is over.
type NotMoved struct {
	Change string
	TagChangeFile
	// There: its song still has the old path, or it is no song's.
	There bool
}

// NotMoved are those of all renamings, each with its id, library and paths,
// the last renaming first.
func (s *Store) NotMoved(ctx context.Context) ([]NotMoved, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, f.position, coalesce(f.song_id, ''), f.library_id, f.path, f.to_path,
			f.song_id IS NULL OR EXISTS (SELECT 1 FROM song s WHERE s.id = f.song_id AND s.library_id = f.library_id AND s.path = f.path)
		FROM tag_change c JOIN tag_change_file f ON f.change_id = c.id
		WHERE c.what = 'paths' AND c.state IN (?, ?) AND f.written = 0 AND f.to_path != ''
		ORDER BY c.created_at DESC, c.rowid DESC, f.position`, TagFailed, TagPartial)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NotMoved
	for rows.Next() {
		var f NotMoved
		if err := rows.Scan(&f.Change, &f.Position, &f.SongID, &f.LibraryID, &f.Path, &f.ToPath, &f.There); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// PutBack is what the undos of a change have done.
type PutBack struct {
	// Last are the files of the last one, with what it left alone.
	Last []TagChangeFile
	// Images are the album folders' pictures any of them put back, by path.
	Images map[int64]map[string]bool
}

// PutBackOf looks at the undos of a change that hold.
func (s *Store) PutBackOf(ctx context.Context, id string) (PutBack, error) {
	out := PutBack{Images: map[int64]map[string]bool{}}
	undos, err := s.strings(ctx, `SELECT id FROM tag_change WHERE target_id = ? AND state = ? AND undone = 0
		ORDER BY created_at DESC, rowid DESC`, id, TagDone)
	if err != nil {
		return out, err
	}
	for i, undo := range undos {
		files, err := s.TagChangeFiles(ctx, undo)
		if err != nil {
			return out, err
		}
		if i == 0 {
			out.Last = files
		}
		for _, f := range files {
			if f.SongID != "" || !f.Cover || !f.Written {
				continue
			}
			if out.Images[f.LibraryID] == nil {
				out.Images[f.LibraryID] = map[string]bool{}
			}
			out.Images[f.LibraryID][f.Path] = true
		}
	}
	return out, nil
}

// ForgetTagChanges drops the changes from before a time, and answers the
// pictures the remaining ones still need.
func (s *Store) ForgetTagChanges(ctx context.Context, before time.Time) (map[string]bool, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM tag_change WHERE created_at < ? AND state != ?`,
		before.Unix(), TagRunning); err != nil {
		return nil, err
	}
	kept, err := s.strings(ctx, `SELECT cover_before FROM tag_change_file WHERE cover_before != ''
		UNION SELECT cover_after FROM tag_change_file WHERE cover_after != ''
		UNION SELECT m.value ->> 'id' FROM tag_change_file, json_each(cover_more) m`)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(kept))
	for _, k := range kept {
		out[k] = true
	}
	return out, nil
}

func (s *Store) strings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
