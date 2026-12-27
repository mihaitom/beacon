package tagging

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/naming"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
)

// planner plans one library's moves against its folders as they will be
// after the moves planned so far.
type planner struct {
	lib  store.Library
	tree *tree
	// at is whose song a path is, missing ones' included.
	at    map[string]string
	moves []FileMove
	stays []Stays
}

func (j *Job) newPlanner(ctx context.Context, lib store.Library) (*planner, error) {
	at, err := j.store.SongsAt(ctx, lib.ID)
	return &planner{lib: lib, tree: newTree(lib.Path), at: at}, err
}

func (p *planner) stay(path, reason, detail string) {
	p.stays = append(p.stays, Stays{path, reason, detail})
}

func (p *planner) move(m FileMove) {
	m.LibraryID = p.lib.ID
	p.moves = append(p.moves, m)
	p.tree.move(m.From, m.To)
	if m.SongID != "" {
		delete(p.at, m.From)
		p.at[m.To] = m.SongID
	}
}

// free: nothing is at a path, on disk or in the library, but the file that
// is to go there.
func (p *planner) free(rel, from string) bool {
	return p.at[rel] == "" && !p.tree.taken(rel, from)
}

// albumFolder is the folder an album has a song in, in lower case.
func albumFolder(song string) string {
	dirs := scanner.AlbumFolders(path.Dir(song))
	return strings.ToLower(dirs[len(dirs)-1])
}

// shutOut are the albums, by id, that would share a folder with another one
// where the pattern has a folder for each: two editions it cannot tell
// apart. The folder goes to the album that has most songs there already,
// then to one that was asked for, then to the larger one.
func shutOut(pattern naming.Pattern, songs, all []store.NamedSong) map[string]bool {
	if !pattern.InFolder(naming.Album) {
		return nil
	}
	asked := map[string]bool{}
	for _, s := range songs {
		asked[s.AlbumID] = true
	}
	type album struct {
		id           string
		folders      map[string]bool
		there, songs int
	}
	byID := map[string]*album{}
	var albums []*album
	for _, s := range all {
		to, missing := pattern.Path(ValuesOf(s))
		if s.AlbumID == "" || s.Album == "" || len(missing) > 0 {
			continue
		}
		a := byID[s.AlbumID]
		if a == nil {
			a = &album{id: s.AlbumID, folders: map[string]bool{}}
			byID[s.AlbumID] = a
			albums = append(albums, a)
		}
		folder := albumFolder(to)
		a.folders[folder] = true
		a.songs++
		if albumFolder(s.Path) == folder {
			a.there++
		}
	}
	slices.SortStableFunc(albums, func(a, b *album) int {
		first := 0
		if asked[a.id] != asked[b.id] {
			first = 1
			if asked[a.id] {
				first = -1
			}
		}
		return cmp.Or(cmp.Compare(b.there, a.there), first, cmp.Compare(b.songs, a.songs))
	})
	taken, out := map[string]bool{}, map[string]bool{}
	for _, a := range albums {
		for f := range a.folders {
			if taken[f] {
				out[a.id] = true
			}
		}
		if !out[a.id] {
			maps.Copy(taken, a.folders)
		}
	}
	return out
}

// wish is a song and the place the pattern has for it.
type wish struct {
	song store.NamedSong
	to   string
	// origin is where a song that stepped aside was.
	origin string
}

// bestFirst has the better file of several with one place try first, as
// the duplicates would keep it.
func bestFirst(wishes []wish) {
	same := map[string][]int{}
	for i, w := range wishes {
		to := strings.ToLower(w.to)
		same[to] = append(same[to], i)
	}
	for _, at := range same {
		if len(at) < 2 {
			continue
		}
		group := make([]wish, len(at))
		for i, n := range at {
			group[i] = wishes[n]
		}
		slices.SortStableFunc(group, func(a, b wish) int {
			switch {
			case duplicates.Better(copyOf(a.song), copyOf(b.song)):
				return -1
			case duplicates.Better(copyOf(b.song), copyOf(a.song)):
				return 1
			}
			return 0
		})
		for i, n := range at {
			wishes[n] = group[i]
		}
	}
}

func copyOf(s store.NamedSong) store.DuplicateCandidate {
	return store.DuplicateCandidate{Path: s.Path, Title: s.Title, Suffix: s.Suffix, Bitrate: s.Bitrate, Size: s.Size}
}

