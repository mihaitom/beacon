package tagging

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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/naming"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// Files are moved to where their library's pattern (internal/naming) puts
// them, one by one: each is recorded before it moves and its song's path
// changes with it, so a stop in between leaves every song where the
// library says it is.

// Naming is which songs to move: a library's, or albums'.
type Naming struct {
	LibraryID int64
	Albums    []string
	// Name is what the history calls it.
	Name string
	// Token is the plan agreed to, as PreviewPaths gave it.
	Token string
}

// Why a file stays where it is.
const (
	StaysMissing = "missing" // a value the pattern needs; Detail names it
	StaysTaken   = "taken"   // another file is there, or a song that was
	StaysGone    = "gone"    // not on disk any more
	StaysLink    = "link"    // a symbolic link, which may point nowhere from elsewhere
	StaysDisk    = "disk"    // the folder lies on another disk
	StaysAlbum   = "album"   // another album has that folder, say another edition
)

// FileMove is a file to move, both paths below its library.
type FileMove struct {
	SongID    string // "" for a file beside the songs
	LibraryID int64
	Title     string
	From, To  string
	// skipped: an undo leaves it alone, To is "".
	skipped bool
	// album is a song's. with is the song or folder a file beside it moves
	// with: it stays when nothing of that could be moved.
	album, with string
	// aside: only out of the way, under a name of its own, until the file it
	// swaps places with has moved. origin is where such a one was before.
	aside  bool
	origin string
}

// Stays is a file the pattern has another place for that is not moved.
type Stays struct{ Path, Reason, Detail string }

// PathPlan is what a renaming would do.
type PathPlan struct {
	Moves []FileMove
	// steps are Moves as they are made, with those out of the way.
	steps []FileMove
	Stays []Stays
	// Right are the songs that are where they belong.
	Right int
	// Fits are their ids, of Songs looked at.
	Fits  []string
	Songs int
	Token string
}

// PreviewPaths moves nothing.
func (j *Job) PreviewPaths(ctx context.Context, n Naming) (PathPlan, error) {
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return PathPlan{}, err
	}
	var plan PathPlan
	for _, lib := range libs {
		if n.LibraryID != 0 && lib.ID != n.LibraryID {
			continue
		}
		songs, err := j.store.SongsToName(ctx, lib.ID, n.Albums)
		if err != nil {
			return PathPlan{}, err
		}
		if len(songs) == 0 {
			continue
		}
		if err := writable(lib); err != nil {
			return PathPlan{}, err
		}
		all := songs
		if len(n.Albums) > 0 {
			if all, err = j.store.SongsToName(ctx, lib.ID, nil); err != nil {
				return PathPlan{}, err
			}
		}
		p, err := j.planPaths(ctx, lib, songs, all)
		if err != nil {
			return PathPlan{}, err
		}
		plan.Moves = append(plan.Moves, p.Moves...)
		plan.steps = append(plan.steps, p.steps...)
		plan.Stays = append(plan.Stays, p.Stays...)
		plan.Right += p.Right
		plan.Fits = append(plan.Fits, p.Fits...)
		plan.Songs += p.Songs
	}
	sum := sha256.New()
	for _, m := range plan.Moves {
		fmt.Fprintf(sum, "%d\x00%s\x00%s\n", m.LibraryID, m.From, m.To)
	}
	plan.Token = hex.EncodeToString(sum.Sum(nil))
	return plan, nil
}

func writable(lib store.Library) error {
	if !ondisk.Reachable(lib.Path) {
		return &FileError{lib.Name, ondisk.ErrOutOfReach}
	}
	if ro, err := tagwrite.ReadOnly(lib.Path); err != nil || ro {
		return tagwrite.ErrReadOnly
	}
	return nil
}

