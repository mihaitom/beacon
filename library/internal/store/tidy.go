package store

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// The steps for tidying up a collection (docs/plans/tagging-steps.md).
const (
	TidySound      = "sound"
	TidyTags       = "tags"
	TidyArtists    = "artists"
	TidyDuplicates = "duplicates"
	TidyNames      = "names"
)

// The states of a tidy_item.
const (
	tidyFound    = ""
	tidyLeft     = "left"
	tidyDone     = "done"
	tidySearched = "searched"
)

// An artist counts as scattered with so many albums there is one song of, if
// those are at least half of all.
const scatteredFrom = 10

// TidyCount is how far a step is: what was put right, was fine already, needs
// somebody, was left as it is, and lacks what nobody has (tags only). Of Open,
// Fresh only came with new music.
type TidyCount struct{ Right, Fine, Open, Left, NothingMore, Fresh int }

// tidyItems are what a step has found before, by id.
func (s *Store) tidyItems(ctx context.Context, step string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item_id, state FROM tidy_item WHERE step = ?`, step)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, state string
		if err := rows.Scan(&id, &state); err != nil {
			return nil, err
		}
		out[id] = state
	}
	return out, rows.Err()
}

// TidyFound remembers what a step finds, for it to count as put right later.
func (s *Store) TidyFound(ctx context.Context, step string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO tidy_item (step, item_id) SELECT ?, value FROM json_each(?) WHERE true
		ON CONFLICT DO NOTHING`, step, jsonList(ids))
	return err
}

func (s *Store) setTidy(ctx context.Context, step, id, state string, lacked []string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO tidy_item (step, item_id, state, lacked) VALUES (?, ?, ?, ?)
		ON CONFLICT (step, item_id) DO UPDATE SET state = excluded.state, lacked = excluded.lacked`,
		step, id, state, jsonList(lacked))
	return err
}

// Doubles are the albums that are there once more, as another edition, by the
// artist (tagging.Doubles).
type Doubles map[string][]Double

// Double is an album there twice: the edition that gets no folder, and the one
// that has it. With more songs they change places.
type Double struct{ Album, Beside string }

// ByFirstArtist are the albums, each with the one beside it, by the first of
// their artists.
func (s *Store) ByFirstArtist(ctx context.Context, beside map[string]string) (Doubles, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT artist_id, album_id FROM album_artist aa
		WHERE album_id IN (SELECT value FROM json_each(?))
			AND position = (SELECT min(position) FROM album_artist WHERE album_id = aa.album_id)
		ORDER BY album_id`, jsonList(slices.Collect(maps.Keys(beside))))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Doubles{}
	for rows.Next() {
		var artist, album string
		if err := rows.Scan(&artist, &album); err != nil {
			return nil, err
		}
		out[artist] = append(out[artist], Double{album, beside[album]})
	}
	return out, rows.Err()
}

// Settling is what a sorting did for the artists it had.
type Settling struct {
	// Joined: it only put editions together. That does nothing for songs that
	// are scattered.
	Joined  bool
	Doubles Doubles
}

// ArtistsSorted says that artists' songs were sorted. It holds until as many
// more are scattered as make an artist scattered, or another album is there
// twice. One left as it is stays so, with the albums there twice by now, and one
// who had nothing to sort was not put right.
func (s *Store) ArtistsSorted(ctx context.Context, artists []string, by Settling) error {
	return s.settleArtists(ctx, artists, tidyDone, by)
}

// ArtistsSearched says that sorting has no better place for any song of the
// artists. It holds as long as being sorted.
func (s *Store) ArtistsSearched(ctx context.Context, artists []string, by Settling) error {
	return s.settleArtists(ctx, artists, tidySearched, by)
}

