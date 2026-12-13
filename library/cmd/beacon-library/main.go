// beacon-library is Beacon's own music library: a Subsonic server over a
// music folder, run inside Beacon's image next to connect and nginx
// (docs/plans/own-library.md).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	ownapi "github.com/mihaitom/beacon/library/internal/api"
	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/loudness"
	"github.com/mihaitom/beacon/library/internal/measure"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/subsonic"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// version is set at build time to Beacon's version.
var version = "dev"

// measureWorkers is how many songs are measured at once: measuring runs
// beside browsing and casts on the same machine, so it leaves most of a
// small server's cores to them.
const measureWorkers = 2

type config struct {
	musicFolder string
	libraryName string
	dataDir     string
	address     string
	username    string
	password    string
	workers     int
	debug       bool
}

func loadConfig() (config, error) {
	c := config{
		musicFolder: os.Getenv("LIBRARY_MUSIC_FOLDER"),
		libraryName: envOr("LIBRARY_NAME", "Music"),
		dataDir:     envOr("LIBRARY_DATA_DIR", envOr("CONNECT_DATA_DIR", "./data")),
		// 127.0.0.1 only: Beacon runs on the host network for casting, and
		// the library is reached through nginx and connect, never directly.
		address:  envOr("LIBRARY_ADDRESS", "127.0.0.1:"+envOr("LIBRARY_PORT", "7072")),
		username: os.Getenv("LIBRARY_USER"),
		password: os.Getenv("LIBRARY_PASSWORD"),
		// Reading tags costs half a millisecond of CPU a file and is
		// otherwise waiting on the disk, or on the network for a share,
		// where a file takes a quarter of a second (measured over SMB): so
		// many readers, far more than cores.
		workers: 16,
	}
	switch strings.ToLower(os.Getenv("DEBUG")) {
	case "1", "true", "yes", "on":
		c.debug = true
	}
	if v := os.Getenv("LIBRARY_SCAN_WORKERS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return c, fmt.Errorf("LIBRARY_SCAN_WORKERS must be a positive number, not %q", v)
		}
		c.workers = n
	}
	if c.musicFolder == "" {
		return c, errors.New("LIBRARY_MUSIC_FOLDER is not set")
	}
	if c.username == "" || c.password == "" {
		return c, errors.New("LIBRARY_USER and LIBRARY_PASSWORD are needed for the first account")
	}
	abs, err := filepath.Abs(c.musicFolder)
	if err != nil {
		return c, err
	}
	c.musicFolder = abs
	return c, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// exitConfig is EX_CONFIG: start.sh does not restart the library after it,
// since a restart would only repeat the mistake.
const exitConfig = 78

type configError struct{ error }

func main() {
	if err := run(); err != nil {
		slog.Error("library stopped", "err", err)
		var ce configError
		if errors.As(err, &ce) || errors.Is(err, store.ErrNewerSchema) {
			os.Exit(exitConfig)
		}
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	level := slog.LevelInfo
	if cfg.debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)
	if err != nil {
		return configError{err}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(cfg.dataDir, 0o755); err != nil {
		return err
	}
	st, err := store.Open(ctx, filepath.Join(cfg.dataDir, "library.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	key, err := store.LoadKey(filepath.Join(cfg.dataDir, "library-secret.key"))
	if err != nil {
		return err
	}
	if err := st.UseKey(key); err != nil {
		return err
	}
	if n, err := st.SealedElsewhere(ctx); err != nil {
		return err
	} else if n > 0 {
		log.Error("generated passwords sealed with another key: they no longer sign in; "+
			"restore library-secret.key with library.db, or make new ones in Beacon's settings",
			"passwords", n)
	}

	// Before the scan, so it reads the files as they are meant to be.
	if err := tagwrite.Recover(ctx, st.Journal()); err != nil {
		log.Warn("finishing interrupted tag writes", "err", err)
	}

	if _, err := st.EnsureLibrary(ctx, cfg.libraryName, cfg.musicFolder); err != nil {
		return err
	}
	if _, err := st.EnsureUser(ctx, cfg.username, cfg.password, true); err != nil {
		return err
	}

	sc := scanner.New(st, cfg.workers, log)
	covers := artwork.New(st, filepath.Join(cfg.dataDir, "library-cache", "artwork"))
	api := subsonic.New(st, sc, covers, version, log)

	// Started by the admin only, never by a scan; it waits while one runs.
	measuring := measure.New(st, func() bool { return sc.Status().Scanning },
		measure.Config{FFmpeg: loudness.FFmpeg(), Workers: measureWorkers}, log)
	own := ownapi.New(ctx, api, st, measuring, version, log)

	mux := http.NewServeMux()
	mux.Handle("/rest/", api.Handler())
	mux.Handle(ownapi.Prefix, own.Handler())
	mux.Handle(ownapi.Prefix+"/", own.Handler())
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})
	srv := &http.Server{
		Addr:              cfg.address,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	sc.Start(ctx)
	log.Info("library started", "version", version, "address", cfg.address, "music", cfg.musicFolder,
		"workers", cfg.workers)

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}
