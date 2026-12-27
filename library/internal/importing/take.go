package importing

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/naming"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/takein"
	"github.com/mihaitom/beacon/library/internal/task"
)

// Take is an album to be taken in.
type Take struct {
	ID       string
	Revision string // the album's, as it was looked at
	Library  store.Library
	// Matched has the match found in the background written, with its cover
	// for songs without one. Changes and Cover are then not looked at.
	Matched bool
	// Songs are the ids to take, there or not; nil for all that can be read
	// and are not there.
	Songs []string
	// Replace names the library's song that one of Songs takes the place of:
	// the one shown, by its id.
	Replace map[string]string
	// Better, with Songs nil: songs the library has in worse quality are
	// taken too, and replace those.
	Better  bool
	Changes []tagging.Change
	// Cover is the id tagging.KeepCover gave, "" for none.
	Cover        string
	CoverMissing bool // only for songs without one
}

// plan is a Take checked against the album.
type plan struct {
	album   *Album
	lib     store.Library
	songs   []*song
	chosen  bool // by hand: also those that are there
	fields  map[string]map[string][]string
	matched bool
	cover   []byte
	missing bool
	replace map[string]string
	better  bool
}

// Take has an album taken in after those asked for before, or says why not.
func (j *Job) Take(ctx context.Context, t Take) error {
	if !takein.Reachable(ctx, j.store, t.Library) {
		return takein.ErrOutOfReach
	}
	if ro, err := tagwrite.ReadOnly(t.Library.Path); err != nil || ro {
		return tagwrite.ErrReadOnly
	}
	a, err := j.Album(t.ID)
	if err != nil {
		return err
	}
	switch {
	case a.State == Queued || a.State == Taking:
		return ErrBusy
	case a.State == Arriving, a.State == Reading, t.Matched && (a.Match == nil || t.Revision != a.Revision),
		// One gone through by hand has its own tags, whatever was found
		// in the background since.
		!t.Matched && filesIn(t.Revision) != a.files:
		return tagwrite.ErrChanged
	}
	p, err := j.planned(t, &a)
	if err != nil {
		return err
	}
	if !p.chosen {
		x, err := j.shelf(ctx, t.Library)
		if err != nil {
			return err
		}
		missing := false
		for _, s := range p.songs {
			as := a.described(s)
			if !t.Matched {
				as = as[:1]
			}
			// Not listened to yet counts as missing: it is, before it goes in.
			there, err := x.find(ctx, false, as...)
			if err != nil {
				return err
			}
			missing = missing || there == nil || there.Checking || (p.better && there.better())
		}
		if !missing {
			return ErrNothing
		}
	}
	free, freeErr := j.free(t.Library.Path)
	j.mu.Lock()
	defer j.mu.Unlock()
	now := j.albums[t.ID]
	if now == nil || now.files != a.files {
		return tagwrite.ErrChanged
	}
	if now.State == Queued || now.State == Taking {
		return ErrBusy
	}
	size := p.size()
	for _, waits := range j.queue {
		if waits.lib.ID == p.lib.ID {
			size += waits.size()
		}
	}
	if freeErr == nil && !takein.Fits(free, size) {
		return takein.ErrNoSpace
	}
	if !j.takingLocked() {
		j.through, j.inLine, j.unsaid, j.halted, j.taking = 0, 0, 0, false, time.Now()
	}
	j.inLine++
	next := *now
	next.State, next.Error, next.Detail, next.Done, next.Total = Queued, "", "", 0, len(p.songs)
	j.albums[t.ID] = &next
	p.album = &next
	j.queue = append(j.queue, p)
	wake(j.takeNow)
	return nil
}

// size is what its songs take on the disk.
func (p plan) size() int64 {
	size := int64(0)
	for _, s := range p.songs {
		size += s.size
	}
	return size
}

func (j *Job) planned(t Take, a *Album) (plan, error) {
	p := plan{lib: t.Library, chosen: t.Songs != nil, matched: t.Matched, missing: t.CoverMissing || t.Matched,
		fields: map[string]map[string][]string{}, replace: t.Replace, better: t.Better && t.Songs == nil}
	byID := map[string]*song{}
	for _, s := range a.songs {
		byID[s.ID] = s
		if t.Songs == nil && s.Locked != tagging.LockedUnreadable {
			p.songs = append(p.songs, s)
		}
	}
	for _, id := range t.Songs {
		s := byID[id]
		if s == nil {
			return p, tagwrite.ErrChanged
		}
		if s.Locked == tagging.LockedUnreadable {
			return p, &tagging.FileError{Path: s.shown, Err: tagwrite.ErrUnsupported}
		}
		if !slices.Contains(p.songs, s) {
			p.songs = append(p.songs, s)
		}
	}
	if len(p.songs) == 0 {
		return p, ErrNothing
	}
	for id, old := range t.Replace {
		if !slices.Contains(t.Songs, id) || old == "" {
			return p, tagwrite.ErrChanged
		}
	}
	if t.Matched {
		for _, s := range p.songs {
			if fields := a.Match.Fields[s.ID]; len(fields) > 0 && s.Locked == "" {
				p.fields[s.ID] = fitted(s, fields)
			}
		}
		return p, nil
	}
	for _, c := range t.Changes {
		s := byID[c.ID]
		if s == nil || s.Revision != c.Revision {
			return p, tagwrite.ErrChanged
		}
		fields, _ := tagedit.Fit(s.abs, s.raw, c.Fields, c.Loose)
		if _, err := tagedit.Result(s.abs, s.raw, tagedit.Edit{Fields: fields}); err != nil {
			return p, &tagging.FileError{Path: s.shown, Err: err}
		}
		p.fields[s.ID] = fields
	}
	if t.Cover != "" {
		var err error
		if p.cover, err = j.tagging.Cover(t.Cover); err != nil {
			return p, err
		}
	}
	return p, nil
}

