package store

import (
	"context"

	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// WriteJournal is tagwrite's journal, in library.db.
type WriteJournal struct{ s *Store }

// Journal returns the journal of writes into music files.
func (s *Store) Journal() WriteJournal { return WriteJournal{s} }

// Begin records a write about to start.
func (j WriteJournal) Begin(ctx context.Context, e tagwrite.JournalEntry) (int64, error) {
	res, err := j.s.db.ExecContext(ctx,
		`INSERT INTO write_journal (path, runs, temp_path) VALUES (?, ?, ?)`,
		e.Path, tagwrite.EncodeRuns(e.Runs), e.Temp)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Done forgets a write that finished, or was undone.
func (j WriteJournal) Done(ctx context.Context, id int64) error {
	_, err := j.s.db.ExecContext(ctx, `DELETE FROM write_journal WHERE id = ?`, id)
	return err
}

// Settled marks a write of which only leftovers are to be cleared away.
func (j WriteJournal) Settled(ctx context.Context, id int64) error {
	_, err := j.s.db.ExecContext(ctx, `UPDATE write_journal SET settled = 1 WHERE id = ?`, id)
	return err
}

// Pending lists the writes a crash interrupted.
func (j WriteJournal) Pending(ctx context.Context) ([]tagwrite.JournalEntry, error) {
	rows, err := j.s.db.QueryContext(ctx,
		`SELECT id, path, runs, temp_path, settled FROM write_journal ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tagwrite.JournalEntry
	for rows.Next() {
		var e tagwrite.JournalEntry
		var runs []byte
		if err := rows.Scan(&e.ID, &e.Path, &runs, &e.Temp, &e.Settled); err != nil {
			return nil, err
		}
		if e.Runs, err = tagwrite.DecodeRuns(runs); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
