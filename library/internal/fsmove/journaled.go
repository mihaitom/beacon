package fsmove

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/mihaitom/beacon/library/internal/ondisk"
)

// Move is a file about to be moved, both paths on disk in full. Key names
// its row in the journal.
type Move struct {
	Key  string
	From string
	To   string
}

// Journaled makes moves that were written down first, and takes them back:
// all of a change's files are moved or none. The journal's rows are removed
// in the transaction that records the change, so a row left over is a
// change that never committed (Recover).
type Journaled struct {
	// Folders are where in a library the files are put aside.
	Folders []string
	// Forget removes rows from the journal, by key.
	Forget func(ctx context.Context, keys []string) error
	Log    *slog.Logger
	// After runs after each file moved; tests only.
	After func()
}

// Make makes the planned moves; if one fails, those made go back.
func (j Journaled) Make(ctx context.Context, moves []Move) error {
	for i, m := range moves {
		if err := NoReplace(m.From, m.To); err != nil {
			j.Undo(ctx, moves[:i])
			j.forget(ctx, keys(moves[i:]))
			return fmt.Errorf("%s: %w", m.From, err)
		}
		if j.After != nil {
			j.After()
		}
	}
	return nil
}

// Undo puts moved files back and clears their journal rows. A file that
// cannot go back keeps its row, so the next start tries again.
func (j Journaled) Undo(ctx context.Context, moves []Move) {
	var back []string
	for i := len(moves) - 1; i >= 0; i-- {
		m := moves[i]
		// Not onto a name: over SMB a refused replace deletes the target.
		if err := NoReplace(m.To, m.From); err != nil {
			j.Log.Error("a moved file did not go back", "from", m.To, "to", m.From, "err", err)
			continue
		}
		back = append(back, m.Key)
	}
	j.forget(ctx, back)
}

func (j Journaled) forget(ctx context.Context, keys []string) {
	if err := j.Forget(ctx, keys); err != nil {
		j.Log.Error("journal of moved files not cleared", "folders", j.Folders, "err", err)
	}
}

// Recover puts back the files of changes that never committed: pending is
// what the journal still holds. A file still at its old place was never
// moved.
func (j Journaled) Recover(ctx context.Context, pending []Move) error {
	var done []string
	var errs []error
	for _, m := range pending {
		if _, err := os.Lstat(m.From); err == nil {
			// Never moved, unless something new took its place since: then
			// the moved file stays where it is, overwriting nothing. It
			// leaves the journal on purpose: which of the two is wanted is
			// not for Beacon to say, and off the record it is never emptied.
			if _, err := os.Lstat(m.To); err == nil {
				j.Log.Warn("a file to put back has a new file in its place; left where it is",
					"path", m.From, "moved to", m.To)
			}
			done = append(done, m.Key)
			continue
		}
		if _, err := os.Lstat(m.To); errors.Is(err, os.ErrNotExist) {
			if root, ok := j.libraryOf(m); ok && !ondisk.Reachable(root) {
				// The share not mounted: kept for a later try.
				errs = append(errs, fmt.Errorf("%s: %w", m.From, ondisk.ErrOutOfReach))
				continue
			}
			j.Log.Warn("a file to put back is in neither place", "path", m.From, "moved to", m.To)
			done = append(done, m.Key)
			continue
		}
		if err := NoReplace(m.To, m.From); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", m.To, err))
			continue
		}
		j.Log.Warn("an unfinished move undone", "path", m.From, "from", m.To)
		done = append(done, m.Key)
	}
	if err := j.Forget(ctx, done); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// libraryOf is the library folder a move is in, whichever way it goes. The
// paths are absolute and Linux's, as the library runs in the image only.
func (j Journaled) libraryOf(m Move) (string, bool) {
	sep := string(filepath.Separator)
	for _, p := range []string{m.To, m.From} {
		for _, folder := range j.Folders {
			if i := strings.Index(p, sep+folder+sep); i >= 0 {
				return filepath.Clean(sep + p[:i]), true
			}
		}
	}
	return "", false
}

func keys(moves []Move) []string {
	out := make([]string, len(moves))
	for i, m := range moves {
		out[i] = m.Key
	}
	return out
}
