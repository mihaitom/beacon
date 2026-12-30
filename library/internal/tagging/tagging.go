// Package tagging edits the tags of songs for an administrator: reading
// them for the editor, saving a set of songs as one change, and taking a
// change back for 30 days (docs/plans/tagging.md). How a file is written is
// tagedit's.
package tagging

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/task"
)

// Kept is how long a change can be taken back, as long as a deleted song
// is kept.
const Kept = 30 * 24 * time.Hour

var (
	ErrNothing     = errors.New("nothing to change")
	ErrUndone      = errors.New("already taken back")
	ErrNothingLeft = errors.New("every value has changed since")
	ErrRunning     = errors.New("the change is still being written")
)

// Why a file cannot be written, for the editor.
const (
	LockedReadOnly    = "read_only"
	LockedHardlinked  = "hardlinked"
	LockedUnsupported = "unsupported"
	LockedUnreadable  = "unreadable"
	LockedBroken      = "broken" // tagwrite.ErrBroken
)

// What saving would do to the albums, asked about first.
const (
	WarnSplit = "split"
	WarnMerge = "merge"
)

// Warning is one album a change would tear apart or join with another.
type Warning struct{ Kind, Album string }

// ConfirmError: a change the administrator has to agree to first.
type ConfirmError struct{ Warnings []Warning }

func (e *ConfirmError) Error() string { return "the change regroups albums" }

// FileError names the file a change stopped at.
type FileError struct {
	Path string
	Err  error
}

func (e *FileError) Error() string { return e.Path + ": " + e.Err.Error() }
func (e *FileError) Unwrap() error { return e.Err }

// Detail is what the app tells beside an error's key: where one has words
// of its own there, the file, the field and the reason on a line each,
// either of the last two possibly empty. Else the error as it is.
func Detail(err error) string {
	var file *FileError
	if !errors.As(err, &file) || ErrorKey(err) == KeyFailed {
		return err.Error()
	}
	var field *tagedit.FieldError
	name, reason := "", ""
	switch ErrorKey(err) {
	case KeyBroken, KeyTaken, KeyDenied, KeyUnreachable, KeyInterrupted, KeyNoSpace, KeyUnfinished:
		return strings.ReplaceAll(file.Path, "\n", " ") + "\n\n" // the key says it all
	}
	if errors.As(err, &field) {
		name, reason = field.Field, field.Reason
	} else {
		reason = file.Err.Error()
		for _, known := range []error{tagwrite.ErrUnsupported, tagedit.ErrCheck, tagwrite.ErrChanged, tagwrite.ErrHardlinked, tagwrite.ErrReadOnly} {
			reason = strings.TrimPrefix(strings.TrimPrefix(reason, known.Error()), ": ")
		}
	}
	lines := []string{file.Path, name, reason}
	for i := range lines {
		lines[i] = strings.ReplaceAll(lines[i], "\n", " ")
	}
	return strings.Join(lines, "\n")
}

// Job saves and takes back changes, one at a time.
type Job struct {
	store   *store.Store
	scanner *scanner.Scanner
	covers  covers
	log     *slog.Logger

	mu       sync.Mutex
	progress map[string]Progress // of the changes being written
	// writing are those of them that are no part of a run, for the list of
	// tasks.
	writing map[string]*listing
	failed  task.Failures
	free    func(root string) (uint64, error)
	// afterProgress is for tests only.
	afterProgress func()
	// ungrouped is what was written since its library was regrouped
	// (Request.Later). Lost with a stop, so a library not in regrouped,
	// those regrouped since the start, may have some nobody knows of: the
	// scan at the start fails if its folder is not there yet.
	ungrouped map[int64]*ungrouped
	regrouped map[int64]bool
}

