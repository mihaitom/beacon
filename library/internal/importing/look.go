package importing

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mihaitom/beacon/library/internal/albumparts"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// IDPrefix is what the id of a song in the import folder starts with; a
// library's songs have none.
const IDPrefix = "import-"

// file is one in the import folder. It is not changed once its album is
// shown: what is seen differently becomes another one.
type file struct {
	rel   string // below the folder, as the disk writes it
	shown string // the same, composed
	abs   string
	size  int64
	mod   time.Time
	since time.Time // when it was first seen like this
	song  *song     // read once it has arrived
}

func (f *file) dir() string { return path.Dir(f.rel) }

func (f *file) same(fi os.FileInfo) bool { return f.size == fi.Size() && f.mod.Equal(fi.ModTime()) }

// Song is a music file of an album.
type Song struct {
	ID       string
	Path     string
	Revision string
	Duration float64
	Bitrate  int // kbit/s
	Size     int64
	Format   string
	Fields   map[string][]string
	HasCover bool
	// Locked is tagging's: LockedUnreadable stays where it is,
	// LockedUnsupported and LockedBroken go along with the tags they have.
	Locked string
}

type song struct {
	Song
	*file
	raw   map[string][]string // its tags as TagLib keys them
	track tags.Track
	known store.AlbumSong
	// again: it could not be read at readAt for reasons not its own.
	again  bool
	readAt time.Time
}

// unfinished are names of downloads under way, or files beside one.
var unfinished = regexp.MustCompile(`(?i)\.(part|partial|filepart|crdownload|download|aria2|!qb|!ut|bts|tmp|temp)$|` +
	// rsync's: .01 Song.flac.Xa3f9Z
	`^\..+\.[a-z0-9]{2,5}\.[A-Za-z0-9]{6}$`)

// junk is what systems leave in folders by themselves.
var junk = map[string]bool{".ds_store": true, "thumbs.db": true, "desktop.ini": true}

// look walks the folder and works out its albums.
func (j *Job) look(ctx context.Context) {
	j.settleOpen(ctx)
	j.mu.Lock()
	inLine := len(j.queue) > 0
	j.mu.Unlock()
	if inLine {
		// Albums leave faster than a large folder is walked, which would be
		// out of date each time. The end of the queue asks for a look.
		return
	}
	state, removes := j.reach(ctx)
	if ctx.Err() != nil {
		return // says nothing about the folder
	}
	if state != OK {
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.state != state && state != Off {
			j.log.Warn("the import folder is not used", "path", j.root, "why", state)
		}
		j.state, j.looked, j.albums, j.maybes = state, j.now(), map[string]*Album{}, nil
		return
	}
	j.mu.Lock()
	changes := j.changes
	if j.looked.IsZero() {
		j.state, j.removes, j.looking = OK, removes, true
	}
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.looking, j.have, j.toRead = false, 0, 0
	}()
	hidden, kept, err := j.hidden(ctx)
	if err != nil {
		j.log.Error("what stayed in the import folder is not known", "err", err)
		return
	}
	if err := j.readDecisions(ctx); err != nil {
		j.log.Error("which albums in the import folder were joined is not known", "err", err)
		return
	}
	if err := j.recall(ctx); err != nil {
		j.log.Error("what was found for the albums in the import folder is not known", "err", err)
		return
	}
	w := &walker{job: j, hidden: hidden, files: map[string]*file{}, unfinished: map[string]bool{}}
	if err := w.walk(ctx, "."); err != nil {
		if ctx.Err() == nil {
			j.log.Warn("the import folder cannot be read", "path", j.root, "err", err)
			j.mu.Lock()
			j.state, j.looked = Unreachable, j.now()
			j.mu.Unlock()
		}
		return
	}
	j.seen = w.files
	folders := j.group(w)
	show := func(read, toRead int) bool { return j.show(folders, removes, kept, changes, read, toRead) }
	if j.readAll(ctx, folders, show) && show(0, 0) {
		j.mu.Lock()
		gone := j.forgotten
		j.forgotten = nil
		j.mu.Unlock()
		if err := j.store.ForgetImportAnswers(ctx, gone...); err != nil {
			j.log.Warn("answers about albums that left the import folder stay for now", "err", err)
		}
	}
}

