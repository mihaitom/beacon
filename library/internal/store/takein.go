package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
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
	AddedAt     int64      `json:"addedAt"`
	DoneAt      int64      `json:"doneAt,omitempty"`
	LibraryName string     `json:"library"`
	LibraryPath string     `json:"-"`
}

// TakeInMatch says which songs the library has already: the path of the
// present song each matches, "" for none. Matched as moving in matches
// (moveInMatcher), among the library's present songs only: a missing one
// is no copy.
func (s *Store) TakeInMatch(ctx context.Context, libraryID int64, songs []MoveInSong) ([]string, error) {
	m, err := s.moveInMatcher(ctx, Libraries{libraryID})
	if err != nil {
		return nil, err
	}
	out := make([]string, len(songs))
	for i, x := range songs {
		if id := m.song(x); id != "" {
			if c := m.songs[m.byID[id]]; !c.missing {
				out[i] = c.path
			}
		}
	}
	return out, nil
}

// QueueTakeIn adds songs to the queue as one batch; those found already
// (there, by index) are stored as such, to be listed with the rest.
func (s *Store) QueueTakeIn(ctx context.Context, libraryID int64, userID, server, serverName string,
	songs []TakeInSong, there []string, now time.Time) (string, error) {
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
	t.tries, t.detail, t.path, t.added_at, t.done_at, l.name, l.path`

func scanTakeIn(row interface{ Scan(...any) error }) (TakeInItem, error) {
	var it TakeInItem
	var song string
	err := row.Scan(&it.ID, &it.Batch, &it.LibraryID, &it.UserID, &it.Server, &it.ServerName, &song,
		&it.State, &it.Tries, &it.Detail, &it.Path, &it.AddedAt, &it.DoneAt, &it.LibraryName, &it.LibraryPath)
	if err != nil {
		return it, err
	}
	return it, json.Unmarshal([]byte(song), &it.Song)
}

// NextTakeIn is the oldest waiting song, or ErrNotFound.
func (s *Store) NextTakeIn(ctx context.Context) (*TakeInItem, error) {
	it, err := scanTakeIn(s.db.QueryRowContext(ctx, `SELECT `+takeInColumns+`
		FROM take_in t JOIN library l ON l.id = t.library_id
		WHERE t.state = ? ORDER BY t.added_at, t.id LIMIT 1`, TakeInWaiting))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &it, nil
}

// TakeInWritingAt notes the file a song is being written to, before the
// first byte: a library stopped halfway removes it on its next start.
func (s *Store) TakeInWritingAt(ctx context.Context, id, tmp string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE take_in SET state = ?, path = ? WHERE id = ? AND state = ?`,
		TakeInWriting, tmp, id, TakeInWaiting)
	return err
}

// FinishTakeIn ends a song: done or there with its path, failed or stopped
// with why.
func (s *Store) FinishTakeIn(ctx context.Context, id, state, path, detail string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE take_in SET state = ?, path = ?, detail = ?, done_at = ?
		WHERE id = ?`, state, path, detail, now.UnixMilli(), id)
	return err
}

// RetryTakeIn counts a failed try and puts the song back in the queue.
func (s *Store) RetryTakeIn(ctx context.Context, id, detail string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE take_in SET state = ?, path = '', detail = ?, tries = tries + 1
		WHERE id = ?`, TakeInWaiting, detail, id)
	return err
}

// TakeInBeingWritten are the songs a stopped library left halfway, with
// the file each was being written to.
func (s *Store) TakeInBeingWritten(ctx context.Context) ([]TakeInItem, error) {
	return s.takeInList(ctx, `t.state = ?`, TakeInWriting)
}

// RequeueTakeIn puts a song left halfway back in the queue, uncounted: the
// library stopping is not the song's fault.
func (s *Store) RequeueTakeIn(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE take_in SET state = ?, path = '' WHERE id = ? AND state = ?`,
		TakeInWaiting, id, TakeInWriting)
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

// ClearTakeIn forgets every song that is through, done or not.
func (s *Store) ClearTakeIn(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM take_in WHERE state NOT IN (?, ?)`,
		TakeInWaiting, TakeInWriting)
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
// as their size.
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
