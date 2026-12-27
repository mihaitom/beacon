package store

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// regroupEnv is a store whose songs are written and regrouped as a scan
// does it, with two accounts to mark things.
type regroupEnv struct {
	t        *testing.T
	st       *Store
	ctx      context.Context
	lib      int64
	ann, bob string
}

func newRegroupEnv(t *testing.T) *regroupEnv {
	t.Helper()
	e := &regroupEnv{t: t, st: openTestStore(t, nil), ctx: context.Background()}
	for name, id := range map[string]*string{"ann": &e.ann, "bob": &e.bob} {
		u, err := e.st.CreateUser(e.ctx, name, "pw", false)
		if err != nil {
			t.Fatal(err)
		}
		*id = u.ID
	}
	e.lib = e.library("one")
	return e
}

func (e *regroupEnv) library(name string) int64 {
	e.t.Helper()
	lib, err := e.st.EnsureLibrary(e.ctx, name, filepath.Join(e.t.TempDir(), name))
	if err != nil {
		e.t.Fatal(err)
	}
	return lib.ID
}

func (e *regroupEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.st.db.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

// credit reads "Name" or "Name|mbid".
func credit(s string) tags.Credit {
	name, mbid, _ := strings.Cut(s, "|")
	return tags.Credit{Name: name, MBID: mbid}
}

func track(album string, artists ...string) tags.Track {
	t := tags.Track{Album: album}
	for _, a := range artists {
		t.Artists = append(t.Artists, credit(a))
	}
	t.AlbumArtists = t.Artists[:1]
	t.DisplayArtist, t.DisplayAlbumArtist = t.Artists[0].Name, t.Artists[0].Name
	return t
}

func by(t tags.Track, albumArtist string) tags.Track {
	t.AlbumArtists = []tags.Credit{credit(albumArtist)}
	t.DisplayAlbumArtist = t.AlbumArtists[0].Name
	return t
}

func release(t tags.Track, mbid string) tags.Track {
	t.MBAlbumID = mbid
	return t
}

// add writes n new songs with the same tags and returns their ids.
func (e *regroupEnv) add(lib int64, n int, t tags.Track) []string {
	e.t.Helper()
	batch := make([]SongWrite, n)
	for i := range batch {
		t.Track = i + 1
		batch[i] = SongWrite{LibraryID: lib, Path: NewID() + ".flac", Track: t}
	}
	ids, err := e.st.WriteSongs(e.ctx, batch)
	if err != nil {
		e.t.Fatal(err)
	}
	return ids
}

// retag writes songs again with other tags, as after an edit; it brings a
// missing one back.
func (e *regroupEnv) retag(t tags.Track, ids ...string) {
	e.t.Helper()
	for i, id := range ids {
		w := SongWrite{ID: id, Track: t}
		w.Track.Track = i + 1
		if err := e.st.db.QueryRow(`SELECT library_id, path FROM song WHERE id = ?`, id).Scan(&w.LibraryID, &w.Path); err != nil {
			e.t.Fatal(err)
		}
		if _, err := e.st.WriteSongs(e.ctx, []SongWrite{w}); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *regroupEnv) lose(ids ...string) {
	e.t.Helper()
	if err := e.st.MarkMissing(e.ctx, ids, time.Now()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *regroupEnv) regroup(lib int64) {
	e.t.Helper()
	if err := e.st.Regroup(e.ctx, lib, nil); err != nil {
		e.t.Fatal(err)
	}
}

func (e *regroupEnv) one(q string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.st.db.QueryRow(q, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s %v: %v", q, args, err)
	}
	return out
}

// albumOf is the one album these songs are in.
func (e *regroupEnv) albumOf(ids ...string) string {
	e.t.Helper()
	album := e.one(`SELECT album_id FROM song WHERE id = ?`, ids[0])
	for _, id := range ids[1:] {
		if other := e.one(`SELECT album_id FROM song WHERE id = ?`, id); other != album {
			e.t.Fatalf("songs in two albums, %s and %s", album, other)
		}
	}
	return album
}

func (e *regroupEnv) artistOf(song string) string {
	e.t.Helper()
	return e.one(`SELECT artist_id FROM song_artist WHERE song_id = ? ORDER BY position LIMIT 1`, song)
}

func (e *regroupEnv) albumArtistOf(song string) string {
	e.t.Helper()
	return e.one(`SELECT aa.artist_id FROM album_artist aa JOIN song s ON s.album_id = aa.album_id WHERE s.id = ?`, song)
}

func (e *regroupEnv) mark(user, kind, id string, a Annotation) {
	e.t.Helper()
	var starred, played any
	if a.StarredAt > 0 {
		starred = a.StarredAt
	}
	if a.PlayedAt > 0 {
		played = a.PlayedAt
	}
	e.exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating, play_count, played_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, user, kind, id, starred, a.Rating, a.PlayCount, played)
}

func (e *regroupEnv) has(what, user, kind, id string, want Annotation) {
	e.t.Helper()
	all, err := e.st.Annotations(e.ctx, user, kind, []string{id})
	if err != nil {
		e.t.Fatal(err)
	}
	got := all[id]
	got.AverageRating = 0
	if got != want {
		e.t.Errorf("%s: marks %+v, want %+v", what, got, want)
	}
}

// settled checks that regrouping again writes nothing.
func (e *regroupEnv) settled(libs ...int64) {
	e.t.Helper()
	state := func() string {
		var out []string
		for _, q := range []string{
			`SELECT id || key || updated_at || missing FROM album ORDER BY id`,
			`SELECT id || key || updated_at FROM artist ORDER BY id`,
			`SELECT id || album_id FROM song ORDER BY id`,
			`SELECT song_id || artist_id || position FROM song_artist ORDER BY song_id, position`,
			`SELECT album_id || artist_id || position FROM album_artist ORDER BY album_id, position`,
			`SELECT user_id || item_type || item_id || coalesce(starred_at, '') || rating || '/' || play_count
				FROM annotation ORDER BY user_id, item_type, item_id`,
		} {
			rows, err := stringColumnDB(e.st, q)
			if err != nil {
				e.t.Fatal(err)
			}
			out = append(out, strings.Join(rows, "\n"))
		}
		return strings.Join(out, "\n\n")
	}
	// A row written again would show in its time.
	e.exec(`UPDATE album SET updated_at = 1`)
	e.exec(`UPDATE artist SET updated_at = 1`)
	before := state()
	for _, lib := range libs {
		e.regroup(lib)
	}
	if after := state(); after != before {
		e.t.Errorf("a second regroup changed something:\n%s\n\nbefore:\n%s", after, before)
	}
}

func TestMergedAlbumsKeepTheMarksOfAll(t *testing.T) {
	e := newRegroupEnv(t)
	small := e.add(e.lib, 2, track("Disc 1", "Ada"))
	big := e.add(e.lib, 3, track("Disc 2", "Ada"))
	other := e.add(e.lib, 1, track("Other", "Ada"))
	e.regroup(e.lib)
	smallID, bigID, otherID := e.albumOf(small...), e.albumOf(big...), e.albumOf(other...)
	e.mark(e.ann, ItemAlbum, smallID, Annotation{StarredAt: 10, Rating: 2, PlayCount: 3, PlayedAt: 50})
	e.mark(e.ann, ItemAlbum, bigID, Annotation{StarredAt: 20, Rating: 5, PlayCount: 4, PlayedAt: 40})
	e.mark(e.bob, ItemAlbum, smallID, Annotation{Rating: 4})
	e.mark(e.bob, ItemAlbum, otherID, Annotation{StarredAt: 7})
	e.exec(`INSERT INTO move_in_source (user_id, server, done_at) VALUES (?, 'srv', 1)`, e.ann)
	e.exec(`INSERT INTO move_in_taken (user_id, server, kind, ref, item_id) VALUES (?, 'srv', 'album', 'r', ?)`, e.ann, smallID)

	all := append(slices.Clone(small), big...)
	e.retag(track("Both", "Ada"), all...)
	e.regroup(e.lib)
	if got := e.albumOf(all...); got != bigID {
		t.Errorf("merged into %s, want the one most songs come from, %s", got, bigID)
	}
	merged := Annotation{StarredAt: 10, Rating: 5, PlayCount: 7, PlayedAt: 50}
	e.has("ann", e.ann, ItemAlbum, bigID, merged)
	e.has("bob", e.bob, ItemAlbum, bigID, Annotation{Rating: 4})
	e.has("bob's other album", e.bob, ItemAlbum, otherID, Annotation{StarredAt: 7})
	e.has("the vanished album", e.ann, ItemAlbum, smallID, Annotation{})
	if got := e.one(`SELECT item_id FROM move_in_taken`); got != bigID {
		t.Errorf("moved in as %s, want %s", got, bigID)
	}
	e.settled(e.lib)

	// Put back, each is what it was, but for what was said about it since.
	e.exec(`UPDATE annotation SET rating = 1 WHERE user_id = ? AND item_id = ?`, e.bob, bigID)
	e.retag(track("Disc 1", "Ada"), small...)
	e.retag(track("Disc 2", "Ada"), big...)
	e.regroup(e.lib)
	if got := e.albumOf(big...); got != bigID {
		t.Errorf("after undoing: %s, want %s", got, bigID)
	}
	if got := e.albumOf(small...); got != smallID {
		t.Errorf("split off again as %s, want %s", got, smallID)
	}
	e.has("ann after undoing", e.ann, ItemAlbum, bigID, Annotation{StarredAt: 20, Rating: 5, PlayCount: 4, PlayedAt: 40})
	e.has("the album split off again", e.ann, ItemAlbum, smallID, Annotation{StarredAt: 10, Rating: 2, PlayCount: 3, PlayedAt: 50})
	e.has("bob, who rated the merged one", e.bob, ItemAlbum, bigID, Annotation{Rating: 1})
	e.has("bob, split off again", e.bob, ItemAlbum, smallID, Annotation{Rating: 4})
	e.settled(e.lib)
}

func TestAnEvenMergeAlwaysKeepsTheSameID(t *testing.T) {
	for range 8 { // map order would show
		e := newRegroupEnv(t)
		a, b := e.add(e.lib, 2, track("A", "Ada")), e.add(e.lib, 2, track("B", "Ada"))
		e.regroup(e.lib)
		want := min(e.albumOf(a...), e.albumOf(b...))
		all := append(slices.Clone(a), b...)
		e.retag(track("C", "Ada"), all...)
		e.regroup(e.lib)
		if got := e.albumOf(all...); got != want {
			t.Fatalf("kept %s, want %s", got, want)
		}
	}
}

func TestAnAlbumJoiningAnotherHandsItsMarksOver(t *testing.T) {
	e := newRegroupEnv(t)
	joins, stays := e.add(e.lib, 4, track("Joins", "Ada")), e.add(e.lib, 1, track("Stays", "Ada"))
	e.regroup(e.lib)
	from, to := e.albumOf(joins...), e.albumOf(stays...)
	e.mark(e.ann, ItemAlbum, from, Annotation{StarredAt: 5, Rating: 3})
	e.mark(e.bob, ItemAlbum, from, Annotation{StarredAt: 6})
	e.mark(e.bob, ItemAlbum, to, Annotation{Rating: 1})
	// Half first, as a scan may see it: the album is still there.
	e.retag(track("Stays", "Ada"), joins[:2]...)
	e.regroup(e.lib)
	e.has("half moved", e.ann, ItemAlbum, from, Annotation{StarredAt: 5, Rating: 3})
	e.has("half joined", e.ann, ItemAlbum, to, Annotation{})
	e.retag(track("Stays", "Ada"), joins[2:]...)
	e.regroup(e.lib)
	if got := e.albumOf(append(joins, stays...)...); got != to {
		t.Fatalf("in %s, want the album that was there, %s", got, to)
	}
	e.has("ann", e.ann, ItemAlbum, to, Annotation{StarredAt: 5, Rating: 3})
	e.has("bob", e.bob, ItemAlbum, to, Annotation{StarredAt: 6, Rating: 1})
	e.settled(e.lib)

	// Put back, the marks go along.
	e.retag(track("Joins", "Ada"), joins...)
	e.regroup(e.lib)
	if got := e.albumOf(joins...); got != from {
		t.Errorf("back as %s, want %s", got, from)
	}
	e.has("undone", e.ann, ItemAlbum, to, Annotation{})
	e.has("undone, back", e.ann, ItemAlbum, from, Annotation{StarredAt: 5, Rating: 3})
	e.has("undone, bob", e.bob, ItemAlbum, to, Annotation{Rating: 1})
	e.has("undone, back, bob", e.bob, ItemAlbum, from, Annotation{StarredAt: 6})
	e.settled(e.lib)
}

// A favourite taken away while two were one does not come back on that one.
func TestAnAlbumThatComesBackLeavesNewerMarksAlone(t *testing.T) {
	e := newRegroupEnv(t)
	joins, stays := e.add(e.lib, 1, track("Joins", "Ada")), e.add(e.lib, 2, track("Stays", "Ada"))
	e.regroup(e.lib)
	from, to := e.albumOf(joins...), e.albumOf(stays...)
	e.mark(e.ann, ItemAlbum, from, Annotation{Rating: 3})
	e.mark(e.ann, ItemAlbum, to, Annotation{StarredAt: 5})
	e.retag(track("Stays", "Ada"), joins...)
	e.regroup(e.lib)
	e.exec(`UPDATE annotation SET starred_at = NULL WHERE item_id = ?`, to)
	e.retag(track("Joins", "Ada"), joins...)
	e.regroup(e.lib)
	e.has("the one that stayed", e.ann, ItemAlbum, to, Annotation{})
	e.has("the one that is back", e.ann, ItemAlbum, from, Annotation{Rating: 3})
}

func TestAnAlbumGoneLongAgoIsANewOne(t *testing.T) {
	e := newRegroupEnv(t)
	joins, stays := e.add(e.lib, 1, track("Joins", "Ada")), e.add(e.lib, 2, track("Stays", "Ada"))
	e.regroup(e.lib)
	from := e.albumOf(joins...)
	e.retag(track("Stays", "Ada"), joins...)
	e.regroup(e.lib)
	e.albumOf(append(joins, stays...)...)
	e.exec(`UPDATE mark_gone SET gone_at = gone_at - 31 * 86400`)
	e.retag(track("Joins", "Ada"), joins...)
	e.regroup(e.lib)
	if e.albumOf(joins...) == from {
		t.Error("remembered for good")
	}
	if n := e.one(`SELECT count(*) FROM mark_gone`); n != "0" {
		t.Errorf("%s kept", n)
	}
}

func TestAStraySongBringsNoMarks(t *testing.T) {
	e := newRegroupEnv(t)
	a, b := e.add(e.lib, 3, track("A", "Ada")), e.add(e.lib, 2, track("B", "Ada"))
	e.regroup(e.lib)
	aID := e.albumOf(a...)
	e.mark(e.ann, ItemAlbum, aID, Annotation{StarredAt: 5, Rating: 3})
	e.retag(track("B", "Ada"), a[0])
	e.retag(track("New", "Ada"), a[1])
	e.regroup(e.lib)
	e.has("left", e.ann, ItemAlbum, aID, Annotation{StarredAt: 5, Rating: 3})
	e.has("joined", e.ann, ItemAlbum, e.albumOf(append(b, a[0])...), Annotation{})
	e.has("new", e.ann, ItemAlbum, e.albumOf(a[1]), Annotation{})
	if e.albumOf(a[2]) != aID {
		t.Error("the album still there lost its id")
	}
	e.settled(e.lib)
}

func TestASplitAlbumLivesOnInItsLargestPart(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 5, track("All", "Ada"))
	e.regroup(e.lib)
	id := e.albumOf(songs...)
	e.mark(e.ann, ItemAlbum, id, Annotation{StarredAt: 5, Rating: 3})
	e.retag(track("One", "Ada"), songs[:2]...)
	e.retag(track("Two", "Ada"), songs[2:]...)
	e.regroup(e.lib)
	if got := e.albumOf(songs[2:]...); got != id {
		t.Errorf("the larger part is %s, want %s", got, id)
	}
	e.has("larger", e.ann, ItemAlbum, id, Annotation{StarredAt: 5, Rating: 3})
	e.has("smaller", e.ann, ItemAlbum, e.albumOf(songs[:2]...), Annotation{})
	e.settled(e.lib)
	// Put together again it is the same album.
	e.retag(track("All", "Ada"), songs...)
	e.regroup(e.lib)
	if got := e.albumOf(songs...); got != id {
		t.Errorf("together again %s, want %s", got, id)
	}
	e.has("together again", e.ann, ItemAlbum, id, Annotation{StarredAt: 5, Rating: 3})
}

func TestAnAlbumScatteredOverOthersHandsNothingOver(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 5, track("Mixed bag", "Ada"))
	var others []string
	for i := range 3 {
		others = append(others, e.add(e.lib, 3, track(fmt.Sprint("Album ", i), "Ada"))...)
	}
	// Strays of an album that stays outnumber it in a new one.
	strays := e.add(e.lib, 9, track("Big", "Ada"))
	e.regroup(e.lib)
	id := e.albumOf(songs...)
	e.mark(e.ann, ItemAlbum, id, Annotation{StarredAt: 5})
	for i := range 3 {
		e.retag(track(fmt.Sprint("Album ", i), "Ada"), songs[i])
	}
	e.retag(track("New", "Ada"), append(slices.Clone(strays[:6]), songs[3:]...)...)
	e.regroup(e.lib)
	for _, s := range append(others, strays...) {
		e.has("scattered over", e.ann, ItemAlbum, e.albumOf(s), Annotation{})
	}
}

