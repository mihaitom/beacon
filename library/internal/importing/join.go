package importing

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/albumparts"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// An album whose songs came in several folders is shown and taken in as one:
// where a library would make one album of them by their tags (albumparts), a
// release proves it, or somebody said so. Its parts stay albums of their own
// inside it, so that it can be taken apart, and joined anew when another
// part arrives.

// ErrOverlap: albums to be joined have a song, or a number, in common.
var ErrOverlap = errors.New("the albums have songs in common")

// Akin is an album another one may belong with.
type Akin struct {
	ID     string
	Name   string
	Folder string
}

// each are the albums of the single folders it is made of.
func (a *Album) each() []*Album {
	if a.parts != nil {
		return a.parts
	}
	return []*Album{a}
}

// verdict is what was answered about parts asked for together. It holds for
// their files as they were: those are in its key.
type verdict struct {
	parts []string // ids
	joins bool
	match *Match
	// tries is how often there was no answer yet, the last time at.
	tries int
	at    time.Time
}

func (v *verdict) answered() bool { return v != nil && v.tries == 0 }

// triesTogether is how often parts are asked for together in vain before
// they are asked for each on its own meanwhile.
const triesTogether = 3

// keyOf stands for parts with the files they have.
func keyOf(parts []*Album) string {
	of := make([]string, len(parts))
	for i, p := range parts {
		of[i] = p.ID + p.files
	}
	slices.Sort(of)
	return idOf(of...)
}

type pair [2]string

func pairOf(a, b string) pair { return pair{min(a, b), max(a, b)} }

// pairs calls f for every two.
func pairs(parts []*Album, f func(a, b *Album)) {
	for i, a := range parts {
		for _, b := range parts[i+1:] {
			f(a, b)
		}
	}
}

func (j *Job) apart(a, b string) bool {
	joined, said := j.decided[pairOf(a, b)]
	return said && !joined
}

// ── what an album is compared by ────────────────────────────────────────────

var discNumber = regexp.MustCompile(`(?i)\b(?:cd|dis[ck])\s*(\d{1,3})\b`)

// discNamed is the disc a name speaks of, 0 for none.
func discNamed(names ...string) int {
	for _, n := range names {
		if m := discNumber.FindStringSubmatch(n); m != nil {
			disc, _ := strconv.Atoi(m[1])
			return disc
		}
	}
	return 0
}

// bareName is an album's name as a folder's is read (NamedByFolder), to
// compare the two.
func bareName(name string) string {
	if bare := strings.TrimSpace(inBrackets.ReplaceAllString(name, " ")); bare != "" {
		name = bare
	}
	return tags.Fold(albumparts.WithoutDisc(name))
}

// compared works out what an album is compared by, once for its files.
func (a *Album) compared() {
	p := albumparts.Part{ID: a.ID, Name: albumparts.WithoutDisc(a.Name)}
	a.bare = bareName(a.Name)
	var credits, versions, releases, groups []string
	var artists [][]string
	byID := map[string]string{}
	names := map[string][]string{}
	tagged := true // every song says what album it is on, and all the same
	for _, s := range a.songs {
		t := s.track
		p.Songs = append(p.Songs, albumparts.Song{Disc: cmp.Or(t.Disc, discNamed(t.Album, path.Base(s.dir()))), Track: t.Track, Side: t.TrackSide,
			Title: cmp.Or(t.Title, leadingNumber.ReplaceAllString(stem(path.Base(s.shown)), "")), Duration: s.Duration})
		if s.Locked == tagging.LockedUnreadable {
			continue
		}
		tagged = tagged && t.Album != "" && tags.Fold(t.Album) == tags.Fold(p.Name)
		credit := t.DisplayAlbumArtist
		if t.Compilation {
			credit = tags.VariousArtists // as the library groups it
		}
		credits, versions = append(credits, credit), append(versions, t.AlbumVersion)
		releases, groups = append(releases, strings.ToLower(t.MBAlbumID)), append(groups, strings.ToLower(t.MBReleaseGroupID))
		artists = append(artists, tags.Names(t.Artists))
		byID[credit] = cmp.Or(byID[credit], t.AlbumArtistByID())
		names[credit] = tags.Names(t.AlbumArtists)
	}
	credit := mostCommon(credits)
	p.Artist = cmp.Or(tags.MainArtist(credit, byID[credit], names[credit], artists), a.Artist)
	p.Credit, p.Version = credit, mostCommon(versions)
	most := 0
	for _, c := range credits {
		if tags.Fold(c) == tags.Fold(credit) {
			most++
		}
	}
	p.Various = tags.Fold(credit) == tags.Fold(tags.VariousArtists) || (credit != "" && 2*most <= len(credits))
	var all bool
	p.Release, all = agreed(releases)
	p.OwnRelease = all && p.Release != ""
	p.Group, _ = agreed(groups)
	if !tagged || !alike(credits) || !alike(versions) || (p.Release == "" && slices.ContainsFunc(releases, func(r string) bool { return r != "" })) ||
		(p.Release != "" && !all) {
		p.Credit = uncertain(a.ID)
	}
	a.part = &p
	if !p.Various && tags.Fold(p.Name) != "" && tags.Fold(p.Artist) != "" {
		a.near = tags.Fold(p.Artist) + "\x1f" + tags.Fold(p.Name)
	}
}

