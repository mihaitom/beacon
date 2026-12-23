package tagbulk

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/albumparts"
	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// Albums that may be parts of one (albumparts): suspected by what the library
// knows before anything is asked, or because both were found to be the same
// album in several editions. Only a release with all of their songs joins
// them.

// piece is a part of a joined album. Its songs stay what they are where the
// album's id does not: written as one, only one of the parts keeps its own.
type piece struct {
	Songs []string `json:"songs"`
	Apart []string `json:"apart,omitempty"`
}

// question is about albums that were found each on its own.
type question struct {
	of     []string // their ids
	key    string
	awayAt time.Time
	tries  int
}

var errNotOne = errors.New("no release with all songs")

func (a *album) joined() bool { return len(a.Parts) > 0 }

// ids are the albums of the library it is about.
func (a *album) ids() []string {
	out := []string{a.ID}
	for _, p := range a.Parts {
		if p.ID != a.ID {
			out = append(out, p.ID)
		}
	}
	return out
}

// songs are a joined album's; any other is known by its id alone.
func (a *album) songs() []string {
	var out []string
	for _, p := range a.Pieces {
		out = append(out, p.Songs...)
	}
	return out
}

func (a *album) ref() Ref { return Ref{ID: a.ID, Name: a.Name} }

// apart: they, or parts of them, were taken apart by hand.
func (a *album) apart(b *album) bool {
	from := func(a, b *album) bool {
		has := func(ids []string) bool {
			return slices.ContainsFunc(b.ids(), func(id string) bool { return slices.Contains(ids, id) })
		}
		return has(a.Apart) || slices.ContainsFunc(a.Pieces, func(p piece) bool { return has(p.Apart) })
	}
	return from(a, b) || from(b, a)
}

func unionKey(albums []*album) string {
	var ids []string
	for _, a := range albums {
		ids = append(ids, a.ids()...)
	}
	slices.Sort(ids)
	return strings.Join(slices.Compact(ids), " ")
}

func groupOf(m *importing.Match) string {
	var r pictured
	_ = json.Unmarshal(m.Release, &r)
	return strings.ToLower(r.ReleaseGroup)
}

// partOf is an album for albumparts, whose name says nothing of a disc.
func partOf(p *store.AlbumPart) albumparts.Part {
	out := p.Part
	out.Name = albumparts.WithoutDisc(p.Name)
	return out
}

// joinedOf is one album made of several, waiting to be asked about.
func joinedOf(of []*album, lib map[string]*store.AlbumPart) *album {
	type both struct {
		part Part
		kept piece
	}
	var parts []both
	out := &album{Album: Album{State: Waiting}}
	for _, a := range of {
		out.Songs += a.Songs
		out.Asked = append(out.Asked, a.Asked...)
		for i, p := range a.Parts {
			parts = append(parts, both{p, a.Pieces[i]})
		}
		if !a.joined() {
			own := piece{Apart: a.Apart}
			if p := lib[a.ID]; p != nil {
				own.Songs = p.SongIDs
			}
			parts = append(parts, both{Part{ID: a.ID, Name: a.Name, Artist: a.Artist, CoverArt: a.CoverArt, Songs: a.Songs}, own})
		}
	}
	slices.SortFunc(parts, func(a, b both) int { return cmp.Or(b.part.Songs-a.part.Songs, cmp.Compare(a.part.ID, b.part.ID)) })
	for _, p := range parts {
		out.Parts, out.Pieces = append(out.Parts, p.part), append(out.Pieces, p.kept)
	}
	first := out.Parts[0]
	out.ID, out.Name, out.Artist, out.CoverArt = first.ID, first.Name, first.Artist, first.CoverArt
	return out
}

// ── before the search ───────────────────────────────────────────────────────

