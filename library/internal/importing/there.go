package importing

import (
	"cmp"
	"context"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/albumparts"
	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// What a library has already, told as the duplicates are: the same version of
// the same song on the same album, however it is cut. On another album it is
// no reason to leave a song out, or a best-of would come in with holes.

// Copies is what is done about a song that is there twice (duplicates.Job).
type Copies interface {
	// SameAudio compares by ear.
	SameAudio(ctx context.Context, a, b store.DuplicateCandidate) (bool, error)
	// Replace has a song take over an old one's history and place, and says
	// where its file is then.
	Replace(ctx context.Context, song, old string, whileIdle func(func() error) error) (string, error)
}

// There is the song a library has of one in the import folder.
type There struct {
	Library  int64
	SongID   string // "" until a scan has read it
	Path     string
	Format   string
	Bitrate  int
	Duration float64
	// Quality of the new one against it: 1 better, -1 worse, 0 the same.
	Quality int
	// OtherCut: the same recording, but longer or shorter.
	OtherCut bool
	// Damaged is known once somebody looked at the album.
	Damaged bool
	// Unheard: whether it is damaged could not be found out.
	Unheard bool
	// Checking: it is still being listened to.
	Checking bool

	song store.AlbumSong
}

// shelf is one library's albums, read as they are asked for.
type shelf struct {
	job *Job
	lib store.Library

	mu     sync.Mutex
	named  map[string][]string // album ids by name
	keyed  map[string]AlbumIn  // albums by key
	songs  map[string][]store.AlbumSong
	known  map[string]*There            // what was found, by song and match
	placed map[string][]store.AlbumSong // by album name
	// Songs without tags, by the album their folder is named after; nil
	// until read.
	nameless map[string][]nameless
}

// shelfAge is how long what a library has is taken as read: tags can change
// without a scan.
const shelfAge = 5 * time.Minute

func albumKey(name string) string {
	if name == "[Unknown Album]" { // as the library shows songs without one
		return ""
	}
	return tags.Fold(albumparts.WithoutDisc(name))
}

func (j *Job) shelf(ctx context.Context, lib store.Library) (*shelf, error) {
	j.mu.Lock()
	// Between albums waiting in line only this package adds songs, and they
	// are in placed: each has its scan, but no need to read all anew.
	scanned := j.scannedAt().After(j.shelved) && !j.takingLocked()
	if scanned || j.now().Sub(j.shelved) > shelfAge {
		j.shelves, j.shelved = map[int64]*shelf{}, j.now()
	}
	x := j.shelves[lib.ID]
	j.mu.Unlock()
	if x != nil {
		return x, nil
	}
	names, err := j.store.AlbumNames(ctx, lib.ID)
	if err != nil {
		return nil, err
	}
	x = &shelf{job: j, lib: lib, named: map[string][]string{}, keyed: map[string]AlbumIn{}, songs: map[string][]store.AlbumSong{}, known: map[string]*There{},
		placed: map[string][]store.AlbumSong{}}
	for id, a := range names {
		x.named[albumKey(a.Name)] = append(x.named[albumKey(a.Name)], id)
		x.keyed[a.Key] = AlbumIn{ID: id, Name: a.Name}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	fresh := slices.DeleteFunc(j.placed[lib.ID], func(p placed) bool { return j.now().Sub(p.at) > placedFor })
	j.placed[lib.ID] = fresh
	for _, p := range fresh {
		x.place(p.song)
	}
	j.shelves[lib.ID] = x
	return x, nil
}

func (j *Job) takingLocked() bool {
	if len(j.queue) > 0 {
		return true
	}
	for _, a := range j.albums {
		if a.State == Taking {
			return true
		}
	}
	return false
}

// placed is a song put in place, known here until a scan surely has read it.
type placed struct {
	song store.AlbumSong
	at   time.Time
}

const placedFor = time.Hour

func (x *shelf) add(songs ...store.AlbumSong) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, s := range songs {
		x.place(s)
	}
	x.known = map[string]*There{}
}

func (x *shelf) place(s store.AlbumSong) {
	key := albumKey(s.Album)
	x.placed[key] = append(x.placed[key], s)
}

// on are the library's songs on an album; with x.mu held.
func (x *shelf) on(ctx context.Context, album string) ([]store.AlbumSong, error) {
	key := albumKey(album)
	songs, read := x.songs[key]
	if !read {
		var err error
		if songs, err = x.job.store.AlbumSongs(ctx, x.named[key]); err != nil {
			return nil, err
		}
		x.songs[key] = songs
	}
	out := slices.Clone(songs)
	for _, p := range x.placed[key] {
		if slices.ContainsFunc(songs, func(s store.AlbumSong) bool { return s.Path == p.Path }) {
			continue
		}
		if _, err := os.Lstat(ondisk.Path(x.lib.Path, p.Path)); err == nil {
			out = append(out, p)
		}
	}
	return out, nil
}

// find is the song the library has of any of these, one file as its own tags
// describe it and as a match would; nil for none. With listen, songs of
// other lengths are compared now, else in the background.
func (x *shelf) find(ctx context.Context, listen bool, as ...store.AlbumSong) (*There, error) {
	key := ""
	for _, a := range as {
		key += strings.Join([]string{a.ID, a.Album, a.Artist, a.Title, a.Recording, naturals(a.Track, a.Disc), stamp(a.DuplicateCandidate)}, "\x00") + "\x01"
	}
	x.mu.Lock()
	if t, known := x.known[key]; known {
		x.mu.Unlock()
		return t, nil
	}
	var near []store.AlbumSong
	for _, a := range as {
		songs, err := x.on(ctx, a.Album)
		if err != nil {
			x.mu.Unlock()
			return nil, err
		}
		for _, s := range songs {
			if sameOnAlbum(a, s) && !slices.ContainsFunc(near, func(o store.AlbumSong) bool { return o.Path == s.Path }) {
				near = append(near, s)
			}
		}
	}
	var byName []nameless
	if len(near) == 0 {
		var err error
		if byName, err = x.namelessLike(ctx, as); err != nil {
			x.mu.Unlock()
			return nil, err
		}
	}
	x.mu.Unlock()
	mine := as[0]
	for _, n := range byName {
		// A whole file without tags may be anything.
		if tagwrite.Broken(ondisk.Path(n.LibraryPath, n.Path)) {
			near = append(near, n.AlbumSong)
		}
	}
	slices.SortStableFunc(near, func(a, b store.AlbumSong) int {
		return cmp.Compare(math.Abs(a.Duration-mine.Duration), math.Abs(b.Duration-mine.Duration))
	})
	var found *There
	for _, s := range near {
		same, known, err := x.job.sameSong(ctx, listen, mine.DuplicateCandidate, s.DuplicateCandidate)
		if err != nil {
			return nil, err
		}
		if !known {
			// Left out until that is known.
			t := thereOf(mine, s)
			t.Checking = true
			return t, nil
		}
		if same {
			found = thereOf(mine, s)
			break
		}
	}
	x.mu.Lock()
	x.known[key] = found
	x.mu.Unlock()
	return found, nil
}

// better: the new one is taken for this without being asked about each.
// Another cut would be lost with it, however it sounds.
func (t *There) better() bool { return t.SongID != "" && !t.Checking && t.Quality > 0 && !t.OtherCut }

// sameOnAlbum: songs of one album. Their numbers tell two interludes apart,
// but not the same recording on two editions.
func sameOnAlbum(a, b store.AlbumSong) bool {
	if !duplicates.SameTitle(a.DuplicateCandidate, b.DuplicateCandidate) {
		return false
	}
	other := func(a, b int) bool { return a > 0 && b > 0 && a != b }
	return (a.Recording != "" && a.Recording == b.Recording) || !(other(a.Track, b.Track) || other(a.Disc, b.Disc))
}

func thereOf(mine, s store.AlbumSong) *There {
	return &There{Library: s.LibraryID, SongID: s.ID, Path: s.Path, Format: strings.ToUpper(s.Suffix), Bitrate: s.Bitrate,
		Duration: s.Duration, Quality: duplicates.Quality(mine.DuplicateCandidate, s.DuplicateCandidate),
		OtherCut: !duplicates.SameLength(mine.DuplicateCandidate, s.DuplicateCandidate), song: s}
}

// Present says for each library which of an album's songs it has, by the
// song's id. With closer, the files are listened to as well, in the
// background: whether theirs is damaged is known the next time.
func (j *Job) Present(ctx context.Context, albums []Album, closer bool) (map[int64]map[string]There, error) {
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]map[string]There{}
	for _, lib := range libs {
		x, err := j.shelf(ctx, lib)
		if err != nil {
			return nil, err
		}
		out[lib.ID] = map[string]There{}
		for _, a := range albums {
			a = a.In(lib.ID)
			for _, s := range a.songs {
				found, err := x.find(ctx, false, a.described(s)...)
				if err != nil {
					return nil, err
				}
				if found == nil {
					continue
				}
				t := *found
				if closer && !t.Checking {
					damaged, known, err := j.damaged(ctx, false, t.song.DuplicateCandidate, s.known.Duration)
					t.Damaged, t.Unheard, t.Checking = damaged, err != nil, !known && err == nil
				}
				out[lib.ID][s.ID] = t
			}
		}
	}
	return out, nil
}