// ArtistsUnsorted takes both back. What was left as it is stays left.
func (s *Store) ArtistsUnsorted(ctx context.Context, artists []string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tidy_item SET state = iif(state = 'left', state, ''),
			lacked = iif(state = 'left', json_remove(lacked, '$[2]'), '[]')
		WHERE step = 'artists' AND state IN ('done', 'searched', 'left') AND item_id IN (SELECT value FROM json_each(?))`, jsonList(artists))
	return err
}

func (s *Store) settleArtists(ctx context.Context, artists []string, state string, by Settling) error {
	if len(artists) == 0 {
		return nil
	}
	all, err := s.albumArtists(ctx, 0, by.Doubles)
	if err != nil {
		return err
	}
	about := make(map[string]bool, len(artists))
	for _, id := range artists {
		about[id] = true
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, a := range all {
		single := a.Single
		if by.Joined {
			single = a.settledSingle
			if !a.settled() {
				single = neverSorted
			}
		}
		switch {
		case !about[a.ID], by.Joined && state == tidySearched && len(a.Doubles) == 0:
			continue
		case a.state == tidyLeft:
			if a.newDoubles > 0 {
				_, err = tx.ExecContext(ctx, `UPDATE tidy_item SET lacked = json_array(0, json(coalesce(lacked -> '$[1]', '[]')), json(?))
					WHERE step = 'artists' AND item_id = ? AND state = 'left'`, jsonList(editionsOf(a.Doubles)), a.ID)
			}
		case !scattered(a.Single, a.Albums) && len(a.Doubles) == 0:
			_, err = tx.ExecContext(ctx, `UPDATE tidy_item SET state = '', lacked = '[]'
				WHERE step = 'artists' AND item_id = ? AND state IN ('done', 'searched')`, a.ID)
		default:
			_, err = tx.ExecContext(ctx, `INSERT INTO tidy_item (step, item_id, state, lacked) VALUES ('artists', ?, ?, ?)
				ON CONFLICT (step, item_id) DO UPDATE SET state = excluded.state, lacked = excluded.lacked
				WHERE state <> 'left'`, a.ID, state, settledWith(single, a.Doubles))
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LeaveArtist leaves an artist as they are, until another album is there twice.
func (s *Store) LeaveArtist(ctx context.Context, id string, doubles Doubles) error {
	if _, err := s.ArtistName(ctx, id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO tidy_item (step, item_id, state, lacked) VALUES ('artists', ?, 'left', ?)
		ON CONFLICT (step, item_id) DO UPDATE SET state = excluded.state, lacked = excluded.lacked`,
		id, settledWith(0, doubles[id]))
	return err
}

