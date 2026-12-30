// Package trash deletes songs the way duplicates are put aside: their
// files are moved into the library's .beacon-deleted/ first and go for
// good 30 days later, together with the duplicates moved into
// .beacon-duplicates/ (docs/plans/own-library.md, "Deleting songs").
package trash

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// Folder is where a library's deleted songs go, at the top of its own
// folder: on the same file system, so moving is a rename, and skipped by
// the scanner as every folder starting with a dot is.
const Folder = ".beacon-deleted"

// Kept is how long a file put aside stays, from when it was moved.
const Kept = 30 * 24 * time.Hour

// The refusals.
var (
	// No song asked for is there.
	ErrNothing = errors.New("no song to delete")
	// A song's library is mounted read-only.
	ErrReadOnly = errors.New("the library is read-only")
	// A file could not be moved; none was, and nothing was changed.
	ErrMove = errors.New("could not move a file")
	// Something new is at a restored song's old place.
	ErrOccupied = errors.New("a file is at the old place")
	// A deleted song's file is no longer in the trash.
	ErrTrashGone = errors.New("the file is not in the trash any more")
)

// Job deletes, restores and empties. The caller lets one change through at
// a time, with no scan, measuring or duplicate decision beside it.
type Job struct {
	store *store.Store
	log   *slog.Logger
	now   func() time.Time
	// afterMove runs after each file moved; tests only.
	afterMove func()
}

func New(s *store.Store, log *slog.Logger) *Job {
	return &Job{store: s, log: log, now: time.Now}
}

// Deleted is what a deletion did.
type Deleted struct {
	Songs int
	Files int
}

// Delete moves the songs' files into their library's trash and marks them
// deleted. Side files beside a song with its name (an .lrc) go with it,
// unless another song there has that name too, and a folder left with
// nothing but side files (a cover, a rip log) goes whole.
func (j *Job) Delete(ctx context.Context, songs []store.TrashSong) (Deleted, error) {
	if len(songs) == 0 {
		return Deleted{}, ErrNothing
	}
	checked := map[string]bool{}
	for _, s := range songs {
		if checked[s.LibraryPath] {
			continue
		}
		ro, err := tagwrite.ReadOnly(s.LibraryPath)
		if err != nil || ro {
			return Deleted{}, fmt.Errorf("%w: %s", ErrReadOnly, s.LibraryName)
		}
		checked[s.LibraryPath] = true
	}
	files, folders, err := planDeletion(songs)
	if err != nil {
		return Deleted{}, err
	}
	unfinished, err := tagwrite.UnfinishedIn(ctx, j.store.Journal())
	if err != nil {
		return Deleted{}, err
	}
	moves := make([]store.TrashMove, len(files))
	for i, f := range files {
		if err := unfinished.Check(f.From); err != nil {
			return Deleted{}, fmt.Errorf("%w: %s: %w", ErrMove, f.From, err)
		}
		moves[i] = store.TrashMove{From: f.From, To: f.Path}
	}
	if err := j.store.PlanTrashMoves(ctx, moves); err != nil {
		return Deleted{}, err
	}
	if err := j.moveAll(ctx, moves); err != nil {
		return Deleted{}, err
	}
	ids := make([]string, len(songs))
	for i, s := range songs {
		ids[i] = s.ID
	}
	if err := j.store.RecordDeletion(ctx, ids, files, j.now()); err != nil {
		j.moves().Undo(ctx, journaled(moves))
		return Deleted{}, err
	}
	for _, dir := range folders {
		// Empty now, unless something arrived meanwhile: then it stays.
		_ = os.Remove(dir)
	}
	for _, f := range files {
		j.log.Info("deleted, moved into the trash", "from", f.From, "to", f.Path)
	}
	return Deleted{Songs: len(songs), Files: len(files)}, nil
}

// planDeletion picks each file's place in the trash, and the folders that
// go whole (to be removed once empty).
func planDeletion(songs []store.TrashSong) ([]store.TrashFile, []string, error) {
	batch := store.NewID()
	taken := map[string]bool{}
	moving := map[string]bool{}
	var files []store.TrashFile
	add := func(s store.TrashSong, from, songID string, main bool) error {
		if moving[from] {
			return nil
		}
		to, err := trashPath(s.LibraryPath, from, taken)
		if err != nil {
			return err
		}
		taken[to], moving[from] = true, true
		files = append(files, store.TrashFile{Path: to, From: from, LibraryID: s.LibraryID,
			LibraryPath: s.LibraryPath, Kind: store.TrashDeleted, Batch: batch, SongID: songID, Main: main})
		return nil
	}
	dirs := map[string]store.TrashSong{}
	var order []string
	going := map[string]bool{}
	for _, s := range songs {
		going[ondisk.Path(s.LibraryPath, s.Path)] = true
	}
	for _, s := range songs {
		from := ondisk.Path(s.LibraryPath, s.Path)
		if err := add(s, from, s.ID, true); err != nil {
			return nil, nil, err
		}
		dir := filepath.Dir(from)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %s: %w", ErrMove, dir, err)
		}
		stem := stemOf(from)
		// The lyrics of 01.mp3 are those of a 01.flac beside it too, in any
		// case where the disk finds them so.
		shared := slices.ContainsFunc(entries, func(e os.DirEntry) bool {
			return e.Type().IsRegular() && strings.EqualFold(stemOf(e.Name()), stem) && scanner.AudioSuffixes[suffixOf(e.Name())] && !going[filepath.Join(dir, e.Name())]
		})
		for _, e := range entries {
			name := e.Name()
			if shared || !e.Type().IsRegular() || !isSide(name) || stemOf(name) != stem {
				continue
			}
			if err := add(s, filepath.Join(dir, name), s.ID, false); err != nil {
				return nil, nil, err
			}
		}
		if _, ok := dirs[dir]; !ok {
			dirs[dir] = s
			order = append(order, dir)
		}
	}
	var folders []string
	for _, dir := range order {
		s := dirs[dir]
		if !fsmove.Inside(s.LibraryPath, dir) {
			continue // never the library's own folder
		}
		left, whole, err := leftOver(dir, moving)
		if err != nil {
			return nil, nil, err
		}
		if !whole {
			continue
		}
		for _, p := range left {
			if err := add(s, p, "", false); err != nil {
				return nil, nil, err
			}
		}
		folders = append(folders, dir)
	}
	return files, folders, nil
}

