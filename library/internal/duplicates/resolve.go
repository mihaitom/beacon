package duplicates

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Folder is where a library's duplicates go, at the top of its own folder:
// on the same file system as the copy, so moving is a rename, and skipped
// by the scanner as every folder starting with a dot is.
const Folder = ".beacon-duplicates"

// The refusals of Resolve.
var (
	// The group is gone, or fewer than two of its copies are left.
	ErrGone = errors.New("the group is gone")
	// keep is not one of the group's copies.
	ErrNotInGroup = errors.New("not one of the group's copies")
	// A copy changed since the last scan: the decision was made on
	// something that no longer holds.
	ErrChanged = errors.New("a copy changed since the last scan")
	// A file could not be moved; none was, and nothing was carried.
	ErrMove = errors.New("could not move a copy")
)

// Resolved is what a decision did: the copy kept, and the songs whose
// files were moved away, whose history went to it.
type Resolved struct {
	Kept  store.DuplicateSong
	Moved []string
}

// Resolve keeps one copy of a group and moves the others' files into their
// library's duplicates folder. whileIdle runs it with no scan going.
//
// The moves are written down first (store.PlanDuplicateMoves), and the
// transaction that carries the history removes that record: a crash in
// between leaves it, and Recover puts the files back at the next start.
func (j *Job) Resolve(ctx context.Context, groupID, keep string, whileIdle func(func() error) error) (Resolved, error) {
	var out Resolved
	err := j.Decide(func() error {
		return whileIdle(func() error {
			g, err := j.store.DuplicateGroupByID(ctx, groupID)
			if errors.Is(err, store.ErrNotFound) || (err == nil && len(g.Songs) < 2) {
				return ErrGone
			}
			if err != nil {
				return err
			}
			var kept *store.DuplicateSong
			var others []store.DuplicateSong
			for i, s := range g.Songs {
				if s.ID == keep {
					kept = &g.Songs[i]
				} else {
					others = append(others, s)
				}
			}
			if kept == nil {
				return ErrNotInGroup
			}
			for _, s := range g.Songs {
				fi, err := os.Lstat(ondisk.Path(s.LibraryPath, s.Path))
				if err != nil || fi.ModTime().Unix() != s.Mtime || fi.Size() != s.Size {
					return fmt.Errorf("%w: %s", ErrChanged, s.Path)
				}
			}
			moves, err := planMoves(others)
			if err != nil {
				return err
			}
			if err := j.store.PlanDuplicateMoves(ctx, moves); err != nil {
				return err
			}
			if err := j.moveAll(ctx, moves); err != nil {
				return err
			}
			ids := make([]string, len(others))
			for i, s := range others {
				ids[i] = s.ID
			}
			if err := j.store.ResolveDuplicates(ctx, g.ID, *kept, moves); err != nil {
				j.undo(ctx, moves)
				return err
			}
			out = Resolved{Kept: *kept, Moved: ids}
			for _, m := range moves {
				j.log.Info("duplicate moved", "from", m.From, "to", m.To, "kept", kept.Path)
			}
			return nil
		})
	})
	return out, err
}

// Decide runs f as a decision on the songs: one at a time, and none
// while a search runs, which would store groups from before it. Refused
// with ErrRunning. Handing a missing song's history to a new file is one
// too: a decision running beside it could move the new file away.
func (j *Job) Decide(f func() error) error {
	if !j.beginResolving() {
		return ErrRunning
	}
	defer j.endResolving()
	return f()
}

func (j *Job) beginResolving() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.Running || j.resolving {
		return false
	}
	j.resolving = true
	return true
}

func (j *Job) endResolving() {
	j.mu.Lock()
	j.resolving = false
	j.mu.Unlock()
}