func (j *Job) runTakes(ctx context.Context) {
	for ctx.Err() == nil {
		if p, waits := j.nextTake(); waits {
			j.take(ctx, p)
			continue
		}
		select {
		case <-ctx.Done():
		case <-j.takeNow:
		}
	}
}

func (j *Job) nextTake() (plan, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.queue) == 0 {
		return plan{}, false
	}
	p := j.queue[0]
	j.queue = j.queue[1:]
	j.change(p.album.ID, func(a *Album) { a.State = Taking })
	return p, true
}

// change replaces an album by one changed; with j.mu held.
func (j *Job) change(id string, f func(*Album)) {
	if a := j.albums[id]; a != nil {
		next := *a
		f(&next)
		j.albums[id] = &next
	}
}

func (j *Job) take(ctx context.Context, p plan) {
	j.working.Lock()
	t, err := j.takeIn(ctx, p)
	j.working.Unlock()
	if err != nil {
		j.log.Warn("an album was not taken in", "album", p.album.Name, "library", p.lib.Name, "err", err)
		j.mu.Lock()
		j.change(p.album.ID, func(a *Album) { a.State, a.Error, a.Detail = Failed, ErrorKey(err), ErrorDetail(err) })
		j.through++
		j.unsaid, j.lastWhy, j.lastName = j.unsaid+1, ErrorKey(err), p.album.Name
		j.tell(ctx)
		j.mu.Unlock()
	} else {
		j.log.Info("album taken in", "album", t.Name, "library", p.lib.Name, "songs", t.Songs, "already there", t.Left)
		j.mu.Lock()
		delete(j.albums, p.album.ID)
		j.taken = slices.Insert(j.taken, 0, t)
		j.taken = j.taken[:min(len(j.taken), keptTaken)]
		j.changes++
		j.through++
		j.unscanned = true
		j.tell(ctx)
		j.mu.Unlock()
	}
	j.takenOne()
}

// tell notes how it went after the last album in line. mu is held.
func (j *Job) tell(ctx context.Context) {
	if len(j.queue) > 0 || ctx.Err() != nil {
		return
	}
	if j.unsaid == 0 {
		if !j.halted {
			f := task.Finished{Kind: task.Import, Total: j.inLine, Unit: task.Albums}
			if j.inLine == 1 && len(j.taken) > 0 {
				f.Name = j.taken[0].Name
			}
			j.ends.Add(f, j.taking)
		}
		return
	}
	f := task.Failure{Kind: task.Import, Failed: j.unsaid, Total: j.inLine, Unit: task.Albums}
	if j.inLine == 1 {
		f.Name, f.Error = j.lastName, j.lastWhy
	}
	j.failures.Add(f)
	j.unsaid = 0
}

// Finished are the times it got through lately.
func (j *Job) Finished() []task.Finished { return j.ends.Finished() }

// Tasks is the taking in under way, and what of it failed. Unlike Status it
// counts as nobody watching: the folder is not walked for it.
func (j *Job) Tasks() ([]task.Task, []task.Failure) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var at *Album
	for _, a := range j.albums {
		if a.State == Taking {
			at = a
		}
	}
	if at == nil && len(j.queue) == 0 {
		return j.replacements(), j.failures.All()
	}
	t := task.Task{ID: fmt.Sprintf("%s:%d", task.Import, j.taking.UnixNano()), Kind: task.Import, Done: j.through, Total: j.inLine,
		Unit: task.Albums, State: task.Running, Can: []string{}, Since: j.taking, AtFiles: j.old.atFiles}
	if len(j.queue) > 0 { // the one being taken in is finished
		t.Can = []string{task.Stop}
	}
	if at != nil {
		t.Name = at.Name
		if j.inLine == 1 {
			t.Done, t.Total, t.Unit = at.Done, at.Total, task.Songs
		}
	}
	return []task.Task{t}, j.failures.All()
}

// replacements are the old songs still to be replaced, once all albums are
// taken in: until then most wait for the scan that comes after. mu is held.
func (j *Job) replacements() []task.Task {
	if j.old.left == 0 {
		return nil
	}
	t := task.Task{ID: fmt.Sprintf("%s:%s:%d", task.Import, task.Replacing, j.old.since.UnixNano()), Kind: task.Import, Phase: task.Replacing,
		Done: j.old.done, Total: j.old.done + j.old.left, Unit: task.Songs, State: task.Running, Can: []string{}, Since: j.old.since,
		AtFiles: j.old.atFiles}
	if j.old.waits != "" {
		t.Wait(j.old.waits)
	}
	return []task.Task{t}
}

