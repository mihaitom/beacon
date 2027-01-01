package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// ErrNotFound is an id that does not exist, or that the user may not see.
var ErrNotFound = errors.New("not found")

// Ref is an artist named on a song or album.
type Ref struct {
	ID   string
	Name string
}

// Song is a song as the API shows it.
type Song struct {
	ID, LibraryID                              string
	Path, Title, SortTitle, Artist             string
	AlbumID, Album, AlbumArtist, AlbumVersion  string
	Track, Disc, Year, BPM                     int
	DiscSubtitle, Comment, Suffix              string
	Duration                                   float64
	BitRate, SampleRate, BitDepth, Channels    int
	Size                                       int64
	Created                                    int64
	Compilation                                bool
	ExplicitStatus                             string
	MBRecordingID                              string
	Genres, ISRC, Moods                        []string
	TrackGain, TrackPeak, AlbumGain, AlbumPeak *float64
	CoverArt                                   string
	Artists, AlbumArtists                      []Ref
	LibraryPath                                string
}

// Album is an album as the API shows it.
type Album struct {
	ID, Name, SortName, Artist, Version string
	ArtistID                            string
	Year, OriginalYear, ReleaseYear     int
	Genre                               string
	Genres, ReleaseTypes, Labels, Moods []string
	ExplicitStatus, MBAlbumID           string
	Compilation                         bool
	SongCount                           int
	Duration                            float64
	Created                             int64
	CoverArt                            string
	Artists                             []Ref
}

// Artist is an artist as the API shows it.
type Artist struct {
	ID, Name, SortName, OrderName, MBID string
	AlbumCount                          int
	CoverArt                            string
	// Note says which artist of that name it is, "" unless there are several.
	Note string
}

// Libraries restricts a query to what one user may see. Every query takes
// one; an empty set sees nothing, never everything.
type Libraries []int64

func (l Libraries) clause(column string) (string, []any) {
	if len(l) == 0 {
		return "0", nil
	}
	args := make([]any, len(l))
	for i, id := range l {
		args[i] = id
	}
	return column + " IN (" + placeholders(len(l)) + ")", args
}

// Narrow keeps only the libraries asked for (musicFolderId); none asked
// means all of the user's.
func (l Libraries) Narrow(asked []int64) Libraries {
	if len(asked) == 0 {
		return l
	}
	var out Libraries
	for _, id := range asked {
		for _, own := range l {
			if id == own {
				out = append(out, id)
			}
		}
	}
	return out
}

// Cover ids carry the album and the version of its picture (see the album
// table), "al-<id>_<version>", as Navidrome's do.
func albumCoverID(id, version string) string {
	if version == "" {
		return "al-" + id
	}
	return "al-" + id + "_" + version
}

const songColumns = `s.id, s.library_id, s.path, s.title, s.sort_title, s.artist, s.album_id,
	COALESCE(al.name, s.album), COALESCE(al.album_artist, s.album_artist), s.track, s.disc, s.year, s.bpm,
	s.disc_subtitle, s.comment, s.suffix, s.duration, s.bitrate, s.sample_rate, s.bit_depth, s.channels,
	s.size, s.created_at, s.compilation, s.explicit_status, s.mbz_recording_id, s.genres, s.isrc, s.moods,
	s.rg_track_gain, s.rg_track_peak, s.rg_album_gain, s.rg_album_peak, COALESCE(al.cover_version, ''),
	l.path, COALESCE(al.version, s.album_version)`

const songFrom = ` FROM song s JOIN library l ON l.id = s.library_id LEFT JOIN album al ON al.id = s.album_id`

