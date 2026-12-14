package store

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// Cover is where an album's cover comes from, as a CoverFinder decides.
type Cover struct {
	Path    string // an image file, relative to the library
	SongID  string // or the picture embedded in this song
	Version string
}

// CoverSong is a song of an album that carries a picture of its own.
type CoverSong struct {
	ID    string
	Mtime int64
}

// CoverFinder picks an album's cover: from the folders its songs are in,
// in song order, then from the songs with an embedded picture.
type CoverFinder func(dirs []string, withPicture []CoverSong) Cover

type groupSong struct {
	rowid          int64
	id             string
	albumID        string
	path           string
	mtime          int64
	created        int64
	album          string
	sortAlbum      string
	albumArtist    string
	albumArtists   []storedCredit
	artists        []storedCredit
	version        string
	mbzAlbumID     string
	mbzReleaseGrp  string
	compilation    bool
	year           int
	originalYear   int
	originalDate   string
	releaseYear    int
	releaseDate    string
	genres         []string
	labels         []string
	releaseTypes   []string
	moods          []string
	explicitStatus string
	duration       float64
	size           int64
	disc, track    int
	hasPicture     bool
}

type albumRow struct {
	id, key, name, sortName, orderName          string
	albumArtist, orderAlbumArtist, version      string
	compilation                                 bool
	mbzAlbumID, mbzReleaseGroupID               string
	year, originalYear, releaseYear             int
	originalDate, releaseDate, genre            string
	releaseTypes, labels, moods, explicitStatus string
	songCount                                   int
	duration                                    float64
	size                                        int64
	coverPath, coverSongID, coverVersion        string
	missing                                     bool
	artistIDs                                   []string
	searchText                                  string
	// Its earliest song's; only used for a new album row, so an album
	// that gets a new id keeps its place in "newest".
	created int64
}

type artistRow struct {
	id, key, name, sortName, orderName, mbid string
}

