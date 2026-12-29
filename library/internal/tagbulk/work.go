package tagbulk

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path"
	"slices"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagrun"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/task"
)

const (
	// askAgain is how long after no answer an album is asked for again.
	askAgain = 5 * time.Minute
	// outage is how long nothing is asked after no answer: for the next
	// album it would most likely be the same.
	outage = 30 * time.Second
	// maxTries is how often an album may be the only one without an answer.
	maxTries = 2
	// The library is regrouped after so many albums, and while they are
	// written this often: once for each was half the time of a run over
	// 14,000 albums. Until then the library shows them as they were.
	regroupEvery  = 50
	regroupWithin = time.Minute
	// regroupAgain is how long after a scan or a measuring was in the way;
	// after any other failure it is regroupWithin.
	regroupAgain = 10 * time.Second
)

// The keys of a failure that is not tagging's.
const (
	keyNoAnswer = "musicbrainz_unreachable"
	keyNoSound  = "acoustid_unreachable"
	keyNoCover  = "cover_unreachable"
	keyCoverOut = "cover_gone"
	// The tags are written, the picture could not be had.
	keyCoverLeft  = "cover_left"
	keyUnreadable = "unreadable"
	keyTooMany    = "too_many" // songs to ask for
	// How the API names a tagging.ConfirmError.
	keyRegroups = "confirm"
)

// Load takes up the run a stop left behind. After tagging's Recover, which
// says what became of the change that was being written.
func (j *Job) Load(ctx context.Context) error {
	run, rows, err := j.store.LoadBulkRun(ctx)
	if err != nil || run == nil {
		return err
	}
	albums := make([]*album, len(rows))
	for i, r := range rows {
		albums[i] = &album{}
		if err := json.Unmarshal(r.Shown, albums[i]); err != nil {
			return err
		}
	}
	j.changing.Lock()
	defer j.changing.Unlock()
	j.mu.Lock()
	j.begin(run, albums)
	j.mu.Unlock()
	if _, err := j.change(ctx, func(a *album) *album {
		switch {
		case a.State == Writing:
			return j.cutOff(ctx, a)
		case a.outdated() && j.Available():
			return a.anew()
		}
		return nil
	}); err != nil {
		return err
	}
	groups := map[string]bool{}
	j.mu.Lock()
	for _, a := range j.albums {
		if a.busy() {
			j.progress.Total++
			j.count(phaseOf(a.Task)).total++
		}
		groups[a.Group] = true
	}
	searched := map[string][]string{}
	for _, a := range j.albums {
		maps.Copy(searched, a.nobodyHas())
	}
	j.mu.Unlock()
	// A run from before that was kept.
	if err := j.store.TagsSearched(ctx, searched, true); err != nil {
		return err
	}
	return j.suspect(ctx, groups)
}

// cutOff is an album whose writing or undoing a stop interrupted. Where
// nothing got into the files it waits for its turn again.
func (j *Job) cutOff(ctx context.Context, a *album) *album {
	again := *a
	again.State, again.Seen = Queued, nil
	changes, err := j.changesTo(ctx, a)
	if err != nil {
		j.log.Error("what became of an album is not known", "album", a.Name, "err", err)
		return &again
	}
	kind, target := store.TagSave, ""
	if a.Task == taskUndo {
		kind, target = store.TagUndo, a.ChangeID
	}
	for _, c := range changes {
		if !slices.Contains(a.Seen, c.ID) && c.Kind == kind && c.What == store.ChangeTags && c.TargetID == target && c.Written > 0 {
			return j.ended(ctx, a, c)
		}
	}
	return &again
}

// ended is an album after a change to it.
func (j *Job) ended(ctx context.Context, a *album, c store.TagChange) *album {
	next := *a
	undo := a.Task == taskUndo
	next.Task, next.Seen, next.Error, next.Detail = "", nil, "", ""
	if c.Written > 0 && !undo {
		if a.ChangeID != "" {
			next.Earlier = append(slices.Clone(a.Earlier), a.ChangeID)
		}
		next.ChangeID = c.ID
	}
	next.UndoFailed, next.Before = undo && c.State != store.TagDone, ""
	switch {
	case c.State == store.TagRunning: // its library is out of reach
		next.State, next.Error = Failed, tagging.KeyInterrupted
	case c.State != store.TagDone:
		next.State, next.Error, next.Detail = Failed, c.Error, c.Detail
	case undo && next.earlier():
		// Not all of it yet: its turn comes again.
		next.State, next.Task = Queued, taskUndo
	case undo:
		next.State = Undone
		next.Kept = a.Kept || j.keptSome(ctx, c.ID)
	default:
		next.State, next.Kept = Written, false
	}
	j.follow(ctx, &next)
	j.picture(ctx, &next)
	return &next
}

