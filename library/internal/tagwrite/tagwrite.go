// Package tagwrite writes measured values into music files' tags, and
// nothing else: only the tag area changes, never the audio, and as little
// of it as the value needs (docs/plans/own-library.md, "Writing files
// safely").
//
// Each format plans the stretches of the file that change: an MP3's ID3v2
// tag, a FLAC file's metadata blocks, an APE tag at the end and the
// sizes that point to it. When every stretch keeps its length, only the
// bytes that differ are written into the file in place, after a journal
// has kept the old ones. Otherwise the new stretches and the untouched
// rest of the file go into a copy, which replaces the original by rename.
package tagwrite

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"golang.org/x/sys/unix"
)

// The keys written, as Vorbis comments name them.
const (
	TrackGain = "REPLAYGAIN_TRACK_GAIN"
	TrackPeak = "REPLAYGAIN_TRACK_PEAK"
	AlbumGain = "REPLAYGAIN_ALBUM_GAIN"
	AlbumPeak = "REPLAYGAIN_ALBUM_PEAK"
	BPM       = "BPM"
)

// Field is one value to write.
type Field struct {
	Key   string
	Value string
}

var (
	// ErrUnsupported: a format, or a tag inside one, this package does
	// not write. The file is left alone.
	ErrUnsupported = errors.New("not writable")
	// ErrChanged: the file is not as the caller last saw it; someone else
	// wrote it. It is read again instead.
	ErrChanged = errors.New("the file changed since it was read")
	// ErrHardlinked: the file has other names, which a write would change
	// too (in place) or leave behind (by rename).
	ErrHardlinked = errors.New("the file is hardlinked")
	// ErrReadOnly: the file system is mounted read-only.
	ErrReadOnly = errors.New("the music is mounted read-only")
	// ErrShortCopy: the copy did not come out as long as planned. The
	// original was not touched.
	ErrShortCopy = errors.New("the copy is not as long as planned")
)

// newPadding is the room left free when a head has to grow: FLAC's own
// default, and plenty for every later value.
const newPadding = 8192

// Expect is the file as the caller read it.
type Expect struct {
	ModTime time.Time
	Size    int64
}

// Options for a write.
type Options struct {
	// Overwrite replaces a value the file already has; otherwise it is
	// kept.
	Overwrite bool
	// Hardlinks allows writing a file with other names.
	Hardlinks bool
}

// Result is what happened to the file.
type Result struct {
	// Kept are the fields left as the file had them.
	Kept []string
	// Written is false when every field was kept.
	Written bool
	// InPlace is true when only the changed bytes were written.
	InPlace bool
	// The file's state after the write, for the caller's records, so its
	// own write does not count as someone else's change.
	ModTime time.Time
	Size    int64
}

// JournalEntry is one write in progress: bytes about to be written in
// place, or a copy about to replace its original.
type JournalEntry struct {
	ID   int64
	Path string
	Runs []Run
	// Temp is the copy's path, for a write by rename.
	Temp string
}

// Run is one stretch of a file written in place.
type Run struct {
	Offset int64
	Old    []byte
	New    []byte
}

// Journal keeps entries where a crash cannot lose them.
type Journal interface {
	Begin(ctx context.Context, e JournalEntry) (int64, error)
	Done(ctx context.Context, id int64) error
	Pending(ctx context.Context) ([]JournalEntry, error)
}

type plan struct {
	edits []edit // in file order, apart; none when nothing changes
	kept  []string
}

// edit replaces oldLen bytes at off with data.
type edit struct {
	off    int64
	oldLen int
	data   []byte
}

// headPlan is a plan that replaces the first oldLen bytes, or nothing
// when head is nil.
func headPlan(oldLen int, head []byte, kept []string) plan {
	p := plan{kept: kept}
	if head != nil {
		p.edits = []edit{{off: 0, oldLen: oldLen, data: head}}
	}
	return p
}

func (p plan) check(size int64) error {
	var end int64
	for _, e := range p.edits {
		if e.off < end || e.oldLen < 0 || e.off+int64(e.oldLen) > size {
			return fmt.Errorf("a planned write outside the file or overlapping another (%d+%d)", e.off, e.oldLen)
		}
		end = e.off + int64(e.oldLen)
	}
	return nil
}

