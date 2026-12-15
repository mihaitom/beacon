package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
)

// Songs taken in from a linked server as files: a queue the take-in job
// works through, one row per song (docs/plans/own-library.md, "Taking music
// in from other servers").

// The states of a song in the queue.
const (
	TakeInWaiting = "waiting"
	TakeInWriting = "writing"
	TakeInDone    = "done"
	TakeInThere   = "there" // the library had it already
	TakeInFailed  = "failed"
	TakeInStopped = "stopped"
)

// TakeInSong is a song as the linked server describes it, for matching and
// naming before its file is read. Ref is its id there.
type TakeInSong struct {
	MoveInSong
	AlbumArtist string `json:"albumArtist"`
	Year        int    `json:"year"`
	Suffix      string `json:"suffix"`
	Size        int64  `json:"size"`
	CoverArt    string `json:"coverArt"`
}

// TakeInItem is one song in the queue.
type TakeInItem struct {
	ID          string     `json:"id"`
	Batch       string     `json:"batch"`
	LibraryID   int64      `json:"libraryId"`
	UserID      string     `json:"-"`
	Server      string     `json:"server"`
	ServerName  string     `json:"serverName"`
	Song        TakeInSong `json:"song"`
	State       string     `json:"state"`
	Tries       int        `json:"tries"`
	Detail      string     `json:"detail,omitempty"`
	Path        string     `json:"path,omitempty"`
	Target      string     `json:"-"`
	Placed      MoveInSong `json:"-"`
	AddedAt     int64      `json:"addedAt"`
	DoneAt      int64      `json:"doneAt,omitempty"`
	LibraryName string     `json:"library"`
	LibraryPath string     `json:"-"`
}

// TakeInIndex says which songs a library has already: its present songs (a
// missing one is no copy), and the files taken in that no scan has read
// yet. Matched as moving in matches (moveInMatcher). Building it reads the
// whole library, so the job keeps one and adds what it puts in place.
type TakeInIndex struct {
	m *moveInMatcher
	// The songs taken in that no scan has read yet, by server and id there.
	refs map[string]string
}

// unscanned: a take_in row whose file no scan has read as a present song
// (an old song missing at that path is not it).
const unscanned = `NOT EXISTS (SELECT 1 FROM song s WHERE s.library_id = t.library_id AND s.path = t.path
	AND s.missing = 0 AND s.deleted_at = 0)`

func takeInRef(server, ref string) string { return server + "\x00" + ref }

// TakeInIndex builds the index of a library.
func (s *Store) TakeInIndex(ctx context.Context, libraryID int64) (*TakeInIndex, error) {
	// A missing song is no copy, and would stand before a file taken in
	// as a candidate.
	x := &TakeInIndex{m: newMoveInMatcher(), refs: map[string]string{}}
	if err := s.loadMoveInSongs(ctx, x.m, Libraries{libraryID}, true); err != nil {
		return nil, err
	}
	items, err := s.takeInList(ctx, `t.library_id = ? AND t.state = ? AND t.placed != '' AND `+unscanned,
		libraryID, TakeInDone)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		// Gone again before a scan read it.
		if _, err := os.Stat(ondisk.Path(it.LibraryPath, it.Path)); err != nil {
			continue
		}
		x.Add(it.Server, it.Song.Ref, it.Placed, it.Path)
	}
	return x, nil
}

// Match is the path of the song the library has for this one, "" for none.
// server is where it comes from, "" for a song described by its file.
func (x *TakeInIndex) Match(server string, song MoveInSong) string {
	if server != "" {
		if p, ok := x.refs[takeInRef(server, song.Ref)]; ok {
			return p
		}
	}
	if id := x.m.song(song); id != "" {
		if c := x.m.songs[x.m.byID[id]]; !c.missing {
			return c.path
		}
	}
	return ""
}

// Add notes a file put in place at path: song by its own tags, from ref on
// server.
func (x *TakeInIndex) Add(server, ref string, song MoveInSong, path string) {
	x.refs[takeInRef(server, ref)] = path
	x.m.addSong(moveInCandidate{id: "take-in:" + path, path: path, album: song.Album, disc: song.Disc,
		track: song.Track, duration: song.Duration}, song.Title, song.Artist, song.Recording, song.ISRC)
}