// leaveAll leaves what a step found as it is, by its id with what is kept of
// it.
func (s *Store) leaveAll(ctx context.Context, step string, items map[string]json.RawMessage) error {
	list, err := json.Marshal(items)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO tidy_item (step, item_id, state, lacked)
		SELECT ?, key, 'left', value FROM json_each(?) WHERE true
		ON CONFLICT (step, item_id) DO UPDATE SET state = excluded.state, lacked = excluded.lacked`, step, string(list))
	return err
}

// LeaveAlbums leaves all albums that lack something as they are.
func (s *Store) LeaveAlbums(ctx context.Context) error {
	all, err := s.AlbumGaps(ctx)
	if err != nil {
		return err
	}
	open := map[string]json.RawMessage{}
	for _, a := range all {
		if a.Incomplete() {
			open[a.ID] = json.RawMessage(jsonList(a.Lacks))
		}
	}
	return s.leaveAll(ctx, TidyTags, open)
}

// LeaveArtists leaves all artists there is something to sort for.
func (s *Store) LeaveArtists(ctx context.Context, doubles Doubles) error {
	_, open, err := s.TidyArtistsCount(ctx, 0, doubles)
	if err != nil {
		return err
	}
	items := map[string]json.RawMessage{}
	for _, a := range open {
		items[a.ID] = json.RawMessage(settledWith(0, a.Doubles))
	}
	return s.leaveAll(ctx, TidyArtists, items)
}

// LeaveTidy leaves an album as it is, or takes that or LeaveArtist back.
func (s *Store) LeaveTidy(ctx context.Context, step, id string, leave bool) error {
	if !leave {
		return s.setTidy(ctx, step, id, tidyFound, nil)
	}
	all, err := s.AlbumGaps(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(a AlbumGap) bool { return a.ID == id })
	if i < 0 {
		return ErrNotFound
	}
	return s.setTidy(ctx, step, id, tidyLeft, all[i].Lacks)
}

// TagsSearched keeps what a search found nobody to have: the gaps, by the
// album's id. Of these it keeps those the album has. An album counts as
// AlbumGap.Searched while it lacks nothing else, so also once what was found
// is written. One left as it is stays so, and what it lacks beyond that is kept
// beside (leftSearched). With onlyNew, one searched before stays as it was.
func (s *Store) TagsSearched(ctx context.Context, nobodyHas map[string][]string, onlyNew bool) error {
	if len(nobodyHas) == 0 {
		return nil
	}
	all, err := s.albumGaps(ctx, ` AND album_id IN (SELECT value FROM json_each(?))`, jsonList(slices.Collect(maps.Keys(nobodyHas))))
	if err != nil {
		return err
	}
	left, err := s.leftAlbums(ctx)
	if err != nil {
		return err
	}
	lacked := map[string][]string{}
	for _, a := range all {
		kinds := slices.DeleteFunc(slices.Clone(a.Lacks), func(kind string) bool { return !slices.Contains(nobodyHas[a.ID], kind) })
		if then, is := left[a.ID]; is {
			now := leftSearched(then, kinds)
			if slices.Equal(now, then) || onlyNew && slices.ContainsFunc(then, isSearched) {
				continue
			}
			if err := s.setTidy(ctx, TidyTags, a.ID, tidyLeft, now); err != nil {
				return err
			}
		} else if len(kinds) > 0 {
			lacked[a.ID] = kinds
		} else if a.Searched && !onlyNew {
			if err := s.setTidy(ctx, TidyTags, a.ID, tidyFound, nil); err != nil {
				return err
			}
		}
	}
	list, _ := json.Marshal(lacked)
	_, err = s.db.ExecContext(ctx, `INSERT INTO tidy_item (step, item_id, state, lacked)
		SELECT 'tags', key, 'searched', value FROM json_each(?) WHERE true
		ON CONFLICT (step, item_id) DO UPDATE SET state = excluded.state, lacked = excluded.lacked
		WHERE state = '' OR (state = 'searched' AND NOT ?)`, string(list), onlyNew)
	return err
}

// searchedMark is before a gap of an album left as it is that came later, and
// that nobody has anything for.
const searchedMark = "searched:"

func isSearched(kind string) bool { return strings.HasPrefix(kind, searchedMark) }

// leftSearched is what is kept of an album left as it is once a search found
// nobody to have these gaps.
func leftSearched(then, nobodyHas []string) []string {
	now := slices.DeleteFunc(slices.Clone(then), isSearched)
	for _, kind := range nobodyHas {
		if !slices.Contains(now, kind) {
			now = append(now, searchedMark+kind)
		}
	}
	return now
}

// leftAlbums are those left as they are, with what was kept of each.
func (s *Store) leftAlbums(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item_id, lacked FROM tidy_item WHERE step = 'tags' AND state = 'left'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, lacked string
		if err := rows.Scan(&id, &lacked); err != nil {
			return nil, err
		}
		var then []string
		_ = json.Unmarshal([]byte(lacked), &then) // as stillLeft reads it
		out[id] = then
	}
	return out, rows.Err()
}

// stillLeft: an album left as it is lacks nothing it did not lack then, or that
// a search found nobody to have since.
func stillLeft(lacks []string, lacked string) bool {
	var then []string
	if json.Unmarshal([]byte(lacked), &then) != nil {
		return false
	}
	return !slices.ContainsFunc(lacks, func(kind string) bool {
		return !slices.Contains(then, kind) && !slices.Contains(then, searchedMark+kind)
	})
}

// FreshAlbums are those with a song that came after since, none for zero.
func (s *Store) FreshAlbums(ctx context.Context, since int64) (map[string]bool, error) {
	out := map[string]bool{}
	if since == 0 {
		return out, nil
	}
	ids, err := s.strings(ctx, `SELECT DISTINCT album_id FROM song WHERE missing = 0 AND created_at > ?`, since)
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// freshSongs are the songs which holds for that came after since, how many
// and on which albums.
func (s *Store) freshSongs(ctx context.Context, since int64, which string, args ...any) (n int, albums []string, err error) {
	if since == 0 {
		return 0, nil, nil
	}
	var list string
	if err = s.db.QueryRowContext(ctx, `SELECT count(*), json_group_array(DISTINCT s.album_id)
		FROM song s LEFT JOIN sound_check c ON c.song_id = s.id
		WHERE s.missing = 0 AND s.created_at > ? AND (`+which+`)`, append([]any{since}, args...)...).Scan(&n, &list); err != nil {
		return 0, nil, err
	}
	return n, albums, json.Unmarshal([]byte(list), &albums)
}

// FreshSongs are those of the songs that came after since: how many, and on
// which albums.
func (s *Store) FreshSongs(ctx context.Context, ids []string, since int64) (int, []string, error) {
	return s.freshSongs(ctx, since, `s.id IN (SELECT value FROM json_each(?))`, jsonList(ids))
}

// TidyTagsCount counts albums by whether their tags are complete, and answers
// those that need somebody, the ones lacking most first. Fresh are the albums
// that came with new music (FreshAlbums).
func (s *Store) TidyTagsCount(ctx context.Context, fresh map[string]bool) (TidyCount, []AlbumGap, error) {
	var n TidyCount
	all, err := s.AlbumGaps(ctx)
	if err != nil {
		return n, nil, err
	}
	known, err := s.tidyItems(ctx, TidyTags)
	if err != nil {
		return n, nil, err
	}
	open, found := []AlbumGap{}, []string{}
	for _, a := range all {
		_, before := known[a.ID]
		switch {
		case a.Left:
			n.Left++
		case a.Searched:
			n.NothingMore++
		case len(a.Lacks) > 0:
			n.Open++
			open = append(open, a)
			if fresh[a.ID] {
				n.Fresh++
			}
			if !before {
				found = append(found, a.ID)
			}
		case before:
			n.Right++
		default:
			n.Fine++
		}
	}
	return n, open, s.TidyFound(ctx, TidyTags, found)
}

// ScatteredArtist is one whose songs lie on many albums, how many of those there
// is only one song of, and which are there twice.
type ScatteredArtist struct {
	ID, Name, CoverArt    string
	Songs, Albums, Single int
	Doubles               []Double
	// newDoubles are those that were not there when they were sorted or left.
	newDoubles int
	// of these, the ones of new albums
	freshAlbums, freshSingle, freshDoubles int
	state                                  string
	// Single when they were sorted
	settledSingle int
}

// neverSorted is settledSingle of one whose scattered songs nobody sorted yet:
// there are always enough more.
const neverSorted = -scatteredFrom

// settledWith is what of an artist is kept with being settled: both editions of
// each album by their ids, as one that is put right may make room for another.
// Of one left as they are, the editions a sorting found no better place for
// since come third.
func settledWith(single int, doubles []Double) string {
	kept, _ := json.Marshal([]any{single, editionsOf(doubles)})
	return string(kept)
}

func editionsOf(doubles []Double) []string {
	albums := []string{}
	for _, d := range doubles {
		albums = append(albums, d.Album, d.Beside)
	}
	return albums
}

func (a *ScatteredArtist) readSettled(lacked string) (albums []string) {
	var kept []json.RawMessage
	if json.Unmarshal([]byte(lacked), &kept) != nil {
		return nil
	}
	if len(kept) > 0 {
		_ = json.Unmarshal(kept[0], &a.settledSingle)
	}
	for _, editions := range kept[min(1, len(kept)):] {
		var some []string
		_ = json.Unmarshal(editions, &some)
		albums = append(albums, some...)
	}
	return albums
}

func scattered(single, albums int) bool {
	return single >= scatteredFrom && single*2 >= albums
}

// open: with so many albums the artist needs somebody.
func (a ScatteredArtist) open(single, albums, newDoubles int) bool {
	switch {
	case newDoubles > 0:
		return true
	case a.state == tidyLeft:
		return false
	case a.settled() && single-a.settledSingle < scatteredFrom:
		return false
	}
	return scattered(single, albums)
}

// Scattered is whether it is the many albums that need somebody, and not only
// one that is there twice.
func (a ScatteredArtist) Scattered() bool { return scattered(a.Single, a.Albums) }

func (a ScatteredArtist) settled() bool { return a.state == tidyDone || a.state == tidySearched }

func (a ScatteredArtist) fresh() bool {
	return !a.open(a.Single-a.freshSingle, a.Albums-a.freshAlbums, a.newDoubles-a.freshDoubles)
}

// albumArtists are all of them. An album with a song that came after since is
// a new one, none for zero.
func (s *Store) albumArtists(ctx context.Context, since int64, doubles Doubles) ([]ScatteredArtist, error) {
	twice := []string{}
	for _, all := range doubles {
		for _, d := range all {
			twice = append(twice, d.Album, d.Beside)
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ar.id, ar.name, sum(per.songs), count(*), sum(per.songs = 1),
			sum(per.fresh), sum(per.fresh AND per.songs = 1), json_group_array(per.album) FILTER (WHERE per.fresh AND per.album IN (SELECT value FROM json_each(?2))),
			coalesce(t.state, ''), coalesce(t.lacked, '[]')
		FROM (SELECT al.id AS album, aa.artist_id, count(*) AS songs, ?1 > 0 AND max(s.created_at) > ?1 AS fresh
			FROM album_artist aa JOIN album al ON al.id = aa.album_id JOIN song s ON s.album_id = al.id
			WHERE s.missing = 0 GROUP BY aa.artist_id, al.id) per
		JOIN artist ar ON ar.id = per.artist_id
		LEFT JOIN tidy_item t ON t.step = 'artists' AND t.item_id = ar.id
		GROUP BY ar.id ORDER BY 5 DESC, ar.order_name`, since, jsonList(twice))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScatteredArtist{}
	for rows.Next() {
		var a ScatteredArtist
		var fresh, lacked string
		if err := rows.Scan(&a.ID, &a.Name, &a.Songs, &a.Albums, &a.Single,
			&a.freshAlbums, &a.freshSingle, &fresh, &a.state, &lacked); err != nil {
			return nil, err
		}
		a.Doubles = doubles[a.ID]
		var freshAlbums []string
		if err := json.Unmarshal([]byte(fresh), &freshAlbums); err != nil {
			return nil, err
		}
		known := a.readSettled(lacked)
		for _, d := range a.Doubles {
			if slices.Contains(known, d.Album) && slices.Contains(known, d.Beside) {
				continue
			}
			a.newDoubles++
			if slices.Contains(freshAlbums, d.Album) || slices.Contains(freshAlbums, d.Beside) {
				a.freshDoubles++
			}
		}
		a.CoverArt = "ar-" + a.ID
		out = append(out, a)
	}
	return out, rows.Err()
}

