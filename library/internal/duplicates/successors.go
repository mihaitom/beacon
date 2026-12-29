package duplicates

import (
	"context"
	"slices"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// Why a song is suggested as a missing one's successor, best first.
const (
	ReasonRecording   = "recording"   // the same MusicBrainz recording
	ReasonFingerprint = "fingerprint" // the same audio
	ReasonTags        = "tags"        // the same artist, title and length
)

const (
	// The new file and the old one's leaving are often seen by different
	// scans, in either order: copied in first, the old one deleted later.
	addedSlack = 24 * time.Hour
	// Fingerprinting decodes a file each; only so many of the songs added
	// that are closest in length are tried.
	maxFingerprinted = 20
)

// Suggestion is a present song that is probably a missing one's file.
type Suggestion struct {
	ID     string
	Reason string
}

// fingerprintCache is Fingerprints that can say what they remember of a
// file no longer there.
type fingerprintCache interface {
	MatchRemembered(ctx context.Context, remembered, b store.DuplicateCandidate) bool
}

// Successors suggests songs added since a missing one went that are
// probably its file, re-encoded or re-tagged: by the duplicate search's
// rules, against the songs added since it went missing. Best first. Of its own
// library only while those are kept apart.
func (j *Job) Successors(ctx context.Context, missingID string) ([]Suggestion, error) {
	m, since, err := j.store.MissingCandidate(ctx, missingID)
	if err != nil {
		return nil, err
	}
	added, err := j.store.SongsAddedSince(ctx, since-int64(addedSlack/time.Second))
	if err != nil {
		return nil, err
	}
	if j.store.LibrariesApart(ctx) {
		added = slices.DeleteFunc(added, func(c store.DuplicateCandidate) bool { return c.LibraryID != m.LibraryID })
	}
	var fp fingerprintCache
	if c, ok := j.fp.(fingerprintCache); ok {
		fp = c
	}
	return successors(ctx, m, added, fp), nil
}

func successors(ctx context.Context, missing store.DuplicateCandidate, added []store.DuplicateCandidate, fp fingerprintCache) []Suggestion {
	m := newCandidate(missing)
	key := tagKey(m)
	type found struct {
		c    *candidate
		rank int
	}
	var out []found
	var unsure []*candidate
	for _, a := range added {
		c := newCandidate(a)
		switch {
		case m.Recording != "" && c.Recording == m.Recording && sameSong(c, m) && sameLength(ctx, c, m, true, nil):
			out = append(out, found{c, 0})
		case key != "" && tagKey(c) == key && sameSong(c, m) && sameLength(ctx, c, m, false, nil):
			out = append(out, found{c, 2})
		default:
			unsure = append(unsure, c)
		}
	}
	if fp != nil && m.Duration > 0 {
		// The closest in length first: a re-encode keeps it.
		slices.SortFunc(unsure, func(a, b *candidate) int {
			da, db := abs(a.Duration-m.Duration), abs(b.Duration-m.Duration)
			switch {
			case da < db:
				return -1
			case da > db:
				return 1
			}
			return 0
		})
		for _, c := range unsure[:min(len(unsure), maxFingerprinted)] {
			if ctx.Err() != nil {
				break
			}
			if abs(c.Duration-m.Duration) <= durationTolerance && fp.MatchRemembered(ctx, m.DuplicateCandidate, c.DuplicateCandidate) {
				out = append(out, found{c, 1})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b found) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		if better(a.c, b.c) {
			return -1
		}
		if better(b.c, a.c) {
			return 1
		}
		return 0
	})
	reasons := []string{ReasonRecording, ReasonFingerprint, ReasonTags}
	suggestions := make([]Suggestion, len(out))
	for i, f := range out {
		suggestions[i] = Suggestion{ID: f.c.ID, Reason: reasons[f.rank]}
	}
	return suggestions
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