// gather are the albums chosen, those that may be parts of one as one.
func (j *Job) gather(ctx context.Context, chosen []store.AlbumGap) ([]*album, error) {
	lib, err := j.store.AlbumParts(ctx, nil)
	if err != nil {
		return nil, err
	}
	single := make(map[string]*album, len(chosen))
	var parts []albumparts.Part
	for _, c := range chosen {
		single[c.ID] = &album{Album: Album{ID: c.ID, Name: c.Name, Artist: c.Artist, CoverArt: c.CoverArt, Songs: c.Songs, State: Waiting}}
		if p := lib[c.ID]; p != nil {
			parts = append(parts, partOf(p))
		}
	}
	unions := map[string][]*album{}
	for _, u := range albumparts.Unions(parts, func(a, b string) bool { return lib[a].LibraryID != lib[b].LibraryID }) {
		var of []*album
		for _, id := range u.Parts {
			of = append(of, single[id])
		}
		for _, id := range u.Parts {
			unions[id] = of
		}
	}
	out := make([]*album, 0, len(chosen))
	placed := make(map[string]bool, len(chosen))
	for _, c := range chosen {
		if placed[c.ID] {
			continue
		}
		a := single[c.ID]
		if of := unions[c.ID]; of != nil {
			a = joinedOf(of, lib)
		}
		for _, id := range a.ids() {
			placed[id] = true
		}
		out = append(out, a)
	}
	besides(out, single, lib)
	return out, nil
}

// besides notes for each album of the run which others of the library may be
// parts of it.
func besides(albums []*album, run map[string]*album, lib map[string]*store.AlbumPart) {
	keys := func(p albumparts.Part) []string {
		var out []string
		if p.Group != "" {
			out = append(out, "group:"+p.Group)
		}
		if p.Release != "" {
			out = append(out, "release:"+p.Release)
		}
		if name, artist := tags.Fold(p.Name), tags.Fold(p.Artist); name != "" && artist != "" && !p.Various {
			out = append(out, "name:"+artist+"\x1f"+name)
		}
		return out
	}
	near := map[string][]string{}
	for id, p := range lib {
		if run[id] == nil {
			for _, k := range keys(partOf(p)) {
				near[k] = append(near[k], id)
			}
		}
	}
	for _, a := range albums {
		var parts []albumparts.Part
		var others []string
		var library int64
		for _, id := range a.ids() {
			if lib[id] == nil {
				continue
			}
			p := partOf(lib[id])
			parts, library = append(parts, p), lib[id].LibraryID
			for _, k := range keys(p) {
				others = append(others, near[k]...)
			}
		}
		slices.Sort(others)
		for _, id := range slices.Compact(others) {
			if lib[id].LibraryID == library && oneOf(append(slices.Clip(parts), partOf(lib[id]))) {
				a.Beside = append(a.Beside, Ref{ID: id, Name: lib[id].Title})
			}
		}
	}
}

// oneOf: all of them together may be one album.
func oneOf(parts []albumparts.Part) bool {
	found := albumparts.Unions(parts, func(string, string) bool { return false })
	return len(found) == 1 && len(found[0].Parts) == len(parts)
}

// ── after an answer ─────────────────────────────────────────────────────────

// compare draws from what an album was found to be, beside what others were.
func (j *Job) compare(ctx context.Context, a *album) {
	if a.Group == "" {
		return
	}
	j.changing.Lock()
	// Two different albums after all, however alike their names.
	_, err := j.change(ctx, func(b *album) *album {
		kept := slices.DeleteFunc(slices.Clone(b.Akin), func(r Ref) bool {
			i, there := j.at[r.ID]
			return there && b.Group != "" && j.albums[i].Group != "" && b.Group != j.albums[i].Group
		})
		if len(kept) == len(b.Akin) || b.busy() {
			return nil
		}
		next := *b
		next.Akin = kept
		return &next
	})
	j.changing.Unlock()
	if err == nil {
		err = j.suspect(ctx, map[string]bool{a.Group: true})
	}
	if err != nil {
		j.log.Error("albums of the bulk run not compared with each other", "err", err)
	}
}