// show has the page see the folders as far as they are read; false when an
// album left meanwhile and the folder is to be looked at anew.
func (j *Job) show(folders []*folder, removes bool, kept, changes, read, toRead int) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.changes != changes {
		wake(j.lookNow)
		return false
	}
	busy := map[string]bool{}
	next := map[string]*Album{}
	was := map[string]*Album{}
	for id, a := range j.albums {
		was[id] = a
		for _, p := range a.parts {
			was[p.ID] = p
		}
		if a.State == Queued || a.State == Taking {
			next[id] = a
			for _, s := range a.songs {
				busy[s.ID] = true
			}
		}
	}
	for _, f := range folders {
		for _, a := range f.albums {
			if next[a.ID] != nil || slices.ContainsFunc(a.songs, func(s *song) bool { return busy[s.ID] }) {
				continue
			}
			if old := was[a.ID]; old != nil && old.files == a.files && a.State == Ready {
				fresh := *a // it may be shown already
				a = &fresh
				if old.State == Failed {
					a.State, a.Error, a.Detail = old.State, old.Error, old.Detail
				}
				a.carry(old)
			}
			if a.State == Ready {
				a = j.recalled(a)
			}
			next[a.ID] = a
		}
	}
	for id, a := range j.albums {
		if a.State == Failed && a.parts != nil {
			j.failedStill(id, a, next)
		}
	}
	j.recallParts(next)
	j.state, j.removes, j.kept, j.albums, j.looked = OK, removes, kept, next, j.now()
	j.arrange(was)
	if toRead == 0 {
		j.forgetAnswers()
	}
	j.looking, j.have, j.toRead = false, read, toRead
	wake(j.askNow)
	return true
}

// failedStill keeps a joined album that was not taken in, and why, as long as
// its parts are what they were.
func (j *Job) failedStill(id string, a *Album, next map[string]*Album) {
	var parts []*Album
	for _, p := range a.parts {
		if now := next[p.ID]; now != nil && now.State == Ready && now.files == p.files {
			parts = append(parts, now)
		}
	}
	if len(parts) != len(a.parts) {
		return
	}
	still := joinedAlbum(id, parts)
	still.State, still.Error, still.Detail, still.key, still.said = a.State, a.Error, a.Detail, a.key, a.said
	still.carry(a)
	for _, p := range parts {
		delete(next, p.ID)
	}
	next[id] = still
}

// reach is what is up with the folder, and whether files can be removed.
func (j *Job) reach(ctx context.Context) (state string, removes bool) {
	fi, err := os.Stat(j.root)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !fi.IsDir()) {
		return Off, false
	}
	if err != nil {
		return Unreachable, false
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return Unreachable, false
	}
	for _, l := range libs {
		if overlap(j.mountInfo, j.root, l.Path) {
			return Overlap, false
		}
	}
	ro, err := tagwrite.ReadOnly(j.root)
	return OK, err == nil && !ro && unix.Access(j.root, unix.W_OK) == nil
}

// hidden are the files that are in a library already or on their way, as
// they were then.
func (j *Job) hidden(ctx context.Context) (map[string]store.ImportFile, int, error) {
	known, err := j.store.ImportFiles(ctx)
	if err != nil {
		return nil, 0, err
	}
	out, kept := map[string]store.ImportFile{}, 0
	var gone []string
	for _, f := range known {
		if f.State == store.ImportKept {
			fi, err := os.Lstat(filepath.Join(j.root, f.Path))
			switch {
			case errors.Is(err, os.ErrNotExist) && j.holdsAnything():
				gone = append(gone, f.Path)
				continue
			case err == nil && (fi.Size() != f.Size || fi.ModTime().UnixNano() != f.MtimeNS):
				continue // another file by now: offered again
			case err == nil:
				kept++
			}
		}
		out[f.Path] = f
	}
	return out, kept, j.store.ForgetImportFiles(ctx, gone...)
}

// holdsAnything: an empty folder may be a share that is not mounted.
func (j *Job) holdsAnything() bool {
	d, err := os.Open(j.root)
	if err != nil {
		return false
	}
	defer d.Close()
	names, _ := d.Readdirnames(1)
	return len(names) > 0
}

type walker struct {
	job        *Job
	hidden     map[string]store.ImportFile
	files      map[string]*file
	unfinished map[string]bool // folders with a download under way
}

