// Package takein takes songs from a linked server into a library as files
// (docs/plans/own-library.md, "Taking music in from other servers"). connect
// holds the linked servers' logins and fetches; the library alone writes
// into the music. The queue lives in library.db, so a restart carries on
// where it stopped.
package takein

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// Folder holds the files being written, at the top of their library: on the
// same file system, so putting one in place is a rename, and skipped by the
// scanner as every folder starting with a dot is.
const Folder = ".beacon-take-in"

// Why a song was not taken in, as the tools page words it.
const (
	WhyReadOnly      = "read_only"
	WhyNoSpace       = "no_space"
	WhyUnknownFormat = "unknown_format"
	WhyRefused       = "refused"   // the server does not hand the file out
	WhyNotFound      = "not_found" // the server has no such song (any more)
	WhyServer        = "server"    // the server failed otherwise
	WhyIncomplete    = "incomplete"
	WhyUnreadable    = "unreadable"
	WhyLength        = "length"    // not the length announced: a transcode, or cut short
	WhyTooLarge      = "too_large" // more bytes than announced, than fit, or than any song has
	WhyStalled       = "stalled"   // no byte came for a while
	WhyWrite         = "write"
)

// Tries is how often a song is fetched before it is listed as failed.
const Tries = 2

// A file this much longer or shorter than the server announced is not the
// song asked for. As moving in matches.
const lengthSlack = 3.0

// spareBytes are left free on the disk beyond what a song takes.
const spareBytes = 256 << 20

// maxCover bounds a cover's size; a server's original can be large, not
// this large.
const maxCover = 32 << 20

// While connect cannot be reached, the queue waits this long and asks again.
// A song tried again waits as long since its last try.
const unreachableWait = 30 * time.Second

// MaxFile bounds a song's file: hours of 24-bit, 192 kHz audio stay below.
const MaxFile = 8 << 30

// A download that brings no byte for this long is given up, as a try.
const stallWait = 2 * time.Minute

// The index of what a library has is built again after this long, for what
// changed in it otherwise (files added or deleted by hand); and when the
// queue is through.
const indexAge = 10 * time.Minute

// scanEvery written songs, a scan follows, so a long queue shows up while
// it runs and not only at its end.
const scanEvery = 100

// File is a song's or cover's file as connect hands it on.
type File struct {
	Body io.ReadCloser
	// Length is the announced byte count, -1 when none was.
	Length int64
	Type   string
}

// Fetcher gets files from a linked server through connect.
type Fetcher interface {
	Song(ctx context.Context, username, server, ref string) (File, error)
	Cover(ctx context.Context, username, server, coverArt string) (File, error)
}

// ErrUnreachable is connect not answering: the queue waits, nobody's try is
// counted.
var ErrUnreachable = errors.New("connect cannot be reached")

// Refusal is the linked server's answer when it does not hand a file out.
type Refusal struct{ Why string }

func (r *Refusal) Error() string { return r.Why }

// Job works through the queue, one song at a time.
type Job struct {
	store *store.Store
	fetch Fetcher
	log   *slog.Logger
	now   func() time.Time
	// free is the space left where root lies.
	free func(root string) (uint64, error)
	// stall is how long a download may bring nothing.
	stall time.Duration
	// Written runs once songs were put in place: after every scanEvery,
	// and when the queue is through.
	written func()
	wake    chan struct{}

	mu      sync.Mutex
	current *store.TakeInItem
	cancel  context.CancelFunc
	stopped bool
	// Songs put in place since the last scan was asked for.
	unscanned int

	// What each library has, kept while the queue runs (only Run uses it).
	index map[int64]*libraryIndex
}

type libraryIndex struct {
	*store.TakeInIndex
	built time.Time
}

// New builds the job; written runs when new files want a scan.
func New(s *store.Store, f Fetcher, written func(), log *slog.Logger) *Job {
	return &Job{store: s, fetch: f, log: log, now: time.Now, free: freeSpace, stall: stallWait,
		written: written, wake: make(chan struct{}, 1), index: map[int64]*libraryIndex{}}
}

// Available is whether songs can be fetched at all: there is a connect to
// fetch them.
func (j *Job) Available() bool { return j != nil && j.fetch != nil }

// Free is the space left on the disk a library lies on.
func (j *Job) Free(root string) (uint64, error) { return j.free(root) }

