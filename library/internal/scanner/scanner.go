// Package scanner keeps the database in step with the music folders. It
// only ever reads the files.
package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.senan.xyz/taglib"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/task"
)

// AudioSuffixes are the files the scanner reads, lowercase without the dot.
var AudioSuffixes = map[string]bool{
	"mp3": true, "flac": true, "ogg": true, "oga": true, "opus": true, "m4a": true, "m4b": true,
	"mp4": true, "aac": true, "alac": true, "wav": true, "aif": true, "aiff": true, "wv": true,
	"ape": true, "mpc": true, "wma": true, "dsf": true,
}

var imageSuffixes = map[string]bool{"jpg": true, "jpeg": true, "png": true, "webp": true, "gif": true}

// ErrRootUnavailable stops a library's scan before anything changes: its
// folder is missing, unreadable, or empty where songs were known.
var ErrRootUnavailable = errors.New("music folder unavailable")

// Status is what getScanStatus reports.
type Status struct {
	Scanning bool
	Count    int64
	LastScan time.Time
}

// Scanner scans every library of the store. One scan runs at a time.
type Scanner struct {
	store   *store.Store
	workers int
	log     *slog.Logger

	mu      sync.Mutex
	running bool
	// since when a scan runs, zero without one: running is a change in
	// WhileIdle too.
	since time.Time
	again bool // one more scan once this one ends
	// runs counts the scans loop started; only the tests read it, to tell
	// one scan from two that left the same result.
	runs     atomic.Int64
	count    atomic.Int64
	lastScan atomic.Int64
	// unavailable holds the libraries whose folder the last scan could not
	// read, so the settings can say so instead of "being read" forever.
	unavailable sync.Map // library id -> struct{}
	onScanned   func(success bool)
}

// OnScanned is called after each scan that ran to its end, set before the
// first one starts.
func (s *Scanner) OnScanned(f func(success bool)) { s.onScanned = f }

// scanned reports a scan unless it was stopped.
func (s *Scanner) scanned(err error) error {
	if s.onScanned != nil && !errors.Is(err, context.Canceled) {
		s.onScanned(err == nil)
	}
	return err
}

// New makes a scanner that reads with this many files at once.
func New(s *store.Store, workers int, log *slog.Logger) *Scanner {
	sc := &Scanner{store: s, workers: max(workers, 1), log: log}
	// The last scan before a restart, until the next one ends: an app
	// asking whether anything changed since its copy must not be told
	// "nothing, and nothing is there" while the first scan runs.
	libs, err := s.Libraries(context.Background())
	if err != nil {
		log.Warn("reading when the libraries were last scanned", "err", err)
	}
	for _, l := range libs {
		if l.LastScanAt > sc.lastScan.Load() {
			sc.lastScan.Store(l.LastScanAt)
		}
	}
	return sc
}

// Unavailable reports whether the last scan of a library found its folder
// missing, empty where songs were known, or unreadable.
func (s *Scanner) Unavailable(libraryID int64) bool {
	_, ok := s.unavailable.Load(libraryID)
	return ok
}

// Status reports whether a scan runs and how far it got.
func (s *Scanner) Status() Status {
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	st := Status{Scanning: running, Count: s.count.Load()}
	if t := s.lastScan.Load(); t > 0 {
		st.LastScan = time.Unix(t, 0)
	}
	return st
}

// Tasks is the scan under way; a change in WhileIdle is none. One that failed
// is not told of: with a share that is away that is every hour, and the
// settings say so (Unavailable).
func (s *Scanner) Tasks() ([]task.Task, []task.Failure) {
	s.mu.Lock()
	since := s.since
	s.mu.Unlock()
	if since.IsZero() {
		return nil, nil
	}
	return []task.Task{{ID: fmt.Sprintf("%s:%d", task.Scan, since.UnixNano()), Kind: task.Scan, Done: int(s.count.Load()),
		Unit: task.Songs, State: task.Running, Can: []string{}, Since: since}}, nil
}

func (s *Scanner) begun() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.since = time.Now()
}

// Start runs a scan in the background unless one is already running, and
// says whether it started one.
func (s *Scanner) Start(ctx context.Context) bool {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return false
	}
	s.running = true
	s.mu.Unlock()
	go s.loop(ctx)
	return true
}

