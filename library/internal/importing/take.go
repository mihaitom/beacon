package importing

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagging"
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
	a = a.In(t.Library.ID)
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
	if j.at != nil && j.at.lib.ID == p.lib.ID {
		// What is copied of it is taken off the free space already.
		rest := *j.at
		if a := j.albums[rest.album.ID]; a != nil {
			rest.songs = rest.songs[min(a.Done, len(rest.songs)):]
		}
		size += rest.size()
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
	going := next.In(t.Library.ID)
	p.album = &going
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
			if fields := a.Match.fieldsOf(s); len(fields) > 0 && s.Locked == "" {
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
	j.at = &p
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
	j.mu.Lock()
	j.at = nil
	j.mu.Unlock()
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
