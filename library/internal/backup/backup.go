// Package backup copies library.db on a schedule, with the key its
// passwords are sealed with (docs/plans/own-library.md, "Database"). It
// holds what cannot be read from the music again: accounts, favourites,
// playlists, ids. The copies sit next to the database, so they help
// against a mistake, a broken update or a damaged file, not against losing
// the data folder: that is the data folder's own backup's job, and these
// copies make it consistent, since a copy of a database file in use may
// not be.
package backup

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Every is how often, and Keep how many are kept: a week of days.
const (
	Every = 24 * time.Hour
	Keep  = 7
)

const (
	prefix = "library-"
	suffix = ".db"
	// stamp sorts by time as text, and is a valid file name everywhere.
	stamp = "2006-01-02T150405"
)

// Backups is the folder the copies go to, and the key file taken along.
type Backups struct {
	Dir     string
	KeyFile string
	Store   *store.Store
	Log     *slog.Logger
}

// Run makes a backup whenever the newest one is a day old, until ctx ends.
// At the start too, if the last one is older, so a container restarted
// every night still gets one.
func (b *Backups) Run(ctx context.Context) {
	for {
		var wait time.Duration
		if last, ok := b.newest(); ok {
			wait = time.Until(last.Add(Every))
		}
		if wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		if _, err := b.Once(ctx, time.Now()); err != nil {
			if ctx.Err() != nil {
				return
			}
			b.Log.Error("backing up the library failed", "err", err)
			// Not again at once: a full disk stays full for a while.
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	}
}

// Once makes one backup now, with the key next to it, and drops the
// oldest beyond Keep. It answers the backup's path.
func (b *Backups) Once(ctx context.Context, now time.Time) (string, error) {
	if err := os.MkdirAll(b.Dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(b.Dir, prefix+now.UTC().Format(stamp)+suffix)
	if err := b.Store.BackupTo(ctx, path); err != nil {
		return "", err
	}
	if err := b.copyKey(now); err != nil {
		return "", err
	}
	b.prune()
	b.Log.Info("library backed up", "file", path)
	return path, nil
}

// copyKey keeps the key beside the backups: without it, every generated
// password in a restored database is dead. It never changes, so it is
// written only when missing. A different one there is the key the earlier
// backups were sealed with, and the one in use was made anew (the data
// folder restored without it): the old one is kept under the date it was
// replaced.
func (b *Backups) copyKey(now time.Time) error {
	key, err := os.ReadFile(b.KeyFile)
	if err != nil {
		return err
	}
	dst := filepath.Join(b.Dir, filepath.Base(b.KeyFile))
	old, err := os.ReadFile(dst)
	switch {
	case err == nil && bytes.Equal(old, key):
		return nil
	case err == nil:
		ext := filepath.Ext(dst)
		aside := strings.TrimSuffix(dst, ext) + ".until-" + now.UTC().Format(stamp) + ext
		if err := fsmove.Rename(dst, aside); err != nil {
			return err
		}
		b.Log.Warn("the key changed; the one the earlier backups need is kept", "file", aside)
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	return os.WriteFile(dst, key, 0o600)
}

// list is the scheduled backups, oldest first. The copies made before a
// schema change (library-schema-N.db) are not among them: they are kept
// for going back to an older version, however old.
func (b *Backups) list() []string {
	entries, err := os.ReadDir(b.Dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if _, ok := stampOf(name); ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func stampOf(name string) (time.Time, bool) {
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
		return time.Time{}, false
	}
	t, err := time.Parse(stamp, strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix))
	return t, err == nil
}

func (b *Backups) newest() (time.Time, bool) {
	list := b.list()
	if len(list) == 0 {
		return time.Time{}, false
	}
	return stampOf(list[len(list)-1])
}

func (b *Backups) prune() {
	list := b.list()
	for len(list) > Keep {
		if err := os.Remove(filepath.Join(b.Dir, list[0])); err != nil {
			b.Log.Warn("removing an old backup", "err", err)
		}
		list = list[1:]
	}
}
