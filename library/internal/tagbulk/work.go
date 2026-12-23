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
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

const (
	// askAgain is how long after no answer an album is asked for again.
	askAgain = 5 * time.Minute
	// outage is how long nothing is asked after no answer: for the next
	// album it would most likely be the same.
	outage = 30 * time.Second
	// maxTries is how often an album may be the only one without an answer.
	maxTries = 2
)

// The keys of a failure that is not tagging's.
const (
	keyNoAnswer = "musicbrainz_unreachable"
	keyNoCover  = "cover_unreachable"
	keyCoverOut = "cover_gone"
	// The tags are written, the picture could not be had.
	keyCoverLeft  = "cover_left"
	keyUnreadable = "unreadable"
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
		if a.State != Writing {
			return nil
		}
		return j.cutOff(ctx, a)
	}); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, a := range j.albums {
		if a.busy() {
			j.progress.Total++
		}
	}
	return nil
}

// cutOff is an album whose writing or undoing a stop interrupted. Where
// nothing got into the files it waits for its turn again.
func (j *Job) cutOff(ctx context.Context, a *album) *album {
	again := *a
	again.State, again.StartedAt = Queued, 0
	changes, _, err := j.store.TagChanges(ctx, store.TagChangeFilter{Album: a.ID, Limit: 10})
	if err != nil {
		j.log.Error("what became of an album is not known", "album", a.Name, "err", err)
		return &again
	}
	kind, target := store.TagSave, ""
	if a.Task == taskUndo {
		kind, target = store.TagUndo, a.ChangeID
	}
	for _, c := range changes {
		if c.CreatedAt >= a.StartedAt && c.Kind == kind && c.What == store.ChangeTags && c.TargetID == target && c.Written > 0 {
			return j.ended(ctx, a, c)
		}
	}
	return &again
}

// ended is an album after a change to it.
func (j *Job) ended(ctx context.Context, a *album, c store.TagChange) *album {
	next := *a
	undo := a.Task == taskUndo
	next.Task, next.StartedAt, next.Error, next.Detail = "", 0, "", ""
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
	default:
		next.State = Written
	}
	// Its picture may be another one now.
	if art, _, err := j.store.AlbumPicture(ctx, a.ID); err == nil {
		next.CoverArt = art
	}
	return &next
}

