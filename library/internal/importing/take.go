package importing

import (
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
	Songs   []string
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
	case a.State == Arriving, t.Matched && (a.Match == nil || t.Revision != a.Revision),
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
		index, err := j.index(ctx, t.Library)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(p.songs, func(s *song) bool {
			if t.Matched {
				return j.presentAs(index, &a, s) == ""
			}
			return index.OnAlbum(s.known) == ""
		}) {
			return ErrNothing
		}
	}
	size := int64(0)
	for _, s := range p.songs {
		size += s.size
	}
	if free, err := j.free(t.Library.Path); err == nil && !takein.Fits(free, size) {
		return takein.ErrNoSpace
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	now := j.albums[t.ID]
	if now == nil || now.files != a.files {
		return tagwrite.ErrChanged
	}
	if now.State == Queued || now.State == Taking {
		return ErrBusy
	}
	next := *now
	next.State, next.Error, next.Detail, next.Done, next.Total = Queued, "", "", 0, len(p.songs)
	j.albums[t.ID] = &next
	p.album = &next
	j.queue = append(j.queue, p)
	wake(j.takeNow)
	return nil
}

func (j *Job) planned(t Take, a *Album) (plan, error) {
	p := plan{lib: t.Library, chosen: t.Songs != nil, matched: t.Matched, missing: t.CoverMissing || t.Matched,
		fields: map[string]map[string][]string{}}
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
		j.mu.Unlock()
	} else {
		j.log.Info("album taken in", "album", t.Name, "library", p.lib.Name, "songs", t.Songs, "already there", t.Left)
		j.mu.Lock()
		delete(j.albums, p.album.ID)
		j.taken = slices.Insert(j.taken, 0, t)
		j.taken = j.taken[:min(len(j.taken), keptTaken)]
		j.indexed = time.Time{}
		j.changes++
		j.mu.Unlock()
		j.written()
	}
	// What stayed is offered again.
	wake(j.lookNow)
}

// item is a file to be put in place: a checked copy in Folder.
type item struct {
	tmp    string
	target string // below the library, as wished
	sum    string
	size   int64
	from   *file // the original to remove, nil for a copy of one that stays
	song   *store.MoveInSong
	dst    string // where it went
}

// ready is a song copied and tagged.
type readied struct {
	item
	of    *song
	track tags.Track
}

