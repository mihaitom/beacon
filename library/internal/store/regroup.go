package store

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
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
// recognisable, and favourites and ratings follow where they cannot be, see
// passOn.
func (s *Store) Regroup(ctx context.Context, libraryID int64, findCover CoverFinder) error {
	songs, err := s.groupSongs(ctx, libraryID, "TRUE")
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
	oldAlbumByID := map[string]*albumRow{}
	for _, a := range oldAlbums {
		oldAlbumByKey[a.key] = a
		oldAlbumByID[a.id] = a
	}
	goneAlbums, err := s.goneAlbums(ctx, keys, byKey, oldAlbumByID)
	if err != nil {
		return err
	}
	rememberedAlbums, err := s.remembered(ctx, ItemAlbum, libraryID)
	if err != nil {
		return err
	}
	existingAlbum := func(k string) string {
		if a, ok := oldAlbumByKey[k]; ok {
			return a.id
		}
		return ""
	}
	albumSongs := map[string][]string{}
	for k := range rememberedAlbums {
		for _, sg := range byKey[k] {
			albumSongs[k] = append(albumSongs[k], sg.id)
		}
	}
	returningAlbums, err := s.returning(ctx, ItemAlbum, rememberedAlbums, existingAlbum, albumSongs)
	if err != nil {
		return err
	}
	albumIDFor, albumMarks := passOn(keys, existingAlbum, goneAlbums, returningAlbums, rememberedAlbums)
	albumsBack := broughtBack(albumIDFor, rememberedAlbums)

	// Artists, across the songs' own credits and their album artists.
	type artistUse struct {
		row   artistRow
		names map[string]int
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
			if !slices.Contains(songArtistKeys[sg.id], k) {
				songArtistKeys[sg.id] = append(songArtistKeys[sg.id], k)
			}
		}
	}
	albumArtistKeys := map[string][]string{}
	for _, k := range keys {
		for _, c := range albumArtistSong(byKey[k]).albumArtists {
			ak := use(c)
			if !slices.Contains(albumArtistKeys[k], ak) {
				albumArtistKeys[k] = append(albumArtistKeys[k], ak)
			}
		}
	}
	oldArtistByKey := map[string]*artistRow{}
	oldArtistByID := map[string]*artistRow{}
	for _, a := range oldArtists {
		oldArtistByKey[a.key] = a
		oldArtistByID[a.id] = a
	}
	artistNames := make(map[string]string, len(artistUses))
	for k, u := range artistUses {
		artistNames[k] = u.row.name
	}
	creditsOf := func(sg *groupSong, k string) []credited {
		var albumArtists []string
		if a, ok := oldAlbumByID[sg.albumID]; ok {
			albumArtists = a.artistIDs
		}
		return []credited{{oldSongArtists[sg.id], songArtistKeys[sg.id]}, {albumArtists, albumArtistKeys[k]}}
	}
	rememberedArtists, err := s.remembered(ctx, ItemArtist, 0)
	if err != nil {
		return err
	}
	artistMoves := departures{}
	artistSongs := map[string][]string{}
	for _, k := range keys {
		for _, sg := range byKey[k] {
			credits := creditsOf(sg, k)
			countGoneArtists(artistMoves, oldArtistByID, artistNames, credits...)
			for _, c := range credits {
				for _, ak := range c.now {
					if rememberedArtists[ak] != "" {
						artistSongs[ak] = append(artistSongs[ak], sg.id)
					}
				}
			}
		}
	}
	goneArtists, err := s.goneArtists(ctx, libraryID, artistMoves, oldArtistByID, artistNames)
	if err != nil {
		return err
	}
	existingArtist := func(k string) string {
		if a, ok := oldArtistByKey[k]; ok {
			return a.id
		}
		return ""
	}
	returningArtists, err := s.returning(ctx, ItemArtist, rememberedArtists, existingArtist, artistSongs)
	if err != nil {
		return err
	}
	// Only one that gets its songs back: after a corrected name, a new album
	// with the old spelling must not take the marks from the right artist.
	artistIDFor, artistMarks := passOn(artistKeys, existingArtist, goneArtists, returningArtists, nil)
	artistsBack := broughtBack(artistIDFor, rememberedArtists)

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
	var albums, artists crossings
	for _, k := range keys {
		for _, sg := range byKey[k] {
			if sg.albumID != "" && sg.albumID != songAlbum[sg.id] {
				albums.left = append(albums.left, leaving{item: sg.albumID, song: sg.id})
				albums.back = append(albums.back, leaving{item: songAlbum[sg.id], song: sg.id})
			}
			artists.credits(sg.id, creditsOf(sg, k), oldArtistByID, artistNames, artistIDFor)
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
		albumMarks:     albumMarks,
		artistMarks:    artistMarks,
		albumsBack:     albumsBack,
		artistsBack:    artistsBack,
		albumSongs:     albums,
		artistSongs:    artists,
	})
}

