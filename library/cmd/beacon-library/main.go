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
	"github.com/mihaitom/beacon/library/internal/backup"
	"github.com/mihaitom/beacon/library/internal/loudness"
	"github.com/mihaitom/beacon/library/internal/measure"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/subsonic"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/watch"
)

// version is set at build time to Beacon's version.
var version = "dev"

// scanEvery is how often every library is scanned, whatever the watcher
// saw: NFS and SMB send it nothing. A scan with nothing changed only lists
// the folders.
const scanEvery = time.Hour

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
		// The prototype's variable until start.sh finds the mount itself.
		musicFolder: envOr("LIBRARY_MUSIC_FOLDER", "/music"),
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
	if (c.username == "") != (c.password == "") {
		return c, errors.New("LIBRARY_USER and LIBRARY_PASSWORD go together")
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
	if len(os.Args) > 1 && os.Args[1] == "reset-admin" {
		if err := resetAdmin(); err != nil {
			fmt.Fprintln(os.Stderr, "reset-admin:", err)
			os.Exit(1)
		}
		return
	}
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
	keyFile := filepath.Join(cfg.dataDir, "library-secret.key")
	key, err := store.LoadKey(keyFile)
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

	// The prototype's account from the environment, until the setup code
	// has replaced it everywhere: on the first start only, as the setup
	// form would make it, with the whole folder as its library. After
	// that the settings own both, also when they delete them.
	if cfg.username != "" {
		if err := setUpFromEnvironment(ctx, st, cfg); err != nil {
			return err
		}
	}
	if err := announceSetup(ctx, st, log); err != nil {
		return err
	}

	sc := scanner.New(st, cfg.workers, log)
	covers := artwork.New(st, filepath.Join(cfg.dataDir, "library-cache", "artwork"))
	api := subsonic.New(st, sc, covers, version, log)

	// Started by the admin only, never by a scan; it waits while one runs.
	measuring := measure.New(st, func() bool { return sc.Status().Scanning },
		measure.Config{FFmpeg: loudness.FFmpeg(), Workers: measureWorkers}, log)
	// Changes in local folders are scanned seconds after they settle; the
	// hourly scan finds the rest, network shares above all. Not while
	// measuring: its own writes would start scan after scan, each of which
	// it waits for.
	watcher := startWatcher(ctx, log, func() {
		if !measuring.Status().Running {
			sc.StartAgain(ctx)
		}
	})
	rewatch := func() { go watcher.watchLibraries(ctx, st) }
	own := ownapi.New(ctx, api, st, measuring, version, log).WithSetup(ownapi.Setup{
		MusicRoot: cfg.musicFolder,
		StartScan: func() {
			sc.StartAgain(ctx)
			rewatch()
		},
		WhileIdle: func(f func() error) error {
			defer rewatch()
			return sc.WhileIdle(ctx, f)
		},
	})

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
	rewatch()
	go every(ctx, scanEvery, func() { sc.Start(ctx) })
	backups := &backup.Backups{Dir: filepath.Join(cfg.dataDir, store.BackupDir), KeyFile: keyFile, Store: st, Log: log}
	go backups.Run(ctx)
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

// announceSetup writes a new setup code to the log while there is no
// account, at every start: whoever reads the container's log owns it, and
// whoever merely reaches the page first does not (docs/plans/own-library.md,
// "The first account").
func announceSetup(ctx context.Context, st *store.Store, log *slog.Logger) error {
	has, err := st.HasUsers(ctx)
	if err != nil {
		return err
	}
	state, err := st.SetupState(ctx)
	if err != nil {
		return err
	}
	if has {
		if state == store.SetupFirst {
			return st.ClearSetupCode(ctx)
		}
		return nil
	}
	code, err := st.NewSetupCode(ctx, store.SetupFirst)
	if err != nil {
		return err
	}
	log.Warn("no account yet: open Beacon and set it up with this code", "setup_code", code)
	return nil
}

// resetAdmin is `beacon-library reset-admin`, run in the container: a code
// that gives an administrator a new password on Beacon's login page,
// written to this terminal rather than the network.
func resetAdmin() error {
	dataDir := envOr("LIBRARY_DATA_DIR", envOr("CONNECT_DATA_DIR", "./data"))
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(dataDir, "library.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	has, err := st.HasUsers(ctx)
	if err != nil {
		return err
	}
	if !has {
		return errors.New("there is no account yet: the setup code is in the library's log")
	}
	code, err := st.NewSetupCode(ctx, store.SetupReset)
	if err != nil {
		return err
	}
	fmt.Printf("Setup code: %s\nOpen Beacon's login page, choose \"Reset administrator password\" "+
		"and enter it within %s.\n", code, store.ResetCodeLifetime)
	return nil
}

func setUpFromEnvironment(ctx context.Context, st *store.Store, cfg config) error {
	has, err := st.HasUsers(ctx)
	if err != nil || has {
		return err
	}
	_, err = st.SetUpFirst(ctx, cfg.username, cfg.password, cfg.libraryName, cfg.musicFolder)
	if errors.Is(err, store.ErrUserExists) {
		return nil
	}
	return err
}

// every runs f every d until ctx ends.
func every(ctx context.Context, d time.Duration, f func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f()
		}
	}
}

// libraryWatcher is a watcher, or none where the system refuses one: the
// hourly scan then does all of it.
type libraryWatcher struct{ w *watch.Watcher }

func startWatcher(ctx context.Context, log *slog.Logger, trigger func()) *libraryWatcher {
	w, err := watch.New(trigger, log)
	if err != nil {
		log.Warn("not watching the music folders; changes are found by the hourly scan", "err", err)
		return &libraryWatcher{}
	}
	go func() {
		<-ctx.Done()
		w.Close()
	}()
	go w.Run(ctx)
	return &libraryWatcher{w: w}
}

// watchLibraries watches the folders of the libraries there are now.
func (l *libraryWatcher) watchLibraries(ctx context.Context, st *store.Store) {
	if l.w == nil {
		return
	}
	libs, err := st.Libraries(ctx)
	if err != nil {
		return
	}
	roots := make([]string, len(libs))
	for i, lib := range libs {
		roots[i] = lib.Path
	}
	l.w.Watch(roots)
}