func scanSongs(rows *sql.Rows) ([]*Song, error) {
	defer rows.Close()
	var out []*Song
	for rows.Next() {
		var s Song
		var genres, isrc, moods, coverVersion string
		if err := rows.Scan(&s.ID, &s.LibraryID, &s.Path, &s.Title, &s.SortTitle, &s.Artist, &s.AlbumID,
			&s.Album, &s.AlbumArtist, &s.Track, &s.Disc, &s.Year, &s.BPM, &s.DiscSubtitle, &s.Comment,
			&s.Suffix, &s.Duration, &s.BitRate, &s.SampleRate, &s.BitDepth, &s.Channels, &s.Size, &s.Created,
			&s.Compilation, &s.ExplicitStatus, &s.MBRecordingID, &genres, &isrc, &moods, &s.TrackGain,
			&s.TrackPeak, &s.AlbumGain, &s.AlbumPeak, &coverVersion, &s.LibraryPath, &s.AlbumVersion); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(genres), &s.Genres)
		json.Unmarshal([]byte(isrc), &s.ISRC)
		json.Unmarshal([]byte(moods), &s.Moods)
		if s.AlbumID != "" {
			s.CoverArt = albumCoverID(s.AlbumID, coverVersion)
		}
		out = append(out, &s)
	}
	return out, rows.Err()
}

func (s *Store) songs(ctx context.Context, where string, args ...any) ([]*Song, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+songColumns+songFrom+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	out, err := scanSongs(rows)
	if err != nil {
		return nil, err
	}
	return out, s.creditSongs(ctx, out)
}

// creditSongs fills in the artists of a batch of songs, in two queries.
func (s *Store) creditSongs(ctx context.Context, songs []*Song) error {
	if len(songs) == 0 {
		return nil
	}
	songIDs := make([]any, len(songs))
	albums := map[string]bool{}
	var albumIDs []any
	for i, sg := range songs {
		songIDs[i] = sg.ID
		if sg.AlbumID != "" && !albums[sg.AlbumID] {
			albums[sg.AlbumID] = true
			albumIDs = append(albumIDs, sg.AlbumID)
		}
	}
	songRefs, err := s.refs(ctx, `SELECT sa.song_id, a.id, a.name FROM song_artist sa JOIN artist a ON a.id = sa.artist_id
		WHERE sa.song_id IN (`+placeholders(len(songIDs))+`) ORDER BY sa.song_id, sa.position`, songIDs)
	if err != nil {
		return err
	}
	albumRefs := map[string][]Ref{}
	if len(albumIDs) > 0 {
		albumRefs, err = s.refs(ctx, `SELECT aa.album_id, a.id, a.name FROM album_artist aa JOIN artist a ON a.id = aa.artist_id
			WHERE aa.album_id IN (`+placeholders(len(albumIDs))+`) ORDER BY aa.album_id, aa.position`, albumIDs)
		if err != nil {
			return err
		}
	}
	for _, sg := range songs {
		sg.Artists = songRefs[sg.ID]
		sg.AlbumArtists = albumRefs[sg.AlbumID]
	}
	return nil
}