// picture: it may be another one since the last regrouping.
func (j *Job) picture(ctx context.Context, a *album) {
	if art, _, err := j.store.AlbumPicture(ctx, a.ID); err == nil {
		a.CoverArt = art
	}
}

// keptSome: an undo left values alone that somebody changed since.
func (j *Job) keptSome(ctx context.Context, id string) bool {
	files, err := j.store.TagChangeFiles(ctx, id)
	return err == nil && slices.ContainsFunc(files, func(f store.TagChangeFile) bool { return len(f.Skipped) > 0 })
}

// Run works on the run until ctx ends.
func (j *Job) Run(ctx context.Context) {
	for ctx.Err() == nil {
		a, asking, wait := j.next(ctx)
		if a == nil || asking != nil {
			wait = j.catchUp(ctx, wait)
		}
		switch {
		case a == nil:
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
			case <-j.wake:
			case <-t.C:
			}
			t.Stop()
		case asking != nil:
			j.search(asking, a)
		default:
			j.work(ctx, a)
		}
	}
}

// next is the album to go on with: first those to write, then those to look
// for, with the context that ends when the search has to give way. Without
// one it is how long to wait.
func (j *Job) next(ctx context.Context) (*album, context.Context, time.Duration) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if d := j.pausedTo.Sub(j.now()); j.unreachable && d > 0 {
		return nil, nil, d
	}
	for _, a := range j.albums {
		if a.State == Queued {
			return a, nil, 0
		}
	}
	j.progress = Progress{}
	wait := time.Hour
	if j.run == nil || !j.run.Searching {
		return nil, nil, wait
	}
	now := j.now()
	if d := j.pausedTo.Sub(now); d > 0 {
		return nil, nil, d
	}
	first, wait := j.nextLate(now, wait)
	for _, a := range j.albums {
		if first != nil && first.question != nil {
			break // what is found already can be written any moment
		}
		if !a.unsearched() {
			continue
		}
		if d := a.awayAt.Add(askAgain).Sub(now); a.State == Unavailable && d > 0 {
			wait = min(wait, d)
			continue
		}
		// Those never asked for go before those without an answer.
		if first == nil || (first.State == Unavailable && a.State == Waiting) {
			first = a
		}
	}
	if first == nil {
		return nil, nil, wait
	}
	asking, cancel := context.WithCancel(ctx)
	j.cancelAsk, j.asked = cancel, first
	return first, asking, 0
}

// ── searching ───────────────────────────────────────────────────────────────

func (j *Job) search(ctx context.Context, a *album) {
	defer func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		called := ctx.Err() != nil
		j.cancelAsk()
		j.cancelAsk, j.asked = nil, nil
		if !called && j.run != nil && j.run.Searching && j.searched() {
			j.ends.Add(task.Finished{Kind: task.Bulk, Phase: task.Searching, Total: len(j.albums), Unit: task.Albums}, j.since)
		}
	}()
	if a.question != nil {
		j.searchLate(ctx, a.question)
		return
	}
	next, f, err := j.look(ctx, a)
	if ctx.Err() != nil {
		return // it still waits
	}
	switch {
	case errors.Is(err, ondisk.ErrOutOfReach):
		j.awaitFolder(a)
		return // it still waits
	case errors.Is(err, errNotOne):
		j.takeApart(ctx, a)
		return
	case errors.Is(err, importing.ErrSoundKey):
		j.awaitKey(ctx)
		return // it still waits
	case errors.Is(err, errNoAnswer):
		j.unanswered(a.Name, err, &next.awayAt, &next.tries)
		if next.State = Unavailable; next.tries >= maxTries {
			next.State, next.Error = Failed, keyNoAnswer
			if errors.Is(err, errNoSound) {
				next.Error = keyNoSound
			}
		}
	case err != nil:
		j.fail(next, err)
	}
	if j.replace(ctx, a, next, f) && next.State == Found {
		j.compare(ctx, next)
	}
}

