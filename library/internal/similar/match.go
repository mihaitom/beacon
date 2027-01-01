package similar

import (
	"context"
	"regexp"
	"strings"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// Additions a service may or may not have on a title the files spell
// without them: "(Remastered 2011)", "- Radio Edit", "(feat. Someone)".
// Only these: "(Part 2)", "(Live)" or "- Remix" name another recording.
var (
	qualifier = `(?i)(re-?master(ed)?|radio edit|single edit|edit|single version|album version|` +
		`mono|stereo|explicit|clean|bonus track|feat\.?|ft\.?|featuring|with)\b`
	bracketed = regexp.MustCompile(`\s*[(\[{][^)\]}]*\b` + qualifier + `[^)\]}]*[)\]}]`)
	dashed    = regexp.MustCompile(`\s+[-–—]\s+[^-–—]*\b` + qualifier + `.*$`)
	featuring = regexp.MustCompile(`(?i)\s+(feat\.?|ft\.?|featuring)\s+.*$`)
	notWord   = regexp.MustCompile(`[^\p{L}\p{N}]+`)
)

// coreTitle is a title without those additions, folded: what two
// spellings of one recording share.
func coreTitle(title string) string {
	t := bracketed.ReplaceAllString(title, "")
	t = dashed.ReplaceAllString(t, "")
	t = featuring.ReplaceAllString(t, "")
	return strings.TrimSpace(notWord.ReplaceAllString(tags.Fold(t), " "))
}

var addition = regexp.MustCompile(`\s*[(\[{].*$|\s+[-–—]\s+.*$`)

// bareTitle is a title without any addition, a remixer's name too: enough to
// say whose song it is, not which recording.
func bareTitle(title string) string {
	return coreTitle(addition.ReplaceAllString(title, ""))
}

// artistNames are the names a credit may stand for: itself, and the
// first artist of "A feat. B", "A & B", "A, B".
var creditSplit = regexp.MustCompile(`(?i)\s+(feat\.?|ft\.?|featuring|&|and|x|with)\s+|,\s+`)

func artistNames(credit string) []string {
	names := []string{nameKey(credit)}
	if first := creditSplit.Split(credit, 2)[0]; first != credit {
		names = append(names, nameKey(first))
	}
	return names
}

func nameKey(name string) string { return tags.OrderName(name, "") }

// artistIndex finds library artists by MusicBrainz id or name.
type artistIndex struct {
	byMBID map[string]string
	byName map[string][]string
}

// artistIndex is built once per answer: it reads every artist.
func (s *Service) artistIndex(ctx context.Context) (*artistIndex, error) {
	if a, ok := ctx.Value(answerKey{}).(*answer); ok {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.idx == nil {
			idx, err := s.buildArtistIndex(ctx)
			if err != nil {
				return nil, err
			}
			a.idx = idx
		}
		return a.idx, nil
	}
	return s.buildArtistIndex(ctx)
}

func (s *Service) buildArtistIndex(ctx context.Context) (*artistIndex, error) {
	keys, err := s.Store.ArtistKeys(ctx)
	if err != nil {
		return nil, err
	}
	idx := &artistIndex{byMBID: map[string]string{}, byName: map[string][]string{}}
	for _, k := range keys {
		if k.MBID != "" {
			idx.byMBID[strings.ToLower(k.MBID)] = k.ID
		}
		n := nameKey(k.Name)
		idx.byName[n] = append(idx.byName[n], k.ID)
	}
	return idx, nil
}

// find is the library's artists a name or id stands for.
func (idx *artistIndex) find(name, mbid string) []string {
	if id, ok := idx.byMBID[strings.ToLower(mbid)]; ok && mbid != "" {
		return []string{id}
	}
	for _, n := range artistNames(name) {
		if ids := idx.byName[n]; len(ids) > 0 {
			return ids
		}
	}
	return nil
}

// match finds what another service named in the libraries the user may
// see, in the order named, each song once; what the library lacks is
// left out. The recording id decides first, then artist and title.
func (s *Service) match(ctx context.Context, wanted []Wanted, libs store.Libraries) ([]*store.Song, error) {
	if len(wanted) == 0 {
		return nil, nil
	}
	found := make([]*store.Song, len(wanted))

	var mbids []string
	for _, w := range wanted {
		if w.RecordingMBID != "" {
			mbids = append(mbids, w.RecordingMBID)
		}
	}
	byRecording := map[string][]*store.Song{}
	songs, err := s.Store.SongsByRecordings(ctx, mbids, libs)
	if err != nil {
		return nil, err
	}
	for _, sg := range songs {
		key := strings.ToLower(sg.MBRecordingID)
		byRecording[key] = append(byRecording[key], sg)
	}
	var rest []int
	for i, w := range wanted {
		if c := byRecording[strings.ToLower(w.RecordingMBID)]; w.RecordingMBID != "" && len(c) > 0 {
			found[i] = best(c, w.Album)
		} else {
			rest = append(rest, i)
		}
	}

	if len(rest) > 0 {
		idx, err := s.artistIndex(ctx)
		if err != nil {
			return nil, err
		}
		artistsOf := make(map[int][]string, len(rest))
		seen := map[string]bool{}
		var artistIDs []string
		for _, i := range rest {
			ids := idx.find(wanted[i].Artist, "")
			artistsOf[i] = ids
			for _, id := range ids {
				if !seen[id] {
					seen[id] = true
					artistIDs = append(artistIDs, id)
				}
			}
		}
		songs, err := s.Store.SongsByArtists(ctx, artistIDs, libs)
		if err != nil {
			return nil, err
		}
		byArtist := map[string][]*store.Song{}
		for _, sg := range songs {
			for _, a := range sg.Artists {
				byArtist[a.ID] = append(byArtist[a.ID], sg)
			}
		}
		for _, i := range rest {
			var candidates []*store.Song
			for _, id := range artistsOf[i] {
				candidates = append(candidates, byArtist[id]...)
			}
			found[i] = byTitle(candidates, wanted[i])
		}
	}

	var out []*store.Song
	taken := map[string]bool{}
	for _, sg := range found {
		if sg != nil && !taken[sg.ID] {
			taken[sg.ID] = true
			out = append(out, sg)
		}
	}
	return out, nil
}

// byTitle is the candidate with the title as spelled, else with its core.
func byTitle(candidates []*store.Song, w Wanted) *store.Song {
	exact, core := tags.Fold(w.Title), coreTitle(w.Title)
	var same, alike []*store.Song
	for _, sg := range candidates {
		switch {
		case tags.Fold(sg.Title) == exact:
			same = append(same, sg)
		case core != "" && coreTitle(sg.Title) == core:
			alike = append(alike, sg)
		}
	}
	if len(same) > 0 {
		return best(same, w.Album)
	}
	if len(alike) > 0 {
		return best(alike, w.Album)
	}
	return nil
}

// best is the copy on the album named, else one not on a compilation.
func best(songs []*store.Song, album string) *store.Song {
	if album != "" {
		folded, core := tags.Fold(album), coreTitle(album)
		for _, sg := range songs {
			if tags.Fold(sg.Album) == folded {
				return sg
			}
		}
		for _, sg := range songs {
			if core != "" && coreTitle(sg.Album) == core {
				return sg
			}
		}
	}
	for _, sg := range songs {
		if !sg.Compilation {
			return sg
		}
	}
	return songs[0]
}