// takeIn copies and tags every song, then puts all of them in place, then
// removes the originals. Whatever goes wrong before the last step leaves
// both folders as they were.
func (j *Job) takeIn(ctx context.Context, p plan) (Taken, error) {
	root := p.lib.Path
	// Again: it may have waited long.
	if state, _ := j.reach(ctx); state != OK || !takein.Reachable(ctx, j.store, p.lib) {
		return Taken{}, takein.ErrOutOfReach
	}
	if ro, err := tagwrite.ReadOnly(root); err != nil || ro {
		return Taken{}, tagwrite.ErrReadOnly
	}
	if err := os.MkdirAll(filepath.Join(root, Folder), 0o755); err != nil {
		return Taken{}, err
	}
	var items []item
	defer func() {
		for _, it := range items {
			_ = os.Remove(it.tmp) // moved, or not wanted
		}
		_ = os.Remove(filepath.Join(root, Folder)) // unless something is in it
	}()
	if p.matched {
		p.cover = j.coverFor(ctx, p)
	}
	index, err := j.index(ctx, p.lib)
	if err != nil {
		return Taken{}, err
	}
	var songs []readied
	left := 0
	for i, s := range p.songs {
		r, err := j.ready(ctx, root, p, s)
		if r.tmp != "" {
			items = append(items, r.item) // cleared away also after an error
		}
		if err != nil {
			return Taken{}, &tagging.FileError{Path: s.shown, Err: err}
		}
		as := songAs(r.track, s.Duration)
		if !p.chosen && (index.OnAlbum(s.known) != "" || index.OnAlbum(as) != "") {
			left++
		} else {
			r.song = &as
			songs = append(songs, r)
		}
		j.mu.Lock()
		j.change(p.album.ID, func(a *Album) { a.Done = i + 1 })
		j.mu.Unlock()
	}
	if len(songs) == 0 {
		return Taken{}, ErrNothing
	}
	pattern, err := naming.Parse(p.lib.Pattern)
	if err != nil {
		return Taken{}, err
	}
	name(pattern, root, songs)
	beside, err := j.besides(ctx, root, p, songs)
	items = append(items, beside...) // cleared away also after an error
	if err != nil {
		return Taken{}, err
	}
	var all []*item
	for i := range songs {
		all = append(all, &songs[i].item)
	}
	for i := range beside {
		all = append(all, &beside[i])
	}
	if err := j.place(ctx, p.lib, all); err != nil {
		return Taken{}, err
	}
	first := songs[0]
	out := Taken{ID: p.album.ID, Name: first.track.Album, Artist: albumArtistOf(first.track), Library: p.lib.Name,
		LibraryID: p.lib.ID, Songs: len(songs), Left: left, At: j.now(), Path: below(root, first.dst)}
	if out.Name == "" {
		out.Name = p.album.Name
	}
	if out.Artist == "" {
		out.Artist = p.album.Artist
	}
	j.mu.Lock()
	for _, s := range songs {
		j.placed[p.lib.ID] = append(j.placed[p.lib.ID], placed{*s.song, below(root, s.dst), j.now()})
	}
	j.mu.Unlock()
	return out, nil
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
func (noJournal) Pending(context.Context) ([]tagwrite.JournalEntry, error)    { return nil, nil }

// ready copies a song into Folder and writes its tags there.
func (j *Job) ready(ctx context.Context, root string, p plan, s *song) (readied, error) {
	r := readied{of: s}
	r.tmp = filepath.Join(root, Folder, store.NewID()+strings.ToLower(path.Ext(s.rel)))
	r.from = s.file
	if err := copyChecked(ctx, s.file, r.tmp); err != nil {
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
	type album struct{ artists, years, genres, originals []string }
	albums := map[string]*album{}
	for _, s := range songs {
		key := tags.Fold(s.track.Album)
		if albums[key] == nil {
			albums[key] = &album{}
		}
		a := albums[key]
		a.artists = append(a.artists, albumArtistOf(s.track))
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
		to := pattern.PathAnyway(naming.Values{
			naming.AlbumArtist:  mostCommon(a.artists),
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
// else in the folder once all of its music goes.
func (j *Job) besides(ctx context.Context, root string, p plan, songs []readied) ([]item, error) {
	var files []*file
	targets := map[*file]string{}
	goes := map[string]map[string]bool{} // the folders each folder's songs go to
	for _, s := range songs {
		files = append(files, s.of.file)
		targets[s.of.file] = s.target
		if goes[s.of.dir()] == nil {
			goes[s.of.dir()] = map[string]bool{}
		}
		goes[s.of.dir()][path.Dir(s.target)] = true
	}
	whole := p.album.sole && len(songs) == len(p.album.songs)
	folder := albumFolder(songs[0].of.dir())
	into := above(songs)
	cover, err := scanner.CoverFile(j.root, foldersOf(songs))
	if err != nil {
		return nil, err
	}
	var out []item
	add := func(f *file, target string, data []byte) error {
		it := item{tmp: filepath.Join(root, Folder, store.NewID()+".beside"), target: tagging.Spelled(root, target), from: f}
		var err error
		if data != nil {
			err = writeWhole(it.tmp, data)
		} else {
			err = copyChecked(ctx, f, it.tmp)
		}
		if err == nil {
			it.sum, it.size, err = sumOf(it.tmp)
		}
		out = append(out, it)
		if err != nil {
			return &tagging.FileError{Path: f.shown, Err: err}
		}
		return nil
	}
	for _, f := range p.album.beside {
		if s := songNamedLike(f, files); s != nil {
			if err := add(f, stem(targets[s])+strings.TrimPrefix(tags.NFC(f.rel), tags.NFC(stem(s.rel))), nil); err != nil {
				return out, err
			}
			continue
		}
		if !whole {
			// The album is not all there yet, its picture is wanted already.
			if p.album.sole && f.shown == cover && !takein.HasImage(ondisk.Path(root, into)) {
				if err := add(f, path.Join(into, path.Base(f.shown)), nil); err != nil {
					return out, err
				}
				out[len(out)-1].from = nil
			}
			continue
		}
		to := path.Join(into, strings.TrimPrefix(f.shown, tags.NFC(folder)+"/"))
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
	}
	return out, nil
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
	var done []*item
	defer func() {
		if err != nil {
			j.takeBack(whole, lib, done)
		}
	}()
	var rows []string
	for _, it := range items {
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
	for _, it := range items {
		if it.from != nil {
			j.finish(whole, lib, rowOf(lib, it, store.ImportPlaced))
		}
	}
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
		err = fsmove.NoReplace(it.tmp, dst)
		if err == nil {
			return nil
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

// finish removes an original whose copy is in place, or keeps it in mind
// where it has to stay.
func (j *Job) finish(ctx context.Context, lib store.Library, f store.ImportFile) {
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
	f.State = store.ImportKept
	if err := j.store.SaveImportFile(ctx, f); err != nil {
		j.log.Error("an original that stays is not remembered", "path", f.Path, "err", err)
	}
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

// clean empties the folders copies are made in.
func (j *Job) clean(ctx context.Context) {
	j.recover(ctx)
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return
	}
	for _, l := range libs {
		entries, _ := os.ReadDir(filepath.Join(l.Path, Folder))
		for _, e := range entries {
			if err := os.Remove(filepath.Join(l.Path, Folder, e.Name())); err != nil {
				j.log.Warn("a copy made for an import is not cleared away", "library", l.Name, "err", err)
			}
		}
		_ = os.Remove(filepath.Join(l.Path, Folder))
	}
}

// recover makes up for a stop: an album all in place loses its originals,
// one in place only in part leaves the library again.
func (j *Job) recover(ctx context.Context) {
	if !j.working.TryLock() {
		return // those are being worked on
	}
	defer j.working.Unlock()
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
			j.finish(ctx, libs[i], f)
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
