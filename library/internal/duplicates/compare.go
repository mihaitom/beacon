package duplicates

import (
	"context"

	"github.com/mihaitom/beacon/library/internal/store"
)

// What a search goes by, for two songs outside of one: a file about to come
// in, and the song it may be.

// SameTitle: one recording, or the same artist and title, and the same
// version of it: a live take or a remix is another song, a radio edit may
// be the same (SameAudio).
func SameTitle(a, b store.DuplicateCandidate) bool {
	x, y := newCandidate(a), newCandidate(b)
	if !sameSong(x, y) {
		return false
	}
	if a.Recording != "" && a.Recording == b.Recording {
		return true
	}
	artist := primaryArtist(a.Artist)
	return x.base != "" && x.base == y.base && !placeholderTitle.MatchString(x.base) &&
		!placeholderArtists[artist] && artist == primaryArtist(b.Artist)
}

// Letters is a text by its letters and digits alone, without case or accents:
// file names lack or replace the rest.
func Letters(s string) string { return normalize(s) }

// PrimaryArtist is the first of those a credit names, as Letters.
func PrimaryArtist(credit string) string { return primaryArtist(credit) }

// SameLength: they need no comparing by ear.
func SameLength(a, b store.DuplicateCandidate) bool {
	return sameLength(context.Background(), &candidate{DuplicateCandidate: a}, &candidate{DuplicateCandidate: b}, true, nil)
}

// SameAudio tells whether two songs of other lengths are one recording, cut
// differently. It reads both files; an error is one that cannot be read now.
func (j *Job) SameAudio(ctx context.Context, a, b store.DuplicateCandidate) (bool, error) {
	if h, ok := j.fp.(interface {
		Heard(ctx context.Context, a, b store.DuplicateCandidate) (bool, error)
	}); ok {
		return h.Heard(ctx, a, b)
	}
	return j.fp != nil && j.fp.Match(ctx, a, b), nil
}

// Quality is 1 where a is of better quality than b, -1 where it is of worse,
// 0 where they are about the same.
func Quality(a, b store.DuplicateCandidate) int {
	if x, y := isBroken(newCandidate(a)), isBroken(newCandidate(b)); x != y {
		if y {
			return 1
		}
		return -1
	}
	if x, y := formatRank(a.Suffix), formatRank(b.Suffix); x != y {
		if x > y {
			return 1
		}
		return -1
	}
	// The same encoder's settings differ by a little from song to song.
	switch {
	case a.Bitrate*10 >= b.Bitrate*12 && a.Bitrate > 0 && b.Bitrate > 0:
		return 1
	case b.Bitrate*10 >= a.Bitrate*12 && a.Bitrate > 0 && b.Bitrate > 0:
		return -1
	}
	return 0
}
