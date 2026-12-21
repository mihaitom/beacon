package subsonic

import (
	"context"
	"strings"

	"github.com/mihaitom/beacon/library/internal/similar"
	"github.com/mihaitom/beacon/library/internal/store"
)

// WithSimilar answers similar songs, top songs and similar artists; without
// it they answer empty.
func (s *Server) WithSimilar(svc *similar.Service) *Server {
	s.similar = svc
	return s
}

// getSimilarSongs takes a song, album or artist id, as Navidrome does for
// both versions.
func (s *Server) getSimilarSongs(set func(*Response, *Songs)) handler {
	return func(ctx context.Context, r *request) (*Response, error) {
		id, err := r.required("id")
		if err != nil {
			return nil, err
		}
		list := &Songs{}
		if s.similar != nil {
			songs, err := s.similar.SimilarSongs(ctx, id, clamp(r.intOr("count", 50), 0, 500), r.user.ID, r.libs)
			if err != nil {
				return nil, err
			}
			list.Songs = children(songs)
		} else if _, err := s.store.ItemType(ctx, id, r.libs); err != nil {
			return nil, err
		}
		resp := s.envelope()
		set(resp, list)
		return resp, nil
	}
}

// getTopSongs takes the artist by id (topSongsByArtistId) or by name; the
// id wins where both come.
func (s *Server) getTopSongs(ctx context.Context, r *request) (*Response, error) {
	id, name := r.str("id"), r.str("artist")
	if id == "" && name == "" {
		return nil, fail(ErrMissingParam, "required parameter is missing: artist or id")
	}
	resp := s.envelope()
	resp.TopSongs = &Songs{}
	if s.similar == nil {
		return resp, nil
	}
	// An artist the library does not hold has no songs here: empty, as
	// Navidrome answers.
	var artist *store.Artist
	var err error
	if id != "" {
		artist, _, err = s.store.Artist(ctx, id, r.libs)
	} else {
		artist, err = s.similar.ArtistByName(ctx, name, r.libs)
	}
	if err != nil {
		return resp, nil
	}
	songs, err := s.similar.TopSongs(ctx, artist, clamp(r.intOr("count", 50), 0, 500), r.user.ID, r.libs)
	if err != nil {
		return nil, err
	}
	resp.TopSongs.Songs = children(songs)
	return resp, nil
}

// getArtistInfo answers both versions: the MusicBrainz id, the picture
// the services have, and similar artists, those the library holds and
// with includeNotPresent the others by name. No biography (see the plan).
// A similar artist the library lacks has no id to open it by: "-1", as
// Navidrome marks it.
func (s *Server) getArtistInfo(v2 bool) handler {
	return func(ctx context.Context, r *request) (*Response, error) {
		id, err := r.required("id")
		if err != nil {
			return nil, err
		}
		artist, _, err := s.store.Artist(ctx, id, r.libs)
		if err != nil {
			return nil, err
		}
		base := ArtistInfoBase{MusicBrainzID: artist.MBID}
		var present []*store.Artist
		var others []string
		if s.similar != nil {
			present, others, err = s.similar.SimilarArtists(ctx, artist, clamp(r.intOr("count", 20), 0, 100),
				r.boolOr("includeNotPresent", false), r.libs)
			if err != nil {
				return nil, err
			}
			// After the lookup above, which may just have found it.
			picture, err := s.store.ArtistPicture(ctx, artist.ID, r.libs)
			if err != nil {
				return nil, err
			}
			if picture != "" {
				base.SmallImageURL, base.MediumImageURL, base.LargeImageURL = pictureSizes(picture)
				if base.PictureCredit, err = s.store.ArtistPictureCredit(ctx, artist.ID, picture); err != nil {
					return nil, err
				}
			}
		}
		resp := s.envelope()
		if !v2 {
			info := &ArtistInfo{ArtistInfoBase: base}
			for _, a := range present {
				info.SimilarArtists = append(info.SimilarArtists, artistV1(a))
			}
			for _, name := range others {
				info.SimilarArtists = append(info.SimilarArtists, ArtistV1{ID: "-1", Name: name})
			}
			resp.ArtistInfo = info
			return resp, nil
		}
		info := &ArtistInfo2{ArtistInfoBase: base}
		for _, a := range present {
			info.SimilarArtists = append(info.SimilarArtists, artistID3(a))
		}
		for _, name := range others {
			info.SimilarArtists = append(info.SimilarArtists, artistID3(&store.Artist{ID: "-1", Name: name}))
		}
		resp.ArtistInfo2 = info
		return resp, nil
	}
}

// pictureSizes are Deezer's sizes of one picture, from its address.
func pictureSizes(large string) (small, medium, big string) {
	if !strings.Contains(large, "/1000x1000-") {
		return large, large, large
	}
	return strings.Replace(large, "/1000x1000-", "/250x250-", 1),
		strings.Replace(large, "/1000x1000-", "/500x500-", 1), large
}

func (s *Server) getAlbumInfo(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	album, _, err := s.store.Album(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.AlbumInfo = &AlbumInfo{MusicBrainzID: album.MBAlbumID}
	return resp, nil
}