func TestAMinorityIsNoRename(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 5, track("Old", "Ada"))
	there := e.add(e.lib, 1, track("There", "Bea"))
	e.regroup(e.lib)
	e.mark(e.ann, ItemAlbum, e.albumOf(songs...), Annotation{StarredAt: 5})
	e.mark(e.ann, ItemArtist, e.artistOf(songs[0]), Annotation{StarredAt: 5})
	// The largest part, two of five, goes to an album and an artist there.
	e.retag(track("There", "Bea"), songs[:2]...)
	for i, id := range songs[2:] {
		e.retag(track(fmt.Sprint("Single ", i), fmt.Sprint("Artist ", i)), id)
	}
	e.regroup(e.lib)
	e.has("album", e.ann, ItemAlbum, e.albumOf(there...), Annotation{})
	e.has("artist", e.ann, ItemArtist, e.artistOf(there[0]), Annotation{})
}

func TestAnEvenSplitIsDecidedAlike(t *testing.T) {
	for range 12 { // map order would show
		e := newRegroupEnv(t)
		songs := e.add(e.lib, 2, track("All", "Ada"))
		e.regroup(e.lib)
		id := e.albumOf(songs...)
		e.retag(track("One", "Ada"), songs[1])
		e.retag(track("Two", "Ada"), songs[0])
		e.regroup(e.lib)
		if got := e.albumOf(songs[1]); got != id {
			t.Fatalf("the first by name is %s, want %s", got, id)
		}
	}
}

