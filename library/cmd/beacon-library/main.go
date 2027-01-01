// beacon-library is Beacon's own music library: a Subsonic server over a
// music folder, run inside Beacon's image next to connect and nginx
// (docs/plans/own-library.md).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	ownapi "github.com/mihaitom/beacon/library/internal/api"
	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/audiomuse"
	"github.com/mihaitom/beacon/library/internal/backup"
	"github.com/mihaitom/beacon/library/internal/datadir"
	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/logfmt"
	"github.com/mihaitom/beacon/library/internal/loudness"
	"github.com/mihaitom/beacon/library/internal/measure"
	"github.com/mihaitom/beacon/library/internal/metrics"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/onlinelyrics"
	"github.com/mihaitom/beacon/library/internal/playreport"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/scrobbling"
	"github.com/mihaitom/beacon/library/internal/similar"
	"github.com/mihaitom/beacon/library/internal/sorting"
	"github.com/mihaitom/beacon/library/internal/soundcheck"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/subsonic"
	"github.com/mihaitom/beacon/library/internal/tagbulk"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/takein"
	"github.com/mihaitom/beacon/library/internal/trash"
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
	// importFolder is used when it is there: in the image, when mounted.
	importFolder string
	dataDir      string
	address      string
	logFile      string
	debug        bool
	// connect is connect's address, playsToken the token for handing it
	// other apps' plays; without both, they are only counted here.
	connect    string
	playsToken string
	// metricsPassword switches /metrics on, behind basic auth.
	metricsPassword string
}

// scanWorkers is how many files are read at once. Reading tags costs half
// a millisecond of CPU a file and is otherwise waiting on the disk, or on
// the network for a share, where a file takes a quarter of a second
// (measured over SMB): so many readers, far more than cores.
const scanWorkers = 16

// dataDirDefault is the image's data folder. CONNECT_DATA_DIR moves it for
// connect and the library together; `docker exec` does not see what
// start.sh exported, so the default has to be right on its own.
func dataDirDefault() string {
	if d := os.Getenv("CONNECT_DATA_DIR"); d != "" {
		return d
	}
	return "/data"
}

// loadConfig reads the command line. Nothing about the library is set in
// the environment (docs/plans/own-library.md, "Switched on by its mount"):
// the music is what is mounted at /music, and accounts and libraries are
// made in Beacon. The flags are for running it outside the image.
func loadConfig(args []string) (config, error) {
	flags := flag.NewFlagSet("beacon-library", flag.ContinueOnError)
	c := config{}
	flags.StringVar(&c.musicFolder, "music", "/music", "the folder libraries are made from")
	flags.StringVar(&c.importFolder, "import", "/import", "the folder albums are taken in from; there is none if it does not exist")
	flags.StringVar(&c.dataDir, "data", dataDirDefault(), "Beacon's data folder; the library's files are in library/ in it")
	// 127.0.0.1 only by default: Beacon runs on the host network for
	// casting, and the library is reached through nginx and connect, never
	// directly from the network.
	flags.StringVar(&c.address, "listen", "127.0.0.1:7072", "the address to answer at")
	flags.StringVar(&c.logFile, "log-file", "", "connect's log file, to write the lines into as well")
	flags.StringVar(&c.connect, "connect", "", "connect's address, for other apps' plays in Beacon's play history")
	if err := flags.Parse(args); err != nil {
		return c, err
	}
	// Not a flag: a command line is readable by every process.
	c.playsToken = os.Getenv("BEACON_LIBRARY_TOKEN")
	c.metricsPassword = os.Getenv("LIBRARY_METRICS_PASSWORD")
	switch strings.ToLower(os.Getenv("DEBUG")) {
	case "1", "true", "yes", "on":
		c.debug = true
	}
	abs, err := filepath.Abs(c.musicFolder)
	if err != nil {
		return c, err
	}
	c.musicFolder = abs
	return c, nil
}

// exitConfig is EX_CONFIG: start.sh does not restart the library after it,
// since a restart would only repeat the mistake.
const exitConfig = 78

type configError struct{ error }