// MovePaths starts what PreviewPaths planned, and refuses with
// tagwrite.ErrChanged when it would be something else by now.
// Planning ends with asked, the renaming itself with ctx.
func (j *Job) MovePaths(ctx, asked context.Context, guard Guard, n Naming) (string, error) {
	return j.begin(ctx, asked, guard, store.TagChange{Kind: store.TagSave, What: store.ChangePaths, Name: n.Name},
		func(c store.TagChange) (int, func(), error) {
			plan, err := j.PreviewPaths(asked, n)
			if err == nil && plan.Token != n.Token {
				err = tagwrite.ErrChanged
			}
			return j.moving(ctx, c, plan.steps, err)
		})
}

func (j *Job) moving(ctx context.Context, c store.TagChange, moves []FileMove, err error) (int, func(), error) {
	if err != nil {
		return 0, nil, err
	}
	total := 0
	for _, m := range moves {
		if !m.skipped {
			total++
		}
	}
	return total, func() { j.move(ctx, c.ID, moves, total) }, nil
}

// ValuesOf are a song's for its library's pattern.
func ValuesOf(s store.NamedSong) naming.Values {
	if s.Untitled {
		// Its title is the file's name, which would get longer every time.
		s.Title = ""
	}
	return naming.Values{
		naming.MainArtist:   cmp.Or(s.MainArtist, s.GroupedArtist, s.AlbumArtist),
		naming.AlbumArtist:  cmp.Or(s.GroupedArtist, s.AlbumArtist),
		naming.Artist:       s.Artist,
		naming.Album:        s.Album,
		naming.Version:      s.Version,
		naming.Year:         naming.Number(s.Year),
		naming.OriginalYear: naming.Number(s.OriginalYear),
		naming.Disc:         naming.Number(s.Disc),
		naming.Track:        naming.TrackNumber(s.Track),
		naming.Title:        s.Title,
		naming.Genre:        s.Genre,
		naming.Type:         s.ReleaseType,
		naming.Format:       strings.ToUpper(s.Suffix),
	}
}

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

// besides plans what is beside the songs, once their own moves are: what an
// earlier renaming left behind, then what is in the folders they leave. Each
// file then goes right after the last song of its folder, so that a stop
// halfway catches one album, not the covers of all.
func (p *planner) besides(right []string, left []store.LeftBehind) {
	songs := len(p.moves)
	last := map[string]int{} // by folder: the last move of a song out of it
	for i, m := range p.moves {
		if m.SongID != "" {
			for _, d := range scanner.AlbumFolders(path.Dir(m.From)) {
				last[d] = i
			}
		}
	}
	goes, arrived := p.targets()
	p.leftBehind(right, left, goes, arrived)
	p.rest(goes, arrived)

	// after is the move each one follows. One into a place another leaves
	// follows that one too, as planned.
	after := make([]int, len(p.moves))
	freed := map[string]int{}
	for i, m := range p.moves {
		after[i] = i
		if i >= songs {
			after[i] = -1
			if at, known := last[m.with]; known {
				after[i] = at
			}
			for to := strings.ToLower(m.To); to != "."; to = path.Dir(to) {
				if at, known := freed[to]; known {
					after[i] = max(after[i], at)
				}
			}
		}
		freed[strings.ToLower(m.From)] = after[i]
	}
	order := make([]int, len(p.moves))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(after[a], after[b]) })
	moves := make([]FileMove, len(order))
	for i, at := range order {
		moves[i] = p.moves[at]
	}
	p.moves = moves
}