func TestAnAlbumOnAMissingDriveKeepsItsMarks(t *testing.T) {
	for _, to := range []string{"New", "There"} {
		e := newRegroupEnv(t)
		songs := e.add(e.lib, 4, track("Away", "Ada"))
		e.add(e.lib, 1, track("There", "Ada"))
		e.regroup(e.lib)
		id := e.albumOf(songs...)
		e.mark(e.ann, ItemAlbum, id, Annotation{StarredAt: 5, Rating: 3})
		e.lose(songs[1:]...)
		e.retag(track(to, "Ada"), songs[0])
		e.regroup(e.lib)
		e.has("away", e.ann, ItemAlbum, id, Annotation{StarredAt: 5, Rating: 3})
		e.has("the song that moved", e.ann, ItemAlbum, e.albumOf(songs[0]), Annotation{})
		e.settled(e.lib)
		e.retag(track("Away", "Ada"), songs[1:]...)
		e.regroup(e.lib)
		if got := e.albumOf(songs[1:]...); got != id {
			t.Errorf("%s: back as %s, want %s", to, got, id)
		}
	}
}

func TestAFewMissingSongsDoNotHoldAnAlbumBack(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 4, track("Old", "Ada"))
	there := e.add(e.lib, 1, track("There", "Ada"))
	e.regroup(e.lib)
	id := e.albumOf(songs...)
	e.mark(e.ann, ItemAlbum, id, Annotation{StarredAt: 5, Rating: 3, PlayCount: 9, PlayedAt: 1})
	e.lose(songs[3])
	e.retag(track("Renamed", "Ada"), songs[:3]...)
	e.regroup(e.lib)
	if got := e.albumOf(songs[:3]...); got != id {
		t.Fatalf("renamed: %s, want %s", got, id)
	}
	// Joining another album, it is still held by the missing song: that
	// keeps everything, the other gets the favourite and the rating.
	e.retag(track("There", "Ada"), songs[:3]...)
	e.regroup(e.lib)
	e.has("joined", e.ann, ItemAlbum, e.albumOf(append(there, songs[:3]...)...), Annotation{StarredAt: 5, Rating: 3})
	e.has("held", e.ann, ItemAlbum, id, Annotation{StarredAt: 5, Rating: 3, PlayCount: 9, PlayedAt: 1})
	e.settled(e.lib)
}