// suspect asks later about albums found to be in the same release group that
// complement each other.
func (j *Job) suspect(ctx context.Context, groups map[string]bool) error {
	j.mu.Lock()
	if j.run == nil {
		j.mu.Unlock()
		return nil
	}
	run := j.run.ID
	per := map[string]int{}
	may := func(a *album) bool { return a.Group != "" && groups[a.Group] && a.State == Found && a.ChangeID == "" }
	for _, a := range j.albums {
		if may(a) {
			per[a.Group]++
		}
	}
	of := map[string]*album{}
	var ids []string
	for _, a := range j.albums {
		if may(a) && per[a.Group] > 1 {
			of[a.ID] = a
			ids = append(ids, a.ids()...)
		}
	}
	j.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	lib, err := j.store.AlbumParts(ctx, ids)
	if err != nil {
		return err
	}
	var parts []albumparts.Part
	library := map[string]int64{}
	for id, a := range of {
		// A joined one is compared by all of its songs, and each as what it
		// was found to be, not by its tags.
		p := albumparts.Part{ID: id, Name: a.Name, Release: strings.ToLower(a.Release), Group: a.Group}
		for _, id := range a.ids() {
			if own := lib[id]; own != nil {
				p.Songs = append(p.Songs, own.Songs...)
				library[p.ID] = own.LibraryID
			}
		}
		if len(p.Songs) > 0 {
			parts = append(parts, p)
		}
	}
	unions := albumparts.Unions(parts, func(a, b string) bool { return library[a] != library[b] || of[a].apart(of[b]) })
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil || j.run.ID != run {
		return nil
	}
	for _, u := range unions {
		var albums []*album
		for _, id := range u.Parts {
			albums = append(albums, of[id])
		}
		q := &question{of: u.Parts, key: unionKey(albums)}
		if slices.ContainsFunc(albums, func(a *album) bool { return slices.Contains(a.Asked, q.key) }) {
			continue
		}
		// One about fewer of them is settled by this one, or comes again.
		j.late = slices.DeleteFunc(j.late, func(old *question) bool {
			return slices.ContainsFunc(old.of, func(id string) bool { return slices.Contains(q.of, id) })
		})
		j.late = append(j.late, q)
	}
	return nil
}

// asking are the albums of a question, nil while some are being written;
// false once it is of no use any more. mu is held.
func (j *Job) asking(q *question) ([]*album, bool) {
	var out []*album
	busy := false
	for _, id := range q.of {
		i, there := j.at[id]
		if !there {
			return nil, false
		}
		a := j.albums[i]
		busy = busy || a.busy()
		if !a.busy() && (a.State != Found || a.ChangeID != "") {
			return nil, false
		}
		out = append(out, a)
	}
	if busy || slices.ContainsFunc(out, func(a *album) bool { return slices.Contains(a.Asked, q.key) }) {
		return nil, busy
	}
	return out, true
}

// nextLate is the question to ask next, as an album; or how long to wait for
// one, if shorter than wait. mu is held.
func (j *Job) nextLate(now time.Time, wait time.Duration) (*album, time.Duration) {
	j.late = slices.DeleteFunc(j.late, func(q *question) bool { _, still := j.asking(q); return !still })
	for _, q := range j.late {
		of, _ := j.asking(q)
		if of == nil {
			continue
		}
		if d := q.awayAt.Add(askAgain).Sub(now); !q.awayAt.IsZero() && d > 0 {
			wait = min(wait, d)
			continue
		}
		return &album{Album: Album{ID: of[0].ID, Name: of[0].Name}, question: q}, wait
	}
	return nil, wait
}

func (j *Job) forget(q *question) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.late = slices.DeleteFunc(j.late, func(other *question) bool { return other == q })
}

// searchLate asks whether albums found each on its own are one. Until that
// is answered they are what they were.
func (j *Job) searchLate(ctx context.Context, q *question) {
	j.mu.Lock()
	of, _ := j.asking(q)
	j.mu.Unlock()
	if of == nil {
		return
	}
	var ids []string
	for _, a := range of {
		ids = append(ids, a.ids()...)
		for _, r := range a.Beside {
			ids = append(ids, r.ID)
		}
	}
	lib, err := j.store.AlbumParts(ctx, ids)
	if err != nil {
		if ctx.Err() == nil {
			j.log.Error("albums not asked about together", "album", of[0].Name, "err", err)
			j.forget(q)
		}
		return
	}
	whole := joinedOf(of, lib)
	next, f, err := j.look(ctx, whole)
	switch {
	case ctx.Err() != nil:
	case errors.Is(err, ondisk.ErrOutOfReach):
		j.awaitFolder(whole)
	case errors.Is(err, errNoAnswer):
		if j.unanswered(whole.Name, err, &q.awayAt, &q.tries); q.tries >= maxTries {
			j.forget(q)
		}
	case errors.Is(err, errNotOne):
		j.forget(q)
		j.changing.Lock()
		defer j.changing.Unlock()
		if _, err := j.change(ctx, func(a *album) *album {
			i := slices.IndexFunc(of, func(b *album) bool { return b.ID == a.ID })
			if i < 0 || a.busy() {
				return nil
			}
			next := *a
			next.unproven(of, q.key)
			return &next
		}); err != nil {
			j.log.Error("albums that are not one not recorded", "album", whole.Name, "err", err)
		}
	case err != nil:
		j.log.Warn("albums not asked about together", "album", whole.Name, "err", err)
		j.forget(q)
	default:
		next.Beside = stillBeside(of, whole, lib)
		j.changing.Lock()
		defer j.changing.Unlock()
		j.swap(ctx, of, []*album{next}, f)
	}
}