// TidyArtistsCount counts artists by whether their songs are scattered or an
// album is there twice, and answers those, the most scattered first.
func (s *Store) TidyArtistsCount(ctx context.Context, since int64, doubles Doubles) (TidyCount, []ScatteredArtist, error) {
	var n TidyCount
	all, err := s.albumArtists(ctx, since, doubles)
	if err != nil {
		return n, nil, err
	}
	known, err := s.tidyItems(ctx, TidyArtists)
	if err != nil {
		return n, nil, err
	}
	open, found := []ScatteredArtist{}, []string{}
	for _, a := range all {
		_, before := known[a.ID]
		switch {
		case a.open(a.Single, a.Albums, a.newDoubles):
			n.Open++
			if a.fresh() {
				n.Fresh++
			}
			open = append(open, a)
			if !before {
				found = append(found, a.ID)
			}
		case a.state == tidyLeft:
			n.Left++
		case a.state == tidySearched:
			n.NothingMore++
		case before:
			n.Right++
		default:
			n.Fine++
		}
	}
	return n, open, s.TidyFound(ctx, TidyArtists, found)
}

// FreshArtistAlbums are the new albums of artists only open through them.
func (s *Store) FreshArtistAlbums(ctx context.Context, open []ScatteredArtist, since int64) ([]string, error) {
	var ids []string
	for _, a := range open {
		if a.fresh() {
			ids = append(ids, a.ID)
		}
	}
	_, albums, err := s.freshSongs(ctx, since, `s.album_id IN (SELECT album_id FROM album_artist
		WHERE artist_id IN (SELECT value FROM json_each(?)))`, jsonList(ids))
	return albums, err
}