// Fits says whether bytes more fit on that disk, with room to spare.
func Fits(free uint64, bytes int64) bool { return free >= uint64(max(bytes, 0))+spareBytes }

// Wake has the queue looked at soon; never blocks.
func (j *Job) Wake() {
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

// Current is the song being written, nil for none.
func (j *Job) Current() *store.TakeInItem {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.current == nil {
		return nil
	}
	c := *j.current
	c.State = store.TakeInWriting
	return &c
}

// Unscanned is whether songs were put in place that no scan was asked for
// yet: the queue is through, the scan is still to come.
func (j *Job) Unscanned() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.unscanned > 0
}

// Stop stops every song still waiting, and the one being written. A song
// left writing by a failure on the way is settled too.
func (j *Job) Stop(ctx context.Context) (int, error) {
	j.mu.Lock()
	current := ""
	if j.current != nil {
		current = j.current.ID
	}
	if j.cancel != nil {
		j.stopped = true
		j.cancel()
	}
	j.mu.Unlock()
	n, err := j.store.StopTakeIn(ctx, j.now())
	if err != nil {
		return n, err
	}
	items, err := j.store.TakeInBeingWritten(ctx)
	if err != nil {
		return n, err
	}
	var errs []error
	for _, it := range items {
		if it.ID != current {
			errs = append(errs, j.settle(ctx, it, false))
		}
	}
	return n, errors.Join(errs...)
}