// targets are the folders each folder's songs go to, and every path the
// plan has filled so far.
func (p *planner) targets() (goes map[string]map[string]bool, arrived map[string]bool) {
	goes, arrived = map[string]map[string]bool{}, map[string]bool{}
	albums := map[string]map[string]bool{}
	add := func(to map[string]map[string]bool, key, value string) {
		if to[key] == nil {
			to[key] = map[string]bool{}
		}
		to[key][value] = true
	}
	for _, m := range p.moves {
		arrived[m.To] = true
		if m.SongID != "" {
			add(goes, path.Dir(m.From), path.Dir(m.To))
			add(albums, path.Dir(m.From), m.album)
		}
	}
	// One album split into folders for its discs: what belongs to all of
	// them goes into the folder above.
	for d, to := range goes {
		if len(to) < 2 || len(albums[d]) != 1 {
			continue
		}
		up := map[string]bool{}
		for t := range to {
			if !scanner.IsDiscFolder(path.Base(t)) {
				t = "" // not a disc's: the files stay
			} else {
				t = path.Dir(t)
			}
			up[t] = true
		}
		if len(up) == 1 && !up[""] {
			goes[d] = up
		}
	}
	// What lies above the folders of an album's discs belongs to it too.
	above := map[string]map[string]bool{}
	for d, tos := range goes {
		up := path.Dir(d)
		if goes[up] != nil || !scanner.IsDiscFolder(path.Base(d)) {
			continue
		}
		for to := range tos {
			if scanner.IsDiscFolder(path.Base(to)) {
				to = path.Dir(to)
			}
			add(above, up, to)
		}
	}
	maps.Copy(goes, above)
	return goes, arrived
}

// leftBehind has files an earlier renaming did not get to follow their
// music, which has moved without them: right are the songs that are where
// they belong.
func (p *planner) leftBehind(right []string, left []store.LeftBehind, goes map[string]map[string]bool, arrived map[string]bool) {
	home, songs := map[string]bool{}, map[string]string{}
	for _, s := range right {
		songs[stem(s)] = stem(s)
		for _, d := range scanner.AlbumFolders(path.Dir(s)) {
			home[d] = true
		}
	}
	for _, m := range p.moves {
		if m.SongID != "" {
			songs[stem(cmp.Or(m.origin, m.From))] = stem(m.To)
		}
	}
	stays := map[string]bool{}
	for _, s := range p.stays {
		stays[s.Path] = true
	}
	for _, l := range left {
		if IsMusic(l.Path) || stays[l.Path] {
			continue
		}
		// Lyrics go to their song, whatever else is in the folder.
		if own, there := songOf(songs, l.To); there {
			with := ""
			if songs[own] != own {
				with = path.Dir(own)
			}
			p.moveBeside(l.Path, songs[own]+strings.TrimPrefix(l.To, own), with)
			continue
		}
		at := path.Dir(l.To)
		for at != "." && !home[at] && len(goes[at]) != 1 {
			at = path.Dir(at)
		}
		if at == "." {
			continue
		}
		below := strings.TrimPrefix(l.To, at)
		from, whole := strings.CutSuffix(l.Path, below)
		if !whole {
			from = path.Dir(l.Path)
		}
		// Unless there is music with it, which it may belong to instead.
		if p.tree.hasMusic(from, arrived) || !allGoTo(goes[from], at) {
			continue
		}
		to, with := at, ""
		if !home[at] {
			for t := range goes[at] {
				to, with = t, at
			}
		}
		p.moveBeside(l.Path, to+below, with)
	}
}

// songOf is the song a file is named after, both without extension.
func songOf(songs map[string]string, file string) (string, bool) {
	for name := stem(file); ; name = stem(name) {
		if _, there := songs[name]; there {
			return name, true
		}
		if path.Ext(name) == "" {
			return "", false
		}
	}
}

func allGoTo(goes map[string]bool, dir string) bool {
	for to := range goes {
		if to != dir && (path.Dir(to) != dir || !scanner.IsDiscFolder(path.Base(to))) {
			return false
		}
	}
	return true
}

// rest has what else is in an album's folder follow its songs: where all
// of its music goes to one folder, covers, booklets and scans go too.
func (p *planner) rest(goes map[string]map[string]bool, arrived map[string]bool) {
	// Not twice: lyrics that could not follow their song stay.
	done := maps.Clone(arrived)
	for _, m := range p.moves {
		done[m.To] = true
	}
	for _, s := range p.stays {
		done[s.Path] = true
	}
	for _, d := range slices.Sorted(maps.Keys(goes)) {
		if d == "." || len(goes[d]) != 1 || p.tree.hasMusic(d, arrived) {
			continue
		}
		for to := range goes[d] {
			if to == "." || to == d {
				continue
			}
			for _, f := range p.tree.files(d, func(sub string) bool { return sub == to || goes[sub] != nil }) {
				if !done[f] {
					p.moveBeside(f, path.Join(to, strings.TrimPrefix(f, d+"/")), d)
				}
			}
		}
	}
}

