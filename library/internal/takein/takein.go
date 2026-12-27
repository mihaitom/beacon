// Package takein downloads songs from a linked server into a library as
// files (docs/plans/own-library.md, "Downloading from other servers"): a
// song, an album or an artist's songs at a time. connect holds the linked
// servers' logins and fetches; the library alone writes into the music.
//
// What was asked for is held in memory, one download after the other. A
// restart drops what was still to come: asking again fetches only what the
// library does not have yet.
package takein

import (
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"
	"golang.org/x/sys/unix"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/naming"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/task"
)

// Folder holds the files being written, at the top of their library: on the
// same file system, so putting one in place is a rename, and skipped by the
// scanner as every folder starting with a dot is. Emptied at every start.
const Folder = ".beacon-take-in"

// Why a song was not downloaded.
const (
	WhyReadOnly      = "read_only"
	WhyUnreachable   = "unreachable" // the library's folder is empty or gone: not mounted
	WhyNoSpace       = "no_space"
	WhyUnknownFormat = "unknown_format"
	WhyRefused       = "refused"   // the server does not hand the file out
	WhyNotFound      = "not_found" // the server has no such song (any more)
	WhyServer        = "server"    // the server or connect failed otherwise
	WhyIncomplete    = "incomplete"
	WhyUnreadable    = "unreadable"
	WhyLength        = "length"    // not the length announced: a transcode, or cut short
	WhyTooLarge      = "too_large" // more bytes than announced, than fit, or than any song has
	WhyStalled       = "stalled"   // no byte came for a while
	WhyWrite         = "write"
)

// Tries is how often a song is fetched before it counts as failed.
const Tries = 2

// A song that failed waits this long before it is fetched again.
const retryWait = 10 * time.Second

// A file this much longer or shorter than the server announced is not the
// song asked for. As moving in matches.
const lengthSlack = 3.0

// spareBytes are left free on the disk beyond what a song takes.
const spareBytes = 256 << 20

// maxCover bounds a cover's size; a server's original can be large, not
// this large.
const maxCover = 32 << 20

// MaxFile bounds a song's file: hours of 24-bit, 192 kHz audio stay below.
const MaxFile = 8 << 30

// A download that brings no byte for this long is given up, as a try.
const stallWait = 2 * time.Minute

// kept is how many finished downloads are still answered for: the app asks
// for its own until they are through.
const kept = 50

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

// ErrUnreachable is connect not answering.
var ErrUnreachable = errors.New("connect cannot be reached")

// Refusal is the linked server's answer when it does not hand a file out.
type Refusal struct{ Why string }

func (r *Refusal) Error() string { return r.Why }

// Why a download is not started.
var (
	ErrReadOnly   = errors.New("the library is read-only")
	ErrNoSpace    = errors.New("not enough space")
	ErrOutOfReach = errors.New("the library's folder is out of reach")
)

// The states of a download.
const (
	Waiting  = "waiting"
	Running  = "running"
	Finished = "finished"
)

// What became of one song.
const (
	done   = "done"
	there  = "there" // the library has it
	failed = "failed"
)

// Request is a download asked for: songs of one linked server, into one
// library, fetched with the login there of the account that asked.
type Request struct {
	Library    store.Library
	Username   string
	Server     string
	ServerName string
	Songs      []store.TakeInSong
}

// Asked says what Queue made of a request.
type Asked struct {
	// Download is the download's id, "" when nothing is to be fetched.
	Download string `json:"download"`
	Songs    int    `json:"songs"`
	// There are in the library already; Coming on their way in an earlier
	// download. Neither is fetched.
	There  int `json:"there"`
	Coming int `json:"coming"`
	// Fetched are the others, Bytes what they announce.
	Fetched int   `json:"fetched"`
	Bytes   int64 `json:"bytes"`
}

// Failure is a song not downloaded, and why.
type Failure struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Why    string `json:"why"`
}

// Download is one request being worked through.
type Download struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	ServerName string `json:"serverName"`
	// Songs is how many are fetched; Done of them were put in place, There
	// turned out to be in the library by their files' own tags.
	Songs  int       `json:"songs"`
	Done   int       `json:"done"`
	There  int       `json:"there"`
	Failed []Failure `json:"failed"`

	library  store.Library
	username string
	server   string
	songs    []store.TakeInSong
	// next is the first song not through yet.
	next int
	// since it was asked for.
	since time.Time
}