// stillBeside are the albums beside any of several that have no song of the
// others.
func stillBeside(of []*album, whole *album, lib map[string]*store.AlbumPart) []Ref {
	alike := func(id string) albumparts.Part { return albumparts.Part{ID: id, Group: "one", Songs: lib[id].Songs} }
	var parts []albumparts.Part
	for _, id := range whole.ids() {
		if lib[id] != nil {
			parts = append(parts, alike(id))
		}
	}
	var out []Ref
	for _, a := range of {
		for _, r := range a.Beside {
			if lib[r.ID] != nil && !slices.Contains(out, r) && oneOf(append(slices.Clip(parts), alike(r.ID))) {
				out = append(out, r)
			}
		}
	}
	return out
}

// unproven notes that no release showed an album to be one with the others
// of a union.
func (a *album) unproven(of []*album, key string) {
	a.Asked, a.Akin = append(slices.Clip(a.Asked), key), slices.Clone(a.Akin)
	for _, b := range of {
		if b.ID != a.ID && !slices.Contains(a.Akin, b.ref()) {
			a.Akin = append(a.Akin, b.ref())
		}
	}
}

// ── taking apart ────────────────────────────────────────────────────────────

// takeApart: no release has the songs of all parts, so each is searched for
// on its own.
func (j *Job) takeApart(ctx context.Context, a *album) {
	j.changing.Lock()
	defer j.changing.Unlock()
	parts, err := j.parts(ctx, a)
	if err != nil {
		if ctx.Err() == nil {
			j.log.Error("the parts of an album not known", "album", a.Name, "err", err)
			j.mu.Lock()
			defer j.mu.Unlock()
			j.pausedTo = j.now().Add(outage)
		}
		return
	}
	if len(parts) > 1 {
		key := unionKey(parts)
		for _, p := range parts {
			p.unproven(parts, key)
		}
	}
	j.swap(ctx, []*album{a}, parts, nil)
}

// Split makes the parts of a joined album single ones again, which they stay
// for this run.
func (j *Job) Split(ctx context.Context, id string) error {
	j.changing.Lock()
	defer j.changing.Unlock()
	if j.Writing() {
		return ErrBusy
	}
	j.mu.Lock()
	var a *album
	if i, ok := j.at[id]; ok {
		a = j.albums[i]
	}
	j.mu.Unlock()
	if a == nil || !a.joined() || a.undoable() {
		return ErrNothing
	}
	parts, err := j.parts(ctx, a)
	if err != nil {
		return err
	}
	for _, p := range parts {
		for _, other := range parts {
			if other != p {
				p.Apart = append(slices.Clip(p.Apart), other.ID)
			}
		}
	}
	j.swap(ctx, []*album{a}, parts, nil)
	j.poke()
	return nil
}

// parts are the albums a joined one is made of, as they are now: taken back
// after it was written, some have another id. changing is held.
func (j *Job) parts(ctx context.Context, a *album) ([]*album, error) {
	now, err := j.whereabouts(ctx, a.songs())
	if err != nil {
		return nil, err
	}
	var out []*album
	for i, p := range a.Parts {
		next := &album{Album: Album{ID: p.ID, Name: p.Name, Artist: p.Artist, CoverArt: p.CoverArt, Songs: p.Songs,
			State: Waiting, Beside: a.Beside}, Apart: a.Pieces[i].Apart}
		if next.ID = mostIn(now, a.Pieces[i].Songs, p.ID); next.ID != p.ID {
			if next.CoverArt, _, err = j.store.AlbumPicture(ctx, next.ID); err != nil {
				return nil, err
			}
		}
		_, taken := j.at[next.ID]
		if (taken && next.ID != a.ID) || slices.ContainsFunc(out, func(b *album) bool { return b.ID == next.ID }) {
			continue // one with another of the run by now
		}
		out = append(out, next)
	}
	return out, nil
}

// whereabouts are the albums songs are in now.
func (j *Job) whereabouts(ctx context.Context, songs []string) (map[string]string, error) {
	found, err := j.store.TagSongs(ctx, songs, nil)
	out := make(map[string]string, len(found))
	for _, s := range found {
		out[s.ID] = s.AlbumID
	}
	return out, err
}