// uncertain is a credit no other album has: a library would not make one
// album of songs like these by their tags.
func uncertain(id string) string { return "\x00" + id }

// agreed is the one value there is among them, "" for several; all says that
// each has it.
func agreed(values []string) (one string, all bool) {
	all = true
	for _, v := range values {
		switch {
		case v == "":
			all = false
		case one == "":
			one = v
		case v != one:
			return "", false
		}
	}
	return one, all
}

func alike(values []string) bool {
	return !slices.ContainsFunc(values, func(v string) bool { return tags.Fold(v) != tags.Fold(values[0]) })
}

// asPart has what was found for it besides what its tags say.
func (a *Album) asPart() albumparts.Part {
	p := *a.part
	p.Release, p.Group = cmp.Or(p.Release, a.found.ID), cmp.Or(p.Group, a.found.ReleaseGroup)
	return p
}

// withFound is the album with the release found for it, for its parts too
// unless one names another album than that is.
func (a *Album) withFound(r release) *Album {
	next := *a
	next.found = r
	if slices.ContainsFunc(a.parts, func(p *Album) bool {
		return p.part.Group != "" && r.ReleaseGroup != "" && p.part.Group != r.ReleaseGroup
	}) {
		return &next
	}
	next.parts = nil
	for _, p := range a.parts {
		next.parts = append(next.parts, p.withFound(r))
	}
	return &next
}

// asOne are parts already joined, to be compared with others.
func asOne(id string, parts []*Album) albumparts.Part {
	if len(parts) == 1 {
		p := parts[0].asPart()
		p.ID = id
		return p
	}
	var out albumparts.Part
	var songs []albumparts.Song
	var releases, groups, credits, versions []string
	own := true
	for _, a := range parts {
		p := a.asPart()
		if len(p.Songs) > len(out.Songs) || out.ID == "" {
			out = p
		}
		songs = append(songs, p.Songs...)
		releases, groups = append(releases, p.Release), append(groups, p.Group)
		credits, versions = append(credits, p.Credit), append(versions, p.Version)
		own = own && p.OwnRelease
	}
	out.ID, out.Songs = id, songs
	var all bool
	out.Release, all = agreed(releases)
	out.OwnRelease = own && all
	out.Group, _ = agreed(groups)
	if !alike(credits) || !alike(versions) {
		out.Credit = uncertain(id)
	}
	return out
}

func overlapping(a, b *Album) bool {
	// Of one name, only songs in common keep two apart.
	named := func(id string, a *Album) albumparts.Part {
		return albumparts.Part{ID: id, Name: "x", Artist: "x", Songs: a.part.Songs}
	}
	return len(albumparts.Unions([]albumparts.Part{named("a", a), named("b", b)}, func(string, string) bool { return false })) == 0
}