// placedFile is a file put in place, matched until a scan has read it.
type placedFile struct {
	server, ref string
	song        store.MoveInSong
	path        string
}

// Job fetches the downloads asked for, one after the other.
type Job struct {
	store *store.Store
	fetch Fetcher
	log   *slog.Logger
	// free is the space left where root lies.
	free func(root string) (uint64, error)
	// stall is how long a download may bring nothing; retry how long a
	// song that failed waits for its next try.
	stall, retry time.Duration
	// written has the files put in place scanned.
	written func()
	wake    chan struct{}

	// asking lets one request at a time see what is coming and add to it.
	asking sync.Mutex

	mu        sync.Mutex
	downloads []*Download
	failed    task.Failures
	// The files put in place since the start, by library.
	placed map[int64][]placedFile
}

// New builds the job; written has the files put in place scanned.
func New(s *store.Store, f Fetcher, written func(), log *slog.Logger) *Job {
	return &Job{store: s, fetch: f, log: log, free: FreeSpace, stall: stallWait, retry: retryWait,
		written: written, wake: make(chan struct{}, 1), placed: map[int64][]placedFile{}}
}

// WithFree has the space left told by free instead of the disk, for tests
// that must not depend on how full it is.
func (j *Job) WithFree(free func(root string) (uint64, error)) *Job {
	j.free = free
	return j
}

// Available is whether songs can be fetched at all: there is a connect to
// fetch them.
func (j *Job) Available() bool { return j != nil && j.fetch != nil }

// Fits says whether bytes more fit on a disk with free left, with room to
// spare.
func Fits(free uint64, bytes int64) bool { return free >= uint64(max(bytes, 0))+spareBytes }

// Clean empties the folders files are written in: what a library stopped
// halfway left. Before Run.
func (j *Job) Clean(ctx context.Context) error {
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return err
	}
	var errs []error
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

// Queue adds a download of the songs the library does not have yet and
// that are not coming already.
func (j *Job) Queue(ctx context.Context, req Request) (Asked, error) {
	asked := Asked{Songs: len(req.Songs)}
	root := req.Library.Path
	if !j.reachable(ctx, req.Library) {
		return asked, ErrOutOfReach
	}
	if ro, err := tagwrite.ReadOnly(root); err != nil || ro {
		return asked, ErrReadOnly
	}
	index, err := j.indexOf(ctx, req.Library)
	if err != nil {
		return asked, err
	}
	j.asking.Lock()
	defer j.asking.Unlock()
	coming, waitingBytes := j.coming(req.Library.ID, req.Server)
	var songs []store.TakeInSong
	for _, song := range req.Songs {
		switch {
		case coming[song.Ref]:
			asked.Coming++
		case index.Match(req.Server, song.MoveInSong) != "":
			asked.There++
		default:
			coming[song.Ref] = true
			songs = append(songs, song)
			asked.Bytes += song.Size
		}
	}
	asked.Fetched = len(songs)
	if len(songs) == 0 {
		return asked, nil
	}
	// Not known: not held against it. Each song is checked again before
	// it is fetched.
	if free, err := j.free(root); err == nil && !Fits(free, asked.Bytes+waitingBytes) {
		return asked, ErrNoSpace
	}
	d := &Download{ID: store.NewID(), State: Waiting, ServerName: req.ServerName, Songs: len(songs),
		Failed: []Failure{}, library: req.Library, username: req.Username, server: req.Server, songs: songs, since: time.Now()}
	j.mu.Lock()
	j.downloads = append(j.downloads, d)
	j.forget()
	j.mu.Unlock()
	asked.Download = d.ID
	select {
	case j.wake <- struct{}{}:
	default:
	}
	return asked, nil
}

// reachable says whether a library's folder is the music: there, and not
// empty unless the library is new, without a song known, missing or
// deleted ones included. A share not mounted leaves its mount point empty;
// what is written there lands on another disk, hidden once the share is
// mounted, and the scan takes the library for one that lost every other
// song.
func (j *Job) reachable(ctx context.Context, lib store.Library) bool {
	return Reachable(ctx, j.store, lib)
}

// Reachable is reachable for whoever else puts new files into a library.
func Reachable(ctx context.Context, s *store.Store, lib store.Library) bool {
	if ondisk.Reachable(lib.Path) {
		return true
	}
	if fi, err := os.Stat(lib.Path); err != nil || !fi.IsDir() {
		return false
	}
	has, err := s.HasSongs(ctx, lib.ID)
	return err == nil && !has
}