// mostIn is the album most of songs are in, or own as long as any is.
func mostIn(albums map[string]string, songs []string, own string) string {
	count := map[string]int{}
	best := ""
	for _, id := range songs {
		in := albums[id]
		if in == "" {
			continue
		}
		if in == own {
			return own
		}
		if count[in]++; count[in] > count[best] || (count[in] == count[best] && in < best) {
			best = in
		}
	}
	return cmp.Or(best, own)
}

// swap puts albums in the place of others, unless something else happened to
// those. changing is held. As with put, memory is ahead of a database that
// refuses.
func (j *Job) swap(ctx context.Context, gone, added []*album, f *found) bool {
	j.mu.Lock()
	still := !slices.ContainsFunc(gone, func(a *album) bool {
		i, ok := j.at[a.ID]
		return !ok || j.albums[i] != a
	})
	all := j.albums
	j.mu.Unlock()
	if !still {
		return false
	}
	var ids []string
	for _, a := range gone {
		ids = append(ids, a.ID)
	}
	var refs []Ref
	for _, a := range added {
		refs = append(refs, a.ref())
	}
	albums := make([]*album, 0, len(all)+len(added))
	var others []*album
	placed := false
	for _, a := range all {
		if slices.Contains(ids, a.ID) {
			if !placed {
				albums = append(albums, added...)
			}
			placed = true
			continue
		}
		// Who named one that is gone names what stands in its place.
		if i := slices.IndexFunc(a.Akin, func(r Ref) bool { return slices.Contains(ids, r.ID) }); i >= 0 {
			next := *a
			next.Akin = slices.Insert(slices.DeleteFunc(slices.Clone(a.Akin), func(r Ref) bool { return slices.Contains(ids, r.ID) }), i, refs...)
			a = &next
			others = append(others, a)
		}
		albums = append(albums, a)
	}
	rows := func(albums []*album, f *found) []store.BulkAlbum {
		out := make([]store.BulkAlbum, len(albums))
		for i, a := range albums {
			var err error
			if out[i], err = row(a, f); err != nil {
				j.log.Error("an album of the bulk run not kept", "album", a.Name, "err", err)
			}
		}
		return out
	}
	if err := j.store.SwapBulkAlbums(context.WithoutCancel(ctx), ids, rows(added, f), rows(others, nil)); err != nil {
		j.log.Error("albums of the bulk run not recorded", "album", gone[0].Name, "err", err)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.list(albums)
	return true
}

// ── written as one ──────────────────────────────────────────────────────────

// follow gives a joined album the id its songs have in the library now: the
// largest part's own is gone where another part's edition was written.
func (j *Job) follow(ctx context.Context, a *album) {
	if !a.joined() {
		return
	}
	now, err := j.whereabouts(ctx, a.songs())
	if err != nil {
		return
	}
	id := mostIn(now, a.songs(), a.ID)
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, taken := j.at[id]; !taken {
		a.was, a.ID = a.ID, id
	}
}

// changesTo are the last changes to an album's songs, the newest first. A
// write that stopped halfway may have taken some of them to another album.
func (j *Job) changesTo(ctx context.Context, a *album) ([]store.TagChange, error) {
	f, err := j.found(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	songs := a.songs()
	for _, c := range slices.Concat(f.Missing, f.All) {
		songs = append(songs, c.ID)
	}
	now, err := j.whereabouts(ctx, songs)
	if err != nil {
		return nil, err
	}
	albums := map[string]bool{a.ID: true}
	for _, id := range now {
		albums[id] = true
	}
	var out []store.TagChange
	for id := range albums {
		changes, _, err := j.store.TagChanges(ctx, store.TagChangeFilter{Album: id, Limit: 10})
		if err != nil {
			return nil, err
		}
		out = append(out, changes...)
	}
	slices.SortStableFunc(out, func(a, b store.TagChange) int { return cmp.Compare(b.CreatedAt, a.CreatedAt) })
	return out, nil
}

// regrouped is what an undo has to agree to: the parts of a joined album are
// albums again, and a change that stopped halfway may have torn one apart.
func (j *Job) regrouped(ctx context.Context, a *album) []string {
	c, err := j.store.TagChangeByID(ctx, a.ChangeID)
	if a.joined() || (err == nil && c.State == store.TagPartial) {
		return []string{tagging.WarnSplit, tagging.WarnMerge}
	}
	return nil
}
