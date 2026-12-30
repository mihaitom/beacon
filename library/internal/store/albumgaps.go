package store

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// What an album's tags can lack (AlbumGaps), in the order they are named.
const (
	GapAlbum  = "album"  // songs with no album name
	GapTitle  = "title"  // songs with no title
	GapArtist = "artist" // songs with none; a missing album artist is not kept, as the first artist stands in
	GapYear   = "year"
	GapNumber = "number" // songs without a number, or two with the same (oneTrack)
	GapGenre  = "genre"
	GapCover  = "cover"
)

// noNumbers: the album is what single songs are filed under, by Picard among
// others. They have no numbers to have.
const noNumbers = `lower(al.name) IN ('[standalone recordings]', '[non-album tracks]')`

// oneTrack is the same for files that MusicBrainz has as one track of a
// release: they rightly have one number. With another title the id was copied
// along. Whether one of them is too many, or another song, is for the search for
// duplicates and the sound check to say.
const oneTrack = `iif(mbz_release_track_id != '', lower(mbz_release_track_id || ' ' || title), id)`

// AlbumGap is an album and what its tags lack, nothing for a tidy one.
type AlbumGap struct {
	ID, Name, Artist, CoverArt string
	Lacks                      []string
	Songs                      int
	// SoundsOther: one of its songs sounds like another one than its tags say,
	// and somebody has to decide.
	SoundsOther bool
	// Left: an administrator leaves it as it is, for what it lacks now.
	Left bool
	// Searched: a search has shown that nobody has what it lacks now.
	Searched bool
}

// AlbumGaps are the albums with songs there, those lacking most first.
//
// A hole in the numbers is no gap: those are songs that are not there, which
// no tag brings back.
func (s *Store) AlbumGaps(ctx context.Context) ([]AlbumGap, error) {
	return s.albumGaps(ctx, "")
}

// albumGaps are those of the albums that which, a condition on their songs,
// leaves.
func (s *Store) albumGaps(ctx context.Context, which string, args ...any) ([]AlbumGap, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT al.id, al.name, al.album_artist, al.cover_version,
			g.album, g.title, g.artist, g.year, g.number AND NOT `+noNumbers+`, g.genre,
			al.cover_path = '' AND al.cover_song_id = '', g.songs,
			al.id IN (SELECT s.album_id FROM sound_check c JOIN song s ON s.id = c.song_id
				WHERE s.missing = 0 AND `+needsSomebody+`),
			coalesce(t.state = 'left', 0), coalesce(t.state = 'searched', 0), coalesce(t.lacked, '[]')
		FROM (SELECT album_id,
				max(album = '') AS album, max(untitled) AS title,
				max(artist = '') AS artist,
				max(year = 0 AND original_year = 0 AND release_year = 0) AS year,
				min(track > 0 OR track_side != '') = 0
					OR count(DISTINCT max(disc, 1) || '-' || track || track_side)
						< count(DISTINCT max(disc, 1) || '-' || track || track_side || ' ' || `+oneTrack+`) AS number,
				max(genres = '[]') AS genre, count(*) AS songs
			FROM song WHERE missing = 0`+which+` GROUP BY album_id) g
		JOIN album al ON al.id = g.album_id
		LEFT JOIN tidy_item t ON t.step = 'tags' AND t.item_id = al.id
		ORDER BY al.order_album_artist, al.order_name, al.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	kinds := []string{GapAlbum, GapTitle, GapArtist, GapYear, GapNumber, GapGenre, GapCover}
	out := []AlbumGap{}
	for rows.Next() {
		var a AlbumGap
		var version, lacked string
		lacks := make([]bool, len(kinds))
		into := []any{&a.ID, &a.Name, &a.Artist, &version}
		for i := range lacks {
			into = append(into, &lacks[i])
		}
		into = append(into, &a.Songs, &a.SoundsOther, &a.Left, &a.Searched, &lacked)
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		a.CoverArt = albumCoverID(a.ID, version)
		a.Lacks = []string{}
		for i, kind := range kinds {
			if lacks[i] {
				a.Lacks = append(a.Lacks, kind)
			}
		}
		still := len(a.Lacks) > 0 && stillLeft(a.Lacks, lacked)
		a.Left, a.Searched = a.Left && still, a.Searched && still
		out = append(out, a)
	}
	slices.SortStableFunc(out, func(a, b AlbumGap) int { return cmp.Compare(len(b.Lacks), len(a.Lacks)) })
	return out, rows.Err()
}

// Incomplete: it lacks something somebody may still put right.
func (a AlbumGap) Incomplete() bool { return len(a.Lacks) > 0 && !a.Left && !a.Searched }

// Says whether the album's name and artist have all the words.
func (a AlbumGap) Says(words []string) bool {
	text := tags.Fold(a.Artist + " " + a.Name)
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
}