// New is a job keeping replaced pictures in coverDir.
func New(s *store.Store, sc *scanner.Scanner, coverDir string, log *slog.Logger) *Job {
	return &Job{store: s, scanner: sc, covers: covers{coverDir}, log: log, free: ondisk.Free, progress: map[string]Progress{},
		ungrouped: map[int64]*ungrouped{}, regrouped: map[int64]bool{}}
}

// Guard runs a change with nothing else touching the songs, or refuses at
// once (the API's decide).
type Guard func(func() error) error

// Save starts writing a request and answers its change's id as soon as it
// is accepted. ctx is the service's: the writing outlives the request.
func (j *Job) Save(ctx, asked context.Context, guard Guard, req Request) (string, error) {
	how := manner{hardlinks: req.Hardlinks, later: req.Later, partly: req.Partly}
	if req.Decided {
		for _, c := range req.Changes {
			how.decided = append(how.decided, c.ID)
		}
	}
	id, err := j.start(ctx, asked, guard, store.TagChange{Kind: store.TagSave, Name: req.Name, Batch: req.Batch}, req.Confirm, req.Together, how,
		func() ([]step, []picture, error) {
			steps, images, err := j.planSave(asked, req)
			// Only an undo lists the files it leaves alone.
			return slices.DeleteFunc(steps, func(s step) bool { return s.idle && s.refused == nil }), images, err
		})
	if errors.Is(err, ErrNothing) {
		j.decided(ctx, how.decided) // the files say so already
	}
	return id, err
}

func (j *Job) decided(ctx context.Context, songs []string) {
	if len(songs) == 0 {
		return
	}
	if err := j.store.SettleTracks(context.WithoutCancel(ctx), songs); err != nil {
		j.log.Warn("songs somebody chose may be asked about again", "err", err)
	}
}

// The keys a failed change is recorded with.
const (
	KeyChanged     = "changed"
	KeyReadOnly    = "read_only"
	KeyHardlinked  = "hardlinked"
	KeyUnsupported = "unsupported"
	KeyBroken      = "broken"
	KeyField       = "field"
	KeyCheck       = "check"
	KeyFailed      = "failed"
	// A renaming found a file where it wanted to put one.
	KeyTaken = "taken"
	// The file system lets Beacon read there, not write.
	KeyDenied = "denied"
	// The library's folder is not there: a share not mounted.
	KeyUnreachable = "unreachable"
	KeyNoSpace     = "no_space"
	// An earlier write into the file was cut off (tagwrite.ErrUnfinished).
	KeyUnfinished = "unfinished"
)

func errorKey(err error) string {
	if ondisk.IsFull(err) {
		return KeyNoSpace
	}
	for _, k := range []struct {
		err error
		key string
	}{
		{tagwrite.ErrUnfinished, KeyUnfinished},
		{tagwrite.ErrChanged, KeyChanged},
		{tagwrite.ErrReadOnly, KeyReadOnly},
		{tagwrite.ErrHardlinked, KeyHardlinked},
		{tagedit.ErrField, KeyField},
		{tagedit.ErrCheck, KeyCheck},
		{tagwrite.ErrBroken, KeyBroken},
		{tagwrite.ErrUnsupported, KeyUnsupported},
		{errStopped, KeyInterrupted},
		{ondisk.ErrOutOfReach, KeyUnreachable},
		{os.ErrNotExist, KeyChanged},
		{os.ErrExist, KeyTaken},
		{os.ErrPermission, KeyDenied},
	} {
		if errors.Is(err, k.err) {
			return k.key
		}
	}
	return KeyFailed
}

// ErrorKey is errorKey for the API's refusals.
func ErrorKey(err error) string { return errorKey(err) }

// isRelease: a MusicBrainz id. They go back together or not at all, or a
// file would end up with the ids of two releases.
func isRelease(key string) bool {
	k := strings.ReplaceAll(strings.ToUpper(key), " ", "_")
	return strings.HasPrefix(k, "MUSICBRAINZ_") && strings.HasSuffix(k, "ID")
}