// scanEvery is how often a long queue has its songs scanned on the way: a
// scan reads the whole library, and an album is through in seconds.
const scanEvery = 5 * time.Minute

// takenOne has what was put in place scanned and what stayed offered again:
// at the end of the queue, not after each of a thousand albums.
func (j *Job) takenOne() {
	j.mu.Lock()
	last := len(j.queue) == 0
	scan := j.unscanned && (last || j.now().Sub(j.scanAsked) > scanEvery)
	if scan {
		j.unscanned, j.scanAsked = false, j.now()
	}
	j.mu.Unlock()
	if scan {
		j.written()
	}
	if last {
		wake(j.lookNow)
	}
}

// Stop has the albums still waiting in line stay. The one being taken in is
// finished.
func (j *Job) Stop() {
	j.mu.Lock()
	for _, p := range j.queue {
		j.change(p.album.ID, func(a *Album) { a.State, a.Done, a.Total = Ready, 0, 0 })
	}
	j.inLine -= len(j.queue)
	j.halted = j.halted || len(j.queue) > 0
	j.queue = nil
	j.arrange(j.albums)
	taking := j.takingLocked()
	if !taking { // between two albums
		j.tell(context.Background())
	}
	j.mu.Unlock()
	if !taking {
		j.takenOne()
	}
}

// item is a file to be put in place: a checked copy in Folder.
type item struct {
	tmp    string
	target string // below the library, as wished
	sum    string
	size   int64
	from   *file  // the original to remove, nil for a copy of one that stays
	dst    string // where it went
	// same: the library has this very file where it would go.
	same bool
	// old is the song it takes the place of.
	old *store.AlbumSong
	// with is the song it is named after, wherever that ends up, with after
	// behind the name.
	with  *item
	after string
	// twin has the same bytes for the same place: one is enough.
	twin *item
}

// readied is a song copied and tagged.
type readied struct {
	item
	of    *song
	track tags.Track
}

// takeIn copies and tags every song, then puts all of them in place, then
// removes the originals. Whatever goes wrong before the last step leaves
// both folders as they were.
func (j *Job) takeIn(ctx context.Context, p plan) (Taken, error) {
	// It may have waited long: what holds is what is so now, the path its
	// songs are named by included.
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return Taken{}, err
	}
	i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == p.lib.ID })
	if i < 0 {
		return Taken{}, takein.ErrOutOfReach
	}
	p.lib = libs[i]
	root := p.lib.Path
	if state, _ := j.reach(ctx); state != OK || !takein.Reachable(ctx, j.store, p.lib) {
		return Taken{}, takein.ErrOutOfReach
	}
	if ro, err := tagwrite.ReadOnly(root); err != nil || ro {
		return Taken{}, tagwrite.ErrReadOnly
	}
	// Before the first song is copied: there may be less than when it was asked.
	if free, err := j.free(root); err == nil && !takein.Fits(free, p.size()) {
		return Taken{}, takein.ErrNoSpace
	}
	if err := fsmove.MakeDirs(filepath.Join(root, Folder)); err != nil {
		return Taken{}, err
	}
	var items []item
	defer func() {
		for _, it := range items {
			if it.tmp != "" {
				_ = os.Remove(it.tmp) // moved, or not wanted
			}
		}
		_ = os.Remove(filepath.Join(root, Folder)) // unless something is in it
	}()
	if p.matched {
		p.cover = j.coverFor(ctx, p)
	}
	x, err := j.shelf(ctx, p.lib)
	if err != nil {
		return Taken{}, err
	}
	var songs []readied
	left, replaced := 0, map[string]bool{}
	done := func(i int) {
		j.mu.Lock()
		j.change(p.album.ID, func(a *Album) { a.Done = i + 1 })
		j.mu.Unlock()
	}
	for i, s := range p.songs {
		if !p.chosen {
			// Not copied only to find out that it stays.
			found, err := x.find(ctx, true, s.known)
			if err != nil {
				return Taken{}, &tagging.FileError{Path: s.shown, Err: err}
			}
			if found != nil && !(p.better && found.better()) {
				left++
				done(i)
				continue
			}
		}
		r, err := j.ready(ctx, root, p, s)
		if r.tmp != "" {
			items = append(items, r.item) // cleared away also after an error
		}
		if err != nil {
			return Taken{}, &tagging.FileError{Path: s.shown, Err: err}
		}
		there := false
		if old := p.replace[s.ID]; old != "" && !replaced[old] {
			if r.old, err = j.toReplace(ctx, x, p, r, old); err != nil {
				return Taken{}, err
			}
			replaced[old] = true
		} else if !p.chosen {
			found, err := x.find(ctx, true, s.known, songAs(s, r.track))
			if err != nil {
				return Taken{}, &tagging.FileError{Path: s.shown, Err: err}
			}
			there = found != nil
			if there && p.better && found.better() && !replaced[found.SongID] {
				err := j.mayReplace(ctx, r, found.song)
				switch {
				case err == nil:
					r.old, there = &found.song, false
					replaced[found.SongID] = true
				case !errors.Is(err, ErrDamaged) && !errors.Is(err, tagwrite.ErrChanged):
					return Taken{}, err
				}
			}
		}
		if there {
			left++
		} else {
			songs = append(songs, r)
		}
		done(i)
	}
	if len(songs) == 0 {
		return Taken{}, ErrNothing
	}
	pattern, err := naming.Parse(p.lib.Pattern)
	if err != nil {
		return Taken{}, err
	}
	name(pattern, root, songs)
	for i, s := range songs {
		if s.old != nil {
			// Where the old one is, whatever the pattern says: its lyrics
			// are there, and the rest of its album.
			songs[i].target = stem(s.old.Path) + strings.ToLower(path.Ext(s.of.rel))
		}
	}
	withLyrics(root, p, songs)
	beside, err := j.besides(ctx, root, p, songs)
	for _, it := range beside {
		items = append(items, *it) // cleared away also after an error
	}
	if err != nil {
		return Taken{}, err
	}
	var all []*item
	for i := range songs {
		all = append(all, &songs[i].item)
	}
	all = append(all, beside...)
	if err := j.place(ctx, p.lib, all); err != nil {
		return Taken{}, err
	}
	first := songs[0]
	out := Taken{ID: p.album.ID, Name: first.track.Album, Artist: albumArtistOf(first.track), Library: p.lib.Name,
		LibraryID: p.lib.ID, Songs: len(songs), Left: left, Replaced: len(replaced), At: j.now(), Path: below(root, first.dst)}
	if out.Name == "" {
		out.Name = p.album.Name
	}
	if out.Artist == "" {
		out.Artist = p.album.Artist
	}
	for _, s := range songs {
		in := songAs(s.of, s.track)
		in.ID, in.LibraryID, in.LibraryPath, in.Path, in.Size = "", p.lib.ID, root, below(root, s.dst), s.size
		if fi, err := os.Lstat(s.dst); err == nil {
			in.Mtime = fi.ModTime().Unix()
		}
		x.add(in)
		j.mu.Lock()
		j.placed[p.lib.ID] = append(j.placed[p.lib.ID], placed{in, j.now()})
		j.mu.Unlock()
	}
	return out, nil
}