// Regroup recomputes a library's albums and artists from its songs' tags,
// and writes only what changed. Ids are kept wherever the thing is still
// recognisable, see carryID.
func (s *Store) Regroup(ctx context.Context, libraryID int64, findCover CoverFinder) error {
	songs, err := s.groupSongs(ctx, libraryID)
	if err != nil {
		return err
	}
	oldAlbums, err := s.loadAlbums(ctx, libraryID)
	if err != nil {
		return err
	}
	oldArtists, err := s.loadArtists(ctx)
	if err != nil {
		return err
	}
	oldSongArtists, err := s.loadLinks(ctx, `SELECT song_id, artist_id FROM song_artist ORDER BY song_id, position`)
	if err != nil {
		return err
	}
	// Artists other libraries, or this one's missing songs, still credit:
	// their ids are not free to pass on.
	usedElsewhere, err := s.idSet(ctx, `
		SELECT sa.artist_id FROM song_artist sa JOIN song s ON s.id = sa.song_id
		WHERE s.library_id != ?1 OR s.missing = 1
		UNION SELECT aa.artist_id FROM album_artist aa JOIN album a ON a.id = aa.album_id
		WHERE a.library_id != ?1`, libraryID)
	if err != nil {
		return err
	}

	// Albums.
	byKey := map[string][]*groupSong{}
	var keys []string
	for _, sg := range songs {
		k := albumKey(sg)
		if _, ok := byKey[k]; !ok {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], sg)
	}
	// In track order once, for everything below that picks one song.
	for _, k := range keys {
		inTrackOrder(byKey[k])
	}
	oldAlbumByKey := map[string]*albumRow{}
	for _, a := range oldAlbums {
		oldAlbumByKey[a.key] = a
	}
	albumIDFor := carryID(keys, func(k string) (string, bool) {
		if a, ok := oldAlbumByKey[k]; ok {
			return a.id, true
		}
		return "", false
	}, func(k string) []string {
		var prev []string
		for _, sg := range byKey[k] {
			prev = append(prev, sg.albumID)
		}
		return prev
	}, func(id string) bool {
		for _, a := range oldAlbums {
			if a.id == id {
				_, stillUsed := byKey[a.key]
				return !stillUsed
			}
		}
		return false
	})

	// Artists, across the songs' own credits and their album artists.
	type artistUse struct {
		row      artistRow
		songIDs  []string
		albumKey []string
		names    map[string]int
	}
	// A credit without an MBID joins the one artist of its name that has
	// one: a library tagged in part (one album through MusicBrainz, the next
	// not) keeps one artist, as on Navidrome. Two MBIDs of one name stay two.
	mbidOf := map[string]string{} // folded name: its MBID, "" for several
	note := func(c storedCredit) {
		if c.MBID == "" {
			return
		}
		f := tags.Fold(c.Name)
		if prev, ok := mbidOf[f]; ok && prev != c.MBID {
			mbidOf[f] = ""
		} else if !ok {
			mbidOf[f] = c.MBID
		}
	}
	for _, sg := range songs {
		for _, c := range sg.artists {
			note(c)
		}
	}
	for _, k := range keys {
		for _, c := range albumArtistSong(byKey[k]).albumArtists {
			note(c)
		}
	}
	artistUses := map[string]*artistUse{}
	var artistKeys []string
	use := func(c storedCredit) string {
		if c.MBID == "" {
			c.MBID = mbidOf[tags.Fold(c.Name)]
		}
		k := artistKey(c)
		u, ok := artistUses[k]
		if !ok {
			u = &artistUse{row: artistRow{key: k, name: c.Name, sortName: c.Sort, mbid: c.MBID}, names: map[string]int{}}
			artistUses[k] = u
			artistKeys = append(artistKeys, k)
		}
		// One artist by MBID may be spelled several ways; most credits win.
		u.names[c.Name]++
		if u.names[c.Name] > u.names[u.row.name] {
			u.row.name = c.Name
		}
		if u.row.sortName == "" && c.Sort != "" {
			u.row.sortName = c.Sort
		}
		return k
	}
	songArtistKeys := map[string][]string{}
	for _, sg := range songs {
		for _, c := range sg.artists {
			k := use(c)
			if !contains(songArtistKeys[sg.id], k) {
				songArtistKeys[sg.id] = append(songArtistKeys[sg.id], k)
				artistUses[k].songIDs = append(artistUses[k].songIDs, sg.id)
			}
		}
	}
	albumArtistKeys := map[string][]string{}
	for _, k := range keys {
		for _, c := range albumArtistSong(byKey[k]).albumArtists {
			ak := use(c)
			if !contains(albumArtistKeys[k], ak) {
				albumArtistKeys[k] = append(albumArtistKeys[k], ak)
				artistUses[ak].albumKey = append(artistUses[ak].albumKey, k)
			}
		}
	}
	oldArtistByKey := map[string]*artistRow{}
	oldArtistByID := map[string]*artistRow{}
	for _, a := range oldArtists {
		oldArtistByKey[a.key] = a
		oldArtistByID[a.id] = a
	}
	artistIDFor := carryID(artistKeys, func(k string) (string, bool) {
		if a, ok := oldArtistByKey[k]; ok {
			return a.id, true
		}
		return "", false
	}, func(k string) []string {
		var prev []string
		for _, songID := range artistUses[k].songIDs {
			prev = append(prev, oldSongArtists[songID]...)
		}
		return prev
	}, func(id string) bool {
		a, ok := oldArtistByID[id]
		if !ok || usedElsewhere[id] {
			return false
		}
		_, stillUsed := artistUses[a.key]
		return !stillUsed
	})

	// The new state.
	newAlbums := map[string]*albumRow{}
	for _, k := range keys {
		a := aggregateAlbum(byKey[k], findCover)
		a.id = albumIDFor[k]
		a.key = k
		for _, ak := range albumArtistKeys[k] {
			a.artistIDs = append(a.artistIDs, artistIDFor[ak])
		}
		newAlbums[a.id] = a
	}
	newArtists := make([]artistRow, 0, len(artistKeys))
	for _, k := range artistKeys {
		r := artistUses[k].row
		r.id = artistIDFor[k]
		r.orderName = tags.OrderName(r.name, r.sortName)
		newArtists = append(newArtists, r)
	}
	songAlbum := map[string]string{}
	songArtists := map[string][]string{}
	for _, k := range keys {
		for _, sg := range byKey[k] {
			songAlbum[sg.id] = albumIDFor[k]
		}
	}
	for _, sg := range songs {
		for _, ak := range songArtistKeys[sg.id] {
			songArtists[sg.id] = append(songArtists[sg.id], artistIDFor[ak])
		}
	}
	return s.writeGroups(ctx, groupChange{
		libraryID:      libraryID,
		songs:          songs,
		oldAlbums:      oldAlbums,
		newAlbums:      newAlbums,
		oldArtists:     oldArtistByID,
		newArtists:     newArtists,
		songAlbum:      songAlbum,
		songArtists:    songArtists,
		oldSongArtists: oldSongArtists,
	})
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// carryID gives every key an id: the one it already had; otherwise the one
// its members all had before, if that one's own key is gone (an album whose
// name was corrected, an artist whose spelling was); otherwise a new one.
// One previous id is never handed to two keys.
func carryID(keys []string, existing func(string) (string, bool), previous func(string) []string, orphaned func(string) bool) map[string]string {
	out := map[string]string{}
	taken := map[string]bool{}
	var rest []string
	for _, k := range keys {
		if id, ok := existing(k); ok {
			out[k] = id
			taken[id] = true
		} else {
			rest = append(rest, k)
		}
	}
	for _, k := range rest {
		prev := previous(k)
		var only string
		for _, id := range prev {
			if id == "" || (only != "" && id != only) {
				only = ""
				break
			}
			only = id
		}
		if only != "" && !taken[only] && orphaned(only) {
			out[k] = only
			taken[only] = true
			continue
		}
		out[k] = NewID()
	}
	return out
}

