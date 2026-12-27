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
	// Albums are added to MusicBrainz all the time: what only a shop has is
	// kept no longer than nothing.
	noneKept  = 7 * 24 * time.Hour
	matchKept = 30 * 24 * time.Hour
)

// recall reads the answers from before the start, once.
func (j *Job) recall(ctx context.Context) error {
	j.mu.Lock()
	done := j.matched != nil
	j.mu.Unlock()
	if done {
		return nil
	}
	known, err := j.store.ImportAnswers(ctx, j.now().Add(-noneKept), j.now().Add(-matchKept))
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.matched = map[string]*Match{}
	for _, k := range known {
		var match *Match
		if k.Match != nil {
			if err := store.Unpack(k.Match, &match); err != nil {
				j.log.Warn("what was found for an album in the import folder cannot be read, and is asked for again", "err", err)
				continue
			}
		}
		if match.Outdated() || (match.fromShop() && k.Asked.Before(j.now().Add(-noneKept))) {
			continue
		}
		if k.Parts == nil {
			j.matched[k.Key] = match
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
	match, known := j.matched[keyOf([]*Album{a})]
	if !known {
		return a
	}
	match.describe(a.songs)
	return a.answered(match)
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
		next.Matching = MatchNone
		return &next
	}
	r := match.release()
	next := a.withFound(r)
	next.Matching, next.Match = MatchFound, match
	next.Revision = revisionOf(next.files, r.ID)
	return next
}