func TestAnArtistsMarksFollowWhileAnotherLibraryHasTheBareName(t *testing.T) {
	e := newRegroupEnv(t)
	two := e.library("two")
	here, there := e.add(e.lib, 1, track("A", "Ada")), e.add(two, 3, track("B", "Ada"))
	e.regroup(e.lib)
	e.regroup(two)
	bare := e.artistOf(here[0])
	if e.artistOf(there[0]) != bare {
		t.Fatal("one name, two artists")
	}
	e.mark(e.ann, ItemArtist, bare, Annotation{StarredAt: 5, Rating: 3, PlayCount: 10, PlayedAt: 1})
	e.mark(e.bob, ItemArtist, bare, Annotation{Rating: 2})
	cy, err := e.st.CreateUser(e.ctx, "cy", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	e.mark(cy.ID, ItemArtist, bare, Annotation{PlayCount: 1, PlayedAt: 1})

	e.retag(track("A", "Ada|m1"), here...)
	e.regroup(e.lib)
	known := e.artistOf(here[0])
	if known == bare {
		t.Fatal("the id went although the other library needs it")
	}
	e.has("ann", e.ann, ItemArtist, known, Annotation{StarredAt: 5, Rating: 3})
	e.has("bob", e.bob, ItemArtist, known, Annotation{Rating: 2})
	e.has("the bare name", e.ann, ItemArtist, bare, Annotation{StarredAt: 5, Rating: 3, PlayCount: 10, PlayedAt: 1})
	e.settled(e.lib, two)

	if n := e.one(`SELECT count(*) FROM annotation WHERE item_id = ?`, known); n != "2" {
		t.Errorf("%s rows, want none for marks that are empty", n)
	}

	// A favourite taken back stays so.
	if err := e.st.Star(e.ctx, e.ann, ItemArtist, []string{known}, false); err != nil {
		t.Fatal(err)
	}
	e.regroup(e.lib)
	e.has("taken back", e.ann, ItemArtist, known, Annotation{Rating: 3})

	// The other library follows: one artist, every play counted once.
	e.exec(`UPDATE annotation SET play_count = 2, played_at = 4 WHERE user_id = ? AND item_id = ?`, e.ann, known)
	e.retag(track("B", "Ada|m1"), there...)
	e.regroup(two)
	if got := e.artistOf(there[0]); got != known {
		t.Fatalf("two artists of one MusicBrainz id: %s, %s", got, known)
	}
	e.has("one artist", e.ann, ItemArtist, known, Annotation{StarredAt: 5, Rating: 3, PlayCount: 12, PlayedAt: 4})
	e.has("none left", e.ann, ItemArtist, bare, Annotation{})
	e.settled(e.lib, two)
}

func TestTakingAMusicBrainzIDBackBringsTheMarksBack(t *testing.T) {
	e := newRegroupEnv(t)
	two := e.library("two")
	here := e.add(e.lib, 1, track("A", "Ada"))
	e.add(two, 1, track("B", "Ada"))
	e.regroup(e.lib)
	e.regroup(two)
	bare := e.artistOf(here[0])
	e.mark(e.ann, ItemArtist, bare, Annotation{StarredAt: 5, PlayCount: 10, PlayedAt: 1})
	e.retag(track("A", "Ada|m1"), here...)
	e.regroup(e.lib)
	e.mark(e.bob, ItemArtist, e.artistOf(here[0]), Annotation{Rating: 4, PlayCount: 1, PlayedAt: 1})
	e.retag(track("A", "Ada"), here...)
	e.regroup(e.lib)
	if got := e.artistOf(here[0]); got != bare {
		t.Fatalf("back as %s, want %s", got, bare)
	}
	e.has("ann", e.ann, ItemArtist, bare, Annotation{StarredAt: 5, PlayCount: 10, PlayedAt: 1})
	e.has("bob", e.bob, ItemArtist, bare, Annotation{Rating: 4, PlayCount: 1, PlayedAt: 1})
}

func TestAMissingSongDoesNotKeepAnArtistsMarks(t *testing.T) {
	for _, now := range []string{"Ada|m1", "Adah"} {
		e := newRegroupEnv(t)
		songs := e.add(e.lib, 3, track("A", "Ada"))
		e.regroup(e.lib)
		old := e.artistOf(songs[0])
		e.mark(e.ann, ItemArtist, old, Annotation{StarredAt: 5})
		e.lose(songs[2])
		e.retag(track("A", now), songs[:2]...)
		e.regroup(e.lib)
		if e.artistOf(songs[0]) == old {
			t.Errorf("%s: the missing song's artist was renamed with the others", now)
		}
		e.has(now, e.ann, ItemArtist, e.artistOf(songs[0]), Annotation{StarredAt: 5})
		e.has("the missing song's", e.ann, ItemArtist, old, Annotation{StarredAt: 5})
		e.settled(e.lib)
	}
}

func TestAnArtistRenamedOnSomeSongsStays(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 3, track("A", "Ada"))
	e.regroup(e.lib)
	id := e.artistOf(songs[0])
	e.mark(e.ann, ItemArtist, id, Annotation{StarredAt: 5})
	e.retag(track("A", "Bea"), songs[:2]...)
	e.regroup(e.lib)
	if e.artistOf(songs[2]) != id {
		t.Error("the artist still there lost its id")
	}
	e.has("still there", e.ann, ItemArtist, id, Annotation{StarredAt: 5})
	e.has("the other", e.ann, ItemArtist, e.artistOf(songs[0]), Annotation{})
}