// albumKey groups songs into albums: the MusicBrainz release, otherwise
// album artist + album + version, which is Navidrome's default too.
func albumKey(sg *groupSong) string {
	if sg.mbzAlbumID != "" {
		return "mb:" + strings.ToLower(sg.mbzAlbumID)
	}
	artist := sg.albumArtist
	if sg.compilation {
		artist = tags.VariousArtists
	}
	return "tag:" + tags.Fold(artist) + "\x1f" + tags.Fold(sg.album) + "\x1f" + tags.Fold(sg.version)
}

func artistKey(c storedCredit) string {
	if c.MBID != "" {
		return "mb:" + c.MBID
	}
	return "name:" + tags.Fold(c.Name)
}

func inTrackOrder(songs []*groupSong) {
	sort.SliceStable(songs, func(i, j int) bool {
		if songs[i].disc != songs[j].disc {
			return songs[i].disc < songs[j].disc
		}
		if songs[i].track != songs[j].track {
			return songs[i].track < songs[j].track
		}
		return songs[i].path < songs[j].path
	})
}

// albumArtistSong is the song whose album artist the album shows, so the
// name shown and the artists linked are the same credit. Songs in track
// order.
func albumArtistSong(songs []*groupSong) *groupSong {
	shown := mostCommon(songs, func(sg *groupSong) string { return sg.albumArtist })
	for _, sg := range songs {
		if sg.albumArtist == shown {
			return sg
		}
	}
	return songs[0]
}

// aggregateAlbum takes an album's songs in track order.
func aggregateAlbum(songs []*groupSong, findCover CoverFinder) *albumRow {
	first := songs[0]
	a := &albumRow{
		name:              mostCommon(songs, func(sg *groupSong) string { return sg.album }),
		sortName:          first.sortAlbum,
		albumArtist:       albumArtistSong(songs).albumArtist,
		version:           mostCommon(songs, func(sg *groupSong) string { return sg.version }),
		mbzAlbumID:        first.mbzAlbumID,
		mbzReleaseGroupID: first.mbzReleaseGrp,
		originalDate:      first.originalDate,
		releaseDate:       first.releaseDate,
	}
	if a.name == "" {
		a.name = "[Unknown Album]"
	}
	genreCount := map[string]int{}
	var genreOrder, labels, types, moods []string
	explicit, clean := false, false
	var dirs, searchNames []string
	var withPicture []CoverSong
	for _, sg := range songs {
		for _, c := range append(slices.Clip(sg.albumArtists), sg.artists...) {
			searchNames = appendNew(searchNames, c.Name)
		}
		a.songCount++
		a.duration += sg.duration
		a.size += sg.size
		if a.created == 0 || sg.created < a.created {
			a.created = sg.created
		}
		a.compilation = a.compilation || sg.compilation
		a.year = max(a.year, sg.year)
		if a.originalYear == 0 || (sg.originalYear > 0 && sg.originalYear < a.originalYear) {
			a.originalYear = sg.originalYear
		}
		a.releaseYear = max(a.releaseYear, sg.releaseYear)
		for _, g := range sg.genres {
			if genreCount[g] == 0 {
				genreOrder = append(genreOrder, g)
			}
			genreCount[g]++
		}
		labels = appendNew(labels, sg.labels...)
		types = appendNew(types, sg.releaseTypes...)
		moods = appendNew(moods, sg.moods...)
		explicit = explicit || sg.explicitStatus == "explicit"
		clean = clean || sg.explicitStatus == "clean"
		dirs = appendNew(dirs, path.Dir(sg.path))
		if sg.hasPicture {
			withPicture = append(withPicture, CoverSong{ID: sg.id, Mtime: sg.mtime})
		}
	}
	sort.SliceStable(genreOrder, func(i, j int) bool { return genreCount[genreOrder[i]] > genreCount[genreOrder[j]] })
	if len(genreOrder) > 0 {
		a.genre = genreOrder[0]
	}
	switch {
	case explicit:
		a.explicitStatus = "explicit"
	case clean:
		a.explicitStatus = "clean"
	}
	a.labels, a.releaseTypes, a.moods = list(labels), list(types), list(moods)
	a.orderName = tags.OrderName(a.name, a.sortName)
	a.orderAlbumArtist = tags.OrderName(a.albumArtist, "")
	a.searchText = strings.Join(slices.DeleteFunc(append([]string{a.sortName, a.version}, searchNames...),
		func(s string) bool { return s == "" }), " ")
	if findCover != nil {
		c := findCover(dirs, withPicture)
		a.coverPath, a.coverSongID, a.coverVersion = c.Path, c.SongID, c.Version
	}
	return a
}

