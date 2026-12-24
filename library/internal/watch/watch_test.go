package watch

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func init() {
	Quiet = 100 * time.Millisecond
	MaxWait = 400 * time.Millisecond
}

type env struct {
	t     *testing.T
	w     *Watcher
	scans atomic.Int32
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t}
	w, err := New(func() { e.scans.Add(1) }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go w.Run(ctx)
	e.w = w
	return e
}

// waitFor waits until n scans were asked for, and that no more follow.
func (e *env) waitFor(n int32) {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for e.scans.Load() < n {
		if time.Now().After(deadline) {
			e.t.Fatalf("%d scans, want %d", e.scans.Load(), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(3 * Quiet)
	if got := e.scans.Load(); got != n {
		e.t.Fatalf("%d scans, want %d", got, n)
	}
}

func write(t *testing.T, p string) {
	t.Helper()
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestABurstOfChangesIsOneScan(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Artist", "Album"), 0o755)
	e.w.Watch([]string{root})

	for i := range 5 {
		write(t, filepath.Join(root, "Artist", "Album", string(rune('a'+i))+".flac"))
	}
	e.waitFor(1)

	// A folder made after the start is watched too, with what is in it.
	album := filepath.Join(root, "New", "Album")
	os.MkdirAll(album, 0o755)
	e.waitFor(2)
	write(t, filepath.Join(album, "1.flac"))
	e.waitFor(3)
}

func TestWhatIsNotMusicChangingIsIgnored(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "song.flac"))
	os.Mkdir(filepath.Join(root, ".hidden"), 0o755)
	e.w.Watch([]string{root})

	os.Chmod(filepath.Join(root, "song.flac"), 0o600)
	write(t, filepath.Join(root, ".partial"))
	write(t, filepath.Join(root, ".hidden", "x.flac"))
	time.Sleep(3 * Quiet)
	if n := e.scans.Load(); n != 0 {
		t.Errorf("%d scans for a mode change and hidden files", n)
	}
}

func TestAChangeThatGoesOnIsScannedAnyway(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	e.w.Watch([]string{root})
	stop := time.Now().Add(2 * MaxWait)
	for i := 0; time.Now().Before(stop); i++ {
		write(t, filepath.Join(root, "f.flac"))
		time.Sleep(Quiet / 4)
	}
	if e.scans.Load() == 0 {
		t.Error("no scan while the copy went on")
	}
}

func TestNetworkFoldersAndOldRootsAreNotWatched(t *testing.T) {
	e := newEnv(t)
	local, share, gone := t.TempDir(), t.TempDir(), t.TempDir()
	e.w.remote = func(p string) bool { return p == share }
	e.w.Watch([]string{gone})
	e.w.Watch([]string{local, share})

	write(t, filepath.Join(share, "a.flac"))
	write(t, filepath.Join(gone, "a.flac"))
	time.Sleep(3 * Quiet)
	if n := e.scans.Load(); n != 0 {
		t.Fatalf("%d scans for a share and a dropped folder", n)
	}
	write(t, filepath.Join(local, "a.flac"))
	e.waitFor(1)
}

// Called after every change to files, it must not walk the folders again;
// one that was away and is back is watched again.
func TestTheSameRootsAreWalkedOnlyWhenOneWasLost(t *testing.T) {
	e := newEnv(t)
	root := filepath.Join(t.TempDir(), "music")
	sub := filepath.Join(root, "A")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	e.w.Watch([]string{root})
	e.w.fs.Remove(sub)
	e.w.Watch([]string{root})
	if n := len(e.w.fs.WatchList()); n != 1 {
		t.Errorf("walked again: %d folders watched", n)
	}
	e.w.fs.Remove(root)
	e.w.Watch([]string{root})
	if n := len(e.w.fs.WatchList()); n != 2 {
		t.Errorf("%d folders watched after it came back, want 2", n)
	}
}