func (s *Store) refs(ctx context.Context, query string, args []any) (map[string][]Ref, error) {
	out := map[string][]Ref{}
	// SQLite allows 32766 variables; batches of 500 stay far below.
	for start := 0; start < len(args); start += 500 {
		end := min(start+500, len(args))
		q := query
		if end-start != len(args) {
			q = strings.Replace(query, placeholders(len(args)), placeholders(end-start), 1)
		}
		rows, err := s.db.QueryContext(ctx, q, args[start:end]...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var key string
			var r Ref
			if err := rows.Scan(&key, &r.ID, &r.Name); err != nil {
				rows.Close()
				return nil, err
			}
			out[key] = append(out[key], r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Song is one song the user may see.
func (s *Store) Song(ctx context.Context, id string, libs Libraries) (*Song, error) {
	in, args := libs.clause("s.library_id")
	songs, err := s.songs(ctx, `s.id = ? AND s.missing = 0 AND `+in, append([]any{id}, args...)...)
	if err != nil {
		return nil, err
	}
	if len(songs) == 0 {
		return nil, ErrNotFound
	}
	return songs[0], nil
}

// SongTitle is the title of a song present in any library, "" for none.
func (s *Store) SongTitle(ctx context.Context, id string) string {
	var title string
	s.db.QueryRowContext(ctx, `SELECT title FROM song WHERE id = ? AND missing = 0`, id).Scan(&title)
	return title
}

// SongsByIDs are those of the songs the user may see, in no order.
func (s *Store) SongsByIDs(ctx context.Context, ids []string, libs Libraries) ([]*Song, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	in, args := libs.clause("s.library_id")
	for _, id := range ids {
		args = append(args, id)
	}
	return s.songs(ctx, `s.missing = 0 AND `+in+` AND s.id IN (`+placeholders(len(ids))+`)`, args...)
}

const albumColumns = `al.id, al.name, al.sort_name, al.album_artist, al.version, al.year, al.original_year,
	al.release_year, al.genre, al.release_types, al.labels, al.moods, al.explicit_status, al.mbz_album_id,
	al.compilation, al.song_count, al.duration, al.created_at, al.cover_version`

func (s *Store) albums(ctx context.Context, query string, args ...any) ([]*Album, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var out []*Album
	for rows.Next() {
		var a Album
		var types, labels, moods, coverVersion string
		if err := rows.Scan(&a.ID, &a.Name, &a.SortName, &a.Artist, &a.Version, &a.Year, &a.OriginalYear,
			&a.ReleaseYear, &a.Genre, &types, &labels, &moods, &a.ExplicitStatus, &a.MBAlbumID,
			&a.Compilation, &a.SongCount, &a.Duration, &a.Created, &coverVersion); err != nil {
			rows.Close()
			return nil, err
		}
		json.Unmarshal([]byte(types), &a.ReleaseTypes)
		json.Unmarshal([]byte(labels), &a.Labels)
		json.Unmarshal([]byte(moods), &a.Moods)
		a.CoverArt = albumCoverID(a.ID, coverVersion)
		out = append(out, &a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.detailAlbums(ctx, out)
}

// detailAlbums fills in each album's artists and its genres, most common
// first.
func (s *Store) detailAlbums(ctx context.Context, albums []*Album) error {
	if len(albums) == 0 {
		return nil
	}
	ids := make([]any, len(albums))
	for i, a := range albums {
		ids[i] = a.ID
	}
	artists, err := s.refs(ctx, `SELECT aa.album_id, a.id, a.name FROM album_artist aa JOIN artist a ON a.id = aa.artist_id
		WHERE aa.album_id IN (`+placeholders(len(ids))+`) ORDER BY aa.album_id, aa.position`, ids)
	if err != nil {
		return err
	}
	genres, err := s.refs(ctx, `SELECT s.album_id, '', g.name FROM song s
		JOIN song_genre sg ON sg.song_id = s.id JOIN genre g ON g.id = sg.genre_id
		WHERE s.album_id IN (`+placeholders(len(ids))+`) AND s.missing = 0
		GROUP BY s.album_id, g.id ORDER BY s.album_id, count(*) DESC, min(sg.position), g.name`, ids)
	if err != nil {
		return err
	}
	for _, a := range albums {
		a.Artists = artists[a.ID]
		if len(a.Artists) > 0 {
			a.ArtistID = a.Artists[0].ID
		}
		for _, g := range genres[a.ID] {
			a.Genres = append(a.Genres, g.Name)
		}
	}
	return nil
}

// Album is one album with its songs, in disc and track order.
func (s *Store) Album(ctx context.Context, id string, libs Libraries) (*Album, []*Song, error) {
	in, args := libs.clause("al.library_id")
	albums, err := s.albums(ctx, `SELECT `+albumColumns+` FROM album al WHERE al.id = ? AND al.missing = 0 AND `+in,
		append([]any{id}, args...)...)
	if err != nil {
		return nil, nil, err
	}
	if len(albums) == 0 {
		return nil, nil, ErrNotFound
	}
	songs, err := s.songs(ctx, `s.album_id = ? AND s.missing = 0 ORDER BY s.disc, s.track, s.order_title, s.path`, id)
	if err != nil {
		return nil, nil, err
	}
	return albums[0], songs, nil
}

// AlbumList is getAlbumList2's question.
type AlbumList struct {
	Type             string
	UserID           string // whose favourites and ratings
	Size, Offset     int
	FromYear, ToYear int
	Genre            string
}

// ErrUnknownListType is a getAlbumList2 type the library does not know.
var ErrUnknownListType = errors.New("unknown list type")

// Albums answers getAlbumList2.
func (s *Store) Albums(ctx context.Context, q AlbumList, libs Libraries) ([]*Album, error) {
	in, args := libs.clause("al.library_id")
	where := `al.missing = 0 AND ` + in
	var order string
	switch q.Type {
	case "alphabeticalByName":
		order = `al.order_name, al.order_album_artist, al.id`
	case "alphabeticalByArtist":
		order = `al.order_album_artist, al.order_name, al.id`
	case "newest":
		order = `al.created_at DESC, al.order_name, al.id`
	case "random":
		order = `random()`
	case "byYear":
		lo, hi, desc := q.FromYear, q.ToYear, ""
		if lo > hi {
			lo, hi, desc = hi, lo, " DESC"
		}
		where += ` AND al.year BETWEEN ? AND ?`
		args = append(args, lo, hi)
		order = `al.year` + desc + `, al.order_name, al.id`
	case "byGenre":
		where += ` AND al.id IN (SELECT s.album_id FROM song s JOIN song_genre sg ON sg.song_id = s.id
			JOIN genre g ON g.id = sg.genre_id WHERE g.name = ? AND s.missing = 0)`
		args = append(args, q.Genre)
		order = `al.order_name, al.id`
	case "starred":
		filter, starred, a := starredFilter("al.id", q.UserID, ItemAlbum)
		where += ` AND ` + filter
		args = append(args, a...)
		order = starred + `, al.id`
		args = append(args, a...)
	case "highest":
		rating := `(SELECT rating FROM annotation WHERE user_id = ? AND item_type = 'album' AND item_id = al.id)`
		where += ` AND ` + rating + ` > 0`
		order = rating + ` DESC, al.order_name, al.id`
		args = append(args, q.UserID, q.UserID)
	case "recent":
		played := `(SELECT played_at FROM annotation WHERE user_id = ? AND item_type = 'album' AND item_id = al.id)`
		where += ` AND ` + played + ` IS NOT NULL`
		order = played + ` DESC, al.id`
		args = append(args, q.UserID, q.UserID)
	case "frequent":
		count := `(SELECT play_count FROM annotation WHERE user_id = ? AND item_type = 'album' AND item_id = al.id)`
		where += ` AND ` + count + ` > 0`
		order = count + ` DESC, al.order_name, al.id`
		args = append(args, q.UserID, q.UserID)
	default:
		return nil, ErrUnknownListType
	}
	args = append(args, q.Size, q.Offset)
	return s.albums(ctx, `SELECT `+albumColumns+` FROM album al WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, args...)
}

// ArtistAlbums are the albums an artist is album artist of.
func (s *Store) artistAlbums(ctx context.Context, artistID string, libs Libraries) ([]*Album, error) {
	in, args := libs.clause("al.library_id")
	return s.albums(ctx, `SELECT `+albumColumns+` FROM album al JOIN album_artist aa ON aa.album_id = al.id
		WHERE aa.artist_id = ? AND al.missing = 0 AND `+in+` ORDER BY al.year, al.order_name, al.id`,
		append([]any{artistID}, args...)...)
}

// Artists are the album artists the user may see, each with how many of
// their albums. Artists only credited on songs are not listed, which is
// Navidrome's default too.
func (s *Store) Artists(ctx context.Context, libs Libraries) ([]*Artist, error) {
	in, args := libs.clause("al.library_id")
	artists, err := s.artists(ctx, `SELECT ar.id, ar.name, ar.sort_name, ar.order_name, ar.mbz_artist_id, count(*), ''
		FROM artist ar JOIN album_artist aa ON aa.artist_id = ar.id JOIN album al ON al.id = aa.album_id
		WHERE al.missing = 0 AND `+in+` GROUP BY ar.id ORDER BY ar.order_name, ar.id`, args...)
	if err != nil {
		return nil, err
	}
	if err := s.withNotes(ctx, artists); err != nil {
		return nil, err
	}
	return artists, s.artistCovers(ctx, artists, libs)
}

// artistCovers gives each artist the cover of their latest album, in one
// query for all of them: a subquery per artist had SQLite walk every album
// for each one (49 s for 6,000 artists).
func (s *Store) artistCovers(ctx context.Context, artists []*Artist, libs Libraries) error {
	if len(artists) == 0 {
		return nil
	}
	in, args := libs.clause("al.library_id")
	rows, err := s.db.QueryContext(ctx, `SELECT aa.artist_id, al.id, al.cover_version FROM album_artist aa
		JOIN album al ON al.id = aa.album_id WHERE al.missing = 0 AND `+in+`
		ORDER BY aa.artist_id, al.year DESC, al.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	cover := map[string]string{}
	for rows.Next() {
		var artistID, albumID, version string
		if err := rows.Scan(&artistID, &albumID, &version); err != nil {
			return err
		}
		if _, ok := cover[artistID]; !ok {
			cover[artistID] = albumCoverID(albumID, version)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range artists {
		a.CoverArt = cover[a.ID]
	}
	return s.withPictures(ctx, artists)
}

// Artist is one artist with their albums.
func (s *Store) Artist(ctx context.Context, id string, libs Libraries) (*Artist, []*Album, error) {
	in, args := libs.clause("al.library_id")
	artists, err := s.artists(ctx, `SELECT ar.id, ar.name, ar.sort_name, ar.order_name, ar.mbz_artist_id,
		(SELECT count(*) FROM album_artist aa JOIN album al ON al.id = aa.album_id
		 WHERE aa.artist_id = ar.id AND al.missing = 0 AND `+in+`), ''
		FROM artist ar WHERE ar.id = ?`, append(args, id)...)
	if err != nil {
		return nil, nil, err
	}
	if len(artists) == 0 {
		return nil, nil, ErrNotFound
	}
	albums, err := s.artistAlbums(ctx, id, libs)
	if err != nil {
		return nil, nil, err
	}
	// Seen only through songs in libraries the user may not see: not theirs.
	if len(albums) == 0 {
		in2, args2 := libs.clause("s.library_id")
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM song_artist sa JOIN song s ON s.id = sa.song_id
			WHERE sa.artist_id = ? AND s.missing = 0 AND `+in2, append([]any{id}, args2...)...).Scan(&n); err != nil {
			return nil, nil, err
		}
		if n == 0 {
			return nil, nil, ErrNotFound
		}
	}
	if err := s.withNotes(ctx, artists); err != nil {
		return nil, nil, err
	}
	a := artists[0]
	if len(albums) > 0 {
		a.CoverArt = albums[len(albums)-1].CoverArt
	}
	return a, albums, s.withPictures(ctx, artists)
}

func (s *Store) artists(ctx context.Context, query string, args ...any) ([]*Artist, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Artist
	for rows.Next() {
		var a Artist
		var cover sql.NullString
		if err := rows.Scan(&a.ID, &a.Name, &a.SortName, &a.OrderName, &a.MBID, &a.AlbumCount, &cover); err != nil {
			return nil, err
		}
		if cover.String != "" {
			id, version, _ := strings.Cut(cover.String, "_")
			a.CoverArt = albumCoverID(id, version)
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

// Search is search3's question.
type Search struct {
	Query                     string
	ArtistCount, ArtistOffset int
	AlbumCount, AlbumOffset   int
	SongCount, SongOffset     int
}

// SearchAll answers search3. An empty query lists everything, page by page:
// that is how apps (Beacon among them) load a whole library. A MusicBrainz
// id finds what carries it, as on Navidrome.
func (s *Store) SearchAll(ctx context.Context, q Search, libs Libraries) ([]*Artist, []*Album, []*Song, error) {
	match := ftsQuery(q.Query)
	mbid := strings.ToLower(strings.TrimSpace(q.Query))
	if !isMBID(mbid) {
		mbid = ""
	}
	var artists []*Artist
	var albums []*Album
	var songs []*Song
	var err error

	// Every artist with something in the libraries, not only album artists,
	// as Navidrome: a guest is found by name too.
	if q.ArtistCount > 0 {
		inAlbums, args := libs.clause("al.library_id")
		inSongs, songArgs := libs.clause("s.library_id")
		args = append(append(append([]any{}, args...), args...), songArgs...)
		filter := ""
		switch {
		case mbid != "":
			filter = ` AND lower(ar.mbz_artist_id) = ?`
			args = append(args, mbid)
		case match != "":
			filter = ` AND ar.rowid IN (SELECT rowid FROM artist_fts WHERE artist_fts MATCH ?)`
			args = append(args, match)
		}
		args = append(args, q.ArtistCount, q.ArtistOffset)
		artists, err = s.artists(ctx, `SELECT ar.id, ar.name, ar.sort_name, ar.order_name, ar.mbz_artist_id,
			(SELECT count(*) FROM album_artist aa JOIN album al ON al.id = aa.album_id
				WHERE aa.artist_id = ar.id AND al.missing = 0 AND `+inAlbums+`), ''
			FROM artist ar WHERE (EXISTS (SELECT 1 FROM album_artist aa JOIN album al ON al.id = aa.album_id
				WHERE aa.artist_id = ar.id AND al.missing = 0 AND `+inAlbums+`)
			OR EXISTS (SELECT 1 FROM song_artist sa JOIN song s ON s.id = sa.song_id
				WHERE sa.artist_id = ar.id AND s.missing = 0 AND `+inSongs+`))`+filter+`
			ORDER BY ar.order_name, ar.id LIMIT ? OFFSET ?`, args...)
		if err == nil {
			err = s.artistCovers(ctx, artists, libs)
		}
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if q.AlbumCount > 0 {
		in, args := libs.clause("al.library_id")
		filter := ""
		switch {
		case mbid != "":
			filter = ` AND ? IN (lower(al.mbz_album_id), lower(al.mbz_release_group_id))`
			args = append(args, mbid)
		case match != "":
			filter = ` AND al.rowid IN (SELECT rowid FROM album_fts WHERE album_fts MATCH ?)`
			args = append(args, match)
		}
		args = append(args, q.AlbumCount, q.AlbumOffset)
		albums, err = s.albums(ctx, `SELECT `+albumColumns+` FROM album al WHERE al.missing = 0 AND `+in+filter+
			` ORDER BY al.order_name, al.id LIMIT ? OFFSET ?`, args...)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if q.SongCount > 0 {
		in, args := libs.clause("s.library_id")
		filter := ""
		switch {
		case mbid != "":
			filter = ` AND ? IN (lower(s.mbz_recording_id), lower(s.mbz_release_track_id))`
			args = append(args, mbid)
		case match != "":
			filter = ` AND s.rowid IN (SELECT rowid FROM song_fts WHERE song_fts MATCH ?)`
			args = append(args, match)
		}
		args = append(args, q.SongCount, q.SongOffset)
		songs, err = s.songs(ctx, `s.missing = 0 AND `+in+filter+` ORDER BY s.order_title, s.id LIMIT ? OFFSET ?`, args...)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	return artists, albums, songs, nil
}

var mbidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func isMBID(q string) bool { return mbidPattern.MatchString(q) }

// ftsQuery turns what someone typed into an FTS5 query: every word must
// match, each as a prefix. Quotes and operators are taken literally.
func ftsQuery(q string) string {
	q = strings.TrimSpace(q)
	q = strings.Trim(q, `"`)
	var terms []string
	for _, w := range strings.Fields(q) {
		w = strings.ReplaceAll(w, `"`, `""`)
		if strings.Trim(w, `*`) == "" {
			continue
		}
		terms = append(terms, `"`+strings.TrimRight(w, "*")+`"*`)
	}
	return strings.Join(terms, " ")
}

// RandomSongs answers getRandomSongs.
func (s *Store) RandomSongs(ctx context.Context, size int, genre string, fromYear, toYear int, libs Libraries) ([]*Song, error) {
	in, args := libs.clause("s.library_id")
	where := `s.missing = 0 AND ` + in
	if genre != "" {
		where += ` AND s.id IN (SELECT sg.song_id FROM song_genre sg JOIN genre g ON g.id = sg.genre_id WHERE g.name = ?)`
		args = append(args, genre)
	}
	if fromYear > 0 {
		where += ` AND s.year >= ?`
		args = append(args, fromYear)
	}
	if toYear > 0 {
		where += ` AND s.year <= ?`
		args = append(args, toYear)
	}
	return s.songs(ctx, where+` ORDER BY random() LIMIT ?`, append(args, size)...)
}

// SongsByGenre answers getSongsByGenre.
func (s *Store) SongsByGenre(ctx context.Context, genre string, count, offset int, libs Libraries) ([]*Song, error) {
	in, args := libs.clause("s.library_id")
	return s.songs(ctx, `s.missing = 0 AND `+in+` AND s.id IN (SELECT sg.song_id FROM song_genre sg
		JOIN genre g ON g.id = sg.genre_id WHERE g.name = ?) ORDER BY s.order_title, s.id LIMIT ? OFFSET ?`,
		append(args, genre, count, offset)...)
}

// Genre is one genre with its counts.
type Genre struct {
	Name                  string
	SongCount, AlbumCount int
}

// Genres answers getGenres, the most used first, as Navidrome.
func (s *Store) Genres(ctx context.Context, libs Libraries) ([]Genre, error) {
	in, args := libs.clause("s.library_id")
	rows, err := s.db.QueryContext(ctx, `SELECT g.name, count(DISTINCT s.id), count(DISTINCT s.album_id)
		FROM genre g JOIN song_genre sg ON sg.genre_id = g.id JOIN song s ON s.id = sg.song_id
		WHERE s.missing = 0 AND `+in+` GROUP BY g.id ORDER BY 2 DESC, 3 DESC, g.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Genre
	for rows.Next() {
		var g Genre
		if err := rows.Scan(&g.Name, &g.SongCount, &g.AlbumCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SongLyrics is what a song's file says about its lyrics: the tag, and
// where a sidecar .lrc would be.
func (s *Store) SongLyrics(ctx context.Context, id string, libs Libraries) (tag, libraryPath, path string, err error) {
	in, args := libs.clause("s.library_id")
	err = s.db.QueryRowContext(ctx, `SELECT s.lyrics, l.path, s.path FROM song s JOIN library l ON l.id = s.library_id
		WHERE s.id = ? AND s.missing = 0 AND `+in, append([]any{id}, args...)...).Scan(&tag, &libraryPath, &path)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// CoverSource is where an album's picture is: an image file, or the song
// whose embedded picture it is.
type CoverSource struct {
	LibraryPath string
	ImagePath   string
	SongPath    string
	Version     string
}

// AlbumCover finds an album's picture.
func (s *Store) AlbumCover(ctx context.Context, albumID string, libs Libraries) (CoverSource, error) {
	in, args := libs.clause("al.library_id")
	var c CoverSource
	var songID string
	err := s.db.QueryRowContext(ctx, `SELECT l.path, al.cover_path, al.cover_song_id, al.cover_version
		FROM album al JOIN library l ON l.id = al.library_id WHERE al.id = ? AND `+in,
		append([]any{albumID}, args...)...).Scan(&c.LibraryPath, &c.ImagePath, &songID, &c.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	if songID != "" {
		err = s.db.QueryRowContext(ctx, `SELECT path FROM song WHERE id = ?`, songID).Scan(&c.SongPath)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
	}
	return c, err
}

// AlbumOf is the album a song belongs to, for covers asked by song id.
func (s *Store) AlbumOf(ctx context.Context, songID string, libs Libraries) (string, error) {
	in, args := libs.clause("library_id")
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT album_id FROM song WHERE id = ? AND `+in,
		append([]any{songID}, args...)...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

// ArtistCoverAlbum is the album whose picture stands for an artist: their
// latest.
func (s *Store) ArtistCoverAlbum(ctx context.Context, artistID string, libs Libraries) (string, error) {
	in, args := libs.clause("al.library_id")
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT al.id FROM album al JOIN album_artist aa ON aa.album_id = al.id
		WHERE aa.artist_id = ? AND al.missing = 0 AND `+in+` ORDER BY al.year DESC, al.id LIMIT 1`,
		append([]any{artistID}, args...)...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

// Counts are for the scan status and the log.
func (s *Store) Counts(ctx context.Context) (songs, albums, artists int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM song WHERE missing = 0),
		(SELECT count(*) FROM album WHERE missing = 0), (SELECT count(*) FROM artist)`).Scan(&songs, &albums, &artists)
	return
}