// ArtistsNamed are those with all the words in their name, up to limit, the
// most scattered first.
func (s *Store) ArtistsNamed(ctx context.Context, words []string, limit int, doubles Doubles) ([]ScatteredArtist, error) {
	all, err := s.albumArtists(ctx, 0, doubles)
	out := []ScatteredArtist{}
	for _, a := range all {
		name := tags.Fold(a.Name)
		if len(out) < limit && !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) }) {
			out = append(out, a)
		}
	}
	return out, err
}

// TidySoundCount counts songs by whether they sound like what their tags say,
// and unheard those without a verdict on what they are now. Songs AcoustID does
// not know, or is not sure of, are in none of them. Versions are those left out
// as nothing better is known for them (otherVersion). Fresh are of open and
// unheard ones, on the albums answered.
func (s *Store) TidySoundCount(ctx context.Context, since int64) (n TidyCount, unheard, versions int, albums []string, err error) {
	const toHear = `c.song_id IS NULL OR c.again OR NOT ` + judged
	if _, err = s.db.ExecContext(ctx, `INSERT INTO tidy_item (step, item_id)
		SELECT 'sound', s.id FROM sound_check c JOIN song s ON s.id = c.song_id
		WHERE s.missing = 0 AND `+needsSomebody+` ON CONFLICT DO NOTHING`); err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, `SELECT
		count(*) FILTER (WHERE t.item_id IS NOT NULL AND NOT `+saidRight+` AND NOT `+soundsOther+` AND `+judged+`),
		count(*) FILTER (WHERE t.item_id IS NULL AND c.verdict = 'same' AND `+judged+` AND NOT `+saidRight+` AND NOT `+otherVersion+`),
		count(*) FILTER (WHERE `+needsSomebody+`),
		count(*) FILTER (WHERE `+saidRight+`),
		count(*) FILTER (WHERE `+toHear+`),
		count(*) FILTER (WHERE `+otherVersion+`)
		FROM song s LEFT JOIN sound_check c ON c.song_id = s.id
			LEFT JOIN tidy_item t ON t.step = 'sound' AND t.item_id = s.id
		WHERE s.missing = 0`).Scan(&n.Right, &n.Fine, &n.Open, &n.Left, &unheard, &versions)
	if err == nil {
		n.Fresh, albums, err = s.freshSongs(ctx, since, toHear+` OR `+needsSomebody)
	}
	return
}