func TestAnArtistRenamedHereIsNotThatNameElsewhere(t *testing.T) {
	e := newRegroupEnv(t)
	two := e.library("two")
	here := e.add(e.lib, 1, track("A", "Ada"))
	e.add(two, 3, track("B", "Ada"))
	e.regroup(e.lib)
	e.regroup(two)
	e.mark(e.ann, ItemArtist, e.artistOf(here[0]), Annotation{StarredAt: 5})
	e.retag(track("A", "Someone else"), here...)
	e.regroup(e.lib)
	e.has("another artist", e.ann, ItemArtist, e.artistOf(here[0]), Annotation{})
}

func TestTwoSpellingsBecomeOneArtist(t *testing.T) {
	e := newRegroupEnv(t)
	few, many := e.add(e.lib, 1, track("A", "Ada")), e.add(e.lib, 2, track("B", "The Ada"))
	e.regroup(e.lib)
	fewID, manyID := e.artistOf(few[0]), e.artistOf(many[0])
	e.mark(e.ann, ItemArtist, fewID, Annotation{StarredAt: 5})
	e.mark(e.ann, ItemArtist, manyID, Annotation{Rating: 2})
	e.retag(track("A", "Ada Band|m1"), few...)
	e.retag(track("B", "Ada Band|m1"), many...)
	e.regroup(e.lib)
	if got := e.artistOf(few[0]); got != manyID || e.artistOf(many[0]) != manyID {
		t.Errorf("one artist as %s, want %s", got, manyID)
	}
	e.has("one artist", e.ann, ItemArtist, manyID, Annotation{StarredAt: 5, Rating: 2})
	e.settled(e.lib)
}