// ── which belong together ───────────────────────────────────────────────────

// grouping is how albums that have something in common belong together, by
// the ids of their parts.
type grouping struct {
	joined [][]string
	maybe  []maybe
}

// maybe are albums that look like one, which a release has to show.
type maybe struct {
	key    string
	albums [][]string
}

// groupingOf works it out for these parts; kept, for comparing songs takes
// its time and hardly any of thousands change between two answers.
func (j *Job) groupingOf(parts []*Album, kept map[string]*grouping) *grouping {
	slices.SortFunc(parts, func(a, b *Album) int { return strings.Compare(a.ID, b.ID) })
	of := make([]string, 0, 5*len(parts)+1)
	of = append(of, strconv.Itoa(j.decisions))
	for _, p := range parts {
		of = append(of, p.ID, p.files, p.found.ID, p.found.ReleaseGroup, j.proven[p.ID])
	}
	sign := strings.Join(of, "\x00")
	g := j.groupings[sign]
	if g == nil {
		g = j.grouped(parts)
	}
	kept[sign] = g
	return g
}

func (j *Job) grouped(parts []*Album) *grouping {
	at := map[string]*Album{}
	for _, p := range parts {
		at[p.ID] = p
	}
	units := j.saidOrProven(parts, at)
	apart := func(a, b string) bool {
		for _, x := range units[number(a)] {
			for _, y := range units[number(b)] {
				if j.apart(x.ID, y.ID) {
					return true
				}
			}
		}
		return false
	}
	as := make([]albumparts.Part, len(units))
	for i, u := range units {
		as[i] = asOne(strconv.Itoa(i), u)
	}
	out := &grouping{}
	merged := make([]bool, len(units))
	merge := func(ids []string) []*Album {
		var one []*Album
		for _, id := range ids {
			merged[number(id)] = true
			one = append(one, units[number(id)]...)
		}
		out.joined = append(out.joined, idsOf(one))
		return one
	}
	for _, u := range albumparts.Unions(as, apart) {
		if u.Certain {
			merge(u.Parts)
			continue
		}
		var all []*Album
		var in []albumparts.Part
		for _, id := range u.Parts {
			all = append(all, units[number(id)]...)
			in = append(in, as[number(id)])
		}
		m := maybe{key: keyOf(all)}
		if v := j.verdicts[m.key]; v.answered() && v.joins {
			// Shown already, before another part came and went.
			for _, p := range all {
				j.proven[p.ID] = m.key
			}
			merge(u.Parts)
			continue
		}
		// Some of them may be one album without asking.
		if len(in) > 2 {
			for _, sure := range albumparts.Unions(in, func(a, b string) bool {
				two := albumparts.Unions([]albumparts.Part{as[number(a)], as[number(b)]}, apart)
				return len(two) == 0 || !two[0].Certain
			}) {
				m.albums = append(m.albums, idsOf(merge(sure.Parts)))
			}
		}
		for _, id := range u.Parts {
			if !merged[number(id)] {
				m.albums = append(m.albums, idsOf(units[number(id)]))
			}
		}
		out.maybe = append(out.maybe, m)
	}
	for i, u := range units {
		if !merged[i] && len(u) > 1 {
			out.joined = append(out.joined, idsOf(u))
		}
	}
	return out
}

func number(id string) int { n, _ := strconv.Atoi(id); return n }

func idsOf(parts []*Album) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = p.ID
	}
	return out
}