// planUndoPaths puts a renaming's files back, last first. One that has
// gone elsewhere since, or whose old place is taken, is left alone.
func (j *Job) planUndoPaths(ctx context.Context, id string) ([]FileMove, error) {
	files, err := j.store.TagChangeFiles(ctx, id)
	if err != nil {
		return nil, err
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	planners := map[int64]*planner{}
	folders := map[int64]map[string]bool{}
	for _, f := range files {
		if f.Written && f.ToPath != "" {
			if folders[f.LibraryID] == nil {
				folders[f.LibraryID] = map[string]bool{}
			}
			folders[f.LibraryID][path.Dir(f.Path)], folders[f.LibraryID][path.Dir(f.ToPath)] = true, true
		}
	}
	var out []FileMove
	for _, f := range slices.Backward(files) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !f.Written || f.ToPath == "" {
			continue
		}
		i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == f.LibraryID })
		if i < 0 {
			continue
		}
		p := planners[f.LibraryID]
		if p == nil {
			if err := writable(libs[i]); err != nil {
				return nil, err
			}
			if p, err = j.newPlanner(ctx, libs[i]); err != nil {
				return nil, err
			}
			planners[f.LibraryID] = p
			p.tree.read(ctx, folders[f.LibraryID])
		}
		m := FileMove{SongID: f.SongID, LibraryID: f.LibraryID, Title: f.Title, From: f.ToPath, To: f.Path}
		e, there := p.tree.entry(f.ToPath)
		// A song gone from the library since: its id is, and its file may be
		// anybody's.
		song := scanner.AudioSuffixes[suffixOf(f.ToPath)]
		if !there || !e.regular || song != (f.SongID != "") || p.at[f.ToPath] != f.SongID || !p.free(f.Path, f.ToPath) {
			m.To, m.skipped = "", true
		} else {
			p.move(m)
		}
		out = append(out, m)
	}
	return out, nil
}

// SkippedBeside: a file stayed because nothing it goes with was moved. The
// other reasons a renaming skips a file are the keys of errorKey.
const SkippedBeside = "beside"

// errStopped: the service was told to stop.
var errStopped = errors.New("stopped")

// folders are those of files, by library.
type folders map[int64]map[string]bool

func (f folders) add(library int64, file string) {
	if f[library] == nil {
		f[library] = map[string]bool{}
	}
	f[library][path.Dir(file)] = true
}