// planPaths plans songs of a library; all are every one it has.
func (j *Job) planPaths(ctx context.Context, lib store.Library, songs, all []store.NamedSong) (PathPlan, error) {
	pattern, err := naming.Parse(lib.Pattern)
	if err != nil {
		return PathPlan{}, err
	}
	p, err := j.newPlanner(ctx, lib)
	if err != nil {
		return PathPlan{}, err
	}
	var right, fits []string
	out := shutOut(pattern, songs, all)
	folders := map[string]bool{}
	for _, s := range songs {
		if to, missing := pattern.Path(ValuesOf(s)); len(missing) == 0 && to+path.Ext(s.Path) != s.Path {
			folders[path.Dir(s.Path)], folders[path.Dir(to)] = true, true
		}
	}
	p.tree.read(ctx, folders)
	var waiting []wish
	for _, s := range songs {
		if err := ctx.Err(); err != nil {
			return PathPlan{}, err
		}
		to, missing := pattern.Path(ValuesOf(s))
		if len(missing) > 0 {
			p.stay(s.Path, StaysMissing, missing[0])
			continue
		}
		to += path.Ext(s.Path)
		if to != s.Path {
			to = p.tree.spelled(to)
		}
		if to == s.Path {
			right, fits = append(right, s.Path), append(fits, s.ID)
			continue
		}
		switch e, there := p.tree.entry(s.Path); {
		case !there:
			p.stay(s.Path, StaysGone, "")
		case !e.regular:
			p.stay(s.Path, StaysLink, "")
		case out[s.AlbumID] && albumFolder(s.Path) != albumFolder(to):
			p.stay(s.Path, StaysAlbum, path.Dir(to))
		case p.tree.device(path.Dir(s.Path)) != p.tree.device(path.Dir(to)):
			p.stay(s.Path, StaysDisk, "")
		default:
			waiting = append(waiting, wish{song: s, to: to})
		}
	}
	bestFirst(waiting)
	place := func(w wish, aside bool) {
		beside := p.tree.beside(w.song.Path)
		from, to := stem(w.song.Path), stem(w.to)
		p.move(FileMove{SongID: w.song.ID, Title: w.song.Title, From: w.song.Path, To: w.to, album: w.song.Album, aside: aside, origin: w.origin})
		for _, f := range beside {
			origin := ""
			if w.origin != "" {
				origin = stem(w.origin) + strings.TrimPrefix(f, from)
			}
			p.moveNamed(f, to+strings.TrimPrefix(f, from), w.song.Path, aside, origin)
		}
	}
	// A place another song is about to leave comes free: go round until
	// nothing moves any more.
	for again := true; again; {
		again = false
		var next []wish
		for _, w := range waiting {
			// Its folder may have been planned since, in another case.
			w.to = p.tree.spelled(w.to)
			if !p.free(w.to, w.song.Path) {
				next = append(next, w)
				continue
			}
			place(w, false)
			again = true
		}
		waiting = next
		if again {
			continue
		}
		for _, circle := range p.circles(waiting) {
			// The first steps aside; then each takes the place of the next.
			first := circle[0]
			end := first.to
			first.to = p.asideName(first.song.Path)
			place(first, true)
			for _, w := range slices.Backward(circle[1:]) {
				place(w, false)
			}
			first.origin, first.song.Path, first.to = first.song.Path, first.to, end
			place(first, false)
			waiting = slices.DeleteFunc(waiting, func(w wish) bool {
				return slices.ContainsFunc(circle, func(c wish) bool { return c.song.ID == w.song.ID })
			})
			again = true
		}
	}
	for _, w := range waiting {
		p.stay(w.song.Path, StaysTaken, w.to)
	}
	left, err := j.store.LeftBehind(ctx, lib.ID)
	if err != nil {
		return PathPlan{}, err
	}
	p.besides(right, left)
	return PathPlan{Moves: straight(p.moves), steps: p.moves, Stays: p.stays, Right: len(right), Fits: fits, Songs: len(songs)}, nil
}

// circles are the songs of one folder that have each other's places, two or
// more in a ring: of 1 and 2 with their numbers mixed up neither can go
// first. Across folders they stay: what belongs to the folders, a cover for
// one, could not follow them.
func (p *planner) circles(waiting []wish) [][]wish {
	at := map[string]int{}
	for i, w := range waiting {
		at[strings.ToLower(w.song.Path)] = i
	}
	next := func(i int) int {
		w := waiting[i]
		if n, there := at[strings.ToLower(w.to)]; there && n != i && path.Dir(w.to) == path.Dir(w.song.Path) && p.onlyIn(w, waiting[n]) {
			return n
		}
		return -1
	}
	var out [][]wish
	seen := make([]int, len(waiting)) // in which walk, from 1
	for i := range waiting {
		n := i
		for ; n >= 0 && seen[n] == 0; n = next(n) {
			seen[n] = i + 1
		}
		if n < 0 || seen[n] != i+1 {
			continue
		}
		circle := []wish{waiting[n]}
		for m := next(n); m != n; m = next(m) {
			circle = append(circle, waiting[m])
		}
		out = append(out, circle)
	}
	return out
}

// onlyIn: nothing is in the way of w but the other song.
func (p *planner) onlyIn(w, other wish) bool {
	if id := p.at[w.to]; id != "" && id != other.song.ID {
		return false
	}
	for name := range p.tree.list(path.Dir(w.to)) {
		at := path.Join(path.Dir(w.to), name)
		if strings.EqualFold(name, path.Base(w.to)) && at != other.song.Path && at != w.song.Path {
			return false
		}
	}
	return true
}

// asideName is a free one beside a song, and one that can be read: should
// the renaming stop just then, the song is in the library under it.
func (p *planner) asideName(song string) string {
	for i := 1; ; i++ {
		to := path.Join(path.Dir(song), fmt.Sprintf("beacon-swap-%d%s", i, path.Ext(song)))
		if p.free(to, song) && len(p.tree.beside(to)) == 0 {
			return to
		}
	}
}

// straight are the moves without the steps aside: from where each file was.
func straight(steps []FileMove) []FileMove {
	if !slices.ContainsFunc(steps, func(m FileMove) bool { return m.aside }) {
		return steps
	}
	var out []FileMove
	for _, m := range steps {
		if m.origin != "" {
			m.From, m.origin = m.origin, ""
		}
		if !m.aside {
			out = append(out, m)
		}
	}
	return out
}

func (p *planner) moveBeside(from, to, with string) { p.moveNamed(from, to, with, false, "") }

func (p *planner) moveNamed(from, to, with string, aside bool, origin string) {
	to = p.tree.spelled(to)
	if from == to {
		return
	}
	if e, there := p.tree.entry(from); !there || !e.regular {
		return
	}
	if !p.free(to, from) {
		p.stay(from, StaysTaken, to)
		return
	}
	p.move(FileMove{Title: path.Base(cmp.Or(origin, from)), From: from, To: to, with: with, aside: aside, origin: origin})
}