// toReplace is the library's song with this id, once it is sure that it is
// the one shown for r: found as for the page, not by tags edited since.
func (j *Job) toReplace(ctx context.Context, x *shelf, p plan, r readied, id string) (*store.AlbumSong, error) {
	shown, err := x.find(ctx, true, p.album.described(r.of)...)
	if err == nil && (shown == nil || shown.SongID != id) {
		err = tagwrite.ErrChanged
	}
	if err != nil {
		return nil, &tagging.FileError{Path: r.of.shown, Err: err}
	}
	return &shown.song, j.mayReplace(ctx, r, shown.song)
}

// withLyrics gives a song that replaces another a name of its own for now
// where its lyrics would meet the old one's: they are found by the song's
// name. Both get the old name once the old song is set aside.
func withLyrics(root string, p plan, songs []readied) {
	var files []*file
	for _, s := range songs {
		files = append(files, s.of.file)
	}
	for i, s := range songs {
		if s.old == nil {
			continue
		}
		var kinds []string
		for _, f := range p.album.beside {
			if songNamedLike(f, files) == s.of.file {
				kinds = append(kinds, strings.TrimPrefix(tags.NFC(f.rel), tags.NFC(stem(s.of.rel))))
			}
		}
		meets := func(base string) bool {
			return slices.ContainsFunc(kinds, func(kind string) bool {
				_, err := os.Lstat(ondisk.Path(root, base+kind))
				return !errors.Is(err, os.ErrNotExist)
			})
		}
		base, suffix := stem(s.target), path.Ext(s.target)
		free := base
		for n := 1; n < 100 && meets(free); n++ {
			free = fmt.Sprintf("%s_%d", base, n)
			if n == 1 {
				kinds = append(kinds, suffix) // the song has to fit there too
			}
		}
		songs[i].target = free + suffix
	}
}

// mayReplace: the old file is the one that was looked at, and the new one is
// whole. An old one is given up for nothing less.
func (j *Job) mayReplace(ctx context.Context, r readied, old store.AlbumSong) error {
	fi, err := os.Lstat(ondisk.Path(old.LibraryPath, old.Path))
	if old.ID == "" || err != nil || fi.Size() != old.Size || fi.ModTime().Unix() != old.Mtime {
		return &tagging.FileError{Path: old.Path, Err: tagwrite.ErrChanged}
	}
	damaged, err := damagedFile(ctx, r.tmp, r.of.known.Suffix, r.of.Duration, old.Duration)
	if err == nil && damaged {
		err = ErrDamaged
	}
	if err != nil {
		return &tagging.FileError{Path: r.of.shown, Err: err}
	}
	return nil
}

// below is a path in a library as it is stored.
func below(root, abs string) string {
	rel, _ := filepath.Rel(root, abs)
	return tags.NFC(filepath.ToSlash(rel))
}