func (j *Job) move(ctx context.Context, id string, moves []FileMove, total int) {
	files := make([]store.TagChangeFile, len(moves))
	for i, m := range moves {
		files[i] = store.TagChangeFile{Position: i, SongID: m.SongID, LibraryID: m.LibraryID, Path: m.From, ToPath: m.To, Title: m.Title}
		if m.skipped {
			files[i].Skipped = []string{SkippedSong}
		}
	}
	if err := j.store.PlanTagChange(ctx, id, files); err != nil {
		j.end(ctx, id, store.TagFailed, err)
		return
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		j.end(ctx, id, store.TagFailed, err)
		return
	}
	byID := map[int64]store.Library{}
	for _, l := range libs {
		byID[l.ID] = l
	}
	done, tried, failure := 0, 0, error(nil)
	// skip leaves one file where it is, for the others to go on. The first
	// reason is the one the change is ended with.
	skip := func(f store.TagChangeFile, reason string) error {
		tried++
		j.setProgress(id, &Progress{Done: tried, Total: total})
		return j.store.TagFileSkipped(context.WithoutCancel(ctx), id, f.Position, reason)
	}
	type place struct {
		library int64
		path    string
	}
	moved := map[place]bool{}
	places := map[int64]*newPlaces{}
	arrived, left := folders{}, folders{}
	for i, f := range files {
		if f.ToPath == "" {
			continue
		}
		if ctx.Err() != nil {
			failure = &FileError{f.Path, errStopped}
			break
		}
		if with := moves[i].with; with != "" && !moved[place{f.LibraryID, with}] {
			if err := skip(f, SkippedBeside); err != nil {
				failure = err
				break
			}
			continue
		}
		lib := byID[f.LibraryID]
		if places[lib.ID] == nil {
			places[lib.ID] = newFolders(lib.Path)
		}
		if err := places[lib.ID].move(f.Path, f.ToPath); err != nil {
			// Not this file but all of them: no use going on.
			if whole := writable(lib); whole != nil {
				failure = &FileError{f.Path, whole}
				break
			}
			removeEmpty(lib.Path, path.Dir(f.ToPath)) // made for nothing
			j.log.Warn("a file not renamed", "change", id, "file", f.Path, "err", err)
			if failure == nil {
				failure = &FileError{f.Path, err}
			}
			if err := skip(f, errorKey(err)); err != nil {
				failure = err
				break
			}
			continue
		}
		if f.SongID != "" {
			moved[place{f.LibraryID, f.Path}] = true
			for _, d := range scanner.AlbumFolders(path.Dir(f.Path)) {
				moved[place{f.LibraryID, d}] = true
			}
		}
		arrived.add(f.LibraryID, f.ToPath)
		left.add(f.LibraryID, f.Path)
		done++
		tried++
		if err := j.store.FileMoved(context.WithoutCancel(ctx), id, f); err != nil {
			failure = fmt.Errorf("%w: %w", errUnrecorded, err)
			break
		}
		j.setProgress(id, &Progress{Done: tried, Total: total})
	}
	for lib, dirs := range left {
		for d := range dirs {
			removeEmpty(byID[lib].Path, d)
		}
	}
	for _, lib := range libs {
		if len(arrived[lib.ID]) == 0 {
			continue
		}
		dirs := []string{}
		for _, some := range []map[string]bool{arrived[lib.ID], left[lib.ID]} {
			for d := range some {
				if fi, err := os.Stat(ondisk.Path(lib.Path, d)); err == nil && fi.IsDir() && !slices.Contains(dirs, d) {
					dirs = append(dirs, d)
				}
			}
		}
		if err := j.regroup(ctx, lib, dirs); err != nil {
			// The next scan finds the covers.
			j.log.Warn("albums not read again after renaming", "err", err)
		}
	}
	switch {
	case errors.Is(failure, errUnrecorded):
		j.log.Error("a moved file is not in the history", "change", id, "err", failure)
		if err := j.settle(context.WithoutCancel(ctx), id); err != nil {
			j.log.Error("a renaming not settled", "change", id, "err", err)
		}
	case failure == nil:
		j.log.Info("files renamed", "change", id, "files", done)
		j.end(ctx, id, store.TagDone, nil)
	case done > 0:
		j.end(ctx, id, store.TagPartial, failure)
	default:
		j.end(ctx, id, store.TagFailed, failure)
	}
}

// moveFile moves a file within a library. Folders on the way are made like
// the one it comes from, so that whoever could write there still can.
func moveFile(root, from, to string) error {
	return newFolders(root).move(from, to)
}

// newPlaces finds where files go below a library, reading each folder on
// the way once: ondisk.Path reads the one above a new folder every time,
// which on a share with thousands of artists takes longer than the move.
type newPlaces struct {
	root  string
	dirs  map[string]string            // on disk in full
	names map[string]map[string]string // by folder: as on disk, by composed name
}

func newFolders(root string) *newPlaces {
	return &newPlaces{root: root, dirs: map[string]string{".": root}, names: map[string]map[string]string{}}
}