// Run works on the run until ctx ends.
func (j *Job) Run(ctx context.Context) {
	for ctx.Err() == nil {
		a, asking, wait := j.next(ctx)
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
	var first *album
	for _, a := range j.albums {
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
	j.cancelAsk = cancel
	return first, asking, 0
}

// ── searching ───────────────────────────────────────────────────────────────

func (j *Job) search(ctx context.Context, a *album) {
	defer func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.cancelAsk()
		j.cancelAsk = nil
	}()
	next, f, err := j.look(ctx, a)
	if ctx.Err() != nil {
		return // it still waits
	}
	switch {
	case errors.Is(err, ondisk.ErrOutOfReach):
		j.awaitFolder(a)
		return // it still waits
	case errors.Is(err, errNoAnswer):
		j.log.Info("no answer about an album yet", "album", a.Name, "err", err)
		j.mu.Lock()
		if !a.awayAt.IsZero() && j.answered.After(a.awayAt) {
			next.tries++
		}
		next.awayAt = j.now()
		j.pausedTo = next.awayAt.Add(outage)
		j.mu.Unlock()
		if next.State = Unavailable; next.tries >= maxTries {
			next.State, next.Error = Failed, keyNoAnswer
		}
	case err != nil:
		j.fail(next, err)
	}
	j.replace(ctx, a, next, f)
}

func (j *Job) fail(a *album, err error) {
	a.State = Failed
	var no refusal
	if errors.As(err, &no) {
		a.Error, a.Detail = string(no), ""
	} else {
		a.Error, a.Detail = j.rules.Name(err)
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
func (j *Job) reached(ctx context.Context, album string) error {
	songs, err := j.store.TagSongs(ctx, nil, []string{album})
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, s := range songs {
		if !seen[s.LibraryPath] && !ondisk.Reachable(s.LibraryPath) {
			return ondisk.ErrOutOfReach
		}
		seen[s.LibraryPath] = true
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.unreachable = false
	return nil
}

// look asks for an album and works out what its match would change.
func (j *Job) look(ctx context.Context, a *album) (*album, *found, error) {
	next, f, err := j.lookAt(ctx, a)
	if ctx.Err() != nil || (next.State == Found && next.Locked == 0 && err == nil) {
		return next, f, err
	}
	// What did not go well may be the folder's fault.
	if away := j.reached(ctx, a.ID); away != nil {
		return next, nil, away
	}
	return next, f, err
}

func (j *Job) lookAt(ctx context.Context, a *album) (*album, *found, error) {
	next := *a
	next.Error, next.Detail = "", ""
	files, err := j.tagging.Read(ctx, nil, []string{a.ID})
	if err != nil {
		return &next, nil, err
	}
	next.Songs, next.Locked = len(files), 0
	for _, f := range files {
		if f.Locked != "" {
			next.Locked++
		}
	}
	if len(files) == 0 {
		return &next, nil, store.ErrNotFound
	}
	if !slices.ContainsFunc(files, func(f tagging.File) bool { return f.Locked != tagging.LockedUnreadable }) {
		return &next, nil, refusal(keyUnreadable)
	}
	if err := j.reached(ctx, a.ID); err != nil {
		return &next, nil, err
	}
	match, err := j.ask(ctx, files)
	if err != nil {
		return &next, nil, errors.Join(errNoAnswer, err)
	}
	j.mu.Lock()
	j.answered = j.now()
	j.mu.Unlock()
	if match == nil {
		next.State = None
		return &next, nil, nil
	}
	next.State, next.Release, next.Clear, next.Doubts = Found, match.ReleaseID(), match.Clear, match.Doubts
	f := &found{Release: match.Release}
	for try := range 3 {
		if err = j.weigh(ctx, &next, f, files, match); !errors.Is(err, tagwrite.ErrChanged) || try == 2 {
			break
		}
		// Written by somebody while MusicBrainz was asked.
		if files, err = j.tagging.Read(ctx, nil, []string{a.ID}); err != nil {
			break
		}
	}
	return &next, f, err
}

func (j *Job) ask(ctx context.Context, files []tagging.File) (*importing.Match, error) {
	req := importing.MatchRequest{}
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

// weigh fills in what both ways of writing would do.
func (j *Job) weigh(ctx context.Context, a *album, f *found, files []tagging.File, match *importing.Match) error {
	var release pictured
	if err := json.Unmarshal(match.Release, &release); err != nil {
		return err
	}
	cover := release.HasCover && !slices.ContainsFunc(files, func(f tagging.File) bool { return f.HasCover })
	if cover {
		_, has, err := j.store.AlbumPicture(ctx, a.ID)
		if err != nil {
			return err
		}
		cover = !has
	}
	var err error
	if a.Missing, f.Missing, err = j.effect(ctx, files, match.Fields, Missing, cover); err != nil {
		return err
	}
	if sameChanges(files, match.Fields) {
		a.All, f.All = a.Missing, f.Missing
		return nil
	}
	a.All, f.All, err = j.effect(ctx, files, match.Fields, All, cover)
	return err
}

// sameChanges: nothing the songs have is another value than the match's.
func sameChanges(files []tagging.File, match map[string]map[string][]string) bool {
	return !slices.ContainsFunc(files, func(f tagging.File) bool {
		return f.Locked == "" && len(wanted(f.Fields, match[f.ID], Missing)) != len(wanted(f.Fields, match[f.ID], All))
	})
}

func (j *Job) effect(ctx context.Context, files []tagging.File, match map[string]map[string][]string, mode string, cover bool) (Effect, []tagging.Change, error) {
	var changes []tagging.Change
	fields := map[string]map[string][]string{}
	for _, f := range files {
		if f.Locked != "" {
			continue
		}
		fields[f.ID] = f.Fields
		if w := wanted(f.Fields, match[f.ID], mode); len(w) > 0 || cover {
			changes = append(changes, tagging.Change{ID: f.ID, Revision: f.Revision, Fields: w, Loose: slices.Collect(maps.Keys(w))})
		}
	}
	e := Effect{Cover: cover && len(changes) > 0}
	if len(changes) == 0 {
		return e, nil, nil
	}
	p, err := j.tagging.Preview(ctx, tagging.Request{Changes: changes})
	if err != nil {
		return e, nil, err
	}
	// Where a format cannot hold a value, what it holds instead may be what
	// is there already.
	names := map[string]bool{}
	kept := changes[:0]
	for _, c := range changes {
		for _, fit := range p.Fitted[c.ID] {
			if c.Fields[fit.Field] = fit.Values; fit.Values == nil || sameValues(fit.Field, fields[c.ID][fit.Field], fit.Values) {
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
	if err := j.reached(ctx, a.ID); errors.Is(err, ondisk.ErrOutOfReach) {
		j.awaitFolder(a)
		return // still in line
	}
	started := *a
	started.State, started.StartedAt = Writing, time.Now().Unix()
	if !j.replace(ctx, a, &started, nil) {
		return
	}
	next := j.do(ctx, &started)
	if ctx.Err() != nil {
		return // Load finds out at the next start
	}
	j.replace(ctx, &started, next, nil)
	if next.busy() {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.progress.Done++
}

func (j *Job) do(ctx context.Context, a *album) *album {
	var id string
	var err, noCover error
	if a.Task == taskUndo {
		id, err = j.patiently(ctx, func(guard tagging.Guard) (string, error) {
			return j.tagging.Undo(ctx, ctx, guard, a.ChangeID, nil)
		})
	} else {
		var req tagging.Request
		if req, noCover, err = j.request(ctx, a); err == nil {
			id, err = j.patiently(ctx, func(guard tagging.Guard) (string, error) { return j.tagging.Save(ctx, guard, req) })
		}
	}
	if errors.Is(err, errHalted) {
		return a.unqueued()
	}
	next := *a
	next.Task, next.StartedAt, next.Before, next.UndoFailed, next.Error, next.Detail = "", 0, "", false, "", ""
	if err == nil {
		c, err := j.store.TagChangeByID(ctx, id)
		if err == nil {
			next := j.ended(ctx, a, c)
			if next.State == Written && noCover != nil && !errors.Is(noCover, tagging.ErrNoCover) {
				next.State, next.Error = Failed, keyCoverLeft
			}
			return next
		}
		j.fail(&next, err)
		return &next
	}
	if a.Task == taskUndo {
		switch {
		case errors.Is(err, tagging.ErrUndone):
			if next.State = Undone; next.earlier() {
				next.State, next.Task = Queued, taskUndo
			}
			return &next
		case errors.Is(err, tagging.ErrNothingLeft), errors.Is(err, store.ErrNotFound):
			// Nor would there be the next time.
			if next.ChangeID = ""; next.earlier() {
				next.State, next.Task = Queued, taskUndo
				return &next
			}
		}
		next.UndoFailed = true
	}
	j.fail(&next, err)
	return &next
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
	req := tagging.Request{Name: a.Name, CoverMissing: true, Changes: f.Missing}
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

var errHalted = errors.New("called off")

// patiently starts a change once nothing else is under way, and answers when
// it is over. A scan of a large library or a measuring can take hours, so
// Stop is heard meanwhile.
func (j *Job) patiently(ctx context.Context, start func(tagging.Guard) (string, error)) (string, error) {
	for {
		over := make(chan struct{})
		id, err := start(func(f func() error) error {
			defer close(over)
			return j.rules.Guard(f)
		})
		if err == nil {
			<-over
			return id, nil
		}
		if !j.rules.Busy(err) {
			return "", err
		}
		j.mu.Lock()
		halted := j.halted
		j.mu.Unlock()
		if halted {
			return "", errHalted
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(j.patience):
		}
	}
}
