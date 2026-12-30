package tagging

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
)

// ungrouped are the songs written, and the folders they lie in.
type ungrouped struct {
	songs []string
	dirs  map[string]bool
}

// readIn stores the written files as they now read, and regroups their
// libraries, or notes that this is still to be done. It answers the songs it
// stored, also when something else failed.
func (j *Job) readIn(ctx context.Context, songs []store.TagSong, touched map[int64]map[string]bool, later bool) ([]string, error) {
	var batch []store.SongWrite
	var errs []error
	for _, s := range songs {
		w, err := scanner.ReadFile(s.LibraryPath, s.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		w.ID, w.LibraryID = s.ID, s.LibraryID
		batch = append(batch, w)
	}
	if len(batch) > 0 {
		if _, err := j.store.WriteSongs(ctx, batch); err != nil {
			return nil, errors.Join(append(errs, err)...)
		}
	}
	var stored []string
	byID := map[string]store.TagSong{}
	for _, s := range songs {
		byID[s.ID] = s
	}
	for _, w := range batch {
		// The sound is the same: what was measured stays measured.
		s := byID[w.ID]
		stored = append(stored, w.ID)
		errs = append(errs, j.store.MarkMeasured(ctx, w.ID, w.Mtime, s.LoudnessChecked, s.TempoChecked))
	}
	// Noted in any case: a regrouping that fails is made up for by the next.
	j.note(songs, touched)
	if later {
		return stored, errors.Join(errs...)
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return stored, errors.Join(append(errs, err)...)
	}
	for _, lib := range libs {
		if len(touched[lib.ID]) > 0 {
			errs = append(errs, j.regroup(ctx, lib, nil))
		}
	}
	return stored, errors.Join(errs...)
}

func (j *Job) note(songs []store.TagSong, touched map[int64]map[string]bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for lib, dirs := range touched {
		u := j.ungrouped[lib]
		if u == nil {
			u = &ungrouped{dirs: map[string]bool{}}
			j.ungrouped[lib] = u
		}
		maps.Copy(u.dirs, dirs)
	}
	for _, s := range songs {
		if u := j.ungrouped[s.LibraryID]; u != nil {
			u.songs = append(u.songs, s.ID)
		}
	}
}

func (j *Job) ungroupedSongs(library int64) []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if u := j.ungrouped[library]; u != nil {
		return slices.Clone(u.songs)
	}
	return nil
}

// regroup is RegroupAfter for songs in dirs and all noted before. With the
// guard held, so nothing is noted meanwhile.
func (j *Job) regroup(ctx context.Context, lib store.Library, dirs []string) error {
	j.mu.Lock()
	if u := j.ungrouped[lib.ID]; u != nil {
		for d := range u.dirs {
			// One may have been renamed since.
			if _, err := os.Stat(ondisk.Path(lib.Path, d)); !slices.Contains(dirs, d) && !errors.Is(err, os.ErrNotExist) {
				dirs = append(dirs, d)
			}
		}
	}
	j.mu.Unlock()
	if err := j.scanner.RegroupAfter(ctx, lib, dirs); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.ungrouped, lib.ID)
	j.regrouped[lib.ID] = true
	return nil
}

// regroupFirst regroups the libraries of the steps where that cannot wait
// until they are written: what they join or replace would not be seen.
func (j *Job) regroupFirst(ctx context.Context, steps []step) error {
	after := tagsAfter(steps)
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return err
	}
	for _, lib := range libs {
		if after[lib.ID] == nil {
			continue
		}
		j.mu.Lock()
		due := !j.regrouped[lib.ID]
		j.mu.Unlock()
		if !due {
			if due, err = j.store.TakesOver(ctx, lib.ID, after[lib.ID], j.ungroupedSongs(lib.ID)); err != nil {
				return err
			}
		}
		if due {
			if err := j.regroup(ctx, lib, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// Regroup makes up for what changes left for later (Request.Later).
func (j *Job) Regroup(ctx context.Context, guard Guard) error {
	return guard(func() error {
		libs, err := j.store.Libraries(ctx)
		if err != nil {
			return err
		}
		var errs []error
		for _, lib := range libs {
			j.mu.Lock()
			noted := j.ungrouped[lib.ID] != nil
			j.mu.Unlock()
			if noted {
				errs = append(errs, j.regroup(ctx, lib, nil))
			}
		}
		return errors.Join(errs...)
	})
}