// TakeInQueued are the songs of a server waiting for a library, by their
// id there: asked for again, they are not queued twice.
func (s *Store) TakeInQueued(ctx context.Context, libraryID int64, server string) (map[string]bool, error) {
	items, err := s.takeInList(ctx, `t.library_id = ? AND t.server = ? AND t.state IN (?, ?)`,
		libraryID, server, TakeInWaiting, TakeInWriting)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, it := range items {
		out[it.Song.Ref] = true
	}
	return out, nil
}

// QueueTakeIn adds songs to the queue as one batch; those found already
// (there, by index) are stored as such, to be listed with the rest, and
// those waiting already (skip) are left out.
func (s *Store) QueueTakeIn(ctx context.Context, libraryID int64, userID, server, serverName string,
	songs []TakeInSong, there []string, skip []bool, now time.Time) (string, error) {
	batch := NewID()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO take_in (id, batch, library_id, user_id, server,
		server_name, song, state, path, added_at, done_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return "", err
	}
	defer stmt.Close()
	// One millisecond apart, so the queue keeps the order they came in.
	added := now.UnixMilli()
	for i, song := range songs {
		if i < len(skip) && skip[i] {
			continue
		}
		body, err := json.Marshal(song)
		if err != nil {
			return "", err
		}
		state, path, done := TakeInWaiting, "", int64(0)
		if i < len(there) && there[i] != "" {
			state, path, done = TakeInThere, there[i], added
		}
		if _, err := stmt.ExecContext(ctx, NewID(), batch, libraryID, userID, server, serverName,
			string(body), state, path, added+int64(i), done); err != nil {
			return "", err
		}
	}
	return batch, tx.Commit()
}

const takeInColumns = `t.id, t.batch, t.library_id, t.user_id, t.server, t.server_name, t.song, t.state,
	t.tries, t.detail, t.path, t.target, t.placed, t.added_at, t.done_at, l.name, l.path`

func scanTakeIn(row interface{ Scan(...any) error }) (TakeInItem, error) {
	var it TakeInItem
	var song, placed string
	err := row.Scan(&it.ID, &it.Batch, &it.LibraryID, &it.UserID, &it.Server, &it.ServerName, &song,
		&it.State, &it.Tries, &it.Detail, &it.Path, &it.Target, &placed, &it.AddedAt, &it.DoneAt,
		&it.LibraryName, &it.LibraryPath)
	if err != nil {
		return it, err
	}
	if placed != "" {
		if err := json.Unmarshal([]byte(placed), &it.Placed); err != nil {
			return it, err
		}
	}
	return it, json.Unmarshal([]byte(song), &it.Song)
}

// NextTakeIn is the oldest waiting song, those tried again after the
// others, or ErrNotFound. A song tried again waits until retryAfter has
// passed since (TakeInRetryDue).
func (s *Store) NextTakeIn(ctx context.Context, now time.Time, retryAfter time.Duration) (*TakeInItem, error) {
	it, err := scanTakeIn(s.db.QueryRowContext(ctx, `SELECT `+takeInColumns+`
		FROM take_in t JOIN library l ON l.id = t.library_id
		WHERE t.state = ? AND (t.tries = 0 OR t.added_at <= ?) ORDER BY t.tries > 0, t.added_at, t.id LIMIT 1`,
		TakeInWaiting, now.Add(-retryAfter).UnixMilli()))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &it, nil
}

// TakeInWritingAt notes the file a song is being written to, before the
// first byte: a library stopped halfway removes it on its next start. False
// when the song is no longer waiting: stopped meanwhile.
func (s *Store) TakeInWritingAt(ctx context.Context, id, tmp string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE take_in SET state = ?, path = ? WHERE id = ? AND state = ?`,
		TakeInWriting, tmp, id, TakeInWaiting)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// TakeInPlacing notes where a song's file is about to be moved, and by
// which tags it was matched, right before the move. False when the song is
// no longer being written: then it is not moved.
func (s *Store) TakeInPlacing(ctx context.Context, id, target string, placed MoveInSong) (bool, error) {
	b, err := json.Marshal(placed)
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE take_in SET target = ?, placed = ? WHERE id = ? AND state = ?`,
		target, string(b), id, TakeInWriting)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// FinishTakeIn ends a song still in the queue: done or there with its path,