func TestEachArtistOfASongKeepsItsOwnMarks(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 2, track("A", "Ada", "Bea", "Cy"))
	e.regroup(e.lib)
	ids := func() []string {
		out, err := stringColumnDB(e.st, `SELECT artist_id FROM song_artist WHERE song_id = ? ORDER BY position`, songs[0])
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := ids()
	// Another order, an id for one, another spelling for another.
	e.retag(track("A", "Cy", "Bea|m1", "Adah"), songs...)
	e.regroup(e.lib)
	if got, want := ids(), []string{before[2], before[1], before[0]}; !slices.Equal(got, want) {
		t.Errorf("artists %v, want %v", got, want)
	}
}

func TestADuoIsNeitherOfItsTwo(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 2, track("A", "Ada & Bea"))
	e.regroup(e.lib)
	e.mark(e.ann, ItemArtist, e.artistOf(songs[0]), Annotation{StarredAt: 5})
	e.retag(track("A", "Ada", "Bea"), songs...)
	e.regroup(e.lib)
	e.has("Ada", e.ann, ItemArtist, e.artistOf(songs[0]), Annotation{})
}

func TestAnArtistFoundOnlyOnAlbumsKeepsItsID(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 2, by(track("A", "Ada"), "The Producers"))
	e.regroup(e.lib)
	id := e.albumArtistOf(songs[0])
	e.mark(e.ann, ItemArtist, id, Annotation{StarredAt: 5})
	e.retag(by(track("A", "Ada"), "The Producers|m1"), songs...)
	e.regroup(e.lib)
	if got := e.albumArtistOf(songs[0]); got != id {
		t.Errorf("album artist %s, want %s", got, id)
	}
	// "Various Artists" is nobody's new name.
	e.retag(by(track("A", "Ada"), tags.VariousArtists), songs...)
	e.regroup(e.lib)
	e.has("various artists", e.ann, ItemArtist, e.albumArtistOf(songs[0]), Annotation{})
}