func main() {
	if len(os.Args) > 1 && os.Args[1] == "setup-code" {
		if err := setupCode(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "setup-code:", err)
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
	cfg, err := loadConfig(os.Args[1:])
	level := slog.LevelInfo
	if cfg.debug {
		level = slog.LevelDebug
	}
	// connect's format and colours, so both read as one in `docker logs`,
	// and into connect's log file for the log view in the settings.
	sinks := []logfmt.Sink{{W: os.Stderr, Colour: os.Getenv("NO_COLOR") == ""}}
	var fileErr error
	if cfg.logFile != "" {
		var file *logfmt.SharedFile
		if file, fileErr = logfmt.OpenShared(cfg.logFile); fileErr == nil {
			defer file.Close()
			sinks = append(sinks, logfmt.Sink{W: file, Dated: true})
		}
	}
	log := slog.New(logfmt.New(level, "library", sinks...))
	slog.SetDefault(log)
	if err != nil {
		return configError{err}
	}
	if fileErr != nil {
		// A read-only data folder is no reason not to start; connect says the same.
		log.Warn("not writing to the log file; the settings' log view will not show the library", "err", fileErr)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(cfg.dataDir, 0o755); err != nil {
		return err
	}
	data, err := datadir.Prepare(cfg.dataDir, log)
	if err != nil {
		return err
	}
	limitMemory()
	profileMemory(ctx, filepath.Dir(data.Database()), log)
	st, err := store.Open(ctx, data.Database())
	if err != nil {
		return err
	}
	defer st.Close()
	key, err := store.LoadKey(data.Key())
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
	if err := st.HashKeys(ctx); err != nil {
		return err
	}

	// Before the scan, so it reads the files as they are meant to be. What
	// cannot be finished now is tried again every hour.
	if err := finishWrites(ctx, st); err != nil {
		log.Warn("finishing interrupted tag writes", "err", err)
	}

	if err := announceSetup(ctx, st, log); err != nil {
		return err
	}

	sc := scanner.New(st, scanWorkers, logfmt.Named(log, "lib.scan"))
	covers := artwork.New(st, data.Covers())
	lookups := similar.New(st, version, logfmt.Named(log, "lib.similar"))
	covers.Fetch = lookups.FetchPicture
	go covers.KeepPictures(ctx, logfmt.Named(log, "lib.artwork"))
	if cfg.connect != "" && cfg.playsToken != "" {
		lookups.Fanart = similar.NewFanart(cfg.connect, cfg.playsToken)
		go lookups.RunPictures(ctx)
		go lookups.RunNotes(ctx)
	}
	go lookups.Run(ctx)
	api := subsonic.New(st, sc, covers, version, logfmt.Named(log, "lib.rest")).WithSimilar(lookups)
	scrobbler := scrobbling.New(ctx, st, version, logfmt.Named(log, "lib.scrobble"))
	go scrobbler.Run(ctx)
	api.OnNowPlaying(scrobbler.NowPlaying)
	var toConnect *playreport.Reporter
	if cfg.connect != "" && cfg.playsToken != "" {
		toConnect = playreport.New(st, strings.TrimRight(cfg.connect, "/"), cfg.playsToken, logfmt.Named(log, "lib.plays"))
		go toConnect.Run(ctx)
		// AudioMuse's address and key are set in Beacon, connect lends them.
		api.WithSonic(audiomuse.New(cfg.connect, cfg.playsToken, st.SongTitle, logfmt.Named(log, "lib.audiomuse")))
		api.WithLyrics(onlinelyrics.New(cfg.connect, cfg.playsToken))
	}
	api.OnPlays(func(fromBeacon bool) {
		scrobbler.Wake()
		if toConnect != nil && !fromBeacon {
			toConnect.Wake()
		}
	})

	// Started by the admin only, never by a scan; it waits while one runs.
	measuring := measure.New(st, func() bool { return sc.Status().Scanning },
		measure.Config{FFmpeg: loudness.FFmpeg(), Workers: measureWorkers}, logfmt.Named(log, "lib.measure"))
	// Changes in local folders are scanned seconds after they settle; the
	// hourly scan finds the rest, network shares above all. Neither while
	// measuring or writing many albums, which would wait for each scan
	// (unlessMeasuring); a paused measuring holds none up.
	var bulk atomic.Pointer[tagbulk.Job]
	var sorter atomic.Pointer[sorting.Job]
	measuringNow := func() bool {
		b := bulk.Load()
		s := sorter.Load()
		return measuring.Status().AtWork() || (b != nil && b.Writing()) || (s != nil && s.Writing())
	}
	watcher := startWatcher(ctx, log, unlessMeasuring(measuringNow, func() { sc.StartAgain(ctx) }))
	rewatch := func() { go watcher.watchLibraries(ctx, st) }
	// Started by the admin only. Fingerprints come from the bundled
	// ffmpeg's chromaprint muxer; without it, lengths seconds apart stay
	// apart.
	dupesLog := logfmt.Named(log, "lib.dupes")
	dupes := duplicates.New(st, &duplicates.Chromaprint{FFmpeg: loudness.FFmpeg(), Log: dupesLog}, dupesLog)
	if err := dupes.Recover(ctx); err != nil {
		log.Error("unfinished duplicate decisions not undone", "err", err)
	}
	// Deleted songs and resolved duplicates wait 30 days in their trash
	// folders; emptied at the start and daily, as a decision of its own.
	trashJob := trash.New(st, logfmt.Named(log, "lib.trash"))
	if err := trashJob.Recover(ctx); err != nil {
		log.Error("unfinished moves into or out of the trash not undone", "err", err)
	}
	// After resolving duplicates: once the admin has stopped for a minute,
	// as a scan refuses the next decision while it runs; and like the
	// watcher's, not while measuring, which would wait for it album by album.
	scanSoon := debounce(time.Minute, func() bool { return !measuringNow() }, func() {
		sc.StartAgain(ctx)
		rewatch()
	})
	// Songs downloaded from linked servers: connect fetches, so only beside
	// one. What a stop left halfway is cleaned up either way.
	var fetcher takein.Fetcher
	if cfg.connect != "" && cfg.playsToken != "" {
		fetcher = takein.NewConnect(cfg.connect, cfg.playsToken)
	}
	// Scanned at once, so the app reads the songs when the download is
	// through; measuring waits for that one scan.
	taking := takein.New(st, fetcher, func() {
		sc.StartAgain(ctx)
		rewatch()
	}, logfmt.Named(log, "lib.takein"))
	if err := taking.Clean(ctx); err != nil {
		log.Error("files downloaded halfway not cleaned up", "err", err)
	}
	if taking.Available() {
		go taking.Run(ctx)
	}
	// Tags edited by the admin; a change can be taken back for 30 days.
	tagJob := tagging.New(st, sc, data.TagCovers(), logfmt.Named(log, "lib.tags"))
	if err := tagJob.Recover(ctx); err != nil {
		log.Error("interrupted tag changes not settled", "err", err)
	}
	go tagJob.ForgetDaily(ctx)
	// Albums waiting in the import folder, taken in when the admin says so.
	var matcher importing.Matcher
	if cfg.connect != "" && cfg.playsToken != "" {
		matcher = importing.NewConnect(cfg.connect, cfg.playsToken)
	}
	var own *ownapi.Server
	imports := importing.New(cfg.importFolder, st, tagJob, matcher, func() {
		sc.StartAgain(ctx)
		rewatch()
	}, func() time.Time { return sc.Status().LastScan }, logfmt.Named(log, "lib.import")).
		WithCopies(dupes, func(f func() error) error { return own.ImportGuard(f) })
	// Many albums tagged at once; after tagJob.Recover, which settles what
	// a stop cut off.
	many := tagbulk.New(st, tagJob, matcher, logfmt.Named(log, "lib.tags"))
	if err := many.Load(ctx); err != nil {
		log.Error("the albums being tagged are not taken up again", "err", err)
	}
	bulk.Store(many)
	// An artist's songs put onto the albums they belong on.
	var places sorting.Sorter
	if cfg.connect != "" && cfg.playsToken != "" {
		places = sorting.Connect{Connect: importing.NewConnect(cfg.connect, cfg.playsToken)}
	}
	sorted := sorting.New(st, tagJob, places, logfmt.Named(log, "lib.tags"))
	if err := sorted.Load(ctx); err != nil {
		log.Error("the sorting of an artist's songs is not taken up again", "err", err)
	}
	sorter.Store(sorted)
	// Writes into no file, so nothing has to wait for it.
	sounds := soundcheck.New(st, matcher, logfmt.Named(log, "lib.sound"))
	own = ownapi.New(ctx, api, st, measuring, version, logfmt.Named(log, "lib.api")).WithDuplicates(dupes).WithTrash(trashJob).WithTakeIn(taking).WithTagging(tagJob).WithTagBulk(many).WithSorting(sorted).WithSoundCheck(sounds).WithImport(imports).WithScrobbling(scrobbler.Client).OnSettingsChanged(lookups.Wake).WithSetup(ownapi.Setup{
		MusicRoot: cfg.musicFolder,
		StartScan: func() {
			sc.StartAgain(ctx)
			rewatch()
		},
		ScanSoon:    scanSoon,
		Unavailable: sc.Unavailable,
		Scanning:    func() bool { return sc.Status().Scanning },
		Scans:       sc.Tasks,
		WhileIdle: func(f func() error) error {
			return sc.WhileIdle(ctx, func() error {
				defer rewatch()
				return f()
			})
		},
		Settle: func() {
			if err := settleFiles(ctx, st, tagJob); err != nil && ctx.Err() == nil {
				log.Warn("interrupted tag writes not finished yet, trying again later", "err", err)
			}
		},
	})
	go imports.Run(ctx)

	mux := http.NewServeMux()
	mux.Handle("/rest/", api.Handler())
	mux.Handle(ownapi.Prefix, own.Handler())
	mux.Handle(ownapi.Prefix+"/", own.Handler())
	if cfg.metricsPassword != "" {
		m := metrics.New(version, cfg.metricsPassword, modelTotals(st), logfmt.Named(log, "lib.metrics"))
		api.OnRequest(func(a subsonic.Answered) { m.Request(a.Endpoint, a.HTTPMethod, a.Client, a.Status, a.Took) })
		sc.OnScanned(m.Scanned)
		mux.Handle("GET /metrics", m.Handler())
	}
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
	// After the first scan has started, which it would keep out for hours.
	go many.Run(ctx)
	go sorted.Run(ctx)
	go sounds.Run(ctx)
	// After the first scan has started: emptying first would have it
	// refused, and the scan would wait for the next hour. Refused now
	// by the scan, emptying tries again later.
	// Moves a library out of reach held back are tried again with it, and
	// soon again while one still waits.
	go trashJob.EmptyDaily(ctx, func(f func() error) error {
		return dupes.Decide(func() error {
			defer rewatch()
			return sc.WhileIdle(ctx, func() error {
				held := errors.Join(dupes.Recover(ctx), trashJob.Recover(ctx))
				if held != nil && !errors.Is(held, ondisk.ErrOutOfReach) {
					log.Error("unfinished moves into or out of the trash not undone", "err", held)
					held = nil
				}
				return errors.Join(f(), held)
			})
		})
	})
	go every(ctx, recoverEvery, func() {
		if left, err := writesLeft(ctx, st, tagJob); err != nil || !left {
			return
		}
		err := dupes.Decide(func() error {
			return sc.WhileIdle(ctx, func() error {
				defer rewatch()
				return measuring.Aside(func() error {
					return settleFiles(ctx, st, tagJob)
				})
			})
		})
		if err != nil && ctx.Err() == nil {
			log.Info("interrupted tag writes not finished yet, trying again later", "err", err)
		}
	})
	go every(ctx, scanEvery, unlessMeasuring(measuringNow, func() { sc.Start(ctx) }))
	backups := &backup.Backups{Dir: data.Backups(), KeyFile: data.Key(), Store: st, Log: logfmt.Named(log, "lib.backup")}
	go backups.Run(ctx)
	log.Info("library started", "version", version, "address", cfg.address, "music", cfg.musicFolder)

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
	showSetupCode(log, code)
	return nil
}

// setupCode is `beacon-library setup-code`, run in the container: a new
// code for the login page, written to this terminal rather than the
// network. Before the first account it replaces the one in the log, which
// a long scan may have pushed out of reach; after, it gives an
// administrator a new password.
func setupCode(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("setup-code", flag.ContinueOnError)
	dataDir := flags.String("data", dataDirDefault(), "Beacon's data folder")
	if err := flags.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	data, err := datadir.Prepare(*dataDir, slog.Default())
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, data.Database())
	if err != nil {
		return err
	}
	defer st.Close()
	has, err := st.HasUsers(ctx)
	if err != nil {
		return err
	}
	if !has {
		code, err := st.NewSetupCode(ctx, store.SetupFirst)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Setup code: %s\nOpen Beacon's login page and set up the first account with it. "+
			"The code in the log no longer works.\n", code)
		return nil
	}
	code, err := st.NewSetupCode(ctx, store.SetupReset)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Setup code: %s\nOpen Beacon's login page, choose \"Reset administrator password\" "+
		"and enter it within %s.\n", code, store.ResetCodeLifetime)
	return nil
}