// unanswered notes when nobody answered about an album, and whether others
// got an answer since the last time.
func (j *Job) unanswered(name string, err error, awayAt *time.Time, tries *int) {
	j.log.Info("no answer about an album yet", "album", name, "err", err)
	j.mu.Lock()
	defer j.mu.Unlock()
	if !awayAt.IsZero() && j.answered.After(*awayAt) {
		*tries++
	}
	*awayAt = j.now()
	j.pausedTo = awayAt.Add(outage)
}

func (j *Job) fail(a *album, err error) {
	a.State = Failed
	var no refusal
	if errors.As(err, &no) {
		a.Error, a.Detail = string(no), ""
	} else {
		a.Error, a.Detail = j.turn.Name(err)
	}
	j.log.Warn("an album is not written with the others", "album", a.Name, "err", err)
}

var errNoAnswer = errors.New("no answer from MusicBrainz")

// awaitFolder pauses all work while an album's library is out of reach:
// nothing read or not found there says anything.
func (j *Job) awaitFolder(a *album) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.unreachable {
		j.log.Warn("tagging many albums waits for the library's folder", "album", a.Name)
	}
	j.unreachable, j.pausedTo = true, j.now().Add(outage)
}

// reached: every library with songs of an album can be looked into.
func (j *Job) reached(ctx context.Context, a *album) error {
	if err := tagrun.Reached(ctx, j.store, a.songs(), a.ids()); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.unreachable = false
	return nil
}

// look asks for an album and works out what its match would change.
func (j *Job) look(ctx context.Context, a *album) (*album, *found, error) {
	next, f, err := j.lookAt(ctx, a)
	if ctx.Err() != nil {
		return next, f, err
	}
	if next.State != Found || next.Locked > 0 || err != nil {
		// What did not go well may be the folder's fault.
		if away := j.reached(ctx, a); away != nil {
			return next, nil, away
		}
	}
	if err == nil {
		if err := j.store.TagsSearched(ctx, next.nobodyHas(), false); err != nil {
			j.log.Error("what nobody has for an album not recorded", "album", a.Name, "err", err)
		}
	}
	return next, f, err
}

func (j *Job) lookAt(ctx context.Context, a *album) (*album, *found, error) {
	next := *a
	next.Error, next.Detail, next.Cover = "", "", ""
	files, err := j.read(ctx, a)
	if err != nil {
		return &next, nil, err
	}
	next.Songs, next.Locked, next.Hardlinked = len(files), 0, 0
	for _, f := range files {
		if f.Locked != "" {
			next.Locked++
		}
		if f.Links > 1 {
			next.Hardlinked++
		}
	}
	if len(files) == 0 {
		return &next, nil, store.ErrNotFound
	}
	if !slices.ContainsFunc(files, func(f tagging.File) bool { return f.Locked != tagging.LockedUnreadable }) {
		return &next, nil, refusal(keyUnreadable)
	}
	if err := j.reached(ctx, a); err != nil {
		return &next, nil, err
	}
	if len(files) > importing.MaxMatched && (!a.joined() || a.ChangeID != "") {
		return &next, nil, refusal(keyTooMany)
	}
	match, sounds, err := j.recognise(ctx, files, a.joined())
	if errors.Is(err, importing.ErrSoundKey) {
		return &next, nil, err
	}
	if err != nil {
		return &next, nil, errors.Join(errNoAnswer, err)
	}
	j.mu.Lock()
	j.answered = j.now()
	j.mu.Unlock()
	if a.joined() && (match == nil || !match.Joins) {
		if a.ChangeID == "" {
			return &next, nil, errNotOne
		}
		match = nil // written as one, it stays one to be taken back as such
	}
	if match == nil {
		next.State = None
		return &next, nil, nil
	}
	next.State, next.Release, next.Clear, next.Doubts = Found, match.ReleaseID(), match.Clear, match.Doubts
	next.Incomplete, next.Judged = match.Incomplete, importing.Judging
	next.Joins, next.Group, next.Unknown = a.joined(), groupOf(match), unknown(sounds)
	if next.Cover, err = j.coverOf(ctx, a, files, match); err != nil {
		return &next, nil, err
	}
	f := &found{Release: match.Release}
	for try := range 3 {
		if err = j.weigh(ctx, &next, f, files, match); !errors.Is(err, tagwrite.ErrChanged) || try == 2 {
			break
		}
		// Written by somebody while MusicBrainz was asked.
		if files, err = j.read(ctx, a); err != nil {
			break
		}
	}
	return &next, f, err
}