// length is how long a file of size bytes is with the plan applied.
func (p plan) length(size int64) int64 {
	for _, e := range p.edits {
		size += int64(len(e.data) - e.oldLen)
	}
	return size
}

func (p plan) sameLength() bool {
	for _, e := range p.edits {
		if len(e.data) != e.oldLen {
			return false
		}
	}
	return true
}

type planner func(r *io.SectionReader, fields []Field, overwrite bool) (plan, error)

var planners = map[string]planner{
	".mp3":  id3Head,
	".flac": flacHead,
	".ogg":  oggHead,
	".oga":  oggHead,
	".opus": oggHead,
	".m4a":  mp4Head,
	".m4b":  mp4Head,
	".mp4":  mp4Head,
	".alac": mp4Head,
	".wv":   apeTail,
	".ape":  apeTail,
	".mpc":  apeTail,
	".wav":  riffHead,
	".aif":  riffHead,
	".aiff": riffHead,
	".dsf":  dsfTail,
	".wma":  asfHead,
}

// Suffixes are the formats written, as the scanner stores a song's
// suffix: lowercase, without the dot.
func Suffixes() []string {
	out := make([]string, 0, len(planners))
	for ext := range planners {
		out = append(out, strings.TrimPrefix(ext, "."))
	}
	sort.Strings(out)
	return out
}

// Supported says whether a file's format is written at all.
func Supported(path string) bool {
	_, ok := planners[strings.ToLower(filepath.Ext(path))]
	return ok
}

// Write puts the fields into the file's tags.
func Write(ctx context.Context, j Journal, path string, expect Expect, fields []Field, opts Options) (Result, error) {
	plan, ok := planners[strings.ToLower(filepath.Ext(path))]
	if !ok {
		return Result{}, fmt.Errorf("%w: %s files", ErrUnsupported, filepath.Ext(path))
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return Result{}, err
	}
	if !fi.Mode().IsRegular() {
		return Result{}, fmt.Errorf("%w: not a regular file", ErrUnsupported)
	}
	if err := checkSame(fi, expect); err != nil {
		return Result{}, err
	}
	if links(fi) > 1 && !opts.Hardlinks {
		return Result{}, ErrHardlinked
	}

	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		if errors.Is(err, syscall.EROFS) {
			return Result{}, ErrReadOnly
		}
		return Result{}, err
	}
	defer f.Close()

	p, err := plan(io.NewSectionReader(f, 0, fi.Size()), fields, opts.Overwrite)
	if err != nil {
		return Result{}, err
	}
	if err := p.check(fi.Size()); err != nil {
		return Result{}, err
	}
	res := Result{Kept: p.kept}
	if len(p.edits) == 0 {
		res.ModTime, res.Size = fi.ModTime(), fi.Size()
		return res, nil
	}
	var runs []Run
	if p.sameLength() {
		for _, e := range p.edits {
			old := make([]byte, e.oldLen)
			if _, err := f.ReadAt(old, e.off); err != nil {
				return Result{}, err
			}
			for _, r := range diffRuns(old, e.data) {
				r.Offset += e.off
				runs = append(runs, r)
			}
		}
	}
	if p.sameLength() && changed(runs) <= maxInPlace {
		err = writeInPlace(ctx, j, f, path, expect, runs)
		res.InPlace = true
	} else {
		err = writeByRename(ctx, j, f, path, fi, expect, p)
	}
	if err != nil {
		return Result{}, err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return Result{}, err
	}
	res.Written, res.ModTime, res.Size = true, after.ModTime(), after.Size()
	return res, nil
}

func checkSame(fi os.FileInfo, expect Expect) error {
	if !fi.ModTime().Equal(expect.ModTime) || fi.Size() != expect.Size {
		return ErrChanged
	}
	return nil
}

// maxInPlace is the most a write in place changes. A value of a new
// length in an ID3 tag moves every frame after it, a cover of megabytes
// too; past this, a copy is cheaper than a journal holding all of it.
const maxInPlace = 1 << 20