func TestThePreviewNamesAlbumsThatFallApartOrMeet(t *testing.T) {
	e := newRegroupEnv(t)
	a := e.add(e.lib, 2, track("A", "Ada"))
	b := e.add(e.lib, 2, track("B", "Ada"))
	c := e.add(e.lib, 3, track("C", "Ada"))
	// Fallen apart already, and nobody touches it.
	e.add(e.lib, 1, release(track("D", "Ada"), "r1"))
	e.add(e.lib, 1, track("D", "Ada"))
	e.lose(e.add(e.lib, 1, track("Away", "Ada"))...)
	nobody := e.add(e.lib, 2, tags.Track{Album: "F"})
	e.regroup(e.lib)
	other := e.add(e.library("two"), 1, track("E", "Ada"))

	type change struct {
		songs []string
		tags  tags.Track
	}
	both := append(slices.Clone(a), b...)
	for _, x := range []struct {
		name         string
		changes      []change
		split, merge []string
		together     []string
	}{
		{"nothing", nil, nil, nil, nil},
		{"the same tags", []change{{a, track("A", "Ada")}}, nil, nil, nil},
		{"tags the grouping does not read", []change{{a[:1], track("A", "Ada", "Bea")}}, nil, nil, nil},
		{"renamed as a whole", []change{{a, track("New", "Ada")}}, nil, nil, nil},
		{"tagged as a whole", []change{{a, release(track("A", "Ada"), "R9")}}, nil, nil, nil},
		{"tagged in part", []change{{a[:1], release(track("A", "Ada"), "r9")}}, []string{"A"}, nil, nil},
		{"into another", []change{{a, track("B", "Ada")}}, nil, []string{"B"}, nil},
		{"one song into another", []change{{c[:1], track("B", "Ada")}}, []string{"C"}, []string{"B"}, nil},
		{"two into a new one", []change{{a, track("New", "Ada")}, {b, track("New", "Ada")}}, nil, []string{"New"}, nil},
		{"another artist's album of that name", []change{{a, track("B", "Bea")}}, nil, nil, nil},
		{"a name only missing songs have", []change{{a, track("Away", "Ada")}}, nil, nil, nil},
		{"still without an artist", []change{{nobody[:1], tags.Track{Album: "F"}}}, nil, nil, nil},
		{"without a name", []change{{a[:1], track("", "Ada")}, {b[:1], track("", "Ada")}},
			[]string{"A", "B"}, []string{"[Unknown Album]"}, nil},
		{"songs of another library", []change{{other, track("B", "Ada")}}, nil, nil, nil},
		{"meant to be one", []change{{a, track("New", "Ada")}, {b, track("New", "Ada")}}, nil, nil, both},
		{"meant to be one of those there", []change{{a, track("B", "Ada")}}, nil, nil, both},
		{"one, and a song of a third", []change{{a, track("New", "Ada")}, {b, track("New", "Ada")}, {c[:1], track("New", "Ada")}},
			[]string{"C"}, []string{"New"}, both},
		{"one, and in a third", []change{{a, track("C", "Ada")}, {b, track("C", "Ada")}}, nil, []string{"C"}, both},
		{"meant to be one, less a song", []change{{a, track("New", "Ada")}, {b[:1], track("New", "Ada")}},
			[]string{"B"}, []string{"New"}, both},
		{"meant to be one, and not", []change{{a, track("New", "Ada")}, {b, track("Newer", "Ada")}}, []string{"New"}, nil, both},
		{"one of them gone", []change{{a, track("B", "Ada")}}, nil, []string{"B"}, append([]string{"gone"}, both...)},
	} {
		changed := map[string]tags.Track{}
		for _, ch := range x.changes {
			for _, id := range ch.songs {
				changed[id] = ch.tags
			}
		}
		got, err := e.st.GroupingAfter(e.ctx, e.lib, changed, x.together, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Split, x.split) || !slices.Equal(got.Merge, x.merge) {
			t.Errorf("%s: %+v, want split %q, merge %q", x.name, got, x.split, x.merge)
		}
	}
	e.settled(e.lib)
}

func TestAScatteredAlbumPutBackHasItsMarks(t *testing.T) {
	// Onto albums that are there, and onto one of its own as well, whose
	// songs must not bring back that one's id instead.
	for _, last := range []string{"Album 2", "New"} {
		e := newRegroupEnv(t)
		songs := e.add(e.lib, 6, track("Mixed bag", "Ada"))
		for i := range 3 {
			e.add(e.lib, 5, track(fmt.Sprint("Album ", i), "Ada"))
		}
		e.regroup(e.lib)
		id := e.albumOf(songs...)
		marks := Annotation{StarredAt: 5, Rating: 4, PlayCount: 2, PlayedAt: 9}
		e.mark(e.ann, ItemAlbum, id, marks)
		for i, to := range []string{"Album 0", "Album 0", "Album 1", "Album 1", last, last} {
			e.retag(track(to, "Ada"), songs[i])
		}
		e.regroup(e.lib)
		for _, s := range songs {
			e.has(last+": scattered", e.ann, ItemAlbum, e.albumOf(s), Annotation{})
		}
		e.settled(e.lib)
		// One by one, as a run is undone.
		for i := len(songs) - 1; i >= 0; i-- {
			e.retag(track("Mixed bag", "Ada"), songs[i])
			e.regroup(e.lib)
			if got := e.albumOf(songs[i]); got != id {
				t.Fatalf("%s: song %d is back on %s, want %s", last, i, got, id)
			}
		}
		e.has(last+": put back", e.ann, ItemAlbum, id, marks)
		e.settled(e.lib)
	}
}

func TestTheLastSongsDoNotDecideForAnAlbum(t *testing.T) {
	for _, between := range []bool{false, true} {
		e := newRegroupEnv(t)
		songs := e.add(e.lib, 10, track("Mixed bag", "Ada"))
		for _, to := range []string{"X", "Y", "Z"} {
			e.add(e.lib, 5, track(to, "Ada"))
		}
		e.regroup(e.lib)
		e.mark(e.ann, ItemAlbum, e.albumOf(songs...), Annotation{Rating: 1})
		e.retag(track("Y", "Ada"), songs[:4]...)
		e.retag(track("Z", "Ada"), songs[4:8]...)
		if between {
			e.regroup(e.lib)
		}
		e.retag(track("X", "Ada"), songs[8:]...)
		e.regroup(e.lib)
		for _, s := range songs {
			e.has(fmt.Sprint("regrouped between: ", between), e.ann, ItemAlbum, e.albumOf(s), Annotation{})
		}
	}
}

func TestMostOfAnAlbumDecidesAlsoWhenItLeftFirst(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 5, track("Old", "Ada"))
	most, few := e.add(e.lib, 1, track("Most", "Ada")), e.add(e.lib, 1, track("Few", "Ada"))
	e.regroup(e.lib)
	e.mark(e.ann, ItemAlbum, e.albumOf(songs...), Annotation{Rating: 4})
	e.retag(track("Most", "Ada"), songs[:4]...)
	e.regroup(e.lib)
	e.retag(track("Few", "Ada"), songs[4])
	e.regroup(e.lib)
	e.has("most", e.ann, ItemAlbum, e.albumOf(most...), Annotation{Rating: 4})
	e.has("few", e.ann, ItemAlbum, e.albumOf(few...), Annotation{})
}