// read reads an album's files. One with a second name is as good as any
// other where the run writes those too.
func (j *Job) read(ctx context.Context, a *album) ([]tagging.File, error) {
	files, err := j.tagging.Read(ctx, a.songs(), a.ids())
	if j.hardlinks() {
		for i := range files {
			if files[i].Locked == tagging.LockedHardlinked {
				files[i].Locked = ""
			}
		}
	}
	return files, err
}

func (j *Job) ask(ctx context.Context, files []tagging.File, together bool, sounds map[string]importing.Sound) (*importing.Match, error) {
	req := importing.MatchRequest{Together: together, Sounds: sounds}
	named := false
	for _, f := range files {
		if f.Locked == tagging.LockedUnreadable {
			continue
		}
		file := importing.MatchFileOf(f.ID, f.Fields, f.Duration)
		named = named || file.Album != ""
		req.Files = append(req.Files, file)
	}
	if j.matcher == nil || len(req.Files) == 0 || len(req.Files) > importing.MaxMatched {
		return nil, nil
	}
	if !named {
		req.Artist, req.Album = importing.NamedByFolder(path.Dir(files[0].Path))
	}
	var err error
	if req.TagPreferences, err = importing.TagPreferences(ctx, j.store); err != nil {
		return nil, err
	}
	return j.matcher.Match(ctx, req)
}

// pictured is what of a release is needed for its cover.
type pictured struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
	ReleaseGroup string `json:"releaseGroup"`
	HasCover     bool   `json:"hasCover"`
}

// album.Cover
const (
	coverElsewhere = "elsewhere"
	coverNowhere   = "nowhere"
)

// uncovered: neither a file nor its album has a picture.
func (j *Job) uncovered(ctx context.Context, files []tagging.File) (bool, error) {
	if slices.ContainsFunc(files, func(f tagging.File) bool { return f.HasCover }) {
		return false, nil
	}
	for _, id := range albumsOf(files) {
		if _, has, err := j.store.AlbumPicture(ctx, id); err != nil || has {
			return false, err
		}
	}
	return true, nil
}

// coverOf is album.Cover. No answer is none: the tags do not wait for it.
func (j *Job) coverOf(ctx context.Context, a *album, files []tagging.File, match *importing.Match) (string, error) {
	pictures, able := j.matcher.(importing.Pictures)
	var release pictured
	if err := json.Unmarshal(match.Release, &release); err != nil || release.HasCover || !able {
		return "", err
	}
	if bare, err := j.uncovered(ctx, files); err != nil || !bare {
		return "", err
	}
	has, err := pictures.HasCover(ctx, release.ReleaseGroup, release.Artist, release.Title)
	switch {
	case err != nil:
		j.log.Info("not known whether there is a cover", "album", a.Name, "err", err)
		return "", nil
	case has:
		return coverElsewhere, nil
	}
	return coverNowhere, nil
}

// nobodyHas are the gaps its search found nothing for, by the id of each
// album it is: store.TagsSearched. A number, a name or an artist is for
// somebody to put right, whatever was found.
func (a *album) nobodyHas() map[string][]string {
	if a.Locked > 0 || (a.State != None && a.Release == "") || a.unsearched() {
		return nil
	}
	fills := func(fields ...string) bool {
		return slices.ContainsFunc(fields, func(f string) bool {
			return slices.Contains(a.Missing.Fields, f) || slices.Contains(a.All.Fields, f)
		})
	}
	var kinds []string
	if !fills("date", "originaldate") {
		kinds = append(kinds, store.GapYear)
	}
	if !fills("genre") {
		kinds = append(kinds, store.GapGenre)
	}
	if a.State == None || a.Cover == coverNowhere {
		kinds = append(kinds, store.GapCover)
	}
	out := map[string][]string{}
	for _, id := range a.ids() {
		out[id] = kinds
	}
	return out
}