// StartAgain is Start for a change the running scan may have missed, such
// as a library added halfway through it: one more scan follows it.
func (s *Scanner) StartAgain(ctx context.Context) {
	s.mu.Lock()
	if s.running {
		s.again = true
		s.mu.Unlock()
		return
	}
	s.running = true
	s.mu.Unlock()
	go s.loop(ctx)
}

// ErrBusy: a scan runs, so the change has to wait.
var ErrBusy = errors.New("a scan is running")

// WhileIdle runs f with no scan running and none starting until it is
// done, or answers ErrBusy at once. For changes a scan would write over,
// such as deleting a library it is reading. A scan asked for meanwhile
// with StartAgain runs after f; one asked for with Start does not.
func (s *Scanner) WhileIdle(ctx context.Context, f func() error) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return ErrBusy
	}
	s.running = true
	s.mu.Unlock()
	// Deferred, so a panic in f (which net/http survives) does not leave the
	// scanner marked running and scan nothing until a restart.
	defer func() {
		s.mu.Lock()
		again := s.again && ctx.Err() == nil
		s.again = false
		if !again {
			s.running = false
		}
		s.mu.Unlock()
		if again {
			go s.loop(ctx)
		}
	}()
	return f()
}

func (s *Scanner) loop(ctx context.Context) {
	s.begun()
	for {
		s.runs.Add(1)
		if err := s.scanned(s.scanAll(ctx)); err != nil && !errors.Is(err, context.Canceled) {
			s.log.Error("scan failed", "err", err)
		}
		// Deciding and stopping under one lock, or a StartAgain in between
		// would find it still running and be lost.
		s.mu.Lock()
		again := s.again && ctx.Err() == nil
		s.again = false
		if !again {
			s.running = false
		}
		if !again {
			s.since = time.Time{}
		}
		s.mu.Unlock()
		if !again {
			return
		}
	}
}

// Run scans in the foreground, for tests and the first start.
func (s *Scanner) Run(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errors.New("a scan is already running")
	}
	s.running = true
	s.mu.Unlock()
	s.begun()
	defer s.finish()
	return s.scanned(s.scanAll(ctx))
}

func (s *Scanner) finish() {
	s.mu.Lock()
	s.running, s.since = false, time.Time{}
	s.mu.Unlock()
}