func (w *walker) walk(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(w.job.root, dir))
	if err != nil {
		if dir == "." {
			return err
		}
		w.job.log.Warn("a folder in the import folder cannot be read", "path", dir, "err", err)
		w.unfinished[dir] = true // not known to be complete
		return nil
	}
	for _, e := range entries {
		name, rel := e.Name(), path.Join(dir, e.Name())
		if e.IsDir() {
			if !scanner.SkipDir(name) {
				if err := w.walk(ctx, rel); err != nil {
					return err
				}
			}
			continue
		}
		if !e.Type().IsRegular() || junk[strings.ToLower(name)] {
			continue
		}
		if unfinished.MatchString(name) {
			w.unfinished[dir] = true
			continue
		}
		if strings.HasPrefix(name, ".") {
			continue
		}
		if _, there := w.hidden[rel]; there {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			w.unfinished[dir] = true // gone or renamed just now
			continue
		}
		f := w.job.seen[rel]
		if f == nil || !f.same(fi) {
			f = &file{rel: rel, shown: tags.NFC(rel), abs: filepath.Join(w.job.root, rel), size: fi.Size(),
				mod: fi.ModTime(), since: w.job.now()}
		}
		w.files[rel] = f
	}
	return nil
}

// albumFolder is the folder of the album whose songs are in dir.
func albumFolder(dir string) string {
	all := scanner.AlbumFolders(dir)
	return all[len(all)-1]
}

func within(dir, folder string) bool {
	return dir == folder || strings.HasPrefix(dir, folder+"/")
}

// owner is the folder among those with songs that a file belongs to: the
// nearest above it.
func owner(dir string, folders map[string][]*file) (string, bool) {
	for ; ; dir = path.Dir(dir) {
		if folders[dir] != nil {
			return dir, true
		}
		if dir == "." {
			return "", false
		}
	}
}

// folder is one with songs: an album with its discs, or several albums where
// its songs name them.
type folder struct {
	path          string
	songs, beside []*file
	unread        int
	albums        []*Album
}

// group sorts the files into folders, whose albums are Arriving or, until
// readAll is through with them, Reading.
func (j *Job) group(w *walker) []*folder {
	songs, beside := map[string][]*file{}, map[string][]*file{}
	var rest []*file
	for _, f := range w.files {
		if tagging.IsMusic(f.rel) {
			at := albumFolder(f.dir())
			songs[at] = append(songs[at], f)
		} else {
			rest = append(rest, f)
		}
	}
	arriving := map[string]bool{}
	for _, f := range rest {
		if at, found := owner(f.dir(), songs); found {
			beside[at] = append(beside[at], f)
		}
	}
	for dir := range w.unfinished {
		if at, found := owner(dir, songs); found {
			arriving[at] = true
		}
	}
	var out []*folder
	for _, at := range slices.Sorted(maps.Keys(songs)) {
		f := &folder{path: at, songs: songs[at], beside: beside[at]}
		byPath := func(a, b *file) int { return cmp.Compare(a.rel, b.rel) }
		slices.SortFunc(f.songs, byPath)
		slices.SortFunc(f.beside, byPath)
		// Loose files at the top do not wait for each other.
		wait := func(f *file) bool { return j.now().Sub(f.since) < j.settle }
		state := Reading
		if arriving[at] || slices.ContainsFunc(f.songs, wait) || slices.ContainsFunc(f.beside, wait) {
			state = Arriving
		}
		f.albums = []*Album{j.unread(f, state)}
		out = append(out, f)
	}
	return out
}

// readAll reads the songs of the folders that have arrived, several at once,
// and makes their albums. show is told every so often how far it is and says
// whether to go on; what was read is kept for the next look either way.
func (j *Job) readAll(ctx context.Context, folders []*folder, show func(read, toRead int) bool) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type one struct {
		in   *folder
		file *file
		song *song
	}
	var waiting []one
	for _, f := range folders {
		if f.albums[0].State == Arriving {
			continue
		}
		for _, s := range f.songs {
			if s.song == nil || (s.song.again && j.now().Sub(s.song.readAt) > askAgain) {
				waiting = append(waiting, one{in: f, file: s})
				f.unread++
			}
		}
		if f.unread == 0 {
			f.albums = j.settled(f)
		}
	}
	todo, done := make(chan one), make(chan one)
	var readers sync.WaitGroup
	for range min(readAtOnce, len(waiting)) {
		readers.Go(func() {
			for o := range todo {
				o.song = j.read(ctx, o.file)
				done <- o
			}
		})
	}
	go func() {
		defer close(done)
		defer readers.Wait()
		defer close(todo)
		for _, o := range waiting {
			select {
			case todo <- o:
			case <-ctx.Done():
				return
			}
		}
	}()
	read, last, more := 0, time.Now(), true
	for o := range done { // to its end: the readers must not be left hanging
		o.file.song = o.song
		read++
		if o.in.unread--; o.in.unread == 0 {
			o.in.albums = j.settled(o.in)
		}
		if more && read < len(waiting) && time.Since(last) >= j.shown {
			last = time.Now()
			if more = show(read, len(waiting)); !more {
				cancel()
			}
		}
	}
	return more && ctx.Err() == nil
}

