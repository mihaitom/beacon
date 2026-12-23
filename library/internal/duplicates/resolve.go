package duplicates

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Folder is where a library's duplicates go, at the top of its own folder:
// on the same file system as the copy, so moving is a rename, and skipped
// by the scanner as every folder starting with a dot is.
const Folder = store.DuplicatesFolder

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
			if err := unchanged(g.Songs); err != nil {
				return err
			}
			out, err = j.keepOne(ctx, g.ID, *kept, others)
			return err
		})
	})
	return out, err
}

// unchanged: the songs' files are what the last scan read.
func unchanged(songs []store.DuplicateSong) error {
	for _, s := range songs {
		fi, err := os.Lstat(ondisk.Path(s.LibraryPath, s.Path))
		if err != nil || fi.ModTime().Unix() != s.Mtime || fi.Size() != s.Size {
			return fmt.Errorf("%w: %s", ErrChanged, s.Path)
		}
	}
	return nil
}

// keepOne moves the others away and gives kept their history.
func (j *Job) keepOne(ctx context.Context, group string, kept store.DuplicateSong, others []store.DuplicateSong) (Resolved, error) {
	moves, err := planMoves(others)
	if err != nil {
		return Resolved{}, err
	}
	if err := j.store.PlanDuplicateMoves(ctx, moves); err != nil {
		return Resolved{}, err
	}
	if err := j.moves().Make(ctx, journaled(moves)); err != nil {
		return Resolved{}, fmt.Errorf("%w: %w", ErrMove, err)
	}
	ids := make([]string, len(others))
	for i, s := range others {
		ids[i] = s.ID
	}
	if err := j.store.ResolveDuplicates(ctx, group, kept, moves); err != nil {
		j.moves().Undo(ctx, journaled(moves))
		return Resolved{}, err
	}
	for _, m := range moves {
		j.log.Info("duplicate moved", "from", m.From, "to", m.To, "kept", kept.Path)
	}
	return Resolved{Kept: kept, Moved: ids}, nil
}

// Replace has song take an old one's place, without a search having found
// them: its history, and its name where the new file could not have that
// while the old one was there. Answers where the new file is then.
func (j *Job) Replace(ctx context.Context, song, old string, whileIdle func(func() error) error) (string, error) {
	var at string
	err := j.Decide(func() error {
		return whileIdle(func() error {
			both, err := j.store.PresentSongs(ctx, []string{song, old})
			if err != nil {
				return err
			}
			if len(both) != 2 {
				return ErrGone
			}
			if err := unchanged(both); err != nil {
				return err
			}
			kept := both[0]
			if _, err := j.keepOne(ctx, "", kept, both[1:]); err != nil {
				return err
			}
			at = j.rename(ctx, kept, strings.TrimSuffix(both[1].Path, path.Ext(both[1].Path))+path.Ext(kept.Path))
			return nil
		})
	})
	return at, err
}

// rename gives a song's file the name it should have; it keeps its own
// where that does not work.
func (j *Job) rename(ctx context.Context, s store.DuplicateSong, to string) string {
	if to == s.Path {
		return to
	}
	from, dst := ondisk.Path(s.LibraryPath, s.Path), ondisk.Path(s.LibraryPath, to)
	if err := fsmove.NoReplace(from, dst); err != nil {
		j.log.Info("a song keeps its name: the one wanted is taken", "path", s.Path, "wanted", to, "err", err)
		return s.Path
	}
	if err := j.store.SongMoved(ctx, s.ID, to); err != nil {
		// The next scan recognises the moved file otherwise.
		if back := fsmove.NoReplace(dst, from); back == nil {
			return s.Path
		}
		j.log.Error("a renamed song is not stored yet", "path", to, "err", err)
	}
	return to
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
		if !fsmove.Inside(s.LibraryPath, from) {
			return nil, fmt.Errorf("%w: %s is not inside its library", ErrMove, s.Path)
		}
		rel, err := filepath.Rel(s.LibraryPath, from)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrMove, s.Path, err)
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

// moves are the files moved into the duplicates folder, journaled by their
// song.
func (j *Job) moves() fsmove.Journaled {
	return fsmove.Journaled{Folder: Folder, Forget: j.store.ForgetDuplicateMoves, Log: j.log, After: j.afterMove}
}

// Recover puts back the files of decisions that never committed, at the
// start: their history stayed where it was, so must they.
func (j *Job) Recover(ctx context.Context) error {
	moves, err := j.store.PendingDuplicateMoves(ctx)
	if err != nil {
		return err
	}
	return j.moves().Recover(ctx, journaled(moves))
}

func journaled(moves []store.DuplicateMove) []fsmove.Move {
	out := make([]fsmove.Move, len(moves))
	for i, m := range moves {
		out[i] = fsmove.Move{Key: m.SongID, From: m.From, To: m.To}
	}
	return out
}