func writeInPlace(ctx context.Context, j Journal, f *os.File, path string, expect Expect, runs []Run) error {
	e := JournalEntry{Path: path, Runs: runs}
	if len(e.Runs) == 0 {
		return nil
	}
	// Checked again right before: the window someone else could write in
	// is the planning, which reads the head only.
	if fi, err := f.Stat(); err != nil {
		return err
	} else if err := checkSame(fi, expect); err != nil {
		return err
	}
	id, err := j.Begin(ctx, e)
	if err != nil {
		return err
	}
	for i, r := range e.Runs {
		if _, err := writeAt(f, r.New, r.Offset); err != nil {
			return putBack(ctx, j, f, id, e.Runs[:i+1], err)
		}
	}
	if err := f.Sync(); err != nil {
		return putBack(ctx, j, f, id, e.Runs, err)
	}
	return j.Done(ctx, id)
}

// writeAt is the write in place; a test puts one in that fails halfway.
var writeAt = (*os.File).WriteAt

// putBack undoes a write in place that failed: the old bytes go back at
// once, as a head half new and half old may not be one (a FLAC whose
// comment had moved lost every tag). Only if that fails too does the
// journal entry stay, for the next start.
func putBack(ctx context.Context, j Journal, f *os.File, id int64, runs []Run, err error) error {
	for _, r := range runs {
		if _, backErr := writeAt(f, r.Old, r.Offset); backErr != nil {
			return errors.Join(err, fmt.Errorf("left for the next start to put back: %w", backErr))
		}
	}
	if backErr := f.Sync(); backErr != nil {
		return errors.Join(err, fmt.Errorf("left for the next start to put back: %w", backErr))
	}
	return errors.Join(err, j.Done(ctx, id))
}

// rename moves a file to a free name and refuses a taken one. A test puts
// a stand-in for a file system that behaves differently here.
var rename = fsmove.Rename

// closeCopy closes the finished copy. A test puts a stand-in for a file
// system that loses part of it.
var closeCopy = (*os.File).Close

func checkLength(path string, want int64) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Size() != want {
		return fmt.Errorf("%w: %d bytes, %d planned", ErrShortCopy, fi.Size(), want)
	}
	return nil
}

// backupOf is where the original waits while its copy takes its name:
// beside the copy, so the journal's entry names both.
func backupOf(temp string) string {
	return strings.TrimSuffix(temp, ".tmp") + ".old"
}

// writeByRename writes the new file as a copy and swaps it in. Never by
// renaming onto the original: over SMB a name in use cannot be replaced,
// and the Linux client then deletes the target before trying again, so a
// failed second try lost both files. The original steps aside to a backup
// name first, the copy takes the free name, and the backup goes last; the
// journal puts the original back if anything stops in between.
func writeByRename(ctx context.Context, j Journal, f *os.File, path string, fi os.FileInfo, expect Expect, p plan) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".beacon-write-*.tmp")
	if err != nil {
		if errors.Is(err, syscall.EROFS) {
			return ErrReadOnly
		}
		return err
	}
	backup := backupOf(tmp.Name())
	id, err := j.Begin(ctx, JournalEntry{Path: path, Temp: tmp.Name()})
	if err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	// Until the original has stepped aside, a failure only leaves the copy
	// to clear away.
	asideYet := false
	defer func() {
		if err == nil || asideYet {
			return
		}
		tmp.Close()
		os.Remove(tmp.Name())
		if doneErr := j.Done(ctx, id); doneErr != nil {
			err = errors.Join(err, doneErr)
		}
	}()

	var pos int64
	for _, e := range p.edits {
		if _, err = io.Copy(tmp, io.NewSectionReader(f, pos, e.off-pos)); err != nil {
			return err
		}
		if _, err = tmp.Write(e.data); err != nil {
			return err
		}
		pos = e.off + int64(e.oldLen)
	}
	if _, err = io.Copy(tmp, io.NewSectionReader(f, pos, fi.Size()-pos)); err != nil {
		return err
	}
	if err = keepAttributes(tmp, path, fi); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = closeCopy(tmp); err != nil {
		return err
	}
	// Asked of the file system rather than counted here: on a share the
	// server's answer is what the next reader gets, and the original is
	// still whole to fall back on.
	if err = checkLength(tmp.Name(), p.length(fi.Size())); err != nil {
		return err
	}
	// Ours closed too: a file open here is one a server may refuse to move.
	f.Close()
	now, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if err = checkSame(now, expect); err != nil {
		return err
	}
	if err = rename(path, backup); err != nil {
		_, pathErr := os.Lstat(path)
		_, backupErr := os.Lstat(backup)
		switch {
		case backupErr == nil && errors.Is(pathErr, os.ErrNotExist):
			// Reported as failed, yet moved (a timeout over SMB): the
			// original waits as the backup, and the swap goes on.
			err = nil
		case errors.Is(backupErr, os.ErrNotExist):
			return err // refused, nothing moved: in use elsewhere, say
		default:
			asideYet = true // cannot tell: the entry stays for the next start
			return err
		}
	}
	asideYet = true
	syncDir(dir)
	if err = rename(tmp.Name(), path); err != nil {
		if backErr := rename(backup, path); backErr != nil {
			// Both stay, and the entry: the next start sorts them out.
			return errors.Join(err, fmt.Errorf("left for the next start to put back (%s): %w", backup, backErr))
		}
		os.Remove(tmp.Name())
		return errors.Join(err, j.Done(ctx, id))
	}
	syncDir(dir)
	if rmErr := os.Remove(backup); rmErr != nil {
		// Written; the entry stays so the next start clears the backup.
		return nil
	}
	return j.Done(ctx, id)
}