func (s *Scanner) scanAll(ctx context.Context) error {
	// The start, as each library stores it: the time a restart reads back
	// must not lie before the one clients were given.
	started := time.Now()
	s.count.Store(0)
	libs, err := s.store.Libraries(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, lib := range libs {
		err := s.scanLibrary(ctx, lib)
		if errors.Is(err, ErrRootUnavailable) {
			s.unavailable.Store(lib.ID, struct{}{})
		} else if err == nil {
			s.unavailable.Delete(lib.ID)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", lib.Name, err))
		}
	}
	s.lastScan.Store(started.Unix())
	return errors.Join(errs...)
}

type imageFile struct {
	name  string
	mtime int64
	size  int64
}

type found struct {
	rel   string
	abs   string
	mtime int64
	size  int64
}

func (s *Scanner) scanLibrary(ctx context.Context, lib store.Library) error {
	started := time.Now()
	known, err := s.store.KnownFiles(ctx, lib.ID)
	if err != nil {
		return err
	}
	knownByPath := map[string]*store.KnownFile{}
	present := 0
	for i := range known {
		knownByPath[known[i].Path] = &known[i]
		if !known[i].Missing {
			present++
		}
	}

	files, images, unreadable, err := walk(ctx, lib.Path, s.log)
	if err != nil {
		return err
	}
	if len(files) == 0 && present > 0 {
		return fmt.Errorf("%w: %s has no music, but %d songs are known; not changing anything", ErrRootUnavailable, lib.Path, present)
	}

	var toRead []found
	seen := map[string]bool{}
	readAgain := lib.ReadVersion != tags.ReadVersion
	if readAgain && present > 0 {
		s.log.Info("reading every file again: tags are read differently since the last scan", "library", lib.Name)
	}
	for _, f := range files {
		k := knownByPath[f.rel]
		if k != nil {
			seen[f.rel] = true
			if !readAgain && !k.Missing && k.Mtime == f.mtime && k.Size == f.size {
				s.count.Add(1)
				continue
			}
		}
		toRead = append(toRead, f)
	}

	// What is gone from where it was: songs not seen at their path, unless
	// their folder could not be read (then they are not known to be gone).
	var gone []*store.KnownFile
	for i := range known {
		k := &known[i]
		if seen[k.Path] || k.Deleted || underAny(k.Path, unreadable) {
			continue
		}
		gone = append(gone, k)
	}

	// Files are written as they are read, so a long first scan fills the
	// library as it goes and a crash loses little. Only files at a new path
	// wait, and only when something is gone: they may be it, moved, and
	// that is decided once all of them are known (match.go).
	holdNew := len(gone) > 0
	// On the first scan every song would count as added right now, and
	// "newest" would be the whole library in name order. The file's
	// modification time is the best guess there is for when it arrived;
	// from then on, a song is added when the scan first sees it. A first
	// scan cut short counts as unfinished, and one that found nothing (a
	// share not mounted yet) as not having happened.
	firstScan := lib.LastScanAt == 0 || len(known) == 0
	var held []*readFile
	var batch []store.SongWrite
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		_, err := s.store.WriteSongs(ctx, batch)
		batch = batch[:0]
		return err
	}
	lastRegroup := time.Now()
	progress := time.NewTicker(30 * time.Second)
	defer progress.Stop()
	read := 0
	// Returning early stops the readers, which would wait forever to hand
	// on what nobody takes any more.
	reading, stopReading := context.WithCancel(ctx)
	defer stopReading()
	for r := range s.readAll(reading, toRead) {
		read++
		r.write.LibraryID = lib.ID
		if k := knownByPath[r.write.Path]; k != nil {
			r.write.ID = k.ID
		} else if firstScan {
			r.write.Added = r.write.Mtime
		} else if holdNew {
			held = append(held, r)
			continue
		}
		batch = append(batch, r.write)
		if len(batch) >= 200 {
			if err := flush(); err != nil {
				return err
			}
			if time.Since(lastRegroup) > 2*time.Minute {
				if err := s.store.Regroup(ctx, lib.ID, coverFinder(images)); err != nil {
					return err
				}
				lastRegroup = time.Now()
			}
		}
		select {
		case <-progress.C:
			s.log.Info("scanning", "library", lib.Name, "read", read, "of", len(toRead))
		default:
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	for newIdx, goneIdx := range match(held, gone) {
		held[newIdx].write.ID = gone[goneIdx].ID
		gone[goneIdx] = nil
	}
	for _, r := range held {
		batch = append(batch, r.write)
		if len(batch) >= 200 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}

	var missing []string
	for _, k := range gone {
		if k != nil && !k.Missing {
			missing = append(missing, k.ID)
		}
	}
	if err := s.store.MarkMissing(ctx, missing, time.Now()); err != nil {
		return err
	}

	if err := s.store.Regroup(ctx, lib.ID, coverFinder(images)); err != nil {
		return err
	}
	// Files in a folder that could not be read were not read again.
	readVersion := tags.ReadVersion
	if len(unreadable) > 0 {
		readVersion = lib.ReadVersion
	}
	if err := s.store.MarkScanned(ctx, lib.ID, started, readVersion); err != nil {
		return err
	}
	s.log.Info("scan done", "library", lib.Name, "files", len(files), "read", read,
		"missing", len(missing), "unreadable", len(unreadable), "took", time.Since(started).Round(time.Millisecond))
	return nil
}

// walk lists a library's audio and image files. A folder that cannot be
// read is listed instead of failing the scan, so its songs are not taken
// for gone.
func walk(ctx context.Context, root string, log *slog.Logger) ([]found, map[string][]imageFile, []string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: %v", ErrRootUnavailable, err)
	}
	if !info.IsDir() {
		return nil, nil, nil, fmt.Errorf("%w: %s is not a folder", ErrRootUnavailable, root)
	}
	if _, err := os.ReadDir(root); err != nil {
		return nil, nil, nil, fmt.Errorf("%w: %v", ErrRootUnavailable, err)
	}

	var files []found
	images := map[string][]imageFile{}
	var unreadable []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		rel := relPath(root, p)
		if err != nil {
			log.Warn("folder not readable, its songs are kept as they are", "path", rel, "err", err)
			unreadable = append(unreadable, rel)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && skipDir(name) {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || !d.Type().IsRegular() {
			return nil
		}
		suffix := suffixOf(name)
		if !AudioSuffixes[suffix] && !imageSuffixes[suffix] {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			// Not known to be gone: kept as it is, like an unreadable folder.
			if AudioSuffixes[suffix] {
				log.Warn("file not readable, its song is kept as it is", "path", rel, "err", err)
				unreadable = append(unreadable, rel)
			}
			return nil
		}
		if AudioSuffixes[suffix] {
			files = append(files, found{rel: rel, abs: p, mtime: fi.ModTime().Unix(), size: fi.Size()})
		} else {
			dir := path.Dir(rel)
			images[dir] = append(images[dir], imageFile{name: tags.NFC(name), mtime: fi.ModTime().Unix(), size: fi.Size()})
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return files, images, unreadable, nil
}

// SkipDir says whether the scanner leaves a folder of this name out.
func SkipDir(name string) bool { return skipDir(name) }

func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle" || name == "#snapshot"
}

// relPath is a path inside the library as stored: slashes, NFC.
func relPath(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		rel = p
	}
	return tags.NFC(filepath.ToSlash(rel))
}

func suffixOf(name string) string {
	ext := filepath.Ext(name)
	return strings.ToLower(strings.TrimPrefix(ext, "."))
}

func underAny(p string, dirs []string) bool {
	for _, d := range dirs {
		if d == "." || p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	return false
}

type readFile struct {
	write store.SongWrite
}

// readAll reads tags and properties with the configured number of readers,
// handing each file on as it is read, until ctx ends. A file TagLib cannot
// read is skipped and logged; it is not a song.
func (s *Scanner) readAll(ctx context.Context, files []found) <-chan *readFile {
	jobs := make(chan found)
	results := make(chan *readFile, s.workers)
	var wg sync.WaitGroup
	for range s.workers {
		wg.Go(func() {
			for f := range jobs {
				r, err := readOne(f)
				s.count.Add(1)
				if err != nil {
					s.log.Warn("file not readable, skipped", "path", f.rel, "err", err)
					continue
				}
				select {
				case results <- r:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	go func() {
		defer close(jobs)
		for _, f := range files {
			select {
			case jobs <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()
	return results
}

// addASFReplayGain adds a WMA file's ReplayGain values, which TagLib
// does not read.
func addASFReplayGain(path string, raw map[string][]string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	for k, v := range tagwrite.ReadASFReplayGain(file) {
		raw[k] = v
	}
	return nil
}

func readOne(f found) (*readFile, error) {
	raw, err := taglib.ReadTags(f.abs)
	if err != nil {
		return nil, err
	}
	if suffixOf(f.rel) == "wma" {
		if err := addASFReplayGain(f.abs, raw); err != nil {
			return nil, err
		}
	}
	props, err := taglib.ReadProperties(f.abs)
	if err != nil {
		return nil, err
	}
	return &readFile{write: store.SongWrite{
		Path:   f.rel,
		Mtime:  f.mtime,
		Size:   f.size,
		Suffix: suffixOf(f.rel),
		Track:  tags.Parse(raw),
		Props: tags.Properties{
			Duration:   props.Length.Seconds(),
			BitRate:    int(props.BitRate),
			SampleRate: int(props.SampleRate),
			BitDepth:   int(props.BitDepth),
			Channels:   int(props.Channels),
			HasPicture: len(props.Images) > 0,
		},
	}}, nil
}

// ReadFile reads one song's file as a scan does, for a caller that has
// just changed it and stores it again itself.
func ReadFile(root, rel string) (store.SongWrite, error) {
	abs := ondisk.Path(root, rel)
	fi, err := os.Stat(abs)
	if err != nil {
		return store.SongWrite{}, err
	}
	r, err := readOne(found{rel: rel, abs: abs, mtime: fi.ModTime().Unix(), size: fi.Size()})
	if err != nil {
		return store.SongWrite{}, err
	}
	return r.write, nil
}