// AlbumIn is an album of a library; ID is "" until a scan has read it.
type AlbumIn struct{ ID, Name string }

// Into are the albums a library has that an album's songs would join: with
// the tags they have, and with those of the match. Without a Name there is
// none, and it becomes an album of its own.
type Into struct{ Own, Matched AlbumIn }

// Into says so for each library, by the album's id, where there is one to
// join. Songs that are present stay out and join nothing.
func (j *Job) Into(ctx context.Context, albums []Album, present map[int64]map[string]There) (map[int64]map[string]Into, error) {
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]map[string]Into{}
	for _, lib := range libs {
		x, err := j.shelf(ctx, lib)
		if err != nil {
			return nil, err
		}
		out[lib.ID] = map[string]Into{}
		for _, a := range albums {
			a = a.In(lib.ID)
			var into Into
			for _, s := range a.songs {
				if _, there := present[lib.ID][s.ID]; there {
					continue
				}
				as := a.described(s)
				if into.Own.Name == "" {
					into.Own = x.joined(as[0])
				}
				if into.Matched.Name == "" && len(as) > 1 {
					into.Matched = x.joined(as[1])
				}
			}
			if into != (Into{}) {
				out[lib.ID][a.ID] = into
			}
		}
	}
	return out, nil
}

// joined is the album a song would be grouped into.
func (x *shelf) joined(s store.AlbumSong) AlbumIn {
	if s.Key == "" {
		return AlbumIn{}
	}
	if a, there := x.keyed[s.Key]; there {
		return a
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, p := range x.placed[albumKey(s.Album)] {
		if p.Key != s.Key {
			continue
		}
		if _, err := os.Lstat(ondisk.Path(x.lib.Path, p.Path)); err == nil {
			return AlbumIn{Name: p.Album}
		}
	}
	return AlbumIn{}
}

// described is a song by its own tags, and by those its match would give it.
func (a *Album) described(s *song) []store.AlbumSong {
	out := []store.AlbumSong{s.known}
	if a.Match != nil {
		if as, there := a.Match.as[s.ID]; there {
			out = append(out, as)
		}
	}
	return out
}
