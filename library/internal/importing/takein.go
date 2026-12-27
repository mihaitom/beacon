package importing

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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