// TidyDuplicatesCount counts songs by whether they are there more than once.
// Open and Left are of groups, one for each song that is. The albums are those
// of new songs in them.
func (s *Store) TidyDuplicatesCount(ctx context.Context, since int64) (n TidyCount, albums []string, err error) {
	const grouped = `SELECT ds.song_id FROM duplicate_song ds JOIN duplicate_group g ON g.id = ds.group_id WHERE ` + liveGroup
	const apart = `SELECT song_a FROM duplicate_apart UNION SELECT song_b FROM duplicate_apart`
	if _, err := s.db.ExecContext(ctx, `INSERT INTO tidy_item (step, item_id)
		SELECT DISTINCT 'duplicates', song_id FROM (`+grouped+`) WHERE true ON CONFLICT DO NOTHING`); err != nil {
		return n, nil, err
	}
	left, err := s.LeftDuplicates(ctx)
	if err != nil {
		return n, nil, err
	}
	n.Left = len(left)
	err = s.db.QueryRowContext(ctx, `SELECT
		count(*) FILTER (WHERE id IN (SELECT item_id FROM tidy_item WHERE step = 'duplicates')),
		count(*) FILTER (WHERE id NOT IN (SELECT item_id FROM tidy_item WHERE step = 'duplicates')),
		(SELECT count(*) FROM duplicate_group g WHERE `+liveGroup+`),
		(SELECT count(*) FROM duplicate_group g WHERE ?1 > 0 AND `+liveGroup+` AND EXISTS (
			SELECT 1 FROM duplicate_song ds JOIN song s ON s.id = ds.song_id
			WHERE ds.group_id = g.id AND s.missing = 0 AND s.created_at > ?1))
		FROM song WHERE missing = 0 AND id NOT IN (`+grouped+`) AND id NOT IN (`+apart+`)`, since).
		Scan(&n.Right, &n.Fine, &n.Open, &n.Fresh)
	if err == nil {
		_, albums, err = s.freshSongs(ctx, since, `s.id IN (`+grouped+`)`)
	}
	return n, albums, err
}