// coming are the songs of a server still to come into a library, by their
// id there, and the bytes they announce.
func (j *Job) coming(libraryID int64, server string) (map[string]bool, int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	refs := map[string]bool{}
	var bytes int64
	for _, d := range j.downloads {
		if d.State == Finished || d.library.ID != libraryID {
			continue
		}
		for _, song := range d.songs[d.next:] {
			bytes += song.Size
			if d.server == server {
				refs[song.Ref] = true
			}
		}
	}
	return refs, bytes
}

// forget drops the oldest finished downloads beyond kept; with j.mu held.
func (j *Job) forget() {
	finished := 0
	for _, d := range j.downloads {
		if d.State == Finished {
			finished++
		}
	}
	j.downloads = slices.DeleteFunc(j.downloads, func(d *Download) bool {
		if d.State == Finished && finished > kept {
			finished--
			return true
		}
		return false
	})
}

// Download is how far a download got; false for one not known (any more,
// or before a restart).
func (j *Job) Download(id string) (Download, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, d := range j.downloads {
		if d.ID == id {
			out := *d
			out.Failed = slices.Clone(d.Failed)
			return out, true
		}
	}
	return Download{}, false
}

// indexOf is what a library has, the files put in place that no scan has
// read yet included.
func (j *Job) indexOf(ctx context.Context, lib store.Library) (*store.TakeInIndex, error) {
	x, err := j.store.TakeInIndex(ctx, lib.ID)
	if err != nil {
		return nil, err
	}
	j.mu.Lock()
	placed := slices.Clone(j.placed[lib.ID])
	j.mu.Unlock()
	for _, p := range placed {
		// Stored composed; the disk may hold the name otherwise.
		if exists(ondisk.Path(lib.Path, p.path)) {
			x.Add(p.server, p.ref, p.song, p.path)
		}
	}
	return x, nil
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// Run works through the downloads until ctx ends.
func (j *Job) Run(ctx context.Context) {
	for {
		if d := j.nextDownload(); d != nil {
			j.run(ctx, d)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-j.wake:
		}
	}
}

// Tasks are the downloads not through yet, and those that lack songs.
func (j *Job) Tasks() ([]task.Task, []task.Failure) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []task.Task
	for _, d := range j.downloads {
		if d.State == Finished {
			continue
		}
		t := task.Task{ID: task.Download + ":" + d.ID, Kind: task.Download, Name: d.ServerName, Done: d.next, Total: d.Songs,
			Unit: task.Songs, State: task.Running, Can: []string{}, Since: d.since}
		if d.State == Waiting { // for the one before it
			t.Wait(task.ForDownload)
		}
		out = append(out, t)
	}
	return out, j.failed.All()
}

func (j *Job) nextDownload() *Download {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, d := range j.downloads {
		if d.State == Waiting {
			d.State = Running
			return d
		}
	}
	return nil
}

// run fetches a download's songs one after the other, then has them
// scanned. Finished only after the scan was asked for, so the app finds it
// running.
func (j *Job) run(ctx context.Context, d *Download) {
	wrote := false
	defer func() {
		if wrote {
			j.written()
		}
		j.mu.Lock()
		d.State, d.songs = Finished, nil
		if len(d.Failed) > 0 && ctx.Err() == nil {
			j.failed.Add(task.Failure{Kind: task.Download, Name: d.ServerName, Failed: len(d.Failed), Total: d.Songs, Unit: task.Songs})
		}
		j.forget()
		j.mu.Unlock()
	}()
	index, err := j.indexOf(ctx, d.library)
	// Once a song found the folder out of reach after waiting, the rest
	// are not waited for each: tried once, they go on if it is back.
	tries := Tries
	for i, song := range d.songs {
		if ctx.Err() != nil {
			return
		}
		state, why := failed, WhyWrite
		if err == nil {
			state, why = j.song(ctx, d, index, song, tries)
			tries = Tries
			if why == WhyUnreachable {
				tries = 1
			}
		} else if i == 0 {
			j.log.Error("what the library has not read", "library", d.library.Name, "err", err)
		}
		j.mu.Lock()
		switch state {
		case done:
			d.Done++
			wrote = true
		case there:
			d.There++
		default:
			d.Failed = append(d.Failed, Failure{Title: song.Title, Artist: song.Artist, Why: why})
		}
		d.next = i + 1
		j.mu.Unlock()
	}
}