func TestTheLastSongsDoNotDecideForAnArtist(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 10, track("A", "Ada"))
	bea := e.add(e.lib, 1, track("B", "Bea"))
	e.add(e.lib, 1, track("C", "Cy"))
	e.add(e.lib, 1, track("D", "Dee"))
	e.regroup(e.lib)
	e.mark(e.ann, ItemArtist, e.artistOf(songs[0]), Annotation{Rating: 1})
	e.retag(track("A", "Cy"), songs[:4]...)
	e.retag(track("A", "Dee"), songs[4:8]...)
	e.regroup(e.lib)
	e.retag(track("A", "Bea"), songs[8:]...)
	e.regroup(e.lib)
	e.has("Bea", e.ann, ItemArtist, e.artistOf(bea[0]), Annotation{})
}

func TestAnArtistPutBackHasItsMarks(t *testing.T) {
	e := newRegroupEnv(t)
	ada, bea := e.add(e.lib, 3, track("A", "Ada")), e.add(e.lib, 1, track("B", "Bea"))
	e.regroup(e.lib)
	id, beaID := e.artistOf(ada[0]), e.artistOf(bea[0])
	e.mark(e.ann, ItemArtist, id, Annotation{StarredAt: 5, Rating: 4, PlayCount: 3, PlayedAt: 9})
	e.mark(e.ann, ItemArtist, beaID, Annotation{PlayCount: 1, PlayedAt: 2})
	e.mark(e.bob, ItemArtist, id, Annotation{Rating: 2})
	e.retag(track("A", "Bea"), ada...)
	e.regroup(e.lib)
	e.has("as Bea", e.ann, ItemArtist, beaID, Annotation{StarredAt: 5, Rating: 4, PlayCount: 4, PlayedAt: 9})
	e.settled(e.lib)

	e.retag(track("A", "Ada"), ada...)
	e.regroup(e.lib)
	if got := e.artistOf(ada[0]); got != id {
		t.Errorf("back as %s, want %s", got, id)
	}
	e.has("Ada", e.ann, ItemArtist, id, Annotation{StarredAt: 5, Rating: 4, PlayCount: 3, PlayedAt: 9})
	e.has("Bea", e.ann, ItemArtist, beaID, Annotation{PlayCount: 1, PlayedAt: 2})
	e.has("Ada, bob", e.bob, ItemArtist, id, Annotation{Rating: 2})
	e.has("Bea, bob", e.bob, ItemArtist, beaID, Annotation{})
	e.settled(e.lib)
}

func TestADuoPutBackHasItsMarks(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 2, track("A", "Ada & Bea"))
	e.regroup(e.lib)
	id := e.artistOf(songs[0])
	e.mark(e.ann, ItemArtist, id, Annotation{StarredAt: 5})
	e.retag(track("A", "Ada", "Bea"), songs...)
	e.regroup(e.lib)
	e.retag(track("A", "Ada & Bea"), songs...)
	e.regroup(e.lib)
	if got := e.artistOf(songs[0]); got != id {
		t.Errorf("back as %s, want %s", got, id)
	}
	e.has("the duo", e.ann, ItemArtist, id, Annotation{StarredAt: 5})
}

func TestSongsThatLeftAreForgottenInTime(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 3, track("A", "Ada"))
	e.regroup(e.lib)
	e.retag(track("B", "Bea"), songs[0])
	e.regroup(e.lib)
	if n := e.one(`SELECT count(*) FROM mark_left`); n != "2" {
		t.Fatalf("%s noted, want the album and the artist it left", n)
	}
	e.exec(`UPDATE mark_left SET left_at = left_at - 31 * 86400`)
	e.regroup(e.lib)
	if n := e.one(`SELECT count(*) FROM mark_left`); n != "0" {
		t.Errorf("%s kept", n)
	}
}

func TestANewSongByTheOldNameTakesNoMarksBack(t *testing.T) {
	e := newRegroupEnv(t)
	wrong, right := e.add(e.lib, 2, track("A", "Adah")), e.add(e.lib, 1, track("B", "Ada"))
	e.regroup(e.lib)
	e.mark(e.ann, ItemArtist, e.artistOf(wrong[0]), Annotation{StarredAt: 5})
	e.retag(track("A", "Ada"), wrong...)
	e.regroup(e.lib)
	other := e.add(e.lib, 1, track("C", "Adah"))
	e.regroup(e.lib)
	e.has("the corrected one", e.ann, ItemArtist, e.artistOf(right[0]), Annotation{StarredAt: 5})
	e.has("the new one", e.ann, ItemArtist, e.artistOf(other[0]), Annotation{})
}

func TestAnAlbumPutBackAtOnceIsNotTheOneItsSongsWereOn(t *testing.T) {
	e := newRegroupEnv(t)
	songs := e.add(e.lib, 5, track("Old", "Ada"))
	e.add(e.lib, 1, track("There", "Ada"))
	e.regroup(e.lib)
	id := e.albumOf(songs...)
	e.mark(e.ann, ItemAlbum, id, Annotation{StarredAt: 5, Rating: 4})
	e.retag(track("There", "Ada"), songs[:3]...)
	e.retag(track("New", "Ada"), songs[3:]...)
	e.regroup(e.lib)
	e.retag(track("Old", "Ada"), songs...)
	e.regroup(e.lib)
	if got := e.albumOf(songs...); got != id {
		t.Errorf("back as %s, want %s", got, id)
	}
	e.has("put back", e.ann, ItemAlbum, id, Annotation{StarredAt: 5, Rating: 4})
	e.settled(e.lib)
}
