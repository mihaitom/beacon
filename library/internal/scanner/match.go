package scanner

import (
	"math"
	"strings"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// match pairs files found at a new path with songs gone from their old one,
// so a moved, renamed or re-encoded file keeps its id, and with it every
// favourite, playlist entry and play that hangs on it.
//
// In this order: the MusicBrainz release track id, the same tags and
// length, the same path without the extension (an MP3 replaced by a FLAC).
// A match is only taken when it is the only one either way: a guess would
// hand one song's history to another.
//
// Returns new-file index -> gone-song index.
func match(newFiles []*readFile, gone []*store.KnownFile) map[int]int {
	out := map[int]int{}
	takenGone := map[int]bool{}
	tiers := []func(*readFile) string{
		func(r *readFile) string { return r.write.Track.MBReleaseTrackID },
		func(r *readFile) string {
			return tagKey(r.write.Track.Title, r.write.Track.DisplayArtist, r.write.Track.Album)
		},
		func(r *readFile) string { return withoutSuffix(r.write.Path) },
	}
	goneKeys := []func(*store.KnownFile) string{
		func(k *store.KnownFile) string { return k.ReleaseTrackID },
		func(k *store.KnownFile) string { return tagKey(k.Title, k.Artist, k.Album) },
		// A resolved duplicate put back is at the path it had before.
		func(k *store.KnownFile) string {
			return withoutSuffix(strings.TrimPrefix(k.Path, store.DuplicatesFolder+"/"))
		},
	}
	for tier := range tiers {
		byKey := map[string][]int{}
		for gi, g := range gone {
			if takenGone[gi] {
				continue
			}
			if k := goneKeys[tier](g); k != "" {
				byKey[k] = append(byKey[k], gi)
			}
		}
		claims := map[int][]int{} // gone index -> new indexes wanting it
		wants := map[int]int{}
		for ni, r := range newFiles {
			if _, done := out[ni]; done {
				continue
			}
			k := tiers[tier](r)
			if k == "" {
				continue
			}
			candidates := byKey[k]
			if tier == 1 {
				candidates = sameLength(candidates, gone, r.write.Props.Duration)
			}
			if len(candidates) != 1 {
				continue
			}
			wants[ni] = candidates[0]
			claims[candidates[0]] = append(claims[candidates[0]], ni)
		}
		for ni, gi := range wants {
			if len(claims[gi]) == 1 {
				out[ni] = gi
				takenGone[gi] = true
			}
		}
	}
	return out
}

func tagKey(title, artist, album string) string {
	if strings.TrimSpace(title) == "" {
		return ""
	}
	return tags.Fold(title) + "\x1f" + tags.Fold(artist) + "\x1f" + tags.Fold(album)
}

func sameLength(candidates []int, gone []*store.KnownFile, duration float64) []int {
	var out []int
	for _, gi := range candidates {
		if math.Abs(gone[gi].Duration-duration) <= 2 {
			out = append(out, gi)
		}
	}
	return out
}

func withoutSuffix(p string) string {
	if i := strings.LastIndexByte(p, '.'); i > strings.LastIndexByte(p, '/') {
		return p[:i]
	}
	return p
}