// keepAttributes gives the copy the original's owner, permissions and
// extended attributes. One it cannot give ends the write: the file would
// otherwise change hands, or lose a label something else relies on.
func keepAttributes(tmp *os.File, path string, fi os.FileInfo) error {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if err := tmp.Chown(int(st.Uid), int(st.Gid)); err != nil {
			mine, statErr := tmp.Stat()
			if statErr != nil {
				return err
			}
			if m, ok := mine.Sys().(*syscall.Stat_t); !ok || m.Uid != st.Uid || m.Gid != st.Gid {
				return fmt.Errorf("keeping the owner: %w", err)
			}
		}
	}
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
		return err
	}
	return copyXattrs(path, tmp.Name())
}

func copyXattrs(from, to string) error {
	size, err := unix.Llistxattr(from, nil)
	if err != nil {
		if errors.Is(err, unix.ENOTSUP) {
			return nil
		}
		return fmt.Errorf("listing extended attributes: %w", err)
	}
	if size == 0 {
		return nil
	}
	buf := make([]byte, size)
	size, err = unix.Llistxattr(from, buf)
	if err != nil {
		return fmt.Errorf("listing extended attributes: %w", err)
	}
	for _, name := range strings.Split(strings.TrimRight(string(buf[:size]), "\x00"), "\x00") {
		if name == "" {
			continue
		}
		n, err := unix.Lgetxattr(from, name, nil)
		if err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		val := make([]byte, n)
		if n, err = unix.Lgetxattr(from, name, val); err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		if err := unix.Lsetxattr(to, name, val[:n], 0); err != nil {
			return fmt.Errorf("keeping %s: %w", name, err)
		}
	}
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

func links(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}

// ReadOnly says whether the file system holding root is mounted
// read-only, so writing can be switched off before the first file fails.
func ReadOnly(root string) (bool, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(root, &st); err != nil {
		return false, err
	}
	if st.Flags&unix.ST_RDONLY != 0 {
		return true, nil
	}
	return unix.Access(root, unix.W_OK) == unix.EROFS, nil
}

// Recover finishes what a crash interrupted, at start-up and before
// measuring: a write in place cut short has its old bytes put back (one
// that got through is kept), and a copy that never replaced its original
// is removed. roots are the libraries' folders: a write in one that is out
// of reach (ondisk.Reachable) stays in the journal, as its file is not
// known to be gone.
func Recover(ctx context.Context, j Journal, roots []string) error {
	entries, err := j.Pending(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if err := recoverOne(e, roots); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.Path, err))
			continue
		}
		if err := j.Done(ctx, e.ID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func recoverOne(e JournalEntry, roots []string) error {
	if e.Temp != "" {
		return recoverCopy(e.Path, e.Temp, roots)
	}
	f, err := os.OpenFile(e.Path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return outOfReach(e.Path, roots)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	// All runs or none: half of a head new and half old may not be a head
	// at all.
	finished := true
	for _, r := range e.Runs {
		cur := make([]byte, len(r.Old))
		if _, err := f.ReadAt(cur, r.Offset); err != nil {
			return nil // shorter now: someone else rewrote it
		}
		for i := range cur {
			if cur[i] != r.Old[i] && cur[i] != r.New[i] {
				return nil // neither ours nor the old: someone else wrote it since
			}
		}
		finished = finished && bytes.Equal(cur, r.New)
	}
	if finished {
		return nil
	}
	for _, r := range e.Runs {
		if _, err := f.WriteAt(r.Old, r.Offset); err != nil {
			return err
		}
	}
	return f.Sync()
}

// recoverCopy finishes or undoes a write by rename that stopped. With
// the name taken, whichever file holds it is whole, the original or the
// copy, and the other goes. With the name free the original waits as the
// backup, or, from a version of Beacon that renamed onto the name, only
// the copy is left: either takes the name back.
func recoverCopy(path, temp string, roots []string) error {
	backup := backupOf(temp)
	if _, err := os.Lstat(path); err == nil {
		for _, leftover := range []string{backup, temp} {
			if err := os.Remove(leftover); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, whole := range []string{backup, temp} {
		err := rename(whole, path)
		if err == nil {
			syncDir(filepath.Dir(path))
			// A copy left behind keeps the entry, so the next start clears it.
			if err := os.Remove(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return outOfReach(path, roots) // or neither is there: the file went some other way
}

// outOfReach is ondisk.ErrOutOfReach for a file missing in a library
// whose folder is out of reach, nil for one simply gone.
func outOfReach(path string, roots []string) error {
	for _, root := range roots {
		if fsmove.Inside(root, path) && !ondisk.Reachable(root) {
			return ondisk.ErrOutOfReach
		}
	}
	return nil
}

// runGap is how many equal bytes end a run; fewer are written along.
const runGap = 64

// diffRuns are the stretches where old and new (of one length) differ.
func diffRuns(old, new []byte) []Run {
	var runs []Run
	from, last := -1, -1
	flush := func() {
		if from >= 0 {
			runs = append(runs, Run{Offset: int64(from),
				Old: bytes.Clone(old[from : last+1]), New: bytes.Clone(new[from : last+1])})
		}
	}
	for i := range old {
		if old[i] == new[i] {
			continue
		}
		if from >= 0 && i-last > runGap {
			flush()
			from = -1
		}
		if from < 0 {
			from = i
		}
		last = i
	}
	flush()
	return runs
}

// changedBytes is how much a write in place of new over old writes.
func changedBytes(old, new []byte) int { return changed(diffRuns(old, new)) }

func changed(runs []Run) int {
	n := 0
	for _, r := range runs {
		n += len(r.New)
	}
	return n
}

// EncodeRuns packs runs into one value, for a journal that keeps an entry
// in a row.
func EncodeRuns(runs []Run) []byte {
	var out []byte
	for _, r := range runs {
		out = binary.LittleEndian.AppendUint64(out, uint64(r.Offset))
		out = binary.LittleEndian.AppendUint32(out, uint32(len(r.Old)))
		out = append(out, r.Old...)
		out = append(out, r.New...)
	}
	return out
}

// DecodeRuns unpacks what EncodeRuns packed.
func DecodeRuns(b []byte) ([]Run, error) {
	var runs []Run
	for len(b) > 0 {
		if len(b) < 12 {
			return nil, errors.New("a broken journal entry")
		}
		off := int64(binary.LittleEndian.Uint64(b))
		n := int(binary.LittleEndian.Uint32(b[8:]))
		b = b[12:]
		if n < 0 || len(b) < 2*n {
			return nil, errors.New("a broken journal entry")
		}
		runs = append(runs, Run{Offset: off, Old: bytes.Clone(b[:n]), New: bytes.Clone(b[n : 2*n])})
		b = b[2*n:]
	}
	return runs, nil
}
