package store

import (
	"context"

	"github.com/mihaitom/beacon/library/internal/albumparts"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// AlbumPart is an album as it is compared with others that may belong to it.
type AlbumPart struct {
	albumparts.Part
	LibraryID int64
	Title     string // its name as shown
	SongIDs   []string
}

// AlbumParts are albums by their id, nil for all, from what the last scan
// read. An id without an album is not in it.
func (s *Store) AlbumParts(ctx context.Context, ids []string) (map[string]*AlbumPart, error) {
	all, only := ids == nil, jsonList(ids)
	out := map[string]*AlbumPart{}
	named := []NamedSong{} // one for each album, for its main artist
	rows, err := s.db.QueryContext(ctx, `SELECT id, library_id, name, album_artist, version, compilation FROM album
		WHERE missing = 0 AND (?1 OR id IN (SELECT value FROM json_each(?2)))`, all, only)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		p := &AlbumPart{}
		if err := rows.Scan(&p.ID, &p.LibraryID, &p.Name, &p.Credit, &p.Version, &p.Various); err != nil {
			return nil, err
		}
		p.Title = p.Name
		p.Various = p.Various || standIn(tags.Fold(p.Credit))
		if p.Name == unknownAlbum {
			p.Name = ""
		}
		out[p.ID] = p
		named = append(named, NamedSong{AlbumID: p.ID, GroupedArtist: p.Credit})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.nameMainArtists(ctx, named); err != nil {
		return nil, err
	}
	for _, n := range named {
		out[n.AlbumID].Artist = n.MainArtist
	}
	return out, s.partSongs(ctx, out, all, only)
}

// agreed is a value the songs of an album share, as far as they have one.
type agreed struct {
	value string
	mixed bool
}

func (a *agreed) add(value string) {
	if value == "" {
		return
	}
	a.mixed = a.mixed || (a.value != "" && a.value != value)
	a.value = value
}

func (a *agreed) is() string {
	if a.mixed {
		return ""
	}
	return a.value
}

func (s *Store) partSongs(ctx context.Context, parts map[string]*AlbumPart, all bool, only string) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id, coalesce(album_id, ''), disc, track, track_side, title, duration,
			lower(mbz_album_id), lower(mbz_release_group_id)
		FROM song WHERE missing = 0 AND (?1 OR album_id IN (SELECT value FROM json_each(?2)))`, all, only)
	if err != nil {
		return err
	}
	defer rows.Close()
	releases, groups := map[string]*agreed{}, map[string]*agreed{}
	for rows.Next() {
		var id, album, release, group string
		var song albumparts.Song
		if err := rows.Scan(&id, &album, &song.Disc, &song.Track, &song.Side, &song.Title, &song.Duration, &release, &group); err != nil {
			return err
		}
		p := parts[album]
		if p == nil {
			continue
		}
		p.Songs, p.SongIDs = append(p.Songs, song), append(p.SongIDs, id)
		if releases[album] == nil {
			releases[album], groups[album] = &agreed{}, &agreed{}
		}
		releases[album].add(release)
		groups[album].add(group)
	}
	for id, r := range releases {
		p := parts[id]
		p.Release, p.Group = r.is(), groups[id].is()
		p.OwnRelease = p.Release != "" // or the others were an album of their own (albumKey)
	}
	return rows.Err()
}