// saidOrProven has those joined that somebody joined, then those a release
// has shown to be one album.
func (j *Job) saidOrProven(parts []*Album, at map[string]*Album) [][]*Album {
	var units [][]*Album
	for _, p := range parts {
		i := slices.IndexFunc(units, func(u []*Album) bool {
			// Their files may have changed since.
			return slices.ContainsFunc(u, func(o *Album) bool { return j.decided[pairOf(o.ID, p.ID)] }) &&
				!slices.ContainsFunc(u, func(o *Album) bool { return j.apart(o.ID, p.ID) || overlapping(o, p) })
		})
		if i < 0 {
			units = append(units, []*Album{p})
		} else {
			units[i] = append(units[i], p)
		}
	}
	done := map[string]bool{}
	for _, p := range parts {
		key := j.proven[p.ID]
		if key == "" || done[key] {
			continue
		}
		done[key] = true
		ids := j.verdicts[key].parts
		var all []*Album
		for _, id := range ids {
			if o := at[id]; o != nil {
				all = append(all, o)
			}
		}
		holds := len(all) == len(ids) && keyOf(all) == key
		pairs(all, func(a, b *Album) { holds = holds && !j.apart(a.ID, b.ID) })
		var others [][]*Album
		for _, u := range units {
			within := 0
			for _, o := range u {
				if slices.Contains(ids, o.ID) {
					within++
				}
			}
			if within == 0 {
				others = append(others, u)
			}
			holds = holds && (within == 0 || within == len(u))
		}
		if holds {
			units = append(others, all)
		}
	}
	return units
}

// arrange makes one album of those that belong together and parts of those
// that do not any more, of the albums that are Ready. was are the albums
// before, whose matches hold on. With j.mu held.
func (j *Job) arrange(was map[string]*Album) {
	next := make(map[string]*Album, len(j.albums))
	var parts []*Album
	unread := map[string][]string{} // artists by album, "" for not known
	for id, a := range j.albums {
		if a.State == Ready {
			parts = append(parts, a.each()...)
			continue
		}
		next[id] = a
		// One that has long stopped growing is no reason to wait.
		if a.State == Reading || (a.State == Arriving && j.now().Sub(a.grown) < holdFor) {
			if a.bare != "" {
				unread[a.bare] = append(unread[a.bare], tags.Fold(a.Artist))
			}
		}
	}
	kept := map[string]*grouping{}
	j.maybes = nil
	at := make(map[string]*Album, len(parts)) // the album each part is in
	var maybes []maybe
	for _, near := range related(parts, j.decided) {
		if len(near) == 1 {
			next[near[0].ID], at[near[0].ID] = near[0], near[0]
			continue
		}
		g := j.groupingOf(near, kept)
		byID := map[string]*Album{}
		for _, p := range near {
			byID[p.ID] = p
		}
		for _, ids := range g.joined {
			one := make([]*Album, len(ids))
			for i, id := range ids {
				one[i] = byID[id]
			}
			a := j.join(one, was)
			next[a.ID] = a
			for _, id := range ids {
				at[id] = a
			}
		}
		for _, p := range near {
			if at[p.ID] == nil {
				next[p.ID], at[p.ID] = p, p
			}
		}
		maybes = append(maybes, g.maybe...)
	}
	j.groupings = kept

	akin, held := map[string][]Akin{}, map[string]bool{}
	for _, m := range maybes {
		v := j.verdicts[m.key]
		var all []*Album
		for _, ids := range m.albums {
			all = append(all, at[ids[0]])
		}
		if !v.answered() {
			j.maybes = append(j.maybes, inquiry{key: m.key, albums: all})
			for _, a := range all {
				held[a.ID] = v == nil || v.tries < triesTogether
			}
			continue
		}
		for _, a := range all {
			for _, o := range all {
				if o != a {
					akin[a.ID] = append(akin[a.ID], Akin{ID: o.ID, Name: o.Name, Folder: o.Folder})
				}
			}
		}
	}
	for id, a := range next {
		if a.State != Ready {
			continue
		}
		if len(unread) > 0 && slices.ContainsFunc(a.each(), func(p *Album) bool { return p.like(unread[p.bare]) }) {
			held[id] = true
			j.maybes = slices.DeleteFunc(j.maybes, func(q inquiry) bool {
				return slices.ContainsFunc(q.albums, func(o *Album) bool { return o.ID == id })
			})
		}
		if !slices.Equal(a.Akin, akin[id]) {
			changed := *a
			changed.Akin = akin[id]
			next[id] = &changed
		}
	}
	j.albums, j.held = next, held
}