func stemOf(p string) string { return strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)) }

// leftOver are the files dir keeps once moving is gone, and whether they
// are only side files, so the folder goes whole.
func leftOver(dir string, moving map[string]bool) ([]string, bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %s: %w", ErrMove, dir, err)
	}
	var left []string
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if moving[p] {
			continue
		}
		if !e.Type().IsRegular() || !isSide(e.Name()) {
			return nil, false, nil
		}
		left = append(left, p)
	}
	return left, true, nil
}

func trashPath(libraryPath, from string, taken map[string]bool) (string, error) {
	if !fsmove.Inside(libraryPath, from) {
		return "", fmt.Errorf("%w: %s is not inside its library", ErrMove, from)
	}
	rel, _ := filepath.Rel(libraryPath, from)
	to, err := fsmove.FreeName(filepath.Join(libraryPath, Folder, rel), taken)
	if err != nil {
		return "", fmt.Errorf("%w: %s: %w", ErrMove, from, err)
	}
	return to, nil
}

// sideSuffixes are what an album folder holds beside its music, and goes
// with it. Anything else keeps a folder where it is: music in a format the
// scanner does not read (.dff, .tak), a video, whatever it is.
var sideSuffixes = map[string]bool{
	// Covers and scans.
	"jpg": true, "jpeg": true, "png": true, "webp": true, "gif": true, "bmp": true, "tif": true, "tiff": true,
	// Lyrics, notes, booklets.
	"lrc": true, "txt": true, "nfo": true, "pdf": true,
	// What a rip leaves: cue sheets, logs, checksums, playlists.
	"cue": true, "log": true, "accurip": true, "sfv": true, "md5": true, "ffp": true, "m3u": true, "m3u8": true,
}

// sideNames are the files systems leave in a folder by themselves.
var sideNames = map[string]bool{".ds_store": true, ".directory": true, "thumbs.db": true, "desktop.ini": true}

// isSide says whether a file goes along with a song or its folder. No
// other hidden file does: a .beacon-write-*.old is an original a tag write
// left.
func isSide(name string) bool {
	lower := strings.ToLower(name)
	if sideNames[lower] || strings.HasPrefix(name, "._") { // macOS's resource forks
		return true
	}
	return !strings.HasPrefix(name, ".") && sideSuffixes[suffixOf(name)]
}

func suffixOf(name string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
}

// Restore puts a deleted song's files back where they were and takes the
// deletion back; the next scan finds it there. The files left in its
// folder when that went whole come back with it. Refused with ErrOccupied
// when something new is at the song's place, ErrTrashGone when its file
// is no longer in the trash. A file beside it whose place is taken stays
// in the trash.
func (j *Job) Restore(ctx context.Context, songID string) error {
	files, err := j.store.DeletedSongFiles(ctx, songID)
	if err != nil {
		return err
	}
	// Emptied already: the song only waits for its plays to be sent.
	if len(files) == 0 || !files[0].Main {
		return fmt.Errorf("%w: %s", ErrTrashGone, songID)
	}
	var moves []store.TrashMove
	var restored []store.TrashFile
	for _, f := range files {
		if _, err := os.Lstat(f.Path); errors.Is(err, os.ErrNotExist) {
			if f.Main {
				return fmt.Errorf("%w: %s", ErrTrashGone, f.Path)
			}
			restored = append(restored, f) // nothing to move, only to forget
			continue
		}
		if _, err := os.Lstat(f.From); err == nil {
			if f.Main {
				return fmt.Errorf("%w: %s", ErrOccupied, f.From)
			}
			continue
		}
		if f.Main {
			if ro, err := tagwrite.ReadOnly(f.LibraryPath); err != nil || ro {
				return fmt.Errorf("%w: %s", ErrReadOnly, f.LibraryPath)
			}
		}
		moves = append(moves, store.TrashMove{From: f.Path, To: f.From})
		restored = append(restored, f)
	}
	if err := j.store.PlanTrashMoves(ctx, moves); err != nil {
		return err
	}
	if err := j.moveAll(ctx, moves); err != nil {
		return err
	}
	if err := j.store.RecordRestore(ctx, songID, restored); err != nil {
		j.moves().Undo(ctx, journaled(moves))
		return err
	}
	for _, m := range moves {
		j.log.Info("restored from the trash", "to", m.To)
	}
	return nil
}