// mostCommon is the value most of an album's songs agree on, the first in
// track order among equals: one stray "With Luv'" does not rename the album.
func mostCommon(songs []*groupSong, value func(*groupSong) string) string {
	count := map[string]int{}
	best := ""
	for _, sg := range songs {
		v := value(sg)
		count[v]++
		if count[v] > count[best] || (best == "" && v != "" && count[v] == count[best]) {
			best = v
		}
	}
	return best
}

func appendNew(list []string, values ...string) []string {
	for _, v := range values {
		if !contains(list, v) {
			list = append(list, v)
		}
	}
	return list
}

func (s *Store) groupSongs(ctx context.Context, libraryID int64) ([]*groupSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rowid, id, album_id, path, mtime, created_at, album, sort_album,
		album_artist, album_artists, artists, album_version, mbz_album_id, mbz_release_group_id,
		compilation, year, original_year, original_date, release_year, release_date,
		genres, labels, release_types, moods, explicit_status, duration, size, disc, track, has_picture
		FROM song WHERE library_id = ? AND missing = 0`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*groupSong
	for rows.Next() {
		var sg groupSong
		var albumArtists, artists, genres, labels, types, moods string
		if err := rows.Scan(&sg.rowid, &sg.id, &sg.albumID, &sg.path, &sg.mtime, &sg.created, &sg.album, &sg.sortAlbum,
			&sg.albumArtist, &albumArtists, &artists, &sg.version, &sg.mbzAlbumID, &sg.mbzReleaseGrp,
			&sg.compilation, &sg.year, &sg.originalYear, &sg.originalDate, &sg.releaseYear, &sg.releaseDate,
			&genres, &labels, &types, &moods, &sg.explicitStatus, &sg.duration, &sg.size, &sg.disc, &sg.track,
			&sg.hasPicture); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(albumArtists), &sg.albumArtists)
		json.Unmarshal([]byte(artists), &sg.artists)
		json.Unmarshal([]byte(genres), &sg.genres)
		json.Unmarshal([]byte(labels), &sg.labels)
		json.Unmarshal([]byte(types), &sg.releaseTypes)
		json.Unmarshal([]byte(moods), &sg.moods)
		if len(sg.artists) == 0 {
			sg.artists = []storedCredit{{Name: "[Unknown Artist]"}}
		}
		if len(sg.albumArtists) == 0 {
			sg.albumArtists = sg.artists
		}
		if sg.albumArtist == "" {
			sg.albumArtist = sg.albumArtists[0].Name
		}
		out = append(out, &sg)
	}
	return out, rows.Err()
}

func (s *Store) loadAlbums(ctx context.Context, libraryID int64) ([]*albumRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, key, name, sort_name, order_name, album_artist,
		order_album_artist, version, compilation, mbz_album_id, mbz_release_group_id, year, original_year,
		release_year, original_date, release_date, genre, release_types, labels, moods, explicit_status,
		song_count, duration, size, cover_path, cover_song_id, cover_version, missing, search_text
		FROM album WHERE library_id = ?`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*albumRow
	for rows.Next() {
		var a albumRow
		if err := rows.Scan(&a.id, &a.key, &a.name, &a.sortName, &a.orderName, &a.albumArtist,
			&a.orderAlbumArtist, &a.version, &a.compilation, &a.mbzAlbumID, &a.mbzReleaseGroupID, &a.year,
			&a.originalYear, &a.releaseYear, &a.originalDate, &a.releaseDate, &a.genre, &a.releaseTypes,
			&a.labels, &a.moods, &a.explicitStatus, &a.songCount, &a.duration, &a.size, &a.coverPath,
			&a.coverSongID, &a.coverVersion, &a.missing, &a.searchText); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	links, err := s.loadLinks(ctx, `SELECT album_id, artist_id FROM album_artist ORDER BY album_id, position`)
	if err != nil {
		return nil, err
	}
	for _, a := range out {
		a.artistIDs = links[a.id]
	}
	return out, nil
}

func (s *Store) loadArtists(ctx context.Context) ([]*artistRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, key, name, sort_name, order_name, mbz_artist_id FROM artist`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*artistRow
	for rows.Next() {
		var a artistRow
		if err := rows.Scan(&a.id, &a.key, &a.name, &a.sortName, &a.orderName, &a.mbid); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

func (s *Store) loadLinks(ctx context.Context, query string) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var from, to string
		if err := rows.Scan(&from, &to); err != nil {
			return nil, err
		}
		out[from] = append(out[from], to)
	}
	return out, rows.Err()
}