// holdFor is how long after its last file a folder that is not complete has
// albums of its name wait for it: a download may have been given up.
const holdFor = time.Hour

// like: one of these artists may be the album's.
func (a *Album) like(artists []string) bool {
	return slices.ContainsFunc(artists, func(artist string) bool {
		return artist == "" || a.Artist == "" || artist == tags.Fold(a.Artist) || artist == tags.Fold(a.part.Artist)
	})
}

// related sorts parts into those with a name, a release or a decision in
// common; all others need not be compared.
func related(parts []*Album, decided map[pair]bool) [][]*Album {
	up := make([]int, len(parts))
	for i := range up {
		up[i] = i
	}
	var top func(int) int
	top = func(i int) int {
		if up[i] != i {
			up[i] = top(up[i])
		}
		return up[i]
	}
	type mark struct{ kind, value string }
	first := make(map[mark]int, 2*len(parts))
	link := func(i int, kind, value string) {
		if value == "" {
			return
		}
		if o, there := first[mark{kind, value}]; there {
			up[top(i)] = top(o)
		} else {
			first[mark{kind, value}] = i
		}
	}
	for i, p := range parts {
		link(i, "name", p.near)
		link(i, "release", cmp.Or(p.part.Release, p.found.ID))
		link(i, "group", cmp.Or(p.part.Group, p.found.ReleaseGroup))
	}
	if len(decided) > 0 {
		at := make(map[string]int, len(parts))
		for i, p := range parts {
			at[p.ID] = i
		}
		for two, joined := range decided {
			a, hasA := at[two[0]]
			b, hasB := at[two[1]]
			if joined && hasA && hasB {
				up[top(a)] = top(b)
			}
		}
	}
	by := make(map[int]int, len(parts))
	out := make([][]*Album, 0, len(parts))
	for i, p := range parts {
		t := top(i)
		n, there := by[t]
		if !there {
			n = len(out)
			by[t] = n
			out = append(out, nil)
		}
		out[n] = append(out[n], p)
	}
	return out
}

// join is one album of several, as it was before where its files are the
// same.
func (j *Job) join(parts []*Album, was map[string]*Album) *Album {
	slices.SortFunc(parts, func(a, b *Album) int { return cmp.Or(strings.Compare(a.Folder, b.Folder), strings.Compare(a.ID, b.ID)) })
	id := joinedID(parts)
	old := was[id]
	same := old != nil && old.State == Ready && slices.Equal(old.parts, parts)
	key := ""
	if same {
		key = old.key
	} else {
		key = keyOf(parts)
	}
	v := j.verdicts[key]
	said := false
	pairs(parts, func(a, b *Album) { said = said || j.decided[pairOf(a.ID, b.ID)] })
	proven := v.answered() && v.joins
	if same && old.said == said && (!proven || old.Match == v.match) {
		return old
	}
	a := joinedAlbum(id, parts)
	a.key, a.said = key, said
	switch {
	case proven:
		v.match.describe(a.songs)
		a.Matching, a.Match, a.found = MatchFound, v.match, v.match.release()
		a.Revision = revisionOf(a.files, a.found.ID)
	case old != nil && old.files == a.files:
		a.carry(old)
	}
	return j.recalled(a)
}

// carry has what was found for the same files hold on.
func (a *Album) carry(old *Album) {
	a.Matching, a.Match, a.awayAt, a.againAt = old.Matching, old.Match, old.awayAt, old.againAt
	a.Revision, a.found = old.Revision, old.found
}

func joinedID(parts []*Album) string {
	ids := idsOf(parts)
	slices.Sort(ids)
	return idOf(append([]string{"joined"}, ids...)...)
}

func songsOf(parts []*Album) []*song {
	var out []*song
	for _, p := range parts {
		out = append(out, p.songs...)
	}
	return out
}