// song fetches one song, once more after a failure that may pass.
func (j *Job) song(ctx context.Context, d *Download, index *store.TakeInIndex, song store.TakeInSong, tries int) (string, string) {
	for try := 1; ; try++ {
		state, why := j.one(ctx, d, index, song)
		// Asking again changes nothing about a refusal. A folder out of
		// reach may be a share back a moment later.
		final := why == WhyRefused || why == WhyNotFound || why == WhyReadOnly ||
			why == WhyNoSpace || why == WhyUnknownFormat
		if state != failed || final || try >= tries || ctx.Err() != nil || !sleep(ctx, j.retry) {
			if state == failed {
				j.log.Info("song not downloaded", "title", song.Title, "server", d.ServerName, "why", why)
			}
			return state, why
		}
	}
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

// one fetches a song once: done, there (the library has it) or failed
// with why.
func (j *Job) one(ctx context.Context, d *Download, index *store.TakeInIndex, song store.TakeInSong) (string, string) {
	root := d.library.Path
	if !j.reachable(ctx, d.library) {
		return failed, WhyUnreachable
	}
	if ro, err := tagwrite.ReadOnly(root); err != nil || ro {
		return failed, WhyReadOnly
	}
	suffix := cleanSuffix(song.Suffix)
	if suffix == "" {
		return failed, WhyUnknownFormat
	}
	// What the disk has room for, the file may take.
	room := int64(MaxFile)
	if free, err := j.free(root); err == nil {
		if !Fits(free, song.Size) {
			return failed, WhyNoSpace
		}
		room = min(room, int64(min(free-spareBytes, math.MaxInt64)))
	}
	// Asked when it was queued; an earlier song may have brought it.
	if index.Match(d.server, song.MoveInSong) != "" {
		return there, ""
	}
	tmp := filepath.Join(root, Folder, store.NewID()+"."+suffix)
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		return failed, WhyWrite
	}
	defer os.Remove(tmp)
	why, err := j.download(ctx, d, song, tmp, room)
	if err == nil && why == "" {
		var final string
		final, why, err = j.place(d, index, song, root, tmp, suffix)
		if err == nil && why == "" {
			if final == "" {
				return there, ""
			}
			j.cover(ctx, d, song, root, filepath.Dir(ondisk.Path(root, final)))
			return done, ""
		}
	}
	if err != nil {
		j.log.Warn("downloading a song failed", "ref", song.Ref, "server", d.ServerName, "err", err)
	}
	if why == "" {
		why = WhyServer
	}
	return failed, why
}

var errStalled = errors.New("no byte came for a while")

