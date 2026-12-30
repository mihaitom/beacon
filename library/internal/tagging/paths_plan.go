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

// allotted says which album gets which folder.
type allotted struct {
	pattern naming.Pattern
	// shut are the albums, by id, that would share a folder with another one
	// the pattern cannot tell them from.
	shut map[string]bool
	// twice are those of shut that are another edition of the album with the
	// folder, as far as anybody knows, and which that is.
	twice map[string]string
	// added is what an album has behind the name of its folder.
	added map[string]string
}

// kinds are the types that tell two releases of one name apart, as they are
// added to a folder.
var kinds = map[string]string{"album": " [Album]", "single": " [Single]", "ep": " [EP]", "broadcast": " [Broadcast]"}

// claim is an album and the folders it wants, in lower case.
type claim struct {
	id, group, kind string
	songs           []store.NamedSong
	wants           map[string]bool
	asked           bool
	there           int
}

// foldersFor shares out the folders where the pattern has one for each album.
// One goes to the album that has most songs there already, then to one that
// was asked for, then to the larger one. Another release of the same name, a
// single beside its album, gets its type added; another edition of the same
// one is shut out, as its type would not tell them apart.
func foldersFor(pattern naming.Pattern, songs, all []store.NamedSong) allotted {
	f := allotted{pattern: pattern, shut: map[string]bool{}, twice: map[string]string{}, added: map[string]string{}}
	if !pattern.InFolder(naming.Album) {
		return f
	}
	asked := map[string]bool{}
	for _, s := range songs {
		asked[s.AlbumID] = true
	}
	byID := map[string]*claim{}
	var claims []*claim
	for _, s := range all {
		to, missing := pattern.Path(ValuesOf(s))
		if s.AlbumID == "" || s.Album == "" || len(missing) > 0 {
			continue
		}
		c := byID[s.AlbumID]
		if c == nil {
			c = &claim{id: s.AlbumID, asked: asked[s.AlbumID], wants: map[string]bool{}}
			byID[s.AlbumID] = c
			claims = append(claims, c)
		}
		c.group, c.kind = cmp.Or(c.group, s.ReleaseGroup), cmp.Or(c.kind, strings.ToLower(s.ReleaseType))
		c.songs = append(c.songs, s)
		folder := albumFolder(to)
		c.wants[folder] = true
		if albumFolder(s.Path) == folder {
			c.there++
		}
	}
	inTurn(claims)
	taken := map[string]*claim{}
	var late []*claim
	for _, c := range claims {
		if !take(taken, c) {
			late = append(late, c)
		}
	}
	// Only now, as an album may have such a name of its own.
	var named []*claim
	for _, c := range late {
		if !c.toldApart(taken) {
			f.shutOut(c, taken)
			continue
		}
		f.added[c.id] = kinds[c.kind]
		c.wants, c.there = map[string]bool{}, 0
		for _, s := range c.songs {
			to, _ := f.path(s)
			folder := albumFolder(to)
			c.wants[folder] = true
			if albumFolder(s.Path) == folder {
				c.there++
			}
		}
		named = append(named, c)
	}
	inTurn(named)
	for _, c := range named {
		if !take(taken, c) {
			f.shutOut(c, taken)
			delete(f.added, c.id)
		}
	}
	return f
}

// Doubles are the albums the patterns have no folder for, as another edition has
// it and not just another release of the same name, by the first of their
// artists. It reads no folder.
func (j *Job) Doubles(ctx context.Context) (store.Doubles, error) {
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	twice := map[string]string{}
	for _, lib := range libs {
		pattern, err := naming.Parse(lib.Pattern)
		if err != nil {
			return nil, err
		}
		all, err := j.store.SongsToName(ctx, lib.ID, nil)
		if err != nil {
			return nil, err
		}
		maps.Copy(twice, foldersFor(pattern, all, all).twice)
	}
	return j.store.ByFirstArtist(ctx, twice)
}

func inTurn(claims []*claim) {
	slices.SortStableFunc(claims, func(a, b *claim) int {
		first := 0
		if a.asked != b.asked {
			first = 1
			if a.asked {
				first = -1
			}
		}
		return cmp.Or(cmp.Compare(b.there, a.there), first, cmp.Compare(len(b.songs), len(a.songs)))
	})
}

// take gives an album its folders, all or none.
func take(taken map[string]*claim, c *claim) bool {
	for folder := range c.wants {
		if taken[folder] != nil {
			return false
		}
	}
	for folder := range c.wants {
		taken[folder] = c
	}
	return true
}

func (f allotted) shutOut(c *claim, taken map[string]*claim) {
	f.shut[c.id] = true
	if by := c.edition(taken); by != "" {
		f.twice[c.id] = by
	}
}