// dir fails when a folder on the way cannot be read: made anyway, it could
// be a second one beside one written in another Unicode form.
func (n *newPlaces) dir(rel string) (string, error) {
	if abs, known := n.dirs[rel]; known {
		return abs, nil
	}
	up, name := path.Dir(rel), path.Base(rel)
	above, err := n.dir(up)
	if err != nil {
		return "", err
	}
	if n.names[up] == nil {
		entries, err := os.ReadDir(above)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		n.names[up] = map[string]string{}
		for _, e := range entries {
			composed := tags.NFC(e.Name())
			if _, there := n.names[up][composed]; !there || e.Name() == composed {
				n.names[up][composed] = e.Name()
			}
		}
	}
	if there, known := n.names[up][name]; known {
		name = there
	}
	n.dirs[rel] = filepath.Join(above, name)
	return n.dirs[rel], nil
}

func (n *newPlaces) move(from, to string) error {
	src := ondisk.Path(n.root, from)
	dir, err := n.dir(path.Dir(to))
	if err != nil {
		return err
	}
	dst := filepath.Join(dir, path.Base(to))
	if !ascii(path.Base(to)) {
		// One there in another Unicode form is in the way too.
		dst = ondisk.Path(dir, path.Base(to))
	}
	mode := os.FileMode(0o755)
	if fi, err := os.Stat(filepath.Dir(src)); err == nil {
		mode = fi.Mode().Perm() | 0o700
	}
	if err := fsmove.MakeDirsAs(filepath.Dir(dst), mode); err != nil {
		return err
	}
	if fsmove.CaseOnly(src, dst) {
		return fsmove.Recase(src, dst)
	}
	return fsmove.Rename(src, dst)
}

func ascii(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf })
}

// RemoveEmpty removes folders nothing is left in, for whoever moved files out
// of dir below root.
func RemoveEmpty(root, dir string) { removeEmpty(root, dir) }

// removeEmpty removes a folder and those above it as long as nothing is in
// them, never the library's own.
func removeEmpty(root, dir string) {
	for ; dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		abs := ondisk.Path(root, dir)
		entries, err := os.ReadDir(abs)
		if errors.Is(err, os.ErrNotExist) {
			continue // removed on the way up from another
		}
		// Rmdir, which takes a folder only, and only an empty one.
		if err != nil || len(entries) > 0 || syscall.Rmdir(abs) != nil {
			return
		}
	}
}

// hasMoved: a file recorded for moving is at its new place and gone from
// the old one.
func hasMoved(root string, f store.TagChangeFile) bool {
	if fsmove.CaseOnly(f.Path, f.ToPath) {
		// Either name may find the file: what counts is how it is written.
		names := namesIn(ondisk.Path(root, path.Dir(f.ToPath)))
		_, from := names[path.Base(f.Path)]
		_, to := names[path.Base(f.ToPath)]
		return to && !from
	}
	_, from := os.Lstat(ondisk.Path(root, f.Path))
	_, to := os.Lstat(ondisk.Path(root, f.ToPath))
	return errors.Is(from, os.ErrNotExist) && to == nil
}

func stem(p string) string { return strings.TrimSuffix(p, path.Ext(p)) }

func suffixOf(p string) string { return strings.ToLower(strings.TrimPrefix(path.Ext(p), ".")) }

// tree is a library's folders as they are on disk, each listed once when
// first asked for, and changed along with the plan.
type tree struct {
	root string
	dirs map[string]map[string]entry
	dev  map[string]uint64
	// one: whether two names in different case are one (is).
	one map[[2]string]bool
}

type entry struct{ dir, regular bool }

func newTree(root string) *tree {
	return &tree{root: root, dirs: map[string]map[string]entry{}, dev: map[string]uint64{}, one: map[[2]string]bool{}}
}

// list is a folder's names, composed; nil where there is none.
func (t *tree) list(dir string) map[string]entry {
	if names, listed := t.dirs[dir]; listed {
		return names
	}
	if dir != "." {
		if e, there := t.list(path.Dir(dir))[path.Base(dir)]; !there || !e.dir {
			t.dirs[dir] = nil
			return nil
		}
	}
	names := namesIn(ondisk.Path(t.root, dir))
	t.dirs[dir] = names
	return names
}