// Recover settles what a library stopped halfway left, putting those songs
// back in the queue, and empties the folders files are written in. Before
// Run; one song's trouble does not keep the others.
func (j *Job) Recover(ctx context.Context) error {
	items, err := j.store.TakeInBeingWritten(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, it := range items {
		errs = append(errs, j.settle(ctx, it, true))
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	// Covers, and files of songs no longer in the queue.
	for _, l := range libs {
		entries, err := os.ReadDir(filepath.Join(l.Path, Folder))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if err := os.Remove(filepath.Join(l.Path, Folder, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// settle ends a song left writing: done when its file was moved in place
// already, otherwise its file removed and the song back in the queue
// (requeue) or stopped.
func (j *Job) settle(ctx context.Context, it store.TakeInItem, requeue bool) error {
	tmp := ""
	if it.Path != "" && fsmove.Inside(filepath.Join(it.LibraryPath, Folder), filepath.Join(it.LibraryPath, it.Path)) {
		tmp = filepath.Join(it.LibraryPath, it.Path)
	}
	if it.Target != "" && (tmp == "" || !exists(tmp)) && exists(filepath.Join(it.LibraryPath, filepath.FromSlash(it.Target))) {
		return j.store.FinishTakeIn(ctx, it.ID, store.TakeInDone, it.Target, "", j.now())
	}
	if tmp != "" {
		if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if requeue {
		return j.store.RequeueTakeIn(ctx, it.ID)
	}
	return j.store.FinishTakeIn(ctx, it.ID, store.TakeInStopped, "", "", j.now())
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// indexOf is what the library has, built when missing or old.
func (j *Job) indexOf(ctx context.Context, libraryID int64) (*store.TakeInIndex, error) {
	if x := j.index[libraryID]; x != nil && j.now().Sub(x.built) < indexAge {
		return x.TakeInIndex, nil
	}
	x, err := j.store.TakeInIndex(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	j.index[libraryID] = &libraryIndex{TakeInIndex: x, built: j.now()}
	return x, nil
}

// Run works through the queue until ctx ends.
func (j *Job) Run(ctx context.Context) {
	wrote := 0
	for {
		it, err := j.store.NextTakeIn(ctx)
		if errors.Is(err, store.ErrNotFound) {
			j.index = map[int64]*libraryIndex{}
			if wrote > 0 {
				wrote = 0
				j.scan()
			}
			select {
			case <-ctx.Done():
				return
			case <-j.wake:
			}
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			j.log.Error("reading the queue", "err", err)
			if !sleep(ctx, unreachableWait) {
				return
			}
			continue
		}
		// Only the songs tried again are left: their server gets a moment.
		if it.Tries > 0 {
			if wait := time.UnixMilli(it.AddedAt).Add(unreachableWait).Sub(j.now()); wait > 0 {
				if !sleep(ctx, wait) {
					return
				}
				continue
			}
		}
		done, err := j.one(ctx, it)
		if errors.Is(err, ErrUnreachable) {
			j.log.Warn("connect cannot be reached, waiting", "err", err)
			if !sleep(ctx, unreachableWait) {
				return
			}
			continue
		}
		if err != nil && ctx.Err() == nil {
			j.log.Error("taking a song in", "ref", it.Song.Ref, "err", err)
			if !sleep(ctx, unreachableWait) {
				return
			}
		}
		if done {
			j.mu.Lock()
			j.unscanned++
			j.mu.Unlock()
			if wrote++; wrote%scanEvery == 0 {
				j.scan()
			}
		}
	}
}

func (j *Job) scan() {
	j.written()
	j.mu.Lock()
	j.unscanned = 0
	j.mu.Unlock()
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// one takes one song in and says whether a file was put in place. An
// error is the library's own trouble, or ErrUnreachable; the song's own
// is written down with it.
func (j *Job) one(ctx context.Context, it *store.TakeInItem) (bool, error) {
	root := it.LibraryPath
	if ro, err := tagwrite.ReadOnly(root); err != nil || ro {
		return false, j.store.FinishTakeIn(ctx, it.ID, store.TakeInFailed, "", WhyReadOnly, j.now())
	}
	suffix := cleanSuffix(it.Song.Suffix)
	if suffix == "" {
		return false, j.store.FinishTakeIn(ctx, it.ID, store.TakeInFailed, "", WhyUnknownFormat, j.now())
	}
	// What the disk has room for, the file may take.
	room := int64(MaxFile)
	if free, err := j.free(root); err == nil {
		if !Fits(free, it.Song.Size) {
			return false, j.store.FinishTakeIn(ctx, it.ID, store.TakeInFailed, "", WhyNoSpace, j.now())
		}
		room = min(room, int64(min(free-spareBytes, math.MaxInt64)))
	}
	index, err := j.indexOf(ctx, it.LibraryID)
	if err != nil {
		return false, err
	}
	// Asked when it was queued; the library may have it since.
	if there := index.Match(it.Server, it.Song.MoveInSong); there != "" {
		return false, j.store.FinishTakeIn(ctx, it.ID, store.TakeInThere, there, "", j.now())
	}
	user, err := j.store.UserByID(ctx, it.UserID)
	if err != nil {
		return false, err
	}

	tmpRel := path.Join(Folder, it.ID+"."+suffix)
	tmp := filepath.Join(root, filepath.FromSlash(tmpRel))
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		return false, j.store.FinishTakeIn(ctx, it.ID, store.TakeInFailed, "", WhyWrite, j.now())
	}
	// Current before it is writing, so a stop finds it either waiting or
	// being written, never in between.
	songCtx, cancel := context.WithCancel(ctx)
	j.mu.Lock()
	j.current, j.cancel, j.stopped = it, cancel, false
	j.mu.Unlock()
	defer func() {
		cancel()
		j.mu.Lock()
		j.current, j.cancel = nil, nil
		j.mu.Unlock()
	}()
	if writing, err := j.store.TakeInWritingAt(ctx, it.ID, tmpRel); err != nil || !writing {
		return false, err
	}

	why, err := j.download(songCtx, user.Username, it, tmp, room)
	if err == nil && why == "" {
		var there string
		var placed bool
		there, placed, why, err = j.place(ctx, index, it, root, tmp, suffix, user.Username)
		if placed {
			// In place: whatever went wrong after, the file is not fetched
			// again (Stop or the next start settle the song).
			return err == nil, err
		}
		if err == nil && why == "" {
			return false, j.store.FinishTakeIn(ctx, it.ID, store.TakeInThere, there, "", j.now())
		}
	}
	_ = os.Remove(tmp)
	j.mu.Lock()
	stopped := j.stopped
	j.mu.Unlock()
	switch {
	case stopped:
		return false, j.store.FinishTakeIn(ctx, it.ID, store.TakeInStopped, "", "", j.now())
	case ctx.Err() != nil:
		// The library stops: Recover puts it back.
		return false, nil
	case errors.Is(err, ErrUnreachable):
		return false, errors.Join(err, j.store.RequeueTakeIn(ctx, it.ID))
	case err != nil:
		j.log.Warn("taking a song in failed", "ref", it.Song.Ref, "server", it.ServerName, "err", err)
		if why == "" {
			why = WhyServer
		}
	}
	j.log.Info("song not taken in", "title", it.Song.Title, "server", it.ServerName, "why", why, "try", it.Tries+1)
	// Asking again changes nothing about a refusal.
	final := why == WhyRefused || why == WhyNotFound
	if it.Tries+1 < Tries && !final {
		return false, j.store.RetryTakeIn(ctx, it.ID, why, j.now())
	}
	return false, j.store.FinishTakeIn(ctx, it.ID, store.TakeInFailed, "", why, j.now())
}

var errStalled = errors.New("no byte came for a while")

// download writes the song's file to tmp, whole or not at all, at most room
// bytes. why names what was wrong with the file; err is the way to it
// failing.
func (j *Job) download(ctx context.Context, username string, it *store.TakeInItem, tmp string, room int64) (why string, err error) {
	// Given up when it stalls, as a try; not when it takes long.
	ctx, give := context.WithCancelCause(ctx)
	defer give(nil)
	stall := time.AfterFunc(j.stall, func() { give(errStalled) })
	defer stall.Stop()
	f, err := j.fetch.Song(ctx, username, it.Server, it.Song.Ref)
	var refused *Refusal
	if errors.As(err, &refused) {
		return refused.Why, nil
	}
	if errors.Is(context.Cause(ctx), errStalled) {
		return WhyStalled, errStalled
	}
	if err != nil {
		return "", err
	}
	defer f.Body.Close()
	limit := room
	if f.Length > limit {
		return WhyTooLarge, fmt.Errorf("%d bytes announced, room for %d", f.Length, limit)
	}
	if f.Length >= 0 {
		limit = f.Length
	}
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return WhyWrite, err
	}
	body := &stallReader{r: io.LimitReader(f.Body, limit+1), stall: stall, after: j.stall}
	n, err := io.Copy(out, body)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	switch {
	case errors.Is(context.Cause(ctx), errStalled):
		return WhyStalled, errStalled
	case err != nil && ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil:
		return WhyIncomplete, err
	case n > limit:
		return WhyTooLarge, fmt.Errorf("more than %d bytes", limit)
	case f.Length >= 0 && n != f.Length:
		return WhyIncomplete, fmt.Errorf("%d of %d bytes", n, f.Length)
	}
	return "", nil
}

// stallReader puts the stall off with every read that brings bytes.
type stallReader struct {
	r     io.Reader
	stall *time.Timer
	after time.Duration
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.stall.Reset(s.after)
	}
	return n, err
}

// place reads the file written to tmp, checks it, and puts it where its
// tags say. there is the path of the song the library turned out to have
// already, by the file's own tags; placed says the file was moved in place,
// whatever err says after.
func (j *Job) place(ctx context.Context, index *store.TakeInIndex, it *store.TakeInItem, root, tmp, suffix, username string) (there string, placed bool, why string, err error) {
	rel, err := filepath.Rel(root, tmp)
	if err != nil {
		return "", false, WhyWrite, err
	}
	read, err := scanner.ReadFile(root, filepath.ToSlash(rel))
	if err != nil {
		return "", false, WhyUnreadable, err
	}
	if want, got := it.Song.Duration, read.Props.Duration; want > 0 && math.Abs(want-got) > lengthSlack {
		return "", false, WhyLength, fmt.Errorf("%.0f s, %.0f s announced", got, want)
	}
	t := read.Track
	own := store.MoveInSong{Title: t.Title, Artist: t.DisplayArtist, Album: t.Album, Disc: t.Disc,
		Track: t.Track, Duration: read.Props.Duration, Recording: t.MBRecordingID, ISRC: t.ISRC}
	if matched := index.Match("", own); matched != "" {
		return matched, false, "", os.Remove(tmp)
	}
	dst, err := fsmove.FreeName(filepath.Join(root, filepath.FromSlash(Target(t, it.Song, suffix))), nil)
	if err != nil {
		return "", false, WhyWrite, err
	}
	final, err := filepath.Rel(root, dst)
	if err != nil {
		return "", false, WhyWrite, err
	}
	final = filepath.ToSlash(final)
	// Noted first: a library stopped right after the move finds the file
	// there (settle) instead of fetching it again.
	if err := j.store.TakeInPlacing(ctx, it.ID, final, own); err != nil {
		return "", false, "", err
	}
	if err := fsmove.NoReplace(tmp, dst); err != nil {
		return "", false, WhyWrite, err
	}
	index.Add(it.Server, it.Song.Ref, own, final)
	if err := j.store.FinishTakeIn(ctx, it.ID, store.TakeInDone, final, "", j.now()); err != nil {
		return "", true, "", err
	}
	j.log.Info("song taken in", "path", final, "server", it.ServerName)
	j.cover(ctx, it, root, filepath.Dir(dst), username)
	return "", true, "", nil
}

// cover brings the album's picture along when its folder has none.
func (j *Job) cover(ctx context.Context, it *store.TakeInItem, root, dir, username string) {
	if it.Song.CoverArt == "" || hasImage(dir) {
		return
	}
	// A picture is small: as long as a song may stall, all of it.
	ctx, cancel := context.WithTimeout(ctx, j.stall)
	defer cancel()
	f, err := j.fetch.Cover(ctx, username, it.Server, it.Song.CoverArt)
	if err != nil {
		j.log.Debug("no cover taken in", "dir", dir, "err", err)
		return
	}
	defer f.Body.Close()
	ext := ".jpg"
	switch strings.ToLower(f.Type) {
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	}
	tmp := filepath.Join(root, Folder, it.ID+".cover"+ext)
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return
	}
	n, err := io.Copy(out, io.LimitReader(f.Body, maxCover+1))
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && (n > maxCover || n == 0 || (f.Length >= 0 && n != f.Length)) {
		err = fmt.Errorf("%d bytes", n)
	}
	if err == nil {
		// Another song of the album may have brought one meanwhile: kept.
		err = fsmove.NoReplace(tmp, filepath.Join(dir, "cover"+ext))
	}
	if err != nil {
		_ = os.Remove(tmp)
		if !errors.Is(err, os.ErrExist) {
			j.log.Debug("no cover taken in", "dir", dir, "err", err)
		}
	}
}

var imageSuffixes = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true}

func hasImage(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && imageSuffixes[strings.ToLower(filepath.Ext(e.Name()))] {
			return true
		}
	}
	return false
}

var plainSuffix = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

// cleanSuffix is the file's extension as the server named it, "" for one
// that is no plain extension.
func cleanSuffix(s string) string {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "."))
	if !plainSuffix.MatchString(s) {
		return ""
	}
	return s
}

// Target is where a song goes in its library: a folder per album artist and
// album, named from the file's own tags, the server's names only where a
// tag is missing (Album Artist/Album (Year)/Disc-Track Title.ext).
func Target(t tags.Track, s store.TakeInSong, suffix string) string {
	artist := first(t.DisplayAlbumArtist, s.AlbumArtist)
	if artist == "" && t.Compilation {
		artist = "Various Artists"
	}
	artist = first(artist, t.DisplayArtist, s.Artist, "Unknown Artist")
	album := first(t.Album, s.Album, "Unknown Album")
	if year := firstInt(t.Year, s.Year); year > 0 {
		album = fmt.Sprintf("%s (%d)", album, year)
	}
	name := first(t.Title, s.Title, "Untitled")
	if track := firstInt(t.Track, s.Track); track > 0 {
		if disc := firstInt(t.Disc, s.Disc); disc > 0 {
			name = fmt.Sprintf("%d-%02d %s", disc, track, name)
		} else {
			name = fmt.Sprintf("%02d %s", track, name)
		}
	}
	return path.Join(component(artist, "Unknown Artist"), component(album, "Unknown Album"),
		component(name, "Untitled")+"."+suffix)
}

func first(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func firstInt(values ...int) int {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

// maxComponent leaves room for "_1" and an extension within the 255 bytes
// a name may have.
const maxComponent = 200

// component is one folder or file name: what no file system takes
// replaced, no dot in front (the scanner skips such) or at the end, and
// short enough.
func component(s, fallback string) string {
	s = tags.NFC(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case strings.ContainsRune(`/\:*?"<>|`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s = strings.TrimSpace(strings.TrimLeft(b.String(), ". "))
	for len(s) > maxComponent {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	s = strings.TrimRight(s, ". ")
	if s == "" {
		return fallback
	}
	return s
}

func freeSpace(root string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(root, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
