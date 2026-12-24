package main

import (
	"context"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"testing"
	"time"
)

func TestAMemoryLimitSetByHandStays(t *testing.T) {
	was := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(was)
	for set, want := range map[int64]int64{math.MaxInt64: memoryAim, 300 << 20: 300 << 20} {
		debug.SetMemoryLimit(set)
		limitMemory()
		if got := debug.SetMemoryLimit(-1); got != want {
			t.Errorf("%d became %d, want %d", set, got, want)
		}
	}
}

func TestASignalWritesAMemoryProfile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	profileMemory(ctx, dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if fi, err := os.Stat(filepath.Join(dir, "memory.pprof")); err == nil && fi.Size() > 0 {
			return
		}
	}
	t.Fatal("no profile")
}