// songNamedLike is the song a file belongs to by its name, "01 Song.en.lrc"
// to "01 Song.flac": of several the one with the longest name.
func songNamedLike(f *file, songs []*file) *file {
	var found *file
	for _, s := range songs {
		if s.dir() == f.dir() && strings.HasPrefix(path.Base(f.rel), stem(path.Base(s.rel))+".") &&
			(found == nil || len(stem(s.rel)) > len(stem(found.rel))) {
			found = s
		}
	}
	return found
}

func stem(p string) string { return strings.TrimSuffix(p, path.Ext(p)) }

// Untagged is how many of its songs name no title, artist or album.
func (a *Album) Untagged() int {
	n := 0
	for _, s := range a.songs {
		if s.Locked != tagging.LockedUnreadable && (s.track.Title == "" || s.track.DisplayArtist == "" || s.track.Album == "") {
			n++
		}
	}
	return n
}

func shownFolder(folder string) string {
	if folder == "." {
		return ""
	}
	return tags.NFC(folder)
}

// unread is a folder as one album, by its files alone: their tags may not
// be there yet.
func (j *Job) unread(f *folder, state string) *Album {
	a := &Album{ID: idOf("album", f.path, ""), dir: f.path, Folder: shownFolder(f.path), State: state, Matching: MatchWaiting, beside: f.beside}
	a.Folders = []string{a.Folder}
	a.Artist, a.Name = NamedByFolder(f.path)
	a.bare = bareName(a.Name)
	for _, s := range slices.Concat(f.songs, f.beside) {
		if s.since.After(a.grown) {
			a.grown = s.since
		}
	}
	for _, s := range f.songs {
		a.songs = append(a.songs, &song{Song: Song{ID: songID(s.rel), Path: s.shown, Size: s.size, Format: format(s.rel)}, file: s})
	}
	a.files = filesOf(a.songs)
	a.Revision = a.files
	return a
}

// settled are the albums of a folder whose songs are all read.
func (j *Job) settled(in *folder) []*Album {
	folder, files, beside := in.path, in.songs, in.beside
	byName := map[string][]*song{}
	var order []string
	for _, f := range files {
		key := tags.Fold(albumparts.WithoutDisc(f.song.track.Album))
		if byName[key] == nil {
			order = append(order, key)
		}
		byName[key] = append(byName[key], f.song)
	}
	// One without an album goes with the only one there is.
	if len(order) == 2 && byName[""] != nil {
		one := order[0] + order[1]
		byName, order = map[string][]*song{one: allSongs(files)}, []string{one}
	}
	var out []*Album
	for _, key := range order {
		id := key
		if len(order) == 1 {
			id = "" // as while it was arriving
		}
		a := &Album{ID: idOf("album", folder, id), dir: folder, Folder: shownFolder(folder), State: Ready, Matching: MatchWaiting, songs: byName[key]}
		a.Folders = []string{a.Folder}
		if a.sole = len(order) == 1 && folder != "."; a.sole {
			a.beside = beside
		} else {
			for _, f := range beside {
				if s := songNamedLike(f, files); s != nil && slices.Contains(a.songs, s.song) {
					a.beside = append(a.beside, f)
				}
			}
		}
		describe(a, folder)
		a.compared()
		a.files = filesOf(a.songs)
		a.Revision = a.files
		out = append(out, a)
	}
	return out
}

func allSongs(files []*file) []*song {
	out := make([]*song, len(files))
	for i, f := range files {
		out[i] = f.song
	}
	return out
}

// describe names an album by its songs, or by its folder where they do not.
func describe(a *Album, folder string) {
	var names, artists []string
	for _, s := range a.songs {
		names = append(names, albumparts.WithoutDisc(s.track.Album))
		artists = append(artists, albumArtistOf(s.track))
		if a.Year == 0 {
			a.Year = s.track.Year
		}
	}
	artist, name := NamedByFolder(folder)
	if a.Name = mostCommon(names); a.Name == "" {
		a.Name = name
	}
	if a.Artist = mostCommon(artists); a.Artist == "" {
		var each []string
		for _, s := range a.songs {
			each = append(each, s.track.DisplayArtist)
		}
		if a.Artist = mostCommon(each); a.Artist == "" {
			a.Artist = artist
		}
	}
}