// showSetupCode logs the code, and below it the code alone, framed and in
// colour, so it stands out among the scan's lines in `docker logs`. The
// log line stays for anyone searching for setup_code.
func showSetupCode(log *slog.Logger, code string) {
	log.Warn(setupMessage, "setup_code", code)
	fmt.Fprint(setupOut, setupBanner(code, os.Getenv("NO_COLOR") == ""))
}

// setupOut is where the framed code goes: the log's stream.
var setupOut io.Writer = os.Stderr

func setupBanner(code string, colour bool) string {
	line := "  Beacon setup code:  " + code + "  "
	rule := strings.Repeat("─", len([]rune(line)))
	start, end := "", ""
	if colour {
		start, end = "\033[1;30;43m", "\033[0m" // bold black on yellow
	}
	return "\n  ┌" + rule + "┐\n  │" + start + line + end + "│\n  └" + rule + "┘\n\n"
}

const setupMessage = "no account yet: open Beacon and set it up with this code " +
	"(a new one: docker exec <container> beacon-library setup-code)"

// unlessMeasuring runs f only while no measuring runs. Its own writes
// would start scan after scan, each of which it waits for; and a scan
// passing between the two renames of a write by copy takes the song for
// gone until the next one.
func unlessMeasuring(measuring func() bool, f func()) func() {
	return func() {
		if !measuring() {
			f()
		}
	}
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
	w, err := watch.New(trigger, logfmt.Named(log, "lib.watch"))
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

// debounce answers a function that runs f once d has passed since it was
// last called and ready says so; until then it looks again every d.
func debounce(d time.Duration, ready func() bool, f func()) func() {
	var mu sync.Mutex
	var t *time.Timer
	var fire func()
	fire = func() {
		if !ready() {
			mu.Lock()
			t = time.AfterFunc(d, fire)
			mu.Unlock()
			return
		}
		f()
	}
	return func() {
		mu.Lock()
		defer mu.Unlock()
		if t != nil {
			t.Stop()
		}
		t = time.AfterFunc(d, fire)
	}
}

// modelTotals counts what the metrics report, by Navidrome's model names.
func modelTotals(st *store.Store) metrics.Totals {
	return func(ctx context.Context) (map[string]int, error) {
		songs, albums, artists, err := st.Counts(ctx)
		if err != nil {
			return nil, err
		}
		users, err := st.Users(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]int{"media": songs, "album": albums, "artist": artists, "user": len(users)}, nil
	}
}

// recoverEvery is how often writes are tried again that could not be
// finished: a file was in use, or its library out of reach.
const recoverEvery = time.Hour

// finishWrites finishes or undoes writes into music files that were cut off.
// Nothing else may be writing.
func finishWrites(ctx context.Context, st *store.Store) error {
	libs, err := st.Libraries(ctx)
	if err != nil {
		return err
	}
	roots := make([]string, len(libs))
	for i, l := range libs {
		roots[i] = l.Path
	}
	return tagwrite.Recover(ctx, st.Journal(), roots)
}

// writesLeft: there is something to finish, or a change is being written.
func writesLeft(ctx context.Context, st *store.Store, tagJob *tagging.Job) (bool, error) {
	pending, err := st.Journal().Pending(ctx)
	if err != nil || len(pending) > 0 {
		return true, err
	}
	return tagJob.Unsettled(ctx)
}

// settleFiles finishes what is left, if anything. Nothing else may be writing.
func settleFiles(ctx context.Context, st *store.Store, tagJob *tagging.Job) error {
	if left, err := writesLeft(ctx, st, tagJob); err != nil || !left {
		return err
	}
	return errors.Join(finishWrites(ctx, st), tagJob.Recover(ctx))
}