func namesIn(abs string) map[string]entry {
	names := map[string]entry{}
	entries, _ := os.ReadDir(abs)
	for _, e := range entries {
		names[tags.NFC(e.Name())] = entry{dir: e.IsDir(), regular: e.Type().IsRegular()}
	}
	return names
}

func (t *tree) entry(rel string) (entry, bool) {
	e, there := t.list(path.Dir(rel))[path.Base(rel)]
	return e, there
}

// folded is the name among names that differs from name in case at most.
func folded(names map[string]entry, name string) (string, bool) {
	if _, there := names[name]; there {
		return name, true
	}
	found := ""
	for n := range names {
		if strings.EqualFold(n, name) && (found == "" || n < found) {
			found = n
		}
	}
	return found, found != ""
}

// spelled is rel with its folders written as those there are, where the
// disk or the plan has them in another case only: on many shares they are
// the same folder.
func (t *tree) spelled(rel string) string {
	dir := path.Dir(rel)
	if dir == "." {
		return rel
	}
	at := "."
	for _, part := range strings.Split(dir, "/") {
		names := t.list(at)
		if name, there := folded(names, part); there && names[name].dir && t.is(path.Join(at, part), path.Join(at, name)) {
			part = name
		}
		at = path.Join(at, part)
	}
	return path.Join(at, path.Base(rel))
}

// Spelled is a new file's path below root, with its folders written as those
// there are.
func Spelled(root, rel string) string { return newTree(root).spelled(rel) }

// is says whether the names rel and there, which differ in case, are one
// on disk. A folder only planned so far takes them as one.
func (t *tree) is(rel, there string) bool {
	if rel == there {
		return true
	}
	key := [2]string{rel, there}
	if one, known := t.one[key]; known {
		return one
	}
	one := t.compare(rel, there)
	t.one[key] = one
	return one
}

// compare does not go by the inodes: an SMB mount may make them up, another
// one for each way to write the name.
func (t *tree) compare(rel, there string) bool {
	if _, err := lstat(ondisk.Path(t.root, there)); err != nil {
		return true
	}
	if _, listed := t.entry(rel); listed {
		return false // both are there
	}
	_, err := lstat(filepath.Join(ondisk.Path(t.root, path.Dir(there)), path.Base(rel)))
	return err == nil
}

// lstat finds a file by its name in another case too where the disk does; a
// test puts such a disk in its place.
var lstat = os.Lstat

// taken: a file or folder other than from is at rel, in whatever case.
func (t *tree) taken(rel, from string) bool {
	at := path.Dir(rel)
	for d := at; d != "."; d = path.Dir(d) {
		// A file where a folder has to be.
		if e, there := t.entry(d); there && !e.dir {
			return true
		}
	}
	for name := range t.list(at) {
		if strings.EqualFold(name, path.Base(rel)) && path.Join(at, name) != from {
			return true
		}
	}
	return false
}

func (t *tree) move(from, to string) {
	delete(t.list(path.Dir(from)), path.Base(from))
	for d := path.Dir(to); d != "."; d = path.Dir(d) {
		if t.list(d) == nil {
			t.dirs[d] = map[string]entry{}
		}
		t.list(path.Dir(d)) // listed before the folder is added to it
	}
	for d := path.Dir(to); d != "."; d = path.Dir(d) {
		if up := path.Dir(d); t.dirs[up] != nil {
			t.dirs[up][path.Base(d)] = entry{dir: true}
		}
	}
	t.list(path.Dir(to))[path.Base(to)] = entry{regular: true}
}