func albumArtistOf(t tags.Track) string {
	if t.DisplayAlbumArtist == "" && t.Compilation {
		return tags.VariousArtists
	}
	return t.DisplayAlbumArtist
}

// mostCommon is the first of those named most often, "" for none.
func mostCommon(values []string) string {
	counts, best := map[string]int{}, ""
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			counts[v]++
		}
	}
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" && counts[v] > counts[best] {
			best = v
		}
	}
	return best
}

var inBrackets = regexp.MustCompile(`\s*(\([^()]*\)|\[[^\[\]]*\]|\{[^{}]*\})\s*`)

// NamedByFolder reads "Artist - Album (1999) [FLAC]".
func NamedByFolder(folder string) (artist, album string) {
	if folder == "." {
		return "", ""
	}
	name := tags.NFC(path.Base(folder))
	if bare := strings.TrimSpace(inBrackets.ReplaceAllString(name, " ")); bare != "" {
		name = bare
	}
	if a, b, found := strings.Cut(name, " - "); found {
		return strings.TrimSpace(a), strings.TrimSpace(b)
	}
	return "", name
}

// read reads a file that has arrived.
func (j *Job) read(ctx context.Context, f *file) *song {
	s := &song{file: f, Song: Song{ID: songID(f.rel), Path: f.shown, Size: f.size, Format: format(f.rel),
		Revision: fmt.Sprintf("%d-%d", f.mod.UnixNano(), f.size), Fields: map[string][]string{}}}
	if !scanner.AudioSuffixes[strings.ToLower(format(f.rel))] {
		s.Locked = tagging.LockedUnreadable // music all the same, of a kind Beacon does not play
		return s
	}
	var read store.SongWrite
	var edit tagedit.File
	tags := func() (err error) {
		if read, err = scanner.ReadFile(j.root, f.rel); err == nil {
			edit, err = tagedit.Read(f.abs)
		}
		return err
	}
	err := tags()
	if err != nil {
		// A share that dropped out for a moment says nothing about the file.
		if unread := ondisk.ReadWhole(ctx, f.abs); unread != nil {
			s.again, s.readAt = true, j.now()
		} else {
			err = tags()
		}
	}
	if err != nil {
		j.log.Warn("a file in the import folder cannot be read", "path", f.shown, "err", err)
		s.Locked = tagging.LockedUnreadable
		return s
	}
	switch {
	case !tagedit.Supported(f.rel):
		s.Locked = tagging.LockedUnsupported
	case tagwrite.Broken(f.abs):
		s.Locked = tagging.LockedBroken
	}
	s.raw, s.track, s.Duration, s.Fields, s.HasCover = edit.Tags, read.Track, read.Props.Duration, edit.Fields, edit.HasFront()
	s.Bitrate = read.Props.BitRate
	s.known = songAs(s, read.Track)
	return s
}

// songAs is a file with these tags, as the library knows its songs.
func songAs(s *song, t tags.Track) store.AlbumSong {
	return store.AlbumSong{DuplicateCandidate: store.DuplicateCandidate{ID: s.ID, LibraryPath: strings.TrimSuffix(s.abs, "/"+s.rel),
		Path: s.rel, Suffix: strings.ToLower(s.Format), Bitrate: s.Bitrate, Size: s.size, Mtime: s.mod.UnixNano(), Duration: s.Duration,
		Artist: t.DisplayArtist, Title: t.Title, Recording: t.MBRecordingID}, Album: t.Album, Track: t.Track, Disc: t.Disc, Key: store.AlbumKey(t)}
}

func format(rel string) string { return strings.ToUpper(strings.TrimPrefix(path.Ext(rel), ".")) }

func songID(rel string) string { return IDPrefix + idOf("song", rel) }

// filesOf changes when any of an album's songs does.
func filesOf(songs []*song) string {
	var parts []string
	for _, s := range songs {
		parts = append(parts, s.rel, fmt.Sprintf("%d-%d", s.mod.UnixNano(), s.size))
		if s.again {
			parts = append(parts, "unread")
		}
	}
	return idOf(parts...)
}

func idOf(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}