// weigh fills in what both ways of writing would do.
func (j *Job) weigh(ctx context.Context, a *album, f *found, files []tagging.File, match *importing.Match) error {
	var release pictured
	if err := json.Unmarshal(match.Release, &release); err != nil {
		return err
	}
	cover := release.HasCover || a.Cover == coverElsewhere
	if cover {
		var err error
		if cover, err = j.uncovered(ctx, files); err != nil {
			return err
		}
	}
	has := map[string]map[string][]string{}
	for _, file := range files {
		has[file.ID] = file.Fields
	}
	matched := importing.Named(has, match.Fields)
	want := func(f tagging.File, mode string) map[string][]string {
		return wanted(f.Fields, matched[f.ID], mode)
	}
	if f.Together = nil; a.joined() {
		mixed := mixedIn(files)
		want = func(f tagging.File, mode string) map[string][]string {
			return wantedAsOne(f.Fields, matched[f.ID], mixed, mode)
		}
		for _, file := range files {
			f.Together = append(f.Together, file.ID)
		}
	}
	var err error
	if a.Missing, f.Missing, err = j.effect(ctx, files, want, f.Together, Missing, cover); err != nil {
		return err
	}
	// Nothing the songs have is another value than the match's.
	if !slices.ContainsFunc(files, func(f tagging.File) bool { return f.Locked == "" && len(want(f, Missing)) != len(want(f, All)) }) {
		a.All, f.All = a.Missing, f.Missing
		return nil
	}
	a.All, f.All, err = j.effect(ctx, files, want, f.Together, All, cover)
	return err
}

// albumsOf are the albums songs are in.
func albumsOf(files []tagging.File) []string {
	var out []string
	for _, f := range files {
		if !slices.Contains(out, f.AlbumID) {
			out = append(out, f.AlbumID)
		}
	}
	return out
}

func (j *Job) effect(ctx context.Context, files []tagging.File, want func(tagging.File, string) map[string][]string,
	together []string, mode string, cover bool) (Effect, []tagging.Change, error) {
	var changes []tagging.Change
	fields := map[string]map[string][]string{}
	for _, f := range files {
		if f.Locked != "" {
			continue
		}
		fields[f.ID] = f.Fields
		if w := want(f, mode); len(w) > 0 || cover {
			changes = append(changes, tagging.Change{ID: f.ID, Revision: f.Revision, Fields: w, Loose: slices.Collect(maps.Keys(w))})
		}
	}
	e := Effect{Cover: cover && len(changes) > 0}
	if len(changes) == 0 {
		return e, nil, nil
	}
	p, err := j.tagging.Preview(ctx, tagging.Request{Changes: changes, Together: together})
	if err != nil {
		return e, nil, err
	}
	// Where a format cannot hold a value, what it holds instead may be what
	// is there already.
	names := map[string]bool{}
	kept := changes[:0]
	for _, c := range changes {
		for _, fit := range p.Fitted[c.ID] {
			if c.Fields[fit.Field] = fit.Values; fit.Values == nil || importing.SameValues(fit.Field, fields[c.ID][fit.Field], fit.Values) {
				delete(c.Fields, fit.Field)
			}
		}
		if p.Files == 0 {
			clear(c.Fields)
		}
		c.Loose = nil // all of them, see write
		if len(c.Fields) > 0 || cover {
			kept = append(kept, c)
		}
		for name := range c.Fields {
			names[name] = true
		}
	}
	e.Fields, e.Songs, e.Regroups = slices.Sorted(maps.Keys(names)), len(kept), len(p.Warnings) > 0
	return e, kept, nil
}

// ── writing and taking back ─────────────────────────────────────────────────