// edition is the album that has its folders, if that is the same one, or may be.
func (c *claim) edition(taken map[string]*claim) string {
	for _, folder := range slices.Sorted(maps.Keys(c.wants)) {
		if by := taken[folder]; by != nil && (by.group == "" || c.group == "" || by.group == c.group) {
			return by.id
		}
	}
	return ""
}

// toldApart: whoever has its folders is surely another release, of another
// type.
func (c *claim) toldApart(taken map[string]*claim) bool {
	if kinds[c.kind] == "" || c.group == "" {
		return false
	}
	for folder := range c.wants {
		if by := taken[folder]; by != nil && (by.group == "" || by.group == c.group || by.kind == "" || by.kind == c.kind) {
			return false
		}
	}
	return true
}

// path is where a song belongs, as Pattern.Path gives it.
func (f allotted) path(s store.NamedSong) (string, []string) {
	to, missing := f.pattern.Path(ValuesOf(s))
	added := f.added[s.AlbumID]
	if added == "" || len(missing) > 0 {
		return to, missing
	}
	dirs := scanner.AlbumFolders(path.Dir(to))
	folder := dirs[len(dirs)-1]
	return folder + added + strings.TrimPrefix(to, folder), nil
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
	editions := false
	share := foldersFor(pattern, songs, all)
	touched := map[string]bool{}
	for _, s := range songs {
		if to, missing := share.path(s); len(missing) == 0 && to+path.Ext(s.Path) != s.Path {
			touched[path.Dir(s.Path)], touched[path.Dir(to)] = true, true
		}
	}
	p.tree.read(ctx, touched)
	var waiting []wish
	for _, s := range songs {
		if err := ctx.Err(); err != nil {
			return PathPlan{}, err
		}
		to, missing := share.path(s)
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
		case share.shut[s.AlbumID] && albumFolder(s.Path) != albumFolder(to):
			p.stay(s.Path, StaysAlbum, path.Dir(to))
			editions = editions || share.twice[s.AlbumID] != ""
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
	numbered, stuck := 0, map[string]bool{}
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
		if again {
			continue
		}
		// One at a time, as the place it leaves may be another's.
		if i := p.nextToNumber(waiting, stuck); i >= 0 {
			w := waiting[i]
			again = true
			if to, found := p.numbered(w.to, w.song.Path); found {
				w.to = to
				place(w, false)
				numbered++
				waiting = slices.Delete(waiting, i, i+1)
			} else {
				stuck[w.song.ID] = true
			}
		}
	}
	for _, w := range waiting {
		if stuck[w.song.ID] {
			p.stay(w.song.Path, StaysTaken, w.to)
		} else {
			right, fits = append(right, w.song.Path), append(fits, w.song.ID)
		}
	}
	left, err := j.store.LeftBehind(ctx, lib.ID)
	if err != nil {
		return PathPlan{}, err
	}
	p.besides(right, left)
	return PathPlan{Moves: straight(p.moves), steps: p.moves, Stays: p.stays, Right: len(right), Fits: fits, Songs: len(songs), Editions: editions, Numbered: numbered}, nil
}

// maxNumber is where numbering names ends: that many songs of one name are
// none, and something else is in the way, a file in place of the folder say.
const maxNumber = 1000

// nextToNumber is a song that gets a number, -1 for none: rather one whose
// place is not that of a song still waiting to leave it.
func (p *planner) nextToNumber(waiting []wish, stuck map[string]bool) int {
	leaving := map[string]bool{}
	for _, w := range waiting {
		leaving[w.song.Path] = !isNumbered(w.song.Path, w.to) && !stuck[w.song.ID]
	}
	next := -1
	for i, w := range waiting {
		if !leaving[w.song.Path] {
			continue
		}
		if !p.comesFree(w.to, leaving) {
			return i
		}
		if next < 0 {
			next = i
		}
	}
	return next
}

// comesFree: only songs that are leaving are at a path.
func (p *planner) comesFree(to string, leaving map[string]bool) bool {
	if p.at[to] != "" && !leaving[to] {
		return false
	}
	for name := range p.tree.list(path.Dir(to)) {
		if strings.EqualFold(name, path.Base(to)) && !leaving[path.Join(path.Dir(to), name)] {
			return false
		}
	}
	return true
}

// numbered is a free name for a song whose place is taken, "name_1.ext" and on
// as for downloads and imports (fsmove.FreeName).
func (p *planner) numbered(to, from string) (string, bool) {
	for i := 1; i < maxNumber; i++ {
		if name := fmt.Sprintf("%s_%d%s", stem(to), i, path.Ext(to)); p.free(name, from) {
			return name, true
		}
	}
	return "", false
}

// isNumbered: a song has the name to with a number already. Whichever it is, it
// keeps that, or a gap would rename all behind it.
func isNumbered(at, to string) bool {
	number, is := strings.CutPrefix(stem(at), stem(to)+"_")
	return is && path.Ext(at) == path.Ext(to) && number != "" && number[0] != '0' && strings.Trim(number, "0123456789") == ""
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
