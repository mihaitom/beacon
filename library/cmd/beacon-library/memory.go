package main

import (
	"context"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"syscall"
)

// memoryAim is what the service tries to stay below. What it holds is far
// less, but every file is read into memory of its own, twice the size of its
// tags: eight at once with covers of 50 MB came to 700 MB, most of it done
// with. Go lets that pile up to twice what is in use; from here on it cleans
// up sooner. Not a hard limit: what is needed is still had.
const memoryAim = 1 << 30

// limitMemory leaves a limit set by GOMEMLIMIT alone.
func limitMemory() {
	if debug.SetMemoryLimit(-1) == math.MaxInt64 {
		debug.SetMemoryLimit(memoryAim)
	}
}

// profileMemory writes what is held in memory to a file on SIGUSR1, to be
// read with `go tool pprof`: from outside only the sum can be seen.
func profileMemory(ctx context.Context, dir string, log *slog.Logger) {
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGUSR1)
	go func() {
		defer signal.Stop(asked)
		for {
			select {
			case <-ctx.Done():
				return
			case <-asked:
			}
			to := filepath.Join(dir, "memory.pprof")
			if err := writeProfile(to); err != nil {
				log.Warn("the memory profile was not written", "err", err)
				continue
			}
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			log.Info("memory profile written", "path", to, "in use MB", m.HeapAlloc>>20, "from the system MB", (m.Sys-m.HeapReleased)>>20)
		}
	}()
}

func writeProfile(to string) error {
	f, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	runtime.GC() // or it shows what was in use at the last one
	err = pprof.Lookup("heap").WriteTo(f, 0)
	if closed := f.Close(); err == nil {
		err = closed
	}
	return err
}