func joinedAlbum(id string, parts []*Album) *Album {
	a := &Album{ID: id, Folder: parts[0].Folder, State: Ready, Matching: MatchWaiting, songs: songsOf(parts), parts: parts}
	most := parts[0]
	for _, p := range parts {
		a.Folders = append(a.Folders, p.Folder)
		a.beside = append(a.beside, p.beside...)
		if len(p.songs) > len(most.songs) {
			most = p
		}
	}
	describe(a, most.dir)
	a.files = filesOf(a.songs)
	a.Revision = a.files
	return a
}

// ── what was asked and said ─────────────────────────────────────────────────

// inquiry is what to ask the matcher next: an album, or with a key parts
// that may be one.
type inquiry struct {
	key    string
	albums []*Album
}

// answeredTogether keeps an answer about parts asked for together; with j.mu
// held.
func (j *Job) answeredTogether(q inquiry, parts []*Album, match *Match, err error) {
	v := &verdict{parts: idsOf(parts)}
	if err != nil {
		v.tries, v.at = 1, j.now()
		if old := j.verdicts[q.key]; old != nil {
			v.tries += old.tries
		}
	} else if v.joins = match != nil && match.Joins; v.joins {
		v.match = match
		for _, p := range parts {
			j.proven[p.ID] = q.key
		}
	}
	j.verdicts[q.key] = v
	for _, asked := range q.albums {
		now := j.albums[asked.ID]
		if now == nil || now.files != asked.files || now.State == Queued || now.State == Taking {
			continue
		}
		// Asked in vain too often, it is each one's turn.
		if err != nil && v.tries <= triesTogether && now.Match == nil && now.Matching != MatchNone {
			next := *now
			next.Matching, next.awayAt = MatchUnavailable, v.at
			j.albums[asked.ID] = &next
		} else if v.joins {
			j.albums[asked.ID] = now.withFound(match.release())
		}
	}
}

// forgetAnswers drops those about files that are no longer there or are
// others; with j.mu held, and the folder read in full.
func (j *Job) forgetAnswers() {
	if len(j.albums) == 0 {
		return // maybe a share that is not mounted
	}
	at, still := map[string]*Album{}, map[string]bool{}
	for _, a := range j.albums {
		// Not known yet which albums there are, or not all of their songs.
		if a.State == Arriving || a.State == Reading || slices.ContainsFunc(a.songs, func(s *song) bool { return s.again }) {
			return
		}
		still[keyOf([]*Album{a})] = true
		for _, p := range a.each() {
			at[p.ID] = p
			still[keyOf([]*Album{p})] = true
		}
	}
	for key := range j.matched {
		if !still[key] {
			delete(j.matched, key)
			j.forgotten = append(j.forgotten, key)
		}
	}
	for key, v := range j.verdicts {
		var now []*Album
		for _, id := range v.parts {
			if p := at[id]; p != nil {
				now = append(now, p)
			}
		}
		if len(now) != len(v.parts) || keyOf(now) != key {
			delete(j.verdicts, key)
			if v.answered() {
				j.forgotten = append(j.forgotten, key)
			}
		}
	}
	maps.DeleteFunc(j.proven, func(_, key string) bool { return j.verdicts[key] == nil })
}

// readDecisions has what was said before a restart, and forgets what was
// said about folders that are gone.
func (j *Job) readDecisions(ctx context.Context) error {
	known, err := j.store.ImportJoins(ctx)
	if err != nil {
		return err
	}
	gone := map[string]bool{}
	isGone := func(folder string) bool {
		is, looked := gone[folder]
		if !looked {
			_, err := os.Lstat(filepath.Join(j.root, folder))
			is = errors.Is(err, os.ErrNotExist) && j.holdsAnything()
			gone[folder] = is
		}
		return is
	}
	var forget []store.ImportJoin
	known = slices.DeleteFunc(known, func(i store.ImportJoin) bool {
		is := isGone(i.FolderA) || isGone(i.FolderB)
		if is {
			forget = append(forget, i)
		}
		return is
	})
	if err := j.store.ForgetImportJoins(ctx, forget...); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.decided == nil { // from then on it is kept up by decide
		j.decided = map[pair]bool{}
		for _, i := range known {
			j.decided[pairOf(i.A, i.B)] = i.Joined
		}
	}
	for _, i := range forget {
		delete(j.decided, pairOf(i.A, i.B))
	}
	if len(forget) > 0 {
		j.decisions++
	}
	return nil
}

