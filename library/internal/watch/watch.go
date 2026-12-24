// Package watch notices changes in the libraries' folders, so a scan
// follows them in seconds instead of at the next scheduled one
// (docs/plans/own-library.md, "Tags and file watching"). The schedule stays
// the base: NFS, SMB and FUSE mounts send no events, so they are not
// watched at all, which also spares walking every folder over the network.
package watch

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Quiet is how long the folders have to stay still before the scan: a
// copied album arrives as a burst of events, and one scan after it is
// enough. MaxWait caps it for a copy that goes on and on.
var (
	Quiet   = 5 * time.Second
	MaxWait = time.Minute
)

// Watcher watches folders and everything below them.
type Watcher struct {
	fs      *fsnotify.Watcher
	trigger func()
	log     *slog.Logger
	// remote says whether a folder's file system sends no events.
	remote func(path string) bool

	mu      sync.Mutex
	full    bool            // the kernel's watch limit was reached
	roots   map[string]bool // those watched, and which of them are remote
	changed chan struct{}
}

// New makes a watcher that calls trigger once the folders it watches have
// changed and gone quiet again.
func New(trigger func(), log *slog.Logger) (*Watcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &Watcher{fs: w, trigger: trigger, log: log, remote: isRemote, changed: make(chan struct{}, 1)}, nil
}

// Close stops watching.
func (w *Watcher) Close() error { return w.fs.Close() }

// Watch makes roots the folders watched, in place of the ones before: at
// the start, and whenever a library is added or deleted. It walks every
// folder below them, so it is best not run on the request that asked. With
// the same ones as before it does nothing: it is called after every change
// to files, thousands of times when many albums are tagged.
func (w *Watcher) Watch(roots []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := make(map[string]bool, len(roots))
	for _, root := range roots {
		now[root] = w.remote(root)
	}
	list := w.fs.WatchList()
	// One that was unmounted meanwhile is not in the list any more.
	lost := slices.ContainsFunc(roots, func(root string) bool {
		return !now[root] && !slices.Contains(list, filepath.Clean(root))
	})
	if w.roots != nil && !w.full && !lost && maps.Equal(now, w.roots) {
		return
	}
	for _, p := range list {
		w.fs.Remove(p)
	}
	w.full, w.roots = false, now
	for _, root := range roots {
		if now[root] {
			w.log.Info("not watching a network folder; changes there are found by the scheduled scan", "folder", root)
			continue
		}
		w.addTree(root)
	}
}

// addTree watches dir and every folder below it. Called with mu held.
func (w *Watcher) addTree(dir string) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if p != dir && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if w.full {
			return filepath.SkipAll
		}
		if err := w.fs.Add(p); err != nil {
			if errors.Is(err, syscall.ENOSPC) {
				// fs.inotify.max_user_watches: what is watched stays
				// watched, the rest is the schedule's.
				w.full = true
				w.log.Warn("the system's limit on watched folders is reached; the rest is found by the scheduled scan",
					"folder", p)
				return filepath.SkipAll
			}
			w.log.Debug("not watching a folder", "folder", p, "err", err)
		}
		return nil
	})
}

// Run hands changes on until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	go w.debounce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case err, ok := <-w.fs.Errors:
			if !ok {
				return
			}
			w.log.Warn("watching the music folders", "err", err)
		case ev, ok := <-w.fs.Events:
			if !ok {
				return
			}
			w.handle(ev)
		}
	}
}

func (w *Watcher) handle(ev fsnotify.Event) {
	// Only metadata: a backup tool or a permissions fix touches every file.
	if ev.Op == fsnotify.Chmod {
		return
	}
	if strings.HasPrefix(filepath.Base(ev.Name), ".") {
		return
	}
	if ev.Has(fsnotify.Create) {
		if info, err := os.Lstat(ev.Name); err == nil && info.IsDir() {
			w.mu.Lock()
			w.addTree(ev.Name)
			w.mu.Unlock()
		}
	}
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

// debounce calls trigger once the changes have stopped for Quiet, or
// MaxWait after the first of them.
func (w *Watcher) debounce(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.changed:
		}
		first := time.Now()
		quiet := time.NewTimer(Quiet)
	settle:
		for {
			select {
			case <-ctx.Done():
				quiet.Stop()
				return
			case <-w.changed:
				if time.Since(first) >= MaxWait {
					break settle
				}
				quiet.Reset(Quiet)
			case <-quiet.C:
				break settle
			}
		}
		quiet.Stop()
		w.trigger()
	}
}
