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
}

// albumGaps is GET /tagging/albums: how many albums there are, how many of
// them lack what, and a page of those lacking something, or with ?lacks=
// just that. With ?q= it is a page of all albums with those words, tidy
// ones too: to find one to edit.
func (s *Server) albumGaps(r *http.Request, _ *caller) (any, error) {
	all, err := s.store.AlbumGaps(r.Context())
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	lacks, words := q.Get("lacks"), strings.Fields(tags.Fold(q.Get("q")))
	counts, tidy := map[string]int{}, 0
	found := []store.AlbumGap{}
	for _, a := range all {
		for _, kind := range a.Lacks {
			counts[kind]++
		}
		if len(a.Lacks) == 0 {
			tidy++
		}
		wanted := len(a.Lacks) > 0
		if len(words) > 0 {
			wanted = a.Says(words)
		}
		if wanted && (lacks == "" || slices.Contains(a.Lacks, lacks)) {
			found = append(found, a)
		}
	}
	offset, limit := pageOf(r)
	albums := []AlbumGap{}
	for _, a := range page(found, offset, limit) {
		albums = append(albums, AlbumGap(a))
	}
	return map[string]any{"albums": len(all), "tidy": tidy, "lacks": counts,
		"total": len(found), "found": albums}, nil
}