// beside are the files that go with a song, named like it: "01 Song.lrc",
// "01 Song.en.lrc". One that fits several songs goes with the longest name.
func (t *tree) beside(song string) []string {
	dir, own := path.Dir(song), stem(path.Base(song))
	names := t.list(dir)
	var out []string
	for name, e := range names {
		if e.dir || !strings.HasPrefix(name, own+".") || scanner.AudioSuffixes[suffixOf(name)] {
			continue
		}
		closer := false
		for other, o := range names {
			if s := stem(other); !o.dir && scanner.AudioSuffixes[suffixOf(other)] && len(s) > len(own) && strings.HasPrefix(name, s+".") {
				closer = true
			}
		}
		if !closer {
			out = append(out, path.Join(dir, name))
		}
	}
	slices.Sort(out)
	return out
}

// hasMusic: a folder still holds music besides what the plan brings there.
func (t *tree) hasMusic(dir string, arrived map[string]bool) bool {
	for name, e := range t.list(dir) {
		p := path.Join(dir, name)
		if e.dir {
			if !scanner.SkipDir(name) && t.hasMusic(p, arrived) {
				return true
			}
		} else if !arrived[p] && IsMusic(name) {
			return true
		}
	}
	return false
}

// IsMusic takes in what the scanner does not read: such a file stays, and
// what is beside it is as much its own.
func IsMusic(name string) bool {
	switch s := suffixOf(name); s {
	case "dff", "tak", "tta", "shn", "mka", "mkv", "avi":
		return true
	default:
		return scanner.AudioSuffixes[s]
	}
}

// files are those below a folder, apart from the folders left out and what
// Beacon keeps for itself.
func (t *tree) files(dir string, leftOut func(string) bool) []string {
	var out []string
	for name, e := range t.list(dir) {
		p := path.Join(dir, name)
		switch {
		case strings.HasPrefix(name, ".beacon-") || (e.dir && leftOut(p)):
		case e.dir && !scanner.SkipDir(name):
			out = append(out, t.files(p, leftOut)...)
		case !e.dir:
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// device is the disk a folder is on, or will be.
func (t *tree) device(dir string) uint64 {
	if d, known := t.dev[dir]; known {
		return d
	}
	var d uint64
	// Not looked for on disk where the tree has nothing: that reads the
	// whole folder above it, for every new one. A link to a folder is no
	// folder to the tree, but can lead to another disk.
	if _, there := t.entry(dir); there || dir == "." {
		d = deviceAt(ondisk.Path(t.root, dir))
	}
	if d == 0 && dir != "." {
		d = t.device(path.Dir(dir))
	}
	t.dev[dir] = d
	return d
}

func deviceAt(abs string) uint64 {
	if fi, err := os.Stat(abs); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			return uint64(st.Dev)
		}
	}
	return 0
}

// readers is how many folders are read at once: over a network share most
// of the time is waiting.
const readers = 16

// read lists folders and those above them ahead of time, several at once.
func (t *tree) read(ctx context.Context, dirs map[string]bool) {
	levels := map[int]map[string]bool{}
	for dir := range dirs {
		for d := dir; d != "."; d = path.Dir(d) {
			depth := strings.Count(d, "/")
			if levels[depth] == nil {
				levels[depth] = map[string]bool{}
			}
			levels[depth][d] = true
		}
	}
	for _, depth := range slices.Sorted(maps.Keys(levels)) {
		var wanted []string
		for d := range levels[depth] {
			if _, listed := t.dirs[d]; listed {
				continue
			}
			if e, there := t.entry(d); there && e.dir {
				wanted = append(wanted, d)
			}
		}
		names, devs := make([]map[string]entry, len(wanted)), make([]uint64, len(wanted))
		var next atomic.Int64
		var wg sync.WaitGroup
		for range min(readers, len(wanted)) {
			wg.Go(func() {
				for ctx.Err() == nil {
					i := int(next.Add(1)) - 1
					if i >= len(wanted) {
						return
					}
					abs := ondisk.Path(t.root, wanted[i])
					names[i], devs[i] = namesIn(abs), deviceAt(abs)
				}
			})
		}
		wg.Wait()
		if ctx.Err() != nil {
			return
		}
		for i, d := range wanted {
			t.dirs[d] = names[i]
			if devs[i] != 0 {
				t.dev[d] = devs[i]
			}
		}
	}
}
