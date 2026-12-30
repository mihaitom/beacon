package api

import (
	"net/http"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// AlbumGap is an album in GET /library/v1/tagging/albums.
type AlbumGap struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Artist   string   `json:"artist"`
	CoverArt string   `json:"coverArt"`
	Lacks    []string `json:"lacks"`
	// Open: it lacks something, neither left as it is nor searched for in vain.
	Open bool `json:"open"`
}

// albumGaps is GET /tagging/albums: how many albums there are, how many of
// them lack what, and a page of those lacking something, or with ?lacks=
// just that. With ?q= it is a page of all albums with those words, tidy
// ones too: to find one to edit. ?lacks=all is every album there is. `other`
// is how many have a song that sounds like another one (sound-check/songs),
// `left` how many are left as they are, which only words or ?lacks=all find,
// `searched` how many lack only what a search found nobody to have, which
// ?lacks=searched lists, and `open` how many of the others sound different or
// lack something. ?id= lists just that album, whatever it lacks.
func (s *Server) albumGaps(r *http.Request, _ *caller) (any, error) {
	all, err := s.store.AlbumGaps(r.Context())
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	counts, tidy, other, open, left, searched := map[string]int{}, 0, 0, 0, 0, 0
	for _, a := range all {
		switch {
		case a.Left:
			left++
		case a.Searched:
			searched++
		default:
			for _, kind := range a.Lacks {
				counts[kind]++
			}
		}
		if len(a.Lacks) == 0 {
			tidy++
		}
		if a.SoundsOther {
			other++
		}
		if a.SoundsOther || a.Incomplete() {
			open++
		}
	}
	found := gapsListed(all, q.Get("lacks"), q.Get("q"))
	if id := q.Get("id"); id != "" {
		found = slices.DeleteFunc(slices.Clone(all), func(a store.AlbumGap) bool { return a.ID != id })
	}
	offset, limit := pageOf(r)
	albums := []AlbumGap{}
	for _, a := range page(found, offset, limit) {
		albums = append(albums, AlbumGap{ID: a.ID, Name: a.Name, Artist: a.Artist, CoverArt: a.CoverArt, Lacks: a.Lacks, Open: a.Incomplete()})
	}
	return map[string]any{"albums": len(all), "tidy": tidy, "lacks": counts,
		"other": other, "left": left, "searched": searched, "open": open, "total": len(found), "found": albums}, nil
}

// everyAlbum in place of what is lacking: to match the tidy ones again too.
const everyAlbum = "all"

// searchedAlbums in place of it: those a search found nothing more for.
const searchedAlbums = "searched"

// gapsListed are the albums GET /tagging/albums lists for a filter.
func gapsListed(all []store.AlbumGap, lacks, q string) []store.AlbumGap {
	words := strings.Fields(tags.Fold(q))
	every := lacks == everyAlbum
	found := []store.AlbumGap{}
	for _, a := range all {
		wanted := every || a.Incomplete()
		if len(words) > 0 {
			wanted = a.Says(words)
		}
		if lacks == searchedAlbums {
			if a.Searched && a.Says(words) {
				found = append(found, a)
			}
			continue
		}
		if wanted && (every || lacks == "" || slices.Contains(a.Lacks, lacks)) {
			found = append(found, a)
		}
	}
	return found
}