// download writes the song's file to tmp, whole or not at all, at most room
// bytes. why names what was wrong with the file; err is the way to it
// failing.
func (j *Job) download(ctx context.Context, d *Download, song store.TakeInSong, tmp string, room int64) (why string, err error) {
	// Given up when it stalls, as a try; not when it takes long.
	ctx, give := context.WithCancelCause(ctx)
	defer give(nil)
	stall := time.AfterFunc(j.stall, func() { give(errStalled) })
	defer stall.Stop()
	f, err := j.fetch.Song(ctx, d.username, d.server, song.Ref)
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
	// Read whole: writing it out on a slow share is no stall.
	stalled := err != nil && errors.Is(context.Cause(ctx), errStalled)
	stall.Stop()
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	switch {
	case stalled:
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
// tags say. final is where it went, "" when the library turned out to
// have it already, by the file's own tags.
func (j *Job) place(d *Download, index *store.TakeInIndex, song store.TakeInSong, root, tmp, suffix string) (final, why string, err error) {
	rel, err := filepath.Rel(root, tmp)
	if err != nil {
		return "", WhyWrite, err
	}
	read, err := scanner.ReadFile(root, filepath.ToSlash(rel))
	if err != nil {
		return "", WhyUnreadable, err
	}
	if want, got := song.Duration, read.Props.Duration; want > 0 && math.Abs(want-got) > lengthSlack {
		return "", WhyLength, fmt.Errorf("%.0f s, %.0f s announced", got, want)
	}
	t := read.Track
	own := store.MoveInSong{Title: t.Title, Artist: t.DisplayArtist, Album: t.Album, Disc: t.Disc,
		Track: t.Track, Duration: read.Props.Duration, Recording: t.MBRecordingID, ISRC: t.ISRC}
	if index.Match("", own) != "" {
		return "", "", nil
	}
	target, err := Target(d.library.Pattern, t, song, suffix)
	if err != nil {
		return "", WhyWrite, err
	}
	dst, err := fsmove.FreeName(ondisk.Path(root, target), nil)
	if err != nil {
		return "", WhyWrite, err
	}
	if final, err = filepath.Rel(root, dst); err != nil {
		return "", WhyWrite, err
	}
	final = tags.NFC(filepath.ToSlash(final))
	if err := fsmove.NoReplace(tmp, dst); err != nil {
		return "", WhyWrite, err
	}
	index.Add(d.server, song.Ref, own, final)
	j.mu.Lock()
	j.placed[d.library.ID] = append(j.placed[d.library.ID], placedFile{server: d.server, ref: song.Ref, song: own, path: final})
	j.mu.Unlock()
	j.log.Info("song downloaded", "path", final, "server", d.ServerName)
	return final, "", nil
}

// cover brings the album's picture along when its folder has none.
func (j *Job) cover(ctx context.Context, d *Download, song store.TakeInSong, root, dir string) {
	if song.CoverArt == "" || HasImage(dir) {
		return
	}
	// A picture is small: as long as a song may stall, all of it.
	ctx, cancel := context.WithTimeout(ctx, j.stall)
	defer cancel()
	f, err := j.fetch.Cover(ctx, d.username, d.server, song.CoverArt)
	if err != nil {
		j.log.Debug("no cover taken in", "dir", dir, "err", err)
		return
	}
	defer f.Body.Close()
	tmp := filepath.Join(root, Folder, store.NewID()+".cover")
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
	var ext string
	if err == nil {
		// Named by what it is, not by what the server called it: a
		// server's "image/jpeg" may be a page.
		ext, err = pictureSuffix(tmp)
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

// pictureSuffixes are the pictures a cover is taken in as, by image's
// format name.
var pictureSuffixes = map[string]string{"jpeg": ".jpg", "png": ".png", "webp": ".webp", "gif": ".gif"}

// pictureSuffix is the suffix of the picture in the file, or an error for
// a file that is none.
func pictureSuffix(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	_, format, err := image.DecodeConfig(f)
	if err != nil {
		return "", fmt.Errorf("not a picture: %w", err)
	}
	suffix, ok := pictureSuffixes[format]
	if !ok {
		return "", fmt.Errorf("not a picture: %s", format)
	}
	return suffix, nil
}

var imageSuffixes = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true}

// HasImage says whether a folder has a picture of its own.
func HasImage(dir string) bool {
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

// Target is where a song goes in its library, by the library's pattern:
// named from the file's own tags, the server's names only where a tag is
// missing, and placeholders where both are.
func Target(pattern string, t tags.Track, s store.TakeInSong, suffix string) (string, error) {
	p, err := naming.Parse(pattern)
	if err != nil {
		return "", err
	}
	albumArtist := first(t.DisplayAlbumArtist, s.AlbumArtist)
	if albumArtist == "" && t.Compilation {
		albumArtist = tags.VariousArtists
	}
	mainArtist := albumArtist
	if t.DisplayAlbumArtist != "" {
		mainArtist = t.MainAlbumArtist()
	}
	v := naming.Values{
		naming.MainArtist:   mainArtist,
		naming.AlbumArtist:  albumArtist,
		naming.Artist:       first(t.DisplayArtist, s.Artist),
		naming.Album:        first(t.Album, s.Album),
		naming.Version:      t.AlbumVersion,
		naming.Year:         naming.Number(firstInt(t.Year, s.Year)),
		naming.OriginalYear: naming.Number(t.OriginalYear),
		naming.Disc:         naming.Number(firstInt(t.Disc, s.Disc)),
		naming.Track:        naming.TrackNumber(firstInt(t.Track, s.Track)),
		naming.Title:        first(t.Title, s.Title),
		naming.Genre:        first(t.Genres...),
		naming.Type:         first(t.ReleaseTypes...),
		naming.Format:       strings.ToUpper(suffix),
	}
	return p.PathAnyway(v) + "." + suffix, nil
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

// FreeSpace are the bytes left where root lies.
func FreeSpace(root string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(root, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