// LeftItem is something left as it is: ID is what LeaveTidy, AcceptSound or
// TogetherAgain take it back with.
type LeftItem struct {
	ID, Name, Artist, CoverArt string
	// AlbumID is that of a song.
	AlbumID string
}

// LeftAlbums are the albums left as they are.
func (s *Store) LeftAlbums(ctx context.Context) ([]LeftItem, error) {
	all, err := s.AlbumGaps(ctx)
	out := []LeftItem{}
	for _, a := range all {
		if a.Left {
			out = append(out, LeftItem{ID: a.ID, Name: a.Name, Artist: a.Artist, CoverArt: a.CoverArt})
		}
	}
	return out, err
}

// LeftArtists are the artists left as they are.
func (s *Store) LeftArtists(ctx context.Context, doubles Doubles) ([]LeftItem, error) {
	all, err := s.albumArtists(ctx, 0, doubles)
	out := []LeftItem{}
	for _, a := range all {
		if a.state == tidyLeft && !a.open(a.Single, a.Albums, a.newDoubles) {
			out = append(out, LeftItem{ID: a.ID, Name: a.Name, CoverArt: a.CoverArt})
		}
	}
	return out, err
}

func (s *Store) leftSongs(ctx context.Context, which string, args ...any) ([]LeftItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.title, s.artist, s.album_id, coalesce(al.cover_version, '')
		FROM song s LEFT JOIN album al ON al.id = s.album_id LEFT JOIN sound_check c ON c.song_id = s.id
		WHERE s.missing = 0 AND `+which+` ORDER BY s.artist COLLATE NOCASE, s.title COLLATE NOCASE, s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LeftItem{}
	for rows.Next() {
		var item LeftItem
		var album, version string
		if err := rows.Scan(&item.ID, &item.Name, &item.Artist, &album, &version); err != nil {
			return nil, err
		}
		item.CoverArt, item.AlbumID = albumCoverID(album, version), album
		out = append(out, item)
	}
	return out, rows.Err()
}

// LeftSounds are the songs whose tags somebody said are right.
func (s *Store) LeftSounds(ctx context.Context) ([]LeftItem, error) {
	return s.leftSongs(ctx, saidRight)
}

// OtherVersions are the songs with another file's tags that nothing better is
// known for.
func (s *Store) OtherVersions(ctx context.Context) ([]LeftItem, error) {
	return s.leftSongs(ctx, otherVersion)
}

