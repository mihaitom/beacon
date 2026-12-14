package subsonic

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// Subsonic v1's browsing, for apps that browse by folder: the same
// queries as the v2 calls, in the older shapes, as Navidrome answers them.

func (s *Server) getIndexes(ctx context.Context, r *request) (*Response, error) {
	resp := s.envelope()
	modified := s.lastModified()
	resp.Indexes = &Indexes{IgnoredArticles: strings.Join(tags.IgnoredArticles, " "), LastModified: modified}
	// Nothing changed since the app's copy: an empty index says so.
	if since := int64(r.intOr("ifModifiedSince", 0)); since > 0 && modified <= since {
		return resp, nil
	}
	artists, err := s.store.Artists(ctx, r.folders())
	if err != nil {
		return nil, err
	}
	for _, a := range byIndexLetter(artists) {
		letter := tags.IndexLetter(a.OrderName)
		n := len(resp.Indexes.Index)
		if n == 0 || resp.Indexes.Index[n-1].Name != letter {
			resp.Indexes.Index = append(resp.Indexes.Index, IndexV1{Name: letter})
			n++
		}
		resp.Indexes.Index[n-1].Artists = append(resp.Indexes.Index[n-1].Artists, artistV1(a))
	}
	return resp, nil
}

// getMusicDirectory is an artist's albums or an album's songs. A song is
// no directory, as in Navidrome.
func (s *Server) getMusicDirectory(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	kind, err := s.store.ItemType(ctx, id, r.libs)
	if errors.Is(err, store.ErrNotFound) || (err == nil && kind == store.ItemSong) {
		return nil, fail(ErrNotFound, "Directory not found")
	}
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	if kind == store.ItemArtist {
		artist, albums, err := s.store.Artist(ctx, id, r.libs)
		if err != nil {
			return nil, err
		}
		resp.Directory = &Directory{ID: artist.ID, Name: artist.Name, AlbumCount: len(albums), kind: store.ItemArtist}
		for _, a := range albums {
			resp.Directory.Child = append(resp.Directory.Child, albumChild(a))
		}
		return resp, nil
	}
	album, songs, err := s.store.Album(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	resp.Directory = &Directory{
		ID: album.ID, Name: withVersion(album.Name, album.Version), Parent: album.ArtistID,
		CoverArt: album.CoverArt, SongCount: album.SongCount, Child: children(songs), kind: store.ItemAlbum,
	}
	return resp, nil
}

func (s *Server) getAlbumList(ctx context.Context, r *request) (*Response, error) {
	albums, err := s.albumList(ctx, r)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.AlbumList = &AlbumList{}
	for _, a := range albums {
		resp.AlbumList.Album = append(resp.AlbumList.Album, albumChild(a))
	}
	return resp, nil
}

func (s *Server) search2(ctx context.Context, r *request) (*Response, error) {
	artists, albums, songs, err := s.search(ctx, r)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.SearchResult2 = v1Result(artists, albums, songs)
	return resp, nil
}

func (s *Server) getStarred(ctx context.Context, r *request) (*Response, error) {
	artists, albums, songs, err := s.starred(ctx, r)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Starred = v1Result(artists, albums, songs)
	return resp, nil
}

func v1Result(artists []*store.Artist, albums []*store.Album, songs []*store.Song) *SearchResult2 {
	out := &SearchResult2{Song: children(songs)}
	for _, a := range artists {
		out.Artist = append(out.Artist, artistV1(a))
	}
	for _, a := range albums {
		out.Album = append(out.Album, albumChild(a))
	}
	return out
}

// albumChild is an album as a directory entry, Navidrome's fields.
func albumChild(a *store.Album) Child {
	created := time.Unix(a.Created, 0).UTC()
	name := withVersion(a.Name, a.Version)
	c := Child{
		ID: a.ID, Parent: a.ArtistID, IsDir: true, Title: name, Name: name, Album: name, Artist: a.Artist,
		Year: a.Year, Genre: a.Genre, CoverArt: a.CoverArt, Duration: int(a.Duration + 0.5),
		Created: &created, ArtistID: a.ArtistID, SongCount: a.SongCount,
		OpenSubsonicChild: &OpenSubsonicChild{
			MediaType: "album", SortName: tags.OrderName(a.Name, a.SortName), MusicBrainzID: a.MBAlbumID,
			Moods: a.Moods, Artists: refs(a.Artists), DisplayArtist: a.Artist,
			AlbumArtists: refs(a.Artists), DisplayAlbumArtist: a.Artist,
			ExplicitStatus: a.ExplicitStatus,
		},
	}
	for _, g := range a.Genres {
		c.Genres = append(c.Genres, ItemGenre{Name: g})
	}
	return c
}

// byIndexLetter puts artists in the order of their index headings, "#"
// first, keeping their order within one.
func byIndexLetter(artists []*store.Artist) []*store.Artist {
	slices.SortStableFunc(artists, func(a, b *store.Artist) int {
		return cmp.Compare(tags.IndexLetter(a.OrderName), tags.IndexLetter(b.OrderName))
	})
	return artists
}

func artistV1(a *store.Artist) ArtistV1 {
	return ArtistV1{ID: a.ID, Name: a.Name, CoverArt: a.CoverArt}
}