// decide notes for every two of these what somebody said, and arranges the
// albums by it. skip leaves two out, nil none.
func (j *Job) decide(ctx context.Context, parts []*Album, joined bool, skip func(a, b *Album) bool) error {
	var rows []store.ImportJoin
	pairs(parts, func(a, b *Album) {
		if skip != nil && skip(a, b) {
			return
		}
		if a.ID > b.ID {
			a, b = b, a
		}
		rows = append(rows, store.ImportJoin{A: a.ID, B: b.ID, FolderA: a.dir, FolderB: b.dir, Joined: joined})
	})
	if err := j.store.SaveImportJoins(ctx, rows...); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.decided == nil {
		j.decided = map[pair]bool{}
	}
	for _, r := range rows {
		j.decided[pairOf(r.A, r.B)] = joined
	}
	j.decisions++
	// One that failed is no longer what it was, so neither is why.
	for id, a := range j.albums {
		if a.State == Failed && slices.ContainsFunc(a.each(), func(p *Album) bool { return slices.ContainsFunc(parts, func(o *Album) bool { return o.ID == p.ID }) }) {
			next := *a
			next.State, next.Error, next.Detail = Ready, "", ""
			j.albums[id] = &next
		}
	}
	j.arrange(j.albums)
	wake(j.askNow)
	return nil
}

// partsOf are the parts of several albums, and which of the albums each is
// of. At least two albums, all of them at rest.
func (j *Job) partsOf(ids []string) (parts []*Album, from []int, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for n, id := range ids {
		a := j.albums[id]
		switch {
		case slices.Contains(ids[:n], id):
			continue
		case a == nil:
			return nil, nil, ErrGone
		case a.State != Ready && a.State != Failed:
			return nil, nil, ErrBusy
		}
		for _, p := range a.each() {
			parts, from = append(parts, p), append(from, n)
		}
	}
	if len(from) == 0 || from[0] == from[len(from)-1] {
		return nil, nil, ErrNothing
	}
	return parts, from, nil
}

// Apart keeps albums that may belong together albums of their own, for good.
// What is joined already stays so.
func (j *Job) Apart(ctx context.Context, ids []string) error {
	parts, from, err := j.partsOf(ids)
	if err != nil {
		return err
	}
	of := map[string]int{}
	for i, p := range parts {
		of[p.ID] = from[i]
	}
	return j.decide(ctx, parts, false, func(a, b *Album) bool { return of[a.ID] == of[b.ID] })
}

// Join makes one album of several and says its id.
func (j *Job) Join(ctx context.Context, ids []string) (string, error) {
	parts, from, err := j.partsOf(ids)
	if err != nil {
		return "", err
	}
	for i, a := range parts {
		for k, b := range parts[:i] {
			if from[i] != from[k] && overlapping(a, b) {
				return "", ErrOverlap
			}
		}
	}
	if err := j.decide(ctx, parts, true, nil); err != nil {
		return "", err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	for id, a := range j.albums {
		in := idsOf(a.parts)
		if !slices.ContainsFunc(parts, func(p *Album) bool { return !slices.Contains(in, p.ID) }) {
			return id, nil
		}
	}
	return "", ErrBusy // one of them was asked for meanwhile
}

// Split makes the parts of a joined album albums of their own, for good.
func (j *Job) Split(ctx context.Context, id string) error {
	j.mu.Lock()
	a := j.albums[id]
	j.mu.Unlock()
	switch {
	case a == nil:
		return ErrGone
	case a.State != Ready && a.State != Failed:
		return ErrBusy
	case a.parts == nil:
		return ErrNothing
	}
	if err := j.decide(ctx, a.parts, false, nil); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.albums[id] != nil {
		return ErrBusy // asked for meanwhile
	}
	return nil
}