// work does an album's task, and records how it ended.
func (j *Job) work(ctx context.Context, a *album) {
	if err := j.reached(ctx, a); errors.Is(err, ondisk.ErrOutOfReach) {
		j.awaitFolder(a)
		return // still in line
	}
	started, err := j.started(ctx, a)
	if err != nil {
		if ctx.Err() == nil {
			next := *a
			next.Task, next.Before, next.UndoFailed = "", "", a.Task == taskUndo
			j.fail(&next, err)
			j.finish(ctx, a, &next)
			j.through(phaseOf(a.Task), next.State == Failed)
		}
		return
	}
	if !j.replace(ctx, a, started, nil) {
		return
	}
	next, halted := j.do(ctx, started)
	if ctx.Err() != nil {
		return // Load finds out at the next start
	}
	j.finish(ctx, started, next)
	if next.busy() {
		return
	}
	if halted {
		j.calledOff(phaseOf(started.Task))
		return
	}
	j.through(phaseOf(started.Task), next.State == Failed)
}

// through counts an album that was written, taken back or left.
func (j *Job) through(phase string, failed bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.progress.Done++
	if failed {
		j.count(phase).failed++
	}
	j.tell()
}

// calledOff counts one out that was never begun: it may have failed before,
// and did not again.
func (j *Job) calledOff(phase string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.progress.Total--
	j.count(phase).total--
	j.count(phase).stopped = true
	j.tell()
}

// finish puts next in was's place. Before the last one of a run, and every
// now and then, the library is regrouped: a page that sees the run end reads
// its albums again.
func (j *Job) finish(ctx context.Context, was, next *album) {
	full := len(j.ungrouped) >= regroupEvery || (len(j.ungrouped) > 0 && j.now().Sub(j.ungroupedAt) >= regroupWithin)
	full = full && !j.regroupAfter.After(j.now())
	if full || (!next.busy() && !j.queuedBeside(was)) {
		j.regroup(ctx, was)
		j.picture(ctx, next)
	}
	j.replace(ctx, was, next, nil)
}

func (j *Job) queuedBeside(a *album) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.ContainsFunc(j.albums, func(o *album) bool { return o != a && o.State == Queued })
}

// regroup makes up for what writing left for later. The album at hand, if
// any, is left to its caller.
func (j *Job) regroup(ctx context.Context, at *album) {
	if len(j.ungrouped) == 0 {
		return
	}
	err := j.tagging.Regroup(ctx, j.turn.Guard)
	switch {
	case ctx.Err() != nil:
		return // the scan at the next start does it
	case err != nil && j.turn.Busy(err):
		j.regroupAfter = j.now().Add(regroupAgain)
		return
	case err != nil:
		j.log.Warn("albums written are not regrouped yet", "err", err)
		j.regroupAfter = j.now().Add(regroupWithin)
		return
	}
	written := set(j.ungrouped)
	j.ungrouped, j.regroupAfter = nil, time.Time{}
	j.changing.Lock()
	defer j.changing.Unlock()
	if _, err := j.change(ctx, func(a *album) *album {
		if a == at || !written[a.ID] {
			return nil
		}
		next := *a
		if j.picture(ctx, &next); next.CoverArt == a.CoverArt {
			return nil
		}
		return &next
	}); err != nil {
		j.log.Error("albums of the bulk run not recorded", "err", err)
	}
}

// catchUp regroups what is left when no album is to be written: Stop came,
// or something was in the way. Answers how long to wait at most.
func (j *Job) catchUp(ctx context.Context, wait time.Duration) time.Duration {
	if len(j.ungrouped) > 0 && !j.regroupAfter.After(j.now()) {
		j.regroup(ctx, nil)
	}
	if len(j.ungrouped) > 0 {
		wait = min(wait, max(j.regroupAfter.Sub(j.now()), 0))
	}
	return wait
}

// started is an album whose task begins.
func (j *Job) started(ctx context.Context, a *album) (*album, error) {
	next := *a
	next.State, next.Seen = Writing, nil
	changes, err := j.changesTo(ctx, a)
	for _, c := range changes {
		next.Seen = append(next.Seen, c.ID)
	}
	return &next, err
}