// coverFor is the picture for a match's songs without one; none is no
// reason to leave the album where it is.
func (j *Job) coverFor(ctx context.Context, p plan) []byte {
	lacks := func(s *song) bool { return !s.HasCover && s.Locked == "" }
	if j.matcher == nil || !slices.ContainsFunc(p.songs, lacks) {
		return nil
	}
	r := p.album.Match.release()
	data, err := j.matcher.Cover(ctx, r.ID, r.ReleaseGroup, r.Artist, r.Title)
	if err == nil && data != nil {
		if t := http.DetectContentType(data); t != "image/jpeg" && t != "image/png" {
			err = fmt.Errorf("not a picture: %s", t)
		}
	}
	if err != nil {
		j.log.Info("an album is taken in without its cover", "album", p.album.Name, "err", err)
		return nil
	}
	return data
}

// noJournal: a copy in Folder that a stop leaves behind is cleared with it.
type noJournal struct{}

func (noJournal) Begin(context.Context, tagwrite.JournalEntry) (int64, error) { return 0, nil }
func (noJournal) Done(context.Context, int64) error                           { return nil }
func (noJournal) Settled(context.Context, int64) error                        { return nil }
func (noJournal) Pending(context.Context) ([]tagwrite.JournalEntry, error)    { return nil, nil }

// ready copies a song into Folder and writes its tags there.
func (j *Job) ready(ctx context.Context, root string, p plan, s *song) (readied, error) {
	r := readied{of: s}
	r.tmp = filepath.Join(root, Folder, copyName(s.file, strings.ToLower(path.Ext(s.rel))))
	r.from = s.file
	if err := copyWhole(r.tmp, func(part string) error { return copyChecked(ctx, s.file, part) }); err != nil {
		return r, err
	}
	edit := tagedit.Edit{Fields: p.fields[s.ID]}
	if p.cover != nil && s.Locked == "" && (!p.missing || !s.HasCover) {
		edit.Cover = &tagedit.Cover{Data: p.cover}
	}
	if len(edit.Fields) > 0 || edit.Cover != nil {
		err := j.tag(ctx, r.tmp, edit)
		var field *tagedit.FieldError
		if p.matched && errors.As(err, &field) && field.Field == "cover" {
			// Nobody asked for just this picture.
			edit.Cover = nil
			err = j.tag(ctx, r.tmp, edit)
		}
		if err != nil {
			return r, err
		}
	}
	read, err := scanner.ReadFile(root, path.Join(Folder, filepath.Base(r.tmp)))
	if err != nil {
		return r, err
	}
	r.track = read.Track
	r.sum, r.size, err = sumOf(r.tmp)
	return r, err
}

// tagTries: a server may date a file anew a moment after it was written,
// which looks as if somebody else had changed it. Nobody writes in Folder.
const tagTries = 4

func (j *Job) tag(ctx context.Context, tmp string, edit tagedit.Edit) error {
	for try := 1; ; try++ {
		err := tagOnce(ctx, tmp, edit)
		if !errors.Is(err, tagwrite.ErrChanged) || try == tagTries {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(j.pause):
		}
	}
}

func tagOnce(ctx context.Context, tmp string, edit tagedit.Edit) error {
	fi, err := os.Lstat(tmp)
	if err != nil {
		return err
	}
	p, err := tagedit.Prepare(ctx, noJournal{}, tmp, tagwrite.Expect{ModTime: fi.ModTime(), Size: fi.Size()}, edit, tagedit.Options{})
	if err != nil {
		return err
	}
	_, err = p.Commit(ctx)
	return errors.Join(err, p.Discard(ctx))
}

// copyWhole has a file written under another name first, so that one that is
// not whole is never taken for a song.
func copyWhole(to string, write func(part string) error) error {
	part := to + ".part"
	err := write(part)
	if err == nil {
		err = os.Rename(part, to)
	}
	if err != nil {
		_ = os.Remove(part)
	}
	return err
}

// copyChecked copies an original and reads the copy back.
func copyChecked(ctx context.Context, f *file, to string) error {
	in, err := os.Open(f.abs)
	if err != nil {
		return err
	}
	defer in.Close()
	unchanged := func() error {
		fi, err := os.Lstat(f.abs)
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() || !f.same(fi) {
			return tagwrite.ErrChanged
		}
		return nil
	}
	if err := unchanged(); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, sum), &stoppable{ctx, in})
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	if n != f.size {
		return tagwrite.ErrChanged
	}
	if err := unchanged(); err != nil {
		return err
	}
	have, _, err := sumOf(to)
	if err == nil && have != hex.EncodeToString(sum.Sum(nil)) {
		err = tagedit.ErrCheck
	}
	return err
}

type stoppable struct {
	ctx context.Context
	r   io.Reader
}

func (s *stoppable) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(p)
}

func sumOf(abs string) (string, int64, error) {
	f, err := os.Open(abs)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, f)
	return hex.EncodeToString(sum.Sum(nil)), n, err
}

var leadingNumber = regexp.MustCompile(`^\d{1,3}[\s._-]+`)