// planMoves picks each copy's place in its library's duplicates folder, at
// the same path below it, "name_1.ext" and on where a name is taken.
func planMoves(songs []store.DuplicateSong) ([]store.DuplicateMove, error) {
	var out []store.DuplicateMove
	taken := map[string]bool{}
	for _, s := range songs {
		from := ondisk.Path(s.LibraryPath, s.Path)
		rel, err := filepath.Rel(s.LibraryPath, from)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("%w: %s is not inside its library", ErrMove, s.Path)
		}
		to, err := fsmove.FreeName(filepath.Join(s.LibraryPath, Folder, rel), taken)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrMove, s.Path, err)
		}
		taken[to] = true
		out = append(out, store.DuplicateMove{SongID: s.ID, From: from, To: to})
	}
	return out, nil
}

// moveAll makes the planned moves; if one fails, those made go back.
func (j *Job) moveAll(ctx context.Context, moves []store.DuplicateMove) error {
	for i, m := range moves {
		if err := fsmove.NoReplace(m.From, m.To); err != nil {
			j.undo(ctx, moves[:i])
			if forgetErr := j.store.ForgetDuplicateMoves(ctx, songIDs(moves[i:])); forgetErr != nil {
				j.log.Error("journal not cleared", "err", forgetErr)
			}
			return fmt.Errorf("%w: %s: %w", ErrMove, m.From, err)
		}
		if j.afterMove != nil {
			j.afterMove()
		}
	}
	return nil
}

// undo puts moved files back and clears their journal rows. A file that
// cannot go back keeps its row, so the next start tries again.
func (j *Job) undo(ctx context.Context, moves []store.DuplicateMove) {
	var back []string
	for i := len(moves) - 1; i >= 0; i-- {
		m := moves[i]
		// Not onto a name: over SMB a refused replace deletes the target.
		if err := fsmove.NoReplace(m.To, m.From); err != nil {
			j.log.Error("a moved duplicate did not go back", "from", m.To, "to", m.From, "err", err)
			continue
		}
		back = append(back, m.SongID)
	}
	if err := j.store.ForgetDuplicateMoves(ctx, back); err != nil {
		j.log.Error("journal not cleared", "err", err)
	}
}

// Recover puts back the files of decisions that never committed, at the
// start: their history stayed where it was, so must they. A file still at
// its old place was never moved.
func (j *Job) Recover(ctx context.Context) error {
	moves, err := j.store.PendingDuplicateMoves(ctx)
	if err != nil {
		return err
	}
	var done []string
	var errs []error
	for _, m := range moves {
		if _, err := os.Lstat(m.From); err == nil {
			// Never moved, unless something new took its place since: then
			// the moved file stays where it is, overwriting nothing.
			if _, err := os.Lstat(m.To); err == nil {
				j.log.Warn("a duplicate to put back has a new file in its place; left in the duplicates folder",
					"path", m.From, "moved to", m.To)
			}
			done = append(done, m.SongID)
			continue
		}
		if _, err := os.Lstat(m.To); errors.Is(err, os.ErrNotExist) {
			if root, ok := libraryOf(m.To); ok && !ondisk.Reachable(root) {
				// The share not mounted: kept for a later try.
				errs = append(errs, fmt.Errorf("%s: %w", m.From, ondisk.ErrOutOfReach))
				continue
			}
			j.log.Warn("a duplicate to put back is in neither place", "path", m.From, "moved to", m.To)
			done = append(done, m.SongID)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(m.From), 0o755); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := fsmove.NoReplace(m.To, m.From); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", m.To, err))
			continue
		}
		j.log.Warn("an unfinished duplicate decision undone", "path", m.From)
		done = append(done, m.SongID)
	}
	if err := j.store.ForgetDuplicateMoves(ctx, done); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// libraryOf is the library folder a path in its duplicates folder is in.
func libraryOf(path string) (string, bool) {
	i := strings.Index(path, string(filepath.Separator)+Folder+string(filepath.Separator))
	if i < 0 {
		return "", false
	}
	return filepath.Clean(string(filepath.Separator) + path[:i]), true
}

func songIDs(moves []store.DuplicateMove) []string {
	out := make([]string, len(moves))
	for i, m := range moves {
		out[i] = m.SongID
	}
	return out
}
