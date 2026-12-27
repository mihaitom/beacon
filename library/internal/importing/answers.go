package importing

import (
	"context"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// What MusicBrainz answered is kept in the database: it is asked once a
// second at most, which for thousands of albums takes hours that a restart
// must not cost again.

const (
	// Albums are added to MusicBrainz all the time: noneKept is also for what
	// only a shop has (Match.passing).
	noneKept  = 7 * 24 * time.Hour
	matchKept = 30 * 24 * time.Hour
)

// known is an answer about a single album, match being nil for not found.
type known struct {
	match *Match
	asked time.Time
}

// recall reads the answers from before the start, once.
func (j *Job) recall(ctx context.Context) error {
	j.mu.Lock()
	done := j.matched != nil
	j.mu.Unlock()
	if done {
		return nil
	}
	all, err := j.store.ImportAnswers(ctx, j.now().Add(-noneKept), j.now().Add(-matchKept))
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.matched = map[string]known{}
	for _, k := range all {
		var match *Match
		if k.Match != nil {
			if err := store.Unpack(k.Match, &match); err != nil {
				j.log.Warn("what was found for an album in the import folder cannot be read, and is asked for again", "err", err)
				continue
			}
		}
		// A shop's stays, to be asked about at MusicBrainz only.
		if match.Outdated() || (match.passing() && !match.fromShop() && k.Asked.Before(j.now().Add(-noneKept))) {
			continue
		}
		// From before the shops were asked.
		if k.Parts == nil && match != nil && !match.Shops && !match.Clear && !match.Incomplete {
			continue
		}
		if k.Parts == nil {
			j.matched[k.Key] = known{match, k.Asked}
			continue
		}
		j.verdicts[k.Key] = &verdict{parts: k.Parts, joins: match != nil && match.Joins, match: match}
		if match != nil && match.Joins {
			for _, id := range k.Parts {
				j.proven[id] = k.Key
			}
		}
	}
	return nil
}

// keepAnswer notes one about an album, or about parts asked for together.
func (j *Job) keepAnswer(ctx context.Context, key string, parts []string, match *Match) {
	a := store.ImportAnswer{Key: key, Parts: parts, Asked: j.now()}
	var err error
	if match != nil {
		a.Match, err = store.Pack(match)
	}
	if err == nil {
		err = j.store.SaveImportAnswer(ctx, a)
	}
	if err != nil {
		j.log.Warn("what was found for an album in the import folder is not kept over a restart", "err", err)
	}
}

// recalled is an album with what is known about its files; with j.mu held.
func (j *Job) recalled(a *Album) *Album {
	if a.Matching != MatchWaiting {
		return a
	}
	k, found := j.matched[keyOf([]*Album{a})]
	if !found {
		return a
	}
	k.match.describe(a.songs)
	next := a.answered(k.match)
	if k.match.passing() {
		next.againAt = k.asked.Add(noneKept)
	}
	return next
}

// recallParts has parts shown to be one album compared by the release that
// showed it; with j.mu held.
func (j *Job) recallParts(albums map[string]*Album) {
	for key, v := range j.verdicts {
		if !v.answered() || !v.joins {
			continue
		}
		var parts []*Album
		for _, id := range v.parts {
			if a := albums[id]; a != nil && a.State == Ready && a.parts == nil {
				parts = append(parts, a)
			}
		}
		if len(parts) != len(v.parts) || keyOf(parts) != key {
			continue
		}
		for _, p := range parts {
			if p.found == (release{}) {
				albums[p.ID] = p.withFound(v.match.release())
			}
		}
	}
}

// answered is an album once MusicBrainz said something about it.
func (a *Album) answered(match *Match) *Album {
	if match == nil {
		next := *a
		next.Matching, next.Match, next.againAt = MatchNone, nil, time.Time{}
		return &next
	}
	r := match.release()
	next := a.withFound(r)
	next.Matching, next.Match, next.againAt = MatchFound, match, time.Time{}
	next.Revision = revisionOf(next.files, r.ID)
	return next
}