// do does an album's task. halted: Stop came before it could begin.
func (j *Job) do(ctx context.Context, a *album) (became *album, halted bool) {
	var id string
	var err, noCover error
	later := !a.joined() // whose id is another one once it is regrouped
	if a.Task == taskUndo {
		agreed := j.regrouped(ctx, a)
		later = later && agreed == nil
		id, err = j.patiently(ctx, func(guard tagging.Guard) (string, error) {
			return j.tagging.Undo(ctx, ctx, guard, a.ChangeID, agreed, j.runID(), later)
		})
	} else {
		var req tagging.Request
		if req, noCover, err = j.request(ctx, a); err == nil {
			req.Later, req.Batch = later, j.runID()
			id, err = j.patiently(ctx, func(guard tagging.Guard) (string, error) { return j.tagging.Save(ctx, ctx, guard, req) })
		}
	}
	if errors.Is(err, tagrun.ErrHalted) {
		return a.unqueued(), true
	}
	next := *a
	next.Task, next.Seen, next.Before, next.UndoFailed, next.Error, next.Detail = "", nil, "", false, "", ""
	if err == nil {
		c, err := j.store.TagChangeByID(ctx, id)
		if err == nil {
			if later && c.Written > 0 {
				if len(j.ungrouped) == 0 {
					j.ungroupedAt = j.now()
				}
				j.ungrouped = append(j.ungrouped, a.ID)
			}
			next := j.ended(ctx, a, c)
			if next.State == Written && noCover != nil && !errors.Is(noCover, tagging.ErrNoCover) {
				next.State, next.Error = Failed, keyCoverLeft
			}
			return next, false
		}
		j.fail(&next, err)
		return &next, false
	}
	if a.Task == taskUndo {
		switch {
		case errors.Is(err, tagging.ErrUndone):
			if next.State = Undone; next.earlier() {
				next.State, next.Task = Queued, taskUndo
			}
			return &next, false
		case errors.Is(err, tagging.ErrNothingLeft), errors.Is(err, store.ErrNotFound):
			// Nor would there be the next time.
			if next.ChangeID = ""; next.earlier() {
				next.State, next.Task = Queued, taskUndo
				return &next, false
			}
		}
		next.UndoFailed = true
	}
	j.fail(&next, err)
	return &next, false
}

func (j *Job) runID() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil {
		return ""
	}
	return j.run.ID
}

// refusal is a failure by its key alone.
type refusal string

func (r refusal) Error() string { return string(r) }

// request is what writing an album comes down to, and why its cover is not
// part of it.
func (j *Job) request(ctx context.Context, a *album) (tagging.Request, error, error) {
	f, err := j.found(ctx, a.ID)
	if err != nil {
		return tagging.Request{}, nil, err
	}
	req := tagging.Request{Name: a.Name, CoverMissing: true, Hardlinks: j.hardlinks(), Changes: f.Missing, Together: f.Together}
	if a.Task == All {
		req.Changes = f.All
	}
	if a.effect(a.Task).Cover {
		req.Cover, err = j.cover(ctx, f.Release)
		if err != nil {
			// The rest is worth having without it.
			j.log.Warn("an album is written without its cover", "album", a.Name, "err", err)
		}
	}
	if req.Cover == "" {
		req.Changes = slices.DeleteFunc(req.Changes, func(c tagging.Change) bool { return len(c.Fields) == 0 })
		if len(req.Changes) == 0 && a.effect(a.Task).Cover {
			if errors.Is(err, tagging.ErrNoCover) {
				return req, err, refusal(keyCoverOut)
			}
			return req, err, refusal(keyNoCover)
		}
	}
	for i := range req.Changes {
		c := &req.Changes[i]
		c.Loose = slices.Collect(maps.Keys(c.Fields))
	}
	return req, err, nil
}

func (j *Job) cover(ctx context.Context, release json.RawMessage) (string, error) {
	var r pictured
	if err := json.Unmarshal(release, &r); err != nil {
		return "", err
	}
	if j.matcher == nil {
		return "", errNoAnswer
	}
	data, err := j.matcher.Cover(ctx, r.ID, r.ReleaseGroup, r.Artist, r.Title)
	if err != nil {
		return "", err
	}
	if data == nil {
		return "", tagging.ErrNoCover
	}
	return j.tagging.KeepCover(data)
}

// patiently is the turn's, given up with Stop.
func (j *Job) patiently(ctx context.Context, start func(tagging.Guard) (string, error)) (string, error) {
	return j.turn.Take(ctx, func() bool {
		j.mu.Lock()
		defer j.mu.Unlock()
		return j.halted
	}, start)
}
