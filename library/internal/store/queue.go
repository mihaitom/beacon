package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// PlayQueue is the queue an account left on the server.
type PlayQueue struct {
	// Songs are the queue's songs the account may see now.
	Songs []*Song
	// Current is the current song's index in Songs, -1 when it is not
	// among them.
	Current int
	// Position is milliseconds into the current song.
	Position  int64
	ChangedBy string
	ChangedAt int64 // Unix milliseconds
}

// SavePlayQueue keeps an account's queue; no songs clears it. current is
// an index into songIDs.
func (s *Store) SavePlayQueue(ctx context.Context, userID string, songIDs []string, current int, position int64, changedBy string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM play_queue WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if len(songIDs) > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO play_queue (user_id, current, position, changed_by, changed_at)
			VALUES (?, ?, ?, ?, ?)`, userID, current, position, changedBy, time.Now().UnixMilli()); err != nil {
			return err
		}
		for i, id := range songIDs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO play_queue_song (user_id, position, song_id) VALUES (?, ?, ?)`,
				userID, i, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// GetPlayQueue is the account's queue, or ErrNotFound when it has none.
func (s *Store) GetPlayQueue(ctx context.Context, userID string, libs Libraries) (*PlayQueue, error) {
	q := &PlayQueue{Current: -1}
	var current int
	err := s.db.QueryRowContext(ctx, `SELECT current, position, changed_by, changed_at FROM play_queue WHERE user_id = ?`,
		userID).Scan(&current, &q.Position, &q.ChangedBy, &q.ChangedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT song_id FROM play_queue_song WHERE user_id = ? ORDER BY position`, userID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A song that went missing or out of reach drops out; the current one
	// keeps pointing at the same song.
	cond, args := visibleSongs(libs)
	songs, err := s.songs(ctx, `s.id IN (SELECT song_id FROM play_queue_song WHERE user_id = ?) AND `+cond,
		append([]any{userID}, args...)...)
	if err != nil {
		return nil, err
	}
	byID := map[string]*Song{}
	for _, sg := range songs {
		byID[sg.ID] = sg
	}
	for i, id := range ids {
		sg, ok := byID[id]
		if !ok {
			continue
		}
		if i == current {
			q.Current = len(q.Songs)
		}
		q.Songs = append(q.Songs, sg)
	}
	return q, nil
}