// name gives every song its target, by the library's pattern. Album artist,
// year and genre are the album's, so that one album goes into one folder.
func name(pattern naming.Pattern, root string, songs []readied) {
	type album struct {
		artists, years, genres, originals []string
		own                               map[string][]string // the names in each album artist
		songs                             [][]string
		byID                              map[string]string // the first of them, by its id
	}
	albums := map[string]*album{}
	for _, s := range songs {
		key := tags.Fold(s.track.Album)
		if albums[key] == nil {
			albums[key] = &album{own: map[string][]string{}, byID: map[string]string{}}
		}
		a := albums[key]
		credit := albumArtistOf(s.track)
		a.artists = append(a.artists, credit)
		a.own[credit] = tags.Names(s.track.AlbumArtists)
		a.byID[credit] = cmp.Or(a.byID[credit], s.track.AlbumArtistByID())
		a.songs = append(a.songs, tags.Names(s.track.Artists))
		a.years = append(a.years, naming.Number(s.track.Year))
		a.originals = append(a.originals, naming.Number(s.track.OriginalYear))
		a.genres = append(a.genres, first(s.track.Genres))
	}
	for i := range songs {
		s := &songs[i]
		a := albums[tags.Fold(s.track.Album)]
		title := s.track.Title
		if title == "" {
			title = leadingNumber.ReplaceAllString(stem(path.Base(s.of.shown)), "")
		}
		suffix := path.Ext(s.of.rel)
		artist := mostCommon(a.artists)
		to := pattern.PathAnyway(naming.Values{
			naming.MainArtist:   tags.MainArtist(artist, a.byID[artist], a.own[artist], a.songs),
			naming.AlbumArtist:  artist,
			naming.Artist:       s.track.DisplayArtist,
			naming.Album:        s.track.Album,
			naming.Version:      s.track.AlbumVersion,
			naming.Year:         mostCommon(a.years),
			naming.OriginalYear: mostCommon(a.originals),
			naming.Disc:         naming.Number(s.track.Disc),
			naming.Track:        naming.TrackNumber(s.track.Track),
			naming.Title:        title,
			naming.Genre:        mostCommon(a.genres),
			naming.Type:         first(s.track.ReleaseTypes),
			naming.Format:       format(s.of.rel),
		}) + strings.ToLower(suffix)
		s.target = tagging.Spelled(root, to)
	}
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// besides are the files that go along: lyrics with their song, everything
// else in a folder once all of its music goes.
func (j *Job) besides(ctx context.Context, root string, p plan, songs []readied) ([]*item, error) {
	var files []*file
	songOf := map[*file]*item{}
	for i := range songs {
		s := &songs[i]
		files = append(files, s.of.file)
		songOf[s.of.file] = &s.item
	}
	var out []*item
	add := func(f *file, target string, data []byte) error {
		it := &item{target: tagging.Spelled(root, target), from: f}
		if at := ondisk.Path(root, it.target); data == nil && sameFile(f, at) {
			it.same, it.dst = true, at
			var err error
			it.sum, it.size, err = sumOf(at)
			out = append(out, it)
			return err
		}
		it.tmp = filepath.Join(root, Folder, copyName(f, besideSuffix+plainSuffix(f.rel)))
		err := copyWhole(it.tmp, func(part string) error {
			if data != nil {
				return writeWhole(part, data)
			}
			return copyChecked(ctx, f, part)
		})
		if err == nil {
			it.sum, it.size, err = sumOf(it.tmp)
		}
		if err == nil {
			// Two folders of one album often hold the same picture.
			if i := slices.IndexFunc(out, func(o *item) bool {
				return o.twin == nil && !o.same && o.target == it.target && o.size == it.size && o.sum == it.sum
			}); i >= 0 {
				it.twin = out[i]
			}
		}
		out = append(out, it)
		if err != nil {
			return &tagging.FileError{Path: f.shown, Err: err}
		}
		return nil
	}
	pictured := map[string]bool{} // folders that get a cover
	// Each folder by itself, the one with the most songs first: where two
	// files want one name, its keeps it.
	type leaving struct {
		*Album
		songs []readied
		whole bool
	}
	var from []leaving
	for _, a := range p.album.each() {
		l := leaving{Album: a}
		for _, s := range songs {
			if slices.Contains(a.songs, s.of) {
				l.songs = append(l.songs, s)
			}
		}
		if l.whole = a.sole && len(l.songs) == len(a.songs); len(l.songs) > 0 {
			from = append(from, l)
		}
	}
	slices.SortStableFunc(from, func(a, b leaving) int {
		if a.whole != b.whole {
			return map[bool]int{true: -1, false: 1}[a.whole]
		}
		return len(b.songs) - len(a.songs)
	})
	for _, l := range from {
		goes := map[string]map[string]bool{} // the folders each folder's songs go to
		for _, s := range l.songs {
			if goes[s.of.dir()] == nil {
				goes[s.of.dir()] = map[string]bool{}
			}
			goes[s.of.dir()][path.Dir(s.target)] = true
		}
		into := above(l.songs)
		cover, err := scanner.CoverFile(j.root, foldersOf(l.songs))
		if err != nil {
			return out, err
		}
		for _, f := range l.beside {
			if s := songNamedLike(f, files); s != nil {
				song, after := songOf[s], strings.TrimPrefix(tags.NFC(f.rel), tags.NFC(stem(s.rel)))
				if err := add(f, stem(song.target)+after, nil); err != nil {
					return out, err
				}
				if it := out[len(out)-1]; !it.same {
					it.with, it.after = song, after
					if it.twin != nil && it.twin.with != song {
						it.twin = nil // each song keeps its own
					}
				}
				continue
			}
			if !l.whole {
				// The album is not all there yet, its picture is wanted already.
				if l.sole && f.shown == cover && !pictured[into] && !takein.HasImage(ondisk.Path(root, into)) {
					if err := add(f, path.Join(into, path.Base(f.shown)), nil); err != nil {
						return out, err
					}
					out[len(out)-1].from = nil
					pictured[into] = true
				}
				continue
			}
			to := path.Join(into, strings.TrimPrefix(f.shown, tags.NFC(l.dir)+"/"))
			if one := goes[f.dir()]; len(one) == 1 {
				for dir := range one {
					to = path.Join(dir, path.Base(f.shown))
				}
			}
			var data []byte
			if f.shown == cover && p.cover != nil && !p.missing {
				// It would win over the new one in the songs.
				data = p.cover
				to = stem(to) + map[string]string{"image/png": ".png"}[http.DetectContentType(data)]
				if path.Ext(to) != ".png" {
					to += ".jpg"
				}
			}
			if err := add(f, to, data); err != nil {
				return out, err
			}
			if f.shown == cover {
				pictured[path.Dir(to)] = true
			}
		}
	}
	return out, nil
}

// sameFile: the library has these very bytes there, a cover most likely.
func sameFile(f *file, at string) bool {
	fi, err := os.Lstat(at)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != f.size {
		return false
	}
	have, _, err := sumOf(at)
	if err != nil {
		return false
	}
	mine, _, err := sumOf(f.abs)
	return err == nil && mine == have
}

func writeWhole(to string, data []byte) error {
	f, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func foldersOf(songs []readied) []string {
	var out []string
	for _, s := range songs {
		if d := path.Dir(s.of.shown); !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// above is the folder an album goes to, over those of its discs.
func above(songs []readied) string {
	var dirs []string
	for _, s := range songs {
		if d := path.Dir(s.target); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	if len(dirs) == 1 {
		return dirs[0]
	}
	up := albumFolder(dirs[0])
	for _, d := range dirs {
		if albumFolder(d) != up {
			return dirs[0]
		}
	}
	return up
}

// place gives every file its name, each written down before, then removes
// the originals. If one finds no place all go back.
func (j *Job) place(ctx context.Context, lib store.Library, items []*item) (err error) {
	// From here on it is done or undone as a whole.
	whole := context.WithoutCancel(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	_ = syncFolder(filepath.Join(lib.Path, Folder)) // the copies' own names
	var done []*item
	defer func() {
		if err != nil {
			j.takeBack(whole, lib, done)
		}
	}()
	var rows []string
	for _, it := range items {
		if it.same || it.twin != nil {
			continue
		}
		if it.with != nil {
			it.target = stem(below(lib.Path, it.with.dst)) + it.after
		}
		if err := j.placeOne(whole, lib, it); err != nil {
			if it.from != nil {
				err = &tagging.FileError{Path: it.from.shown, Err: err}
			}
			return err
		}
		done = append(done, it)
		if it.from != nil {
			rows = append(rows, it.from.rel)
		}
	}
	if err := j.store.SetImportState(whole, store.ImportPlaced, rows...); err != nil {
		return err
	}
	var settled []store.ImportFile
	for _, it := range items {
		if it.twin != nil {
			it.dst = it.twin.dst
		}
		if it.from != nil {
			settled = append(settled, rowOf(lib, it, store.ImportPlaced))
		}
	}
	j.finish(whole, lib, settled)
	return nil
}

func rowOf(lib store.Library, it *item, state string) store.ImportFile {
	to, _ := filepath.Rel(lib.Path, it.dst)
	return store.ImportFile{Path: it.from.rel, Size: it.from.size, MtimeNS: it.from.mod.UnixNano(), LibraryID: lib.ID,
		State: state, ToPath: to, ToSize: it.size, ToSHA256: it.sum}
}

// placeTries: another file may take the name that was free, or be there in
// another case on a share that knows no difference.
const placeTries = 20

func (j *Job) placeOne(ctx context.Context, lib store.Library, it *item) error {
	taken := map[string]bool{}
	for try := 1; ; try++ {
		dst, err := fsmove.FreeName(ondisk.Path(lib.Path, it.target), taken)
		if err != nil {
			return err
		}
		it.dst = dst
		if it.from != nil {
			if err := j.store.SaveImportFile(ctx, rowOf(lib, it, store.ImportPlacing)); err != nil {
				return err
			}
		}
		replacing := store.ImportReplacement{LibraryID: lib.ID, Path: below(lib.Path, dst)}
		if it.old != nil {
			replacing.OldSongID = it.old.ID
			if err := j.store.SaveImportReplacement(ctx, replacing); err != nil {
				return err
			}
		}
		err = fsmove.Place(it.tmp, dst)
		if err == nil {
			return nil
		}
		if it.old != nil {
			j.forgetReplacement(ctx, replacing)
		}
		if !errors.Is(err, os.ErrExist) || try == placeTries {
			if it.from != nil {
				err = errors.Join(err, j.store.ForgetImportFiles(ctx, it.from.rel))
			}
			return err
		}
		taken[dst] = true
	}
}

// takeBack moves files put in place back beside the music, to be cleared
// away there. One that does not go stays written down for later.
func (j *Job) takeBack(ctx context.Context, lib store.Library, items []*item) {
	for _, it := range items {
		if it.old != nil {
			j.forgetReplacement(ctx, store.ImportReplacement{LibraryID: lib.ID, Path: below(lib.Path, it.dst)})
		}
		if err := fsmove.Rename(it.dst, it.tmp); err != nil {
			j.log.Error("a file of an album not taken in stays in the library for now", "path", below(lib.Path, it.dst), "err", err)
			continue
		}
		tagging.RemoveEmpty(lib.Path, path.Dir(below(lib.Path, it.dst)))
		if it.from == nil {
			continue
		}
		if err := j.store.ForgetImportFiles(ctx, it.from.rel); err != nil {
			j.log.Error("a file of an album not taken in stays written down", "path", it.from.shown, "err", err)
		}
	}
}

// finish removes the originals whose copies are in place, once the disk has
// those for good. Where it does not say so, the originals stay.
func (j *Job) finish(ctx context.Context, lib store.Library, files []store.ImportFile) {
	var at []string
	for _, f := range files {
		at = append(at, filepath.Join(lib.Path, f.ToPath))
	}
	if err := syncAbove(lib.Path, at); err != nil {
		j.log.Error("originals stay: the disk does not confirm their copies", "library", lib.Name, "err", err)
		for _, f := range files {
			j.keep(ctx, f)
		}
		return
	}
	for _, f := range files {
		j.finishOne(ctx, lib, f)
	}
}

// keep has an original that stays not offered again.
func (j *Job) keep(ctx context.Context, f store.ImportFile) {
	f.State = store.ImportKept
	if err := j.store.SaveImportFile(ctx, f); err != nil {
		j.log.Error("an original that stays is not remembered", "path", f.Path, "err", err)
	}
}

// finishOne removes one, or keeps it in mind where it has to stay.
func (j *Job) finishOne(ctx context.Context, lib store.Library, f store.ImportFile) {
	from, to := filepath.Join(j.root, f.Path), filepath.Join(lib.Path, f.ToPath)
	there, err := os.Lstat(to)
	if err != nil || there.Size() != f.ToSize {
		// Never without its copy.
		j.log.Error("an original stays: its copy is not where it was put", "path", f.Path, "to", f.ToPath, "err", err)
		j.forget(ctx, f.Path)
		return
	}
	now, err := os.Lstat(from)
	switch {
	case errors.Is(err, os.ErrNotExist):
		j.forget(ctx, f.Path)
		return
	case err == nil && (now.Size() != f.Size || now.ModTime().UnixNano() != f.MtimeNS):
		j.forget(ctx, f.Path) // written since: another file
		return
	case err == nil && tagwrite.Links(now) == 1:
		if err = os.Remove(from); err == nil {
			j.forget(ctx, f.Path)
			j.removeEmpty(path.Dir(f.Path))
			return
		}
	}
	if err != nil {
		j.log.Info("an original cannot be removed and stays", "path", f.Path, "err", err)
	}
	j.keep(ctx, f)
}

func (j *Job) forget(ctx context.Context, rel string) {
	if err := j.store.ForgetImportFiles(ctx, rel); err != nil {
		j.log.Error("a file taken in stays written down", "path", rel, "err", err)
	}
}

// removeEmpty removes folders of the import folder nothing is left in but
// what a system put there by itself.
func (j *Job) removeEmpty(dir string) {
	for ; dir != "."; dir = path.Dir(dir) {
		abs := filepath.Join(j.root, dir)
		entries, err := os.ReadDir(abs)
		if err != nil || slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.IsDir() || !junk[strings.ToLower(e.Name())] }) {
			return
		}
		for _, e := range entries {
			_ = os.Remove(filepath.Join(abs, e.Name()))
		}
		if os.Remove(abs) != nil {
			return
		}
	}
}

// recover makes up for a stop: an album all in place loses its originals,
// one in place only in part leaves the library again. With j.working held.
func (j *Job) recover(ctx context.Context) {
	known, err := j.store.ImportFiles(ctx)
	if err != nil {
		return
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return
	}
	for _, f := range known {
		i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == f.LibraryID })
		if f.State == store.ImportKept || i < 0 {
			continue
		}
		// Neither says anything while its share is away.
		if !ondisk.Reachable(libs[i].Path) || !j.holdsAnything() {
			continue
		}
		to := filepath.Join(libs[i].Path, f.ToPath)
		sum, _, err := sumOf(to)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			continue // later
		}
		isCopy := err == nil && sum == f.ToSHA256
		if f.State == store.ImportPlaced && isCopy {
			j.finish(ctx, libs[i], []store.ImportFile{f})
			continue
		}
		fi, err := os.Lstat(filepath.Join(j.root, f.Path))
		original := err == nil && fi.Size() == f.Size && fi.ModTime().UnixNano() == f.MtimeNS
		if f.State == store.ImportPlacing && isCopy && original {
			if err := os.Remove(to); err != nil {
				continue // later
			}
			tagging.RemoveEmpty(libs[i].Path, path.Dir(below(libs[i].Path, to)))
			j.log.Warn("an album was not taken in before the stop: its file left the library again", "path", f.ToPath)
		}
		j.forget(ctx, f.Path)
	}
}