// failed or stopped with why. One stopped meanwhile stays stopped.
func (s *Store) FinishTakeIn(ctx context.Context, id, state, path, detail string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE take_in SET state = ?, path = ?, detail = ?, done_at = ?
		WHERE id = ? AND state IN (?, ?)`, state, path, detail, now.UnixMilli(), id, TakeInWaiting, TakeInWriting)
	return err
}

// RetryTakeIn counts a failed try and puts the song back in the queue,
// behind what was asked for before now: added_at is when it was tried.
func (s *Store) RetryTakeIn(ctx context.Context, id, detail string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE take_in SET state = ?, path = '', target = '', placed = '',
		detail = ?, tries = tries + 1, added_at = ? WHERE id = ? AND state = ?`,
		TakeInWaiting, detail, now.UnixMilli(), id, TakeInWriting)
	return err
}

// TakeInRetryDue is when the first song tried again may be tried once
// more, retryAfter after its try; false when none waits.
func (s *Store) TakeInRetryDue(ctx context.Context, retryAfter time.Duration) (time.Time, bool, error) {
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MIN(added_at) FROM take_in WHERE state = ? AND tries > 0`,
		TakeInWaiting).Scan(&at)
	if err != nil || !at.Valid {
		return time.Time{}, false, err
	}
	return time.UnixMilli(at.Int64).Add(retryAfter), true, nil
}

// TakeInBeingWritten are the songs a stopped library left halfway, with
// the file each was being written to.
func (s *Store) TakeInBeingWritten(ctx context.Context) ([]TakeInItem, error) {
	return s.takeInList(ctx, `t.state = ?`, TakeInWriting)
}

// RequeueTakeIn puts a song left halfway back in the queue, uncounted: the
// library stopping is not the song's fault.
func (s *Store) RequeueTakeIn(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE take_in SET state = ?, path = '', target = '', placed = ''
		WHERE id = ? AND state = ?`, TakeInWaiting, id, TakeInWriting)
	return err
}

// StopTakeIn stops every song still waiting.
func (s *Store) StopTakeIn(ctx context.Context, now time.Time) (int, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE take_in SET state = ?, done_at = ? WHERE state = ?`,
		TakeInStopped, now.UnixMilli(), TakeInWaiting)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ClearTakeIn forgets every song that is through, done or not; but not,
// for a day, a file no scan has read yet, which only its row says is there.
func (s *Store) ClearTakeIn(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM take_in AS t WHERE t.state NOT IN (?, ?)
		AND NOT (t.state = ? AND t.done_at > ? AND `+unscanned+`)`,
		TakeInWaiting, TakeInWriting, TakeInDone, now.Add(-24*time.Hour).UnixMilli())
	return err
}

// TakeInCounts are how many songs are in each state.
func (s *Store) TakeInCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT state, COUNT(*) FROM take_in GROUP BY state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		out[state] = n
	}
	return out, rows.Err()
}

// TakeInWaitingBytes is what the songs still waiting in a library announce
// as their size (each bounded when it was asked for).
func (s *Store) TakeInWaitingBytes(ctx context.Context, libraryID int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(json_extract(song, '$.size')), 0) FROM take_in
		WHERE library_id = ? AND state IN (?, ?)`, libraryID, TakeInWaiting, TakeInWriting).Scan(&n)
	return n, err
}

// TakeInInState lists the songs in these states, newest first, at most
// limit.
func (s *Store) TakeInInState(ctx context.Context, limit int, states ...string) ([]TakeInItem, error) {
	b, err := json.Marshal(states)
	if err != nil {
		return nil, err
	}
	return s.takeInList(ctx, `t.state IN (SELECT value FROM json_each(?)) ORDER BY t.done_at DESC, t.added_at DESC
		LIMIT ?`, string(b), limit)
}

func (s *Store) takeInList(ctx context.Context, where string, args ...any) ([]TakeInItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+takeInColumns+`
		FROM take_in t JOIN library l ON l.id = t.library_id WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TakeInItem
	for rows.Next() {
		it, err := scanTakeIn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