// crossings are the songs that left an album or artist, and those that came
// to one.
type crossings struct{ left, back []leaving }

// credits adds what one song's credits say.
func (c *crossings) credits(song string, credits []credited, old map[string]*artistRow, names, idFor map[string]string) {
	var before, now []string
	for _, cr := range credits {
		before = appendNew(before, cr.before...)
		for _, k := range cr.now {
			now = appendNew(now, idFor[k])
		}
	}
	if len(before) == 0 {
		return // new: it was nowhere
	}
	for _, id := range before {
		if _, ok := old[id]; !ok || slices.Contains(now, id) {
			continue
		}
		i := slices.IndexFunc(credits, func(cr credited) bool { return slices.Contains(cr.before, id) })
		c.left = append(c.left, leaving{id, song, idFor[replacedBy(id, credits[i], old, names)]})
	}
	for _, id := range now {
		if !slices.Contains(before, id) {
			c.back = append(c.back, leaving{item: id, song: song})
		}
	}
}

// broughtBack are the remembered ids given out again.
func broughtBack(idFor, remembered map[string]string) []string {
	var out []string
	for k, id := range remembered {
		if idFor[k] == id {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// departures counts, for each album or artist no present song of the library
// has any more, where its songs went: by new key, "" for nowhere to tell.
type departures map[string]map[string]int

func (d departures) add(id, key string) {
	if d[id] == nil {
		d[id] = map[string]int{}
	}
	d[id][key]++
}

// departed is an album or artist whose songs all have another key now, and
// the one key that takes its place.
type departed struct {
	id, to string
	// The songs that went to that key, and all it had.
	songs, of int
	// Its id is needed where it is: something out of sight still has it.
	held bool
	// Its marks do not go where its id cannot.
	idOnly bool
}

// departed picks the key most songs went to; equals by key, so that every
// run decides alike.
func (d departures) departed(id string) departed {
	g := departed{id: id}
	for key, n := range d[id] {
		g.of += n
		if key != "" && (n > g.songs || (n == g.songs && key < g.to)) {
			g.to, g.songs = key, n
		}
	}
	return g
}

func (g departed) mostWent() bool { return 2*g.songs >= g.of }

// markMove says whose marks go to which id.
type markMove struct{ from, to string }

// passOn gives every key an id: the one it already had; otherwise its own of
// before, if it is returning; otherwise that of the album or artist it takes
// the place of, the one most songs come from when several became one;
// otherwise the one remembered for it, or a new one. The marks of those whose
// id is not kept go to the one that took their place. One previous id is never
// handed to two keys.
func passOn(keys []string, existing func(string) string, gone []departed, returning, remembered map[string]string) (map[string]string, []markMove) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if id := cmp.Or(existing(k), returning[k]); id != "" {
			out[k] = id
		}
	}
	slices.SortFunc(gone, func(a, b departed) int {
		return cmp.Or(b.songs-a.songs, strings.Compare(a.id, b.id))
	})
	var leave []departed
	for _, g := range gone {
		if out[g.to] == "" && !g.held {
			out[g.to] = g.id
		} else if !g.idOnly {
			leave = append(leave, g)
		}
	}
	for _, k := range keys {
		if out[k] == "" {
			out[k] = cmp.Or(remembered[k], NewID())
		}
	}
	var marks []markMove
	for _, g := range leave {
		marks = append(marks, markMove{g.id, out[g.to]})
	}
	return out, marks
}

// goneAlbums are the albums whose present songs all moved on. One with as
// many songs missing as moved is still that album, waiting for its drive to
// come back; fewer are leftovers that must not hold it back.
func (s *Store) goneAlbums(ctx context.Context, keys []string, byKey map[string][]*groupSong, old map[string]*albumRow) ([]departed, error) {
	moves := departures{}
	keyOf := map[string]string{}
	for _, k := range keys {
		for _, sg := range byKey[k] {
			keyOf[sg.id] = k
			if a, ok := old[sg.albumID]; ok {
				if _, there := byKey[a.key]; !there {
					moves.add(a.id, k)
				}
			}
		}
	}
	// Those that left before count as well, wherever they are now: otherwise
	// the last few songs would decide who gets the marks of all.
	left, err := s.songsLeft(ctx, ItemAlbum, slices.Collect(maps.Keys(moves)))
	if err != nil {
		return nil, err
	}
	for _, l := range left {
		if k, ok := keyOf[l.song]; ok {
			moves.add(l.item, k)
		}
	}
	missing, err := s.countFor(ctx, moves, `SELECT album_id, count(*) FROM song
		WHERE album_id IN (SELECT value FROM json_each(?1)) AND missing = 1 GROUP BY album_id`)
	if err != nil {
		return nil, err
	}
	var out []departed
	for id := range moves {
		g := moves.departed(id)
		if missing[id] >= g.of {
			continue
		}
		// An album taken apart lives on in its largest part, but says
		// nothing about another album a few of its songs joined.
		if g.idOnly = !g.mostWent(); g.idOnly && 2*g.songs < len(byKey[g.to]) {
			continue
		}
		out = append(out, g)
	}
	return out, nil
}

// credited are the artists of one credit: ids before, keys now.
type credited struct{ before, now []string }

// countGoneArtists notes for one song what became of its artists that no
// song of the library credits any more. Its own credits say it best; its
// album's count for an artist found only there.
func countGoneArtists(moves departures, old map[string]*artistRow, names map[string]string, credits ...credited) {
	var ids []string
	for _, c := range credits {
		for _, id := range c.before {
			a, ok := old[id]
			if !ok {
				continue
			}
			if _, there := names[a.key]; !there && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	for _, id := range ids {
		i := slices.IndexFunc(credits, func(c credited) bool { return slices.Contains(c.before, id) })
		moves.add(id, replacedBy(id, credits[i], old, names))
	}
}

// replacedBy is the key that stands in a credit where an artist stood: the
// one of its name, otherwise the one in its place when as many names came as
// went. "" where that cannot be told: a duo now credited as two people is
// neither of them.
func replacedBy(id string, c credited, old map[string]*artistRow, names map[string]string) string {
	came := slices.Clone(c.now)
	var went []string
	for _, other := range c.before {
		a, ok := old[other]
		if !ok {
			continue
		}
		i := slices.Index(came, a.key)
		if i < 0 {
			name := tags.Fold(a.name)
			i = slices.IndexFunc(came, func(k string) bool { return tags.Fold(names[k]) == name })
		}
		if i < 0 {
			went = append(went, other)
			continue
		}
		if other == id {
			return came[i]
		}
		came = slices.Delete(came, i, i+1)
	}
	if len(went) != len(came) {
		return ""
	}
	to := came[slices.Index(went, id)]
	if standIn(tags.Fold(old[id].name)) || standIn(tags.Fold(names[to])) {
		return ""
	}
	return to
}

const (
	unknownArtist = "[Unknown Artist]"
	unknownAlbum  = "[Unknown Album]"
)

// standIn says a folded name is no artist's: whoever is credited in its
// place, or gives way to it, is somebody else.
func standIn(name string) bool {
	return name == tags.Fold(tags.VariousArtists) || name == tags.Fold(unknownArtist)
}

// goneArtists are the artists this library no longer credits. Other
// libraries and missing songs may still do: then the id stays there, and
// the marks are shared only with the same name (it got a MusicBrainz id
// here), or when more songs moved on than stayed.
func (s *Store) goneArtists(ctx context.Context, libraryID int64, moves departures, old map[string]*artistRow, names map[string]string) ([]departed, error) {
	// As with albums, those that left before count as well.
	left, err := s.songsLeft(ctx, ItemArtist, slices.Collect(maps.Keys(moves)))
	if err != nil {
		return nil, err
	}
	for _, l := range left {
		to := ""
		if a, ok := old[l.into]; ok && names[a.key] != "" {
			to = a.key
		}
		moves.add(l.item, to)
	}
	// Each side starts from the artist, through its index.
	elsewhere, err := s.countFor(ctx, moves, `SELECT artist_id, count(*) FROM (
			SELECT sa.artist_id, s.id FROM song_artist sa JOIN song s ON s.id = sa.song_id
			WHERE sa.artist_id IN (SELECT value FROM json_each(?1)) AND (s.library_id != ?2 OR s.missing = 1)
			UNION SELECT aa.artist_id, s.id FROM album_artist aa JOIN song s ON s.album_id = aa.album_id
			WHERE aa.artist_id IN (SELECT value FROM json_each(?1)) AND (s.library_id != ?2 OR s.missing = 1))
		GROUP BY artist_id`, libraryID)
	if err != nil {
		return nil, err
	}
	var out []departed
	for id := range moves {
		g := moves.departed(id)
		if g.to == "" {
			continue
		}
		sameName := tags.Fold(old[id].name) == tags.Fold(names[g.to])
		if !sameName && (!g.mostWent() || elsewhere[id] >= g.of) {
			continue
		}
		g.held = elsewhere[id] > 0
		out = append(out, g)
	}
	return out, nil
}

// countFor counts something per departed id; without any it asks nothing,
// which is every scan that changed no album or artist.
func (s *Store) countFor(ctx context.Context, moves departures, query string, args ...any) (map[string]int, error) {
	out := map[string]int{}
	if len(moves) == 0 {
		return out, nil
	}
	ids := mustJSON(slices.Collect(maps.Keys(moves)))
	rows, err := s.db.QueryContext(ctx, query, append([]any{ids}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// GroupingPreview is what changed tags would do to the albums, by name.
type GroupingPreview struct {
	// Albums whose songs, all in one now, would end up in several.
	Split []string
	// Albums that songs of another album would join.
	Merge []string
}

// GroupingAfter tells what the next regroup would do to the albums of a
// library with these songs' tags changed. It writes nothing. The songs
// together, if any, are meant to be one album: only those of them becoming
// that is not told, them not being one afterwards is. ungrouped are songs
// whose tags were stored since the last regroup, if any. gone are songs without
// a file, which no album has any more.
func (s *Store) GroupingAfter(ctx context.Context, libraryID int64, changed map[string]tags.Track, together, ungrouped, gone []string) (GroupingPreview, error) {
	songs, err := s.groupingSongs(ctx, libraryID, changed, slices.Concat(together, ungrouped))
	if err != nil {
		return GroupingPreview{}, err
	}
	before, after := map[string][]*groupSong{}, map[string][]*groupSong{}
	goesTo, comesFrom := map[string][]string{}, map[string][]string{}
	touched := map[string]bool{}
	meant := make(map[string]bool, len(together))
	for _, id := range together {
		meant[id] = true
	}
	var meantIn []string // the albums they end up in
	found := 0
	for _, sg := range songs {
		if slices.Contains(gone, sg.id) {
			continue
		}
		from, to, now := albumKey(sg), "", sg
		if t, ok := changed[sg.id]; ok {
			now = sg.withTags(t)
			to = albumKey(now)
			touched[from], touched[to] = true, true
		} else {
			to = from
		}
		before[from] = append(before[from], sg)
		after[to] = append(after[to], now)
		goesTo[from] = appendNew(goesTo[from], to)
		comesFrom[to] = appendNew(comesFrom[to], from)
		if meant[sg.id] {
			meantIn = appendNew(meantIn, to)
			found++
		}
	}
	joined := ""
	if len(meantIn) == 1 && found == len(meant) && len(after[meantIn[0]]) == found {
		joined = meantIn[0]
	}
	var p GroupingPreview
	for key := range touched {
		if len(goesTo[key]) > 1 {
			p.Split = append(p.Split, groupName(before[key]))
		}
		// An album that is there now is joined under the name it has; two
		// that meet under a new one are named after it.
		if key == joined {
			continue
		}
		if into, there := before[key]; there && slices.ContainsFunc(comesFrom[key], func(k string) bool { return k != key }) {
			p.Merge = append(p.Merge, groupName(into))
		} else if !there && len(comesFrom[key]) > 1 {
			p.Merge = append(p.Merge, groupName(after[key]))
		}
	}
	if len(meantIn) > 1 && len(p.Split)+len(p.Merge) == 0 {
		var names []string
		for _, key := range meantIn {
			names = append(names, groupName(after[key]))
		}
		p.Split = append(p.Split, slices.Min(names))
	}
	slices.Sort(p.Split)
	slices.Sort(p.Merge)
	return p, nil
}

// groupingSongs are the songs GroupingAfter has to know: those named, and all
// of the albums they are in, by what the last regroup made of them, or would
// be in. Tagging many albums asks for each of them, and the whole library
// was 76 MB every time (36,000 songs).
func (s *Store) groupingSongs(ctx context.Context, libraryID int64, changed map[string]tags.Track, besides []string) ([]*groupSong, error) {
	named, err := s.groupSongs(ctx, libraryID, `id IN (SELECT value FROM json_each(?))`,
		mustJSON(slices.AppendSeq(slices.Clone(besides), maps.Keys(changed))))
	if err != nil {
		return nil, err
	}
	var keys []string
	there := make(map[string]bool, len(named))
	for _, sg := range named {
		there[sg.id] = true
		keys = appendNew(keys, albumKey(sg))
		if t, ok := changed[sg.id]; ok {
			keys = appendNew(keys, albumKey(sg.withTags(t)))
		}
	}
	around, err := s.groupSongs(ctx, libraryID, `album_id IN (SELECT id FROM album
		WHERE library_id = ? AND key IN (SELECT value FROM json_each(?)))`, libraryID, mustJSON(keys))
	if err != nil {
		return nil, err
	}
	for _, sg := range around {
		if !there[sg.id] {
			named = append(named, sg)
		}
	}
	return named, nil
}

// TakesOver says whether a changed song gets the key of an album or an artist
// that songs left whose tags were stored since the last regroup. Regrouped
// together, the newcomer would be taken for what had the key before, with its
// id, favourites and ratings.
func (s *Store) TakesOver(ctx context.Context, libraryID int64, changed map[string]tags.Track, ungrouped []string) (bool, error) {
	if len(ungrouped) == 0 {
		return false, nil
	}
	songs, err := s.groupSongs(ctx, libraryID, `id IN (SELECT value FROM json_each(?))`, mustJSON(ungrouped))
	if err != nil {
		return false, err
	}
	now := map[string]bool{}
	for _, sg := range songs {
		for _, k := range sg.keys() {
			now[k] = true
		}
	}
	// By what the last regroup made of them.
	rows, err := s.db.QueryContext(ctx, `
		WITH left_song AS (SELECT id, album_id FROM song WHERE id IN (SELECT value FROM json_each(?1)) AND library_id = ?2)
		SELECT 'album', key FROM album WHERE id IN (SELECT album_id FROM left_song)
		UNION SELECT 'artist', key FROM artist WHERE id IN (
			SELECT artist_id FROM song_artist WHERE song_id IN (SELECT id FROM left_song)
			UNION SELECT artist_id FROM album_artist WHERE album_id IN (SELECT album_id FROM left_song))`,
		mustJSON(ungrouped), libraryID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	left := map[string]bool{}
	for rows.Next() {
		var kind, key string
		if err := rows.Scan(&kind, &key); err != nil {
			return false, err
		}
		if k := kind + " " + key; !now[k] {
			left[k] = true
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, t := range changed {
		if slices.ContainsFunc((&groupSong{}).withTags(t).keys(), func(k string) bool { return left[k] }) {
			return true, nil
		}
	}
	return false, nil
}

// keys are those of a song's album and artists, told apart.
func (sg *groupSong) keys() []string {
	out := []string{"album " + albumKey(sg)}
	for _, c := range slices.Concat(sg.artists, sg.albumArtists) {
		out = append(out, "artist "+artistKey(c))
	}
	return out
}

// withTags is the song as the grouping will see it with these tags.
func (sg *groupSong) withTags(t tags.Track) *groupSong {
	out := *sg
	out.album, out.version, out.mbzAlbumID = t.Album, t.AlbumVersion, t.MBAlbumID
	out.compilation, out.albumArtist = t.Compilation, t.DisplayAlbumArtist
	out.artists, out.albumArtists = storedCredits(t.Artists), storedCredits(t.AlbumArtists)
	out.fillCredits()
	return &out
}

func storedCredits(cs []tags.Credit) []storedCredit {
	out := make([]storedCredit, len(cs))
	for i, c := range cs {
		out[i] = storedCredit(c)
	}
	return out
}

func groupName(songs []*groupSong) string {
	inTrackOrder(songs)
	return albumName(songs)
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
		name:              albumName(songs),
		sortName:          first.sortAlbum,
		albumArtist:       albumArtistSong(songs).albumArtist,
		version:           mostCommon(songs, func(sg *groupSong) string { return sg.version }),
		mbzAlbumID:        first.mbzAlbumID,
		mbzReleaseGroupID: first.mbzReleaseGrp,
		originalDate:      first.originalDate,
		releaseDate:       first.releaseDate,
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

// albumName takes an album's songs in track order.
func albumName(songs []*groupSong) string {
	name := mostCommon(songs, func(sg *groupSong) string { return sg.album })
	if name == "" {
		return unknownAlbum
	}
	return name
}

// mostCommon is the value most of an album's songs agree on: one stray "With
// Luv'" does not rename the album. Among equals it is the first in track order,
// and of two songs with one number the first by the alphabet. Not by their
// paths: those are made from it, and every renaming would turn it around.
func mostCommon(songs []*groupSong, value func(*groupSong) string) string {
	count, first := map[string]int{}, map[string]*groupSong{}
	for _, sg := range songs {
		v := value(sg)
		count[v]++
		if first[v] == nil {
			first[v] = sg
		}
	}
	return slices.MinFunc(slices.Collect(maps.Keys(count)), func(a, b string) int {
		empty := func(v string) int {
			if v == "" {
				return 1
			}
			return 0
		}
		return cmp.Or(cmp.Compare(count[b], count[a]), empty(a)-empty(b), cmp.Compare(first[a].disc, first[b].disc),
			cmp.Compare(first[a].track, first[b].track), cmp.Compare(a, b))
	})
}

func appendNew(list []string, values ...string) []string {
	for _, v := range values {
		if !slices.Contains(list, v) {
			list = append(list, v)
		}
	}
	return list
}

// groupSongs are a library's songs, those where only holds.
func (s *Store) groupSongs(ctx context.Context, libraryID int64, only string, args ...any) ([]*groupSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rowid, id, album_id, path, mtime, created_at, album, sort_album,
		album_artist, album_artists, artists, album_version, mbz_album_id, mbz_release_group_id,
		compilation, year, original_year, original_date, release_year, release_date,
		genres, labels, release_types, moods, explicit_status, duration, size, disc, track, has_picture
		FROM song WHERE library_id = ? AND missing = 0 AND `+only, append([]any{libraryID}, args...)...)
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
		sg.fillCredits()
		out = append(out, &sg)
	}
	return out, rows.Err()
}

// fillCredits puts something in place of the credits a file lacks.
func (sg *groupSong) fillCredits() {
	if len(sg.artists) == 0 {
		sg.artists = []storedCredit{{Name: unknownArtist}}
	}
	if len(sg.albumArtists) == 0 {
		sg.albumArtists = sg.artists
	}
	if sg.albumArtist == "" {
		sg.albumArtist = sg.albumArtists[0].Name
	}
}

func (s *Store) loadAlbums(ctx context.Context, libraryID int64) ([]*albumRow, error) {
	rows, err := s.db.QueryContext(ctx, selectAlbums, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*albumRow
	for rows.Next() {
		var a albumRow
		into := []any{&a.id, &a.searchText}
		for _, c := range a.columns() {
			into = append(into, c.field)
		}
		if err := rows.Scan(into...); err != nil {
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