// Emptied is what emptying did.
type Emptied struct {
	Files int
	// Deleted songs forgotten for good, and those kept until their plays
	// are sent.
	Songs   int
	Waiting int
	// OutOfReach are files due in a library whose folder is out of reach
	// (ondisk.Reachable): kept on record, for a later try.
	OutOfReach int
}

// Empty deletes the files put aside until then, and forgets the deleted songs
// whose files went. Only files recorded as moved there are deleted, never
// anything else in the folders.
func (j *Job) Empty(ctx context.Context, until time.Time) (Emptied, error) {
	due, err := j.store.DueTrash(ctx, until.Unix())
	if err != nil {
		return Emptied{}, err
	}
	var out Emptied
	var done []string
	for _, f := range due {
		root := filepath.Join(f.LibraryPath, folderOf(f.Kind))
		if !fsmove.Inside(root, f.Path) {
			// Kept on record, so the song is not forgotten with its file
			// still there.
			j.log.Error("a file recorded in the trash is outside it; left alone", "path", f.Path)
			continue
		}
		fi, err := os.Lstat(f.Path)
		switch {
		case errors.Is(err, os.ErrNotExist) && !ondisk.Reachable(f.LibraryPath):
			// The share not mounted: the file is not known to be gone.
			out.OutOfReach++
			continue
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			j.log.Warn("a file in the trash could not be looked at", "path", f.Path, "err", err)
			continue
		case fi.IsDir():
			// Kept on record, so it is not lost track of.
			j.log.Error("a folder where a file was put aside; left alone", "path", f.Path)
			continue
		default:
			if err := os.Remove(f.Path); err != nil {
				j.log.Warn("a file in the trash could not be deleted", "path", f.Path, "err", err)
				continue
			}
			out.Files++
			removeEmptyUpTo(filepath.Dir(f.Path), root)
		}
		done = append(done, f.Path)
	}
	if err := j.store.ForgetTrashFiles(ctx, done); err != nil {
		return out, err
	}
	out.Songs, out.Waiting, err = j.store.RemoveEmptiedDeleted(ctx, until.Unix())
	if out.Files > 0 || out.Songs > 0 {
		j.log.Info("trash emptied", "files", out.Files, "songs", out.Songs, "waiting", out.Waiting)
	}
	if out.OutOfReach > 0 {
		j.log.Warn("files in the trash of a library out of reach kept for later", "files", out.OutOfReach)
	}
	return out, err
}

func folderOf(kind string) string {
	if kind == store.TrashDuplicate {
		return duplicates.Folder
	}
	return Folder
}

// removeEmptyUpTo removes dir and the folders above it while they are
// empty, stopping at root, which stays.
func removeEmptyUpTo(dir, root string) {
	for fsmove.Inside(root, dir) {
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// EmptyDaily empties what is due at the start and once a day after, until
// ctx ends. guard runs it as a change the library allows only alone; a
// refusal (a scan running) is tried again a little later.
func (j *Job) EmptyDaily(ctx context.Context, guard func(func() error) error) {
	const retry = 10 * time.Minute
	wait := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		outOfReach := false
		err := guard(func() error {
			done, err := j.Empty(ctx, j.now().Add(-Kept))
			outOfReach = done.OutOfReach > 0
			return err
		})
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			j.log.Info("trash not emptied yet, trying again later", "err", err)
			wait = retry
		case outOfReach:
			wait = retry
		default:
			wait = 24 * time.Hour
		}
	}
}

// moves are the files moved into the trash and out of it, journaled by
// where they come from.
func (j *Job) moves() fsmove.Journaled {
	return fsmove.Journaled{Folders: []string{Folder, duplicates.Folder}, Forget: j.store.ForgetTrashMoves, Log: j.log, After: j.afterMove}
}

// moveAll makes the planned moves; if one fails, those made go back.
func (j *Job) moveAll(ctx context.Context, moves []store.TrashMove) error {
	if err := j.moves().Make(ctx, journaled(moves)); err != nil {
		return fmt.Errorf("%w: %w", ErrMove, err)
	}
	return nil
}

// Recover puts back the files of changes that never committed, at the
// start.
func (j *Job) Recover(ctx context.Context) error {
	moves, err := j.store.PendingTrashMoves(ctx)
	if err != nil {
		return err
	}
	return j.moves().Recover(ctx, journaled(moves))
}

func journaled(moves []store.TrashMove) []fsmove.Move {
	out := make([]fsmove.Move, len(moves))
	for i, m := range moves {
		out[i] = fsmove.Move{Key: m.From, From: m.From, To: m.To}
	}
	return out
}