// LeftDuplicates are the songs kept apart, one for all that are apart from
// each other. Its ID names all of them.
func (s *Store) LeftDuplicates(ctx context.Context) ([]LeftItem, error) {
	pairs, err := apartPairs(ctx, s.db)
	if err != nil || len(pairs) == 0 {
		return []LeftItem{}, err
	}
	songs, err := s.leftSongs(ctx, `s.id IN (SELECT song_a FROM duplicate_apart UNION SELECT song_b FROM duplicate_apart)`)
	if err != nil {
		return nil, err
	}
	beside := map[string][]string{}
	for p := range pairs {
		beside[p.a], beside[p.b] = append(beside[p.a], p.b), append(beside[p.b], p.a)
	}
	out, seen := []LeftItem{}, map[string]bool{}
	for _, song := range songs {
		if seen[song.ID] {
			continue
		}
		seen[song.ID] = true
		all := []string{song.ID}
		for i := 0; i < len(all); i++ {
			for _, other := range beside[all[i]] {
				if !seen[other] {
					seen[other] = true
					all = append(all, other)
				}
			}
		}
		slices.Sort(all)
		song.ID = strings.Join(all, ",")
		out = append(out, song)
	}
	return out, nil
}

// TogetherAgain takes back that songs are kept apart from each other, by an ID
// of LeftDuplicates: the next search finds them again.
func (s *Store) TogetherAgain(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM duplicate_apart
		WHERE song_a IN (SELECT value FROM json_each(?1)) AND song_b IN (SELECT value FROM json_each(?1))`,
		jsonList(strings.Split(id, ",")))
	return err
}

// NamesState is another one whenever files may belong somewhere else.
func (s *Store) NamesState(ctx context.Context) (string, error) {
	var state string
	err := s.db.QueryRowContext(ctx, `SELECT json_array(
		(SELECT json_array(count(*), sum(updated_at), sum(length(path) + size)) FROM song WHERE missing = 0),
		(SELECT json_array(count(*), sum(updated_at)) FROM album),
		(SELECT json_array(count(*), max(rowid)) FROM tag_change),
		(SELECT count(*) FROM tag_change WHERE state = 'running'),
		(SELECT json_group_array(json_array(id, name, path, path_pattern)) FROM library))`).Scan(&state)
	return state, err
}

// TidyNamesRight counts those of the songs that had another name once. Fits
// are the ones called what they should be: a song that is neither there nor to
// be renamed was not put right, but cannot be, or was not looked at.
func (s *Store) TidyNamesRight(ctx context.Context, fits []string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM tidy_item t JOIN song s ON s.id = t.item_id
		WHERE t.step = 'names' AND s.missing = 0 AND s.id IN (SELECT value FROM json_each(?))`, jsonList(fits)).Scan(&n)
	return n, err
}

// The settings of the steps.
const (
	settingTidyThrough = "tidy_through"
	settingTidySkipped = "tidy_skipped"
)

// TidyThrough is when all steps were through, in Unix seconds, 0 for never.
func (s *Store) TidyThrough(ctx context.Context) (int64, error) {
	v, err := s.Setting(ctx, settingTidyThrough, "0")
	if err != nil {
		return 0, err
	}
	var at int64
	err = json.Unmarshal([]byte(v), &at)
	return at, err
}

// SetTidyThrough says that they are now.
func (s *Store) SetTidyThrough(ctx context.Context) error {
	at, _ := json.Marshal(time.Now().Unix())
	return s.SetSetting(ctx, settingTidyThrough, string(at))
}

// TidySkipped are the steps an administrator leaves out.
func (s *Store) TidySkipped(ctx context.Context) ([]string, error) {
	v, err := s.Setting(ctx, settingTidySkipped, "[]")
	if err != nil {
		return nil, err
	}
	out := []string{}
	err = json.Unmarshal([]byte(v), &out)
	return out, err
}

// SkipTidy leaves a step out, or takes that back.
func (s *Store) SkipTidy(ctx context.Context, step string, skip bool) error {
	skipped, err := s.TidySkipped(ctx)
	if err != nil {
		return err
	}
	skipped = slices.DeleteFunc(skipped, func(one string) bool { return one == step })
	if skip {
		skipped = append(skipped, step)
	}
	return s.SetSetting(ctx, settingTidySkipped, jsonList(skipped))
}
