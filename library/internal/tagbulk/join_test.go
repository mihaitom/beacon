package tagbulk

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/testmusic"
	"go.senan.xyz/taglib"
)

type (
	fields = map[string][]string
	answer = func(importing.MatchRequest) (*importing.Match, error)
)

// holds answers with a release that has songs by title, each a track in
// this order. Asked about parts, it holds them if it has every one.
func holds(release, group string, more fields, titles ...string) answer {
	return func(r importing.MatchRequest) (*importing.Match, error) {
		m := &importing.Match{Release: json.RawMessage(`{"id": "` + release + `", "title": "T", "artist": "X", "releaseGroup": "` + group + `"}`),
			Clear: true, Fields: map[string]fields{}}
		for _, f := range r.Files {
			at := slices.Index(titles, f.Title)
			if at < 0 && r.Together {
				return nil, nil
			}
			m.Fields[f.ID] = fields{"album": {"Low Tide"}, "albumartist": {"X"}, "mb_release": {release}, "mb_releasegroup": {group},
				"mb_releasetrack": {release + "-" + f.Title}, "track": {strconv.Itoa(at + 1)}, "tracktotal": {strconv.Itoa(len(titles))}}
			maps.Copy(m.Fields[f.ID], more)
		}
		m.Joins = r.Together
		return m, nil
	}
}

// either answers about parts and about single albums each in a way.
func either(together, alone answer) answer {
	return func(r importing.MatchRequest) (*importing.Match, error) {
		if r.Together {
			return together(r)
		}
		return alone(r)
	}
}

func never(importing.MatchRequest) (*importing.Match, error) { return nil, nil }

func (e *env) titled(folder string, track int, title string, more fields) {
	e.t.Helper()
	all := testmusic.Song(title, "X", "Low Tide", track)
	maps.Copy(all, more)
	testmusic.Write(e.t, e.root, folder+"/"+title+".flac", all)
}

func of(release string, more fields) fields {
	out := fields{"MUSICBRAINZ_ALBUMID": {release}, "MUSICBRAINZ_RELEASEGROUPID": {"g"}}
	maps.Copy(out, more)
	return out
}

// tide are two albums of the library that are one: three songs of an
// edition, and one of another.
func (e *env) tide() {
	e.t.Helper()
	one := of("r1", fields{"BARCODE": {"111"}, "COMPILATION": {"1"}, "ALBUMARTIST": {"X"}, "DATE": {"1990"}})
	e.titled("A", 1, "a", one)
	e.titled("A", 2, "b", one)
	e.titled("A", 3, "c", one)
	e.titled("B", 9, "d", of("r2", fields{"ALBUM": {"Low Tide (Deluxe)"}, "GENRE": {"Mine"}, "DATE": {"2001"}}))
	e.scan()
}

// folders are the albums of the library, each by the folders of its songs.
func (e *env) folders() []string {
	e.t.Helper()
	all, err := e.store.AlbumParts(e.ctx, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for id := range all {
		songs, err := e.store.TagSongs(e.ctx, nil, []string{id})
		if err != nil {
			e.t.Fatal(err)
		}
		in := map[string]bool{}
		for _, s := range songs {
			in[filepath.Dir(s.Path)] = true
		}
		out = append(out, strings.Join(slices.Sorted(maps.Keys(in)), "+"))
	}
	slices.Sort(out)
	return out
}

func (e *env) grouped(want ...string) {
	e.t.Helper()
	if got := e.folders(); !slices.Equal(got, want) {
		e.t.Errorf("albums %q, want %q", got, want)
	}
}

func (e *env) idOf(folder string) string {
	e.t.Helper()
	songs := e.songsIn(folder)
	return songs[0].AlbumID
}

func (e *env) songsIn(folder string) []store.TagSong {
	e.t.Helper()
	all, err := e.store.AlbumParts(e.ctx, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	songs, err := e.store.TagSongs(e.ctx, nil, slices.Collect(maps.Keys(all)))
	if err != nil {
		e.t.Fatal(err)
	}
	songs = slices.DeleteFunc(songs, func(s store.TagSong) bool { return filepath.Dir(s.Path) != folder })
	if len(songs) == 0 {
		e.t.Fatalf("nothing in %s", folder)
	}
	return songs
}

func (e *env) only() Album {
	e.t.Helper()
	r := e.run()
	if len(r.Albums) != 1 || r.Total != 1 {
		e.t.Fatalf("%d albums: %+v", len(r.Albums), r.Albums)
	}
	return r.Albums[0]
}

func (e *env) writeAll(mode string) {
	e.t.Helper()
	var ids []string
	for _, a := range e.run().Albums {
		ids = append(ids, a.ID)
	}
	if err := e.job.Write(e.ctx, ids, mode); err != nil {
		e.t.Fatal(err)
	}
}

func names(refs []Ref) []string {
	out := []string{}
	for _, r := range refs {
		out = append(out, r.ID)
	}
	slices.Sort(out)
	return out
}

func (e *env) together() int {
	n := 0
	for _, r := range e.mb.asked {
		if r.Together {
			n++
		}
	}
	return n
}

// ── written as one ──────────────────────────────────────────────────────────

func TestTwoEditionsBecomeOneAlbumAndTwoAgain(t *testing.T) {
	// Whichever of the two editions it is, or a third.
	for _, release := range []string{"r1", "r2", "r3"} {
		t.Run(release, func(t *testing.T) {
			e := newEnv(t)
			e.tide()
			answers := holds(release, "g", fields{"genre": {"Rock"}, "date": {"2020"}}, "d", "a", "b", "c")
			e.mb.match["Low Tide"], e.mb.match["Low Tide (Deluxe)"] = answers, answers
			user, err := e.store.CreateUser(e.ctx, "ada", "pw", true)
			if err != nil {
				t.Fatal(err)
			}
			a, b := e.songsIn("A"), e.songsIn("B")
			playlist, err := e.store.CreatePlaylist(e.ctx, user.ID, "Mix", []string{b[0].ID, a[2].ID})
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(
				e.store.Star(e.ctx, user.ID, store.ItemSong, []string{a[0].ID, b[0].ID}, true),
				e.store.SetRating(e.ctx, user.ID, store.ItemSong, a[1].ID, 4),
				e.store.Star(e.ctx, user.ID, store.ItemAlbum, []string{e.idOf("A")}, true),
				e.store.SetRating(e.ctx, user.ID, store.ItemAlbum, e.idOf("B"), 5)); err != nil {
				t.Fatal(err)
			}
			kept := func(when string) {
				t.Helper()
				marks, err := e.store.Annotations(e.ctx, user.ID, store.ItemSong, []string{a[0].ID, a[1].ID, b[0].ID})
				if err != nil {
					t.Fatal(err)
				}
				if marks[a[0].ID].StarredAt == 0 || marks[b[0].ID].StarredAt == 0 || marks[a[1].ID].Rating != 4 {
					t.Errorf("%s: marks of the songs %+v", when, marks)
				}
				_, songs, err := e.store.Playlist(e.ctx, playlist, user.ID, store.Libraries{1})
				if err != nil || len(songs) != 2 || songs[0].ID != b[0].ID || songs[1].ID != a[2].ID {
					t.Errorf("%s: playlist %+v %v", when, songs, err)
				}
				// The albums' go where the album went.
				of, err := e.store.Annotations(e.ctx, user.ID, store.ItemAlbum, []string{e.idOf("A"), e.idOf("B")})
				starred, rated := false, false
				for _, m := range of {
					starred, rated = starred || m.StarredAt != 0, rated || m.Rating == 5
				}
				if err != nil || !starred || !rated {
					t.Errorf("%s: marks of the albums %+v %v", when, of, err)
				}
			}

			partA, partB := e.idOf("A"), e.idOf("B")
			e.search()
			found := e.only()
			if found.State != Found || !found.Joins || !found.Clear || found.Songs != 4 || len(found.Parts) != 2 || found.ID != found.Parts[0].ID ||
				found.ID != e.idOf("A") || found.Name != "Low Tide" || found.Parts[1].Songs != 1 || found.Missing.Regroups || found.All.Regroups {
				t.Fatalf("%+v", found)
			}
			if len(e.mb.asked) != 1 || len(e.mb.asked[0].Files) != 4 || !e.mb.asked[0].Together {
				t.Errorf("asked %+v", e.mb.asked)
			}
			e.writeAll(Missing)
			e.work()
			written := e.only()
			if written.State != Written || written.Error != "" {
				t.Fatalf("%+v", written)
			}
			e.grouped("A+B")
			if written.ID != e.idOf("A") {
				t.Error("the page is given an album that is gone")
			}
			if _, _, err := e.store.AlbumPicture(e.ctx, written.ID); err != nil {
				t.Error(err)
			}
			for i, rel := range []string{"B/d.flac", "A/a.flac", "A/b.flac", "A/c.flac"} {
				e.has(rel, "ALBUM", "Low Tide")
				e.has(rel, "MUSICBRAINZ_ALBUMID", release)
				e.has(rel, "TRACKNUMBER", strconv.Itoa(i+1))
				e.has(rel, "TRACKTOTAL", "4")
				e.has(rel, "DATE", "2020")
				e.has(rel, "ALBUMARTIST", "X")
				// Only some said so, and the release does not.
				e.has(rel, "COMPILATION")
			}
			// What does not make it one album is only filled in.
			e.has("B/d.flac", "GENRE", "Mine")
			e.has("A/a.flac", "GENRE", "Rock")
			if release == "r1" {
				e.has("A/a.flac", "BARCODE", "111")
			} else {
				e.has("A/a.flac", "BARCODE")
			}
			kept("written")
			changes, n, err := e.store.TagChanges(e.ctx, store.TagChangeFilter{Limit: 10})
			if err != nil || n != 1 || changes[0].Written != 4 {
				t.Errorf("%d changes %+v %v", n, changes, err)
			}
			if release, err := e.job.Release(e.ctx, written.ID); err != nil || string(release) == "null" {
				t.Errorf("%s %v", release, err)
			}

			e.undo()
			e.work()
			if a := e.only(); a.State != Undone || a.Error != "" {
				t.Fatalf("%+v", a)
			}
			e.grouped("A", "B")
			e.has("A/a.flac", "COMPILATION", "1")
			e.has("A/a.flac", "BARCODE", "111")
			e.has("A/a.flac", "TRACKNUMBER", "1")
			e.has("B/d.flac", "TRACKNUMBER", "9")
			e.has("B/d.flac", "ALBUM", "Low Tide (Deluxe)")
			kept("taken back")
			if e.idOf("A") != partA || e.idOf("B") != partB {
				t.Error("the parts are other albums than before")
			}
			marks, err := e.store.Annotations(e.ctx, user.ID, store.ItemAlbum, []string{partA, partB})
			if err != nil || marks[partA].StarredAt == 0 || marks[partA].Rating != 0 || marks[partB].StarredAt != 0 || marks[partB].Rating != 5 {
				t.Errorf("marks of the parts %+v %v", marks, err)
			}

			// Taken apart now, they are the albums there are.
			if err := e.job.Split(e.ctx, e.only().ID); err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, a := range e.run().Albums {
				got = append(got, a.ID)
			}
			want := []string{e.idOf("A"), e.idOf("B")}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%q, want %q", got, want)
			}
		})
	}
}

func TestAJoinedAlbumTakenBackInTheHistoryIsFollowed(t *testing.T) {
	e := newEnv(t)
	e.tide()
	e.mb.match["Low Tide"] = holds("r2", "g", nil, "d", "a", "b", "c")
	e.mb.match["Low Tide (Deluxe)"] = e.mb.match["Low Tide"]
	e.search()
	e.writeAll(All)
	e.work()
	undo := func(change string) string {
		t.Helper()
		over := make(chan struct{})
		id, err := e.tags.Undo(e.ctx, e.ctx, func(f func() error) error { defer close(over); return e.guard(f) }, change,
			[]string{tagging.WarnSplit, tagging.WarnMerge}, "", false)
		if err != nil {
			t.Fatal(err)
		}
		<-over
		return id
	}
	back := undo(e.only().ChangeID)
	if a := e.only(); a.State != Undone {
		t.Errorf("%+v", a)
	}
	e.grouped("A", "B")
	undo(back)
	if a := e.only(); a.State != Written {
		t.Errorf("%+v", a)
	}
	e.undo()
	e.work()
	if a := e.only(); a.State != Undone {
		t.Errorf("%+v", a)
	}
	e.grouped("A", "B")
}

func TestARestartKnowsWhatBecameOfAJoinedAlbum(t *testing.T) {
	e := newEnv(t)
	e.tide()
	e.mb.match["Low Tide"] = holds("r2", "g", nil, "d", "a", "b", "c")
	e.mb.match["Low Tide (Deluxe)"] = e.mb.match["Low Tide"]
	e.search()
	cut := func() {
		t.Helper()
		a, _, _ := e.job.next(e.ctx)
		started := *a
		started.State = Writing
		e.job.replace(e.ctx, a, &started, nil)
		e.job.do(e.ctx, &started)
		e.restart()
	}
	e.writeAll(Missing)
	e.restart() // before it began
	if a := e.only(); a.State != Queued {
		t.Fatalf("%+v", a)
	}
	cut()
	a := e.only()
	if a.State != Written || a.ID != e.idOf("A") || len(a.Parts) != 2 {
		t.Fatalf("%+v", a)
	}
	e.grouped("A+B")
	e.undo()
	cut()
	if a := e.only(); a.State != Undone {
		t.Fatalf("%+v", a)
	}
	e.grouped("A", "B")
	e.restart()
	if a := e.only(); a.State != Undone {
		t.Errorf("%+v", a)
	}
}

func TestAJoinedAlbumWrittenInPartIsTakenBackOrGoneOnWith(t *testing.T) {
	e := newEnv(t)
	e.tide()
	e.mb.match["Low Tide"] = holds("r2", "g", nil, "d", "a", "b", "c")
	e.mb.match["Low Tide (Deluxe)"] = e.mb.match["Low Tide"]
	e.search()
	// As if the last file could not be swapped.
	half := func() {
		t.Helper()
		e.writeAll(Missing)
		a, _, _ := e.job.next(e.ctx)
		started := *a
		started.State = Writing
		e.job.replace(e.ctx, a, &started, nil)
		f, err := e.job.found(e.ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		over := make(chan struct{})
		if _, err := e.tags.Save(e.ctx, e.ctx, func(f func() error) error { defer close(over); return e.guard(f) },
			tagging.Request{Changes: f.Missing[1:3], Confirm: []string{tagging.WarnMerge, tagging.WarnSplit}}); err != nil {
			t.Fatal(err)
		}
		<-over
		if _, err := e.store.DB().Exec(`UPDATE tag_change SET state = 'partial', error = 'denied' WHERE undone = 0 AND kind = 'save'`); err != nil {
			t.Fatal(err)
		}
		e.restart()
	}
	half()
	if a := e.only(); a.State != Failed || a.Retry != RetrySearch || a.ChangeID == "" {
		t.Fatalf("%+v", a)
	}
	if err := e.job.Split(e.ctx, e.only().ID); !errors.Is(err, ErrNothing) {
		t.Errorf("written, and taken apart: %v", err)
	}
	// Even if nobody can say any more that it is one, it can be undone.
	answers := e.mb.match["Low Tide"]
	e.mb.match["Low Tide"], e.mb.match["Low Tide (Deluxe)"] = never, never
	e.writeAll(Missing)
	e.work()
	if a := e.only(); a.State != None || len(a.Parts) != 2 || e.run().Undoable != 1 {
		t.Fatalf("%+v", a)
	}
	e.undo()
	e.work()
	if a := e.only(); a.State != Undone {
		t.Fatalf("%+v", a)
	}
	e.grouped("A", "B")

	e.mb.match["Low Tide"], e.mb.match["Low Tide (Deluxe)"] = answers, answers
	e.search()
	half()
	e.writeAll(Missing) // looks for it again
	e.work()
	if a := e.only(); a.State != Found || a.Missing.Regroups {
		t.Fatalf("%+v", a)
	}
	e.writeAll(Missing)
	e.work()
	if a := e.only(); a.State != Written {
		t.Fatalf("%+v", a)
	}
	e.grouped("A+B")
	e.undo()
	e.work()
	e.grouped("A", "B")
}

// A single album torn apart by a write that stopped halfway goes back too.
func TestAWriteThatToreAnAlbumApartIsTakenBack(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil, nil)
	e.scan()
	e.mb.match["One"] = says("r1", fields{"mb_release": {"r1"}})
	e.search()
	e.write(Missing, "One")
	a, _, _ := e.job.next(e.ctx)
	started := *a
	started.State = Writing
	e.job.replace(e.ctx, a, &started, nil)
	f, _ := e.job.found(e.ctx, a.ID)
	over := make(chan struct{})
	if _, err := e.tags.Save(e.ctx, e.ctx, func(f func() error) error { defer close(over); return e.guard(f) },
		tagging.Request{Changes: f.Missing[:1], Confirm: []string{tagging.WarnSplit}}); err != nil {
		t.Fatal(err)
	}
	<-over
	if _, err := e.store.DB().Exec(`UPDATE tag_change SET state = 'partial', error = 'denied'`); err != nil {
		t.Fatal(err)
	}
	e.restart()
	e.is("One", Failed, "denied")
	e.undo()
	e.work()
	e.is("One", Undone, "")
	e.has("One/1.flac", "MUSICBRAINZ_ALBUMID")
}

// ── what is not joined ──────────────────────────────────────────────────────

func TestWithoutAProofTheyStayTwoThatMayBelongTogether(t *testing.T) {
	e := newEnv(t)
	e.titled("A", 1, "a", nil)
	e.titled("A", 2, "b", nil)
	e.titled("B", 3, "c", fields{"ALBUMARTIST": {"X feat. Y"}, "ARTISTS": {"X", "Y"}})
	e.scan()
	e.mb.match["Low Tide"] = either(never, holds("r1", "", nil, "a", "b", "c"))
	all, _ := e.store.AlbumGaps(e.ctx)
	if err := e.job.Search(e.ctx, all, ""); err != nil {
		t.Fatal(err)
	}
	r := e.run()
	if len(r.Albums) != 1 || r.Albums[0].State != Waiting || r.Albums[0].Songs != 3 || r.Total != 1 {
		t.Fatalf("%+v", r)
	}
	e.step()
	// The page has to hear that there are two now, whatever it had.
	r, err := e.job.Status(e.ctx, r.Rev)
	if err != nil || !r.Full || r.Total != 2 || r.Searched != 0 || r.State != RunSearching {
		t.Fatalf("%+v %v", r, err)
	}
	a, b := e.idOf("A"), e.idOf("B")
	check := func(state string) {
		t.Helper()
		for _, x := range e.run().Albums {
			other := map[string]string{a: b, b: a}[x.ID]
			if x.State != state || len(x.Parts) != 0 || x.Joins || !slices.Equal(names(x.Akin), []string{other}) {
				t.Errorf("%+v", x)
			}
		}
	}
	check(Waiting)
	e.restart()
	check(Waiting)
	e.work()
	check(Found)
	if e.together() != 1 || len(e.mb.asked) != 3 {
		t.Errorf("asked %+v", e.mb.asked)
	}
	e.grouped("A", "B")
}

func TestCopiesAndSamplersAreNotAskedAboutTogether(t *testing.T) {
	e := newEnv(t)
	e.titled("A", 1, "a", of("r1", nil))
	e.titled("A", 2, "b", of("r1", nil))
	e.titled("B", 2, "b", of("r2", nil))
	e.titled("V", 1, "v", fields{"ALBUM": {"Hits"}, "ALBUMARTIST": {"Various Artists"}, "ALBUMVERSION": {"One"}})
	e.titled("W", 2, "w", fields{"ALBUM": {"Hits"}, "ALBUMARTIST": {"Various Artists"}, "ALBUMVERSION": {"Two"}})
	e.titled("N", 1, "n", fields{"ALBUM": {}, "ALBUMVERSION": {"One"}})
	e.titled("M", 2, "m", fields{"ALBUM": {}, "ALBUMVERSION": {"Two"}})
	e.scan()
	e.search()
	if r := e.run(); r.Total != 6 || e.together() != 0 {
		t.Errorf("%d albums, asked %+v", r.Total, e.mb.asked)
	}
	for _, a := range e.run().Albums {
		if len(a.Parts)+len(a.Akin)+len(a.Beside) != 0 || a.Parts == nil || a.Akin == nil || a.Beside == nil {
			t.Errorf("%+v", a)
		}
	}
}

func TestFoundToBeTwoAlbumsTheyDoNotBelongTogether(t *testing.T) {
	e := newEnv(t)
	e.titled("A", 1, "a", nil)
	e.titled("A", 2, "b", nil)
	e.titled("B", 3, "c", fields{"ALBUMVERSION": {"Single"}})
	e.scan()
	album, single := holds("r1", "g1", nil, "a", "b"), holds("r2", "g2", nil, "c")
	e.mb.match["Low Tide"] = either(never, func(r importing.MatchRequest) (*importing.Match, error) {
		if r.Files[0].Title == "c" {
			return single(r)
		}
		return album(r)
	})
	e.search()
	for _, a := range e.run().Albums {
		if a.State != Found || len(a.Akin) != 0 {
			t.Errorf("%+v", a)
		}
	}
	if e.run().Total != 2 || e.together() != 1 {
		t.Errorf("%+v", e.mb.asked)
	}
}

func TestPartsOfTwoLibrariesStayThere(t *testing.T) {
	e := newEnv(t)
	other := t.TempDir()
	if _, err := e.store.EnsureLibrary(e.ctx, "Other", other); err != nil {
		t.Fatal(err)
	}
	e.titled("A", 1, "a", of("r1", nil))
	testmusic.Write(t, other, "B/b.flac", func() fields {
		out := testmusic.Song("b", "X", "Low Tide", 2)
		maps.Copy(out, of("r2", nil))
		return out
	}())
	e.scan()
	gaps, err := e.store.AlbumGaps(e.ctx)
	if err != nil || len(gaps) != 2 {
		t.Fatalf("%+v, %v", gaps, err)
	}
	if err := e.job.Search(e.ctx, gaps[:1], ""); err != nil {
		t.Fatal(err)
	}
	if a := e.run().Albums[0]; len(a.Beside) != 0 {
		t.Errorf("one of another library is named: %+v", a.Beside)
	}
	if err := e.job.Search(e.ctx, gaps, ""); err != nil {
		t.Fatal(err)
	}
	if e.run().Total != 2 || e.together() != 0 {
		t.Errorf("%+v", e.run())
	}
}

// ── found each on its own ───────────────────────────────────────────────────

// twoNames are parts that nothing but MusicBrainz knows to be one album.
func (e *env) twoNames(together answer) {
	e.t.Helper()
	e.titled("A", 1, "a", nil)
	e.titled("A", 2, "b", nil)
	e.titled("B", 3, "c", fields{"ALBUM": {"Tide, Low"}})
	e.scan()
	one, two := holds("r1", "G", nil, "a", "b"), holds("r2", "g", nil, "c")
	e.mb.match["Low Tide"], e.mb.match["Tide, Low"] = either(together, one), either(together, two)
}

func TestFoundInOneReleaseGroupTheyAreAskedAboutTogether(t *testing.T) {
	e := newEnv(t)
	whole := holds("r3", "g", nil, "a", "b", "c")
	away := true
	e.twoNames(func(r importing.MatchRequest) (*importing.Match, error) {
		if away {
			return nil, errors.New("away")
		}
		return whole(r)
	})
	e.search()
	r := e.run()
	if r.Total != 2 || r.Searched != 2 || r.State != RunSearching {
		t.Fatalf("%+v", r)
	}
	for _, a := range r.Albums {
		if a.State != Found || len(a.Akin) != 0 {
			t.Errorf("not what it was until there is an answer: %+v", a)
		}
	}
	away = false
	e.clock = e.clock.Add(askAgain + time.Second)
	e.restart() // the question comes again by itself
	e.work()
	a := e.only()
	if a.State != Found || !a.Joins || a.Songs != 3 || len(a.Parts) != 2 || a.Release != "r3" || a.Missing.Regroups {
		t.Fatalf("%+v", a)
	}
	if r, err := e.job.Status(e.ctx, r.Rev); err != nil || !r.Full || r.State != RunReady {
		t.Errorf("%+v %v", r, err)
	}
	e.restart()
	e.writeAll(Missing)
	e.work()
	e.grouped("A+B")
}

func TestNotOneAfterAllTheyKeepWhatWasFound(t *testing.T) {
	e := newEnv(t)
	e.twoNames(never)
	e.search()
	r := e.run()
	if r.Total != 2 || r.State != RunReady || e.together() != 1 {
		t.Fatalf("%+v", r)
	}
	for _, a := range r.Albums {
		if a.State != Found || len(a.Akin) != 1 {
			t.Errorf("%+v", a)
		}
	}
	asked := len(e.mb.asked)
	e.restart()
	e.work()
	if len(e.mb.asked) != asked {
		t.Error("asked again")
	}
}

func TestAThirdPartJoinsTwoThatWereJoined(t *testing.T) {
	e := newEnv(t)
	e.tide()
	e.titled("C", 5, "e", fields{"ALBUM": {"Tide, Low"}, "TRACKNUMBER": {"7"}})
	e.scan()
	whole := holds("r2", "g", nil, "d", "a", "b", "c", "e")
	e.mb.match["Low Tide"], e.mb.match["Low Tide (Deluxe)"], e.mb.match["Tide, Low"] = whole, whole, whole
	e.search()
	a := e.only()
	if len(a.Parts) != 3 || a.Songs != 5 || !a.Joins || a.ID != e.idOf("A") {
		t.Fatalf("%+v", a)
	}
	e.writeAll(Missing)
	e.work()
	e.grouped("A+B+C")
	e.undo()
	e.work()
	e.grouped("A", "B", "C")
}

func TestAnAlbumWrittenMeanwhileIsNotAskedAbout(t *testing.T) {
	e := newEnv(t)
	e.twoNames(nil)
	e.mb.match["Low Tide"] = either(func(r importing.MatchRequest) (*importing.Match, error) {
		e.mb.match["Low Tide"] = nil
		e.write(Missing, "Low Tide")
		return holds("r3", "g", nil, "a", "b", "c")(r)
	}, holds("r1", "g", nil, "a", "b"))
	e.mb.match["Tide, Low"] = either(func(r importing.MatchRequest) (*importing.Match, error) { return e.mb.match["Low Tide"](r) },
		holds("r2", "g", nil, "c"))
	e.search()
	r := e.run()
	if r.Total != 2 || r.State != RunReady || e.of("Low Tide").State != Written || e.together() != 1 {
		t.Errorf("%+v", r)
	}
	e.is("Tide, Low", Found, "")
}

// ── taken apart by hand ─────────────────────────────────────────────────────

func TestTakenApartTheyStayApart(t *testing.T) {
	e := newEnv(t)
	e.tide()
	answers := holds("r2", "g", nil, "d", "a", "b", "c")
	e.mb.match["Low Tide"], e.mb.match["Low Tide (Deluxe)"] = answers, answers
	e.search()
	rev := e.run().Rev
	e.busy.Store(true)
	e.writeAll(Missing)
	if err := e.job.Split(e.ctx, e.only().ID); !errors.Is(err, ErrBusy) {
		t.Errorf("%v", err)
	}
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.busy.Store(false)
	if err := e.job.Split(e.ctx, e.only().ID); err != nil {
		t.Fatal(err)
	}
	r, err := e.job.Status(e.ctx, rev)
	if err != nil || !r.Full || r.Total != 2 || r.State != RunSearching {
		t.Fatalf("%+v %v", r, err)
	}
	for _, a := range r.Albums {
		if a.State != Waiting || len(a.Parts) != 0 || len(a.Akin) != 0 || a.Release != "" {
			t.Errorf("%+v", a)
		}
	}
	e.restart()
	// Both are found in the same release group, by itself a reason to ask.
	e.work()
	r = e.run()
	if r.Total != 2 || r.State != RunReady || e.together() != 1 {
		t.Errorf("%+v, asked together %d times", r, e.together())
	}
	for _, id := range []string{r.Albums[0].ID, "gone"} {
		if err := e.job.Split(e.ctx, id); !errors.Is(err, ErrNothing) {
			t.Errorf("%v", err)
		}
	}
	// Another search is another run.
	e.search()
	e.only()
}

func TestWrittenItIsNotTakenApart(t *testing.T) {
	e := newEnv(t)
	e.tide()
	e.mb.match["Low Tide"] = holds("r2", "g", nil, "d", "a", "b", "c")
	e.mb.match["Low Tide (Deluxe)"] = e.mb.match["Low Tide"]
	e.search()
	e.writeAll(Missing)
	e.work()
	if err := e.job.Split(e.ctx, e.only().ID); !errors.Is(err, ErrNothing) {
		t.Errorf("%v", err)
	}
	if a := e.only(); a.State != Written {
		t.Errorf("%+v", a)
	}
}

// ── what gets in the way ────────────────────────────────────────────────────

func TestAThirdAlbumIsNotJoinedInUnasked(t *testing.T) {
	e := newEnv(t)
	e.tide()
	// A copy of one of its songs, under the edition that would be written.
	e.titled("Copy", 4, "c", of("r3", nil))
	e.scan()
	e.mb.match["Low Tide"] = holds("r3", "g", nil, "d", "a", "b", "c")
	e.mb.match["Low Tide (Deluxe)"] = e.mb.match["Low Tide"]
	all, _ := e.store.AlbumGaps(e.ctx)
	third := e.idOf("Copy")
	all = slices.DeleteFunc(all, func(a store.AlbumGap) bool { return a.ID == third })
	if err := e.job.Search(e.ctx, all, ""); err != nil {
		t.Fatal(err)
	}
	e.work()
	if a := e.only(); !a.Joins || !a.Missing.Regroups || !a.All.Regroups {
		t.Fatalf("%+v", a)
	}
	e.writeAll(Missing)
	e.work()
	if a := e.only(); a.State != Failed || a.Error != keyRegroups || a.Retry != RetrySearch {
		t.Errorf("%+v", a)
	}
	e.grouped("A", "B", "Copy")
	e.has("A/a.flac", "TRACKNUMBER", "1")
}

func TestAPartThatIsAnotherByNowIsNotWritten(t *testing.T) {
	for name, meanwhile := range map[string]struct {
		do  func(e *env)
		key string
	}{
		"a file changed": {func(e *env) {
			if err := taglib.WriteTags(filepath.Join(e.root, "B/d.flac"), fields{"COMMENT": {"by hand, and long enough to show"}}, 0); err != nil {
				e.t.Fatal(err)
			}
		}, tagging.KeyChanged},
		"a song came": {func(e *env) {
			e.titled("B", 10, "x", of("r2", fields{"ALBUM": {"Low Tide (Deluxe)"}}))
			e.scan()
		}, keyRegroups},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.tide()
			e.mb.match["Low Tide"] = holds("r3", "g", nil, "d", "a", "b", "c", "x")
			e.mb.match["Low Tide (Deluxe)"] = e.mb.match["Low Tide"]
			e.search()
			meanwhile.do(e)
			e.writeAll(Missing)
			e.work()
			if a := e.only(); a.State != Failed || a.Error != meanwhile.key || a.Retry != RetrySearch {
				t.Fatalf("%+v", a)
			}
			e.has("A/a.flac", "MUSICBRAINZ_ALBUMID", "r1")
			e.writeAll(Missing)
			e.work()
			if a := e.only(); a.State != Found || !a.Joins || a.Missing.Regroups {
				t.Fatalf("%+v", a)
			}
			e.writeAll(Missing)
			e.work()
			if a := e.only(); a.State != Written {
				t.Errorf("%+v", a)
			}
			e.grouped("A+B")
		})
	}
}

// Its songs would not become one album, as this one stays where it is.
func TestALockedSongKeepsAnAlbumFromBeingJoined(t *testing.T) {
	e := newEnv(t)
	e.tide()
	if err := os.Link(filepath.Join(e.root, "B/d.flac"), filepath.Join(t.TempDir(), "seed.flac")); err != nil {
		t.Skip(err)
	}
	e.mb.match["Low Tide"] = holds("r1", "g", nil, "a", "b", "c", "d")
	e.mb.match["Low Tide (Deluxe)"] = e.mb.match["Low Tide"]
	e.search()
	if a := e.only(); a.Locked != 1 || !a.Missing.Regroups {
		t.Fatalf("%+v", a)
	}
}

func TestPartsOnAShareThatIsAwayAreWaitedFor(t *testing.T) {
	e := newEnv(t)
	e.tide()
	e.mb.match["Low Tide"] = holds("r2", "g", nil, "d", "a", "b", "c")
	e.mb.match["Low Tide (Deluxe)"] = e.mb.match["Low Tide"]
	back := e.away()
	e.search()
	if a := e.only(); a.State != Waiting || !e.run().Unreachable {
		t.Fatalf("%+v", a)
	}
	back()
	// Gone while it is asked: that nobody knows them says nothing.
	e.mb.asking = func(context.Context) { back = e.away(); e.mb.asking = nil }
	answers := e.mb.match["Low Tide"]
	e.mb.match["Low Tide"], e.mb.match["Low Tide (Deluxe)"] = never, never
	e.work()
	if a := e.only(); a.State != Waiting || len(a.Parts) != 2 {
		t.Fatalf("%+v", a)
	}
	e.mb.match["Low Tide"], e.mb.match["Low Tide (Deluxe)"] = answers, answers
	back()
	e.work()
	back = e.away()
	e.writeAll(Missing)
	e.work()
	if a := e.only(); a.State != Queued {
		t.Fatalf("%+v", a)
	}
	back()
	e.work()
	if a := e.only(); a.State != Written {
		t.Fatalf("%+v", a)
	}
}

// ── beside the run ──────────────────────────────────────────────────────────

func TestAPartThatWasNotChosenIsNamed(t *testing.T) {
	e := newEnv(t)
	e.tide()
	e.titled("C", 5, "e", of("r3", nil))
	e.titled("Copy", 6, "a", of("r4", nil))
	e.titled("Else", 7, "f", fields{"ALBUM": {"Ebb"}})
	e.scan()
	e.mb.match["Low Tide"] = either(never, holds("r1", "g", nil, "a", "b", "c", "d"))
	gaps, _ := e.store.AlbumGaps(e.ctx)
	chosen := []string{e.idOf("A"), e.idOf("B"), e.idOf("Else")}
	gaps = slices.DeleteFunc(gaps, func(a store.AlbumGap) bool { return !slices.Contains(chosen, a.ID) })
	if err := e.job.Search(e.ctx, gaps, ""); err != nil {
		t.Fatal(err)
	}
	check := func(albums int) {
		t.Helper()
		r := e.run()
		if r.Total != albums {
			t.Fatalf("%+v", r)
		}
		for _, a := range r.Albums {
			want := []string{e.idOf("C")}
			if a.Name == "Ebb" {
				want = []string{}
			}
			if !slices.Equal(names(a.Beside), want) {
				t.Errorf("%s: %+v, want %q", a.Name, a.Beside, want)
			}
		}
	}
	check(2)
	e.step()
	e.step()
	check(3)
}

// Found to be one, two albums may still lack a third: not one that has a song
// of either.
func TestAJoinedAlbumNamesWhatIsStillBesideIt(t *testing.T) {
	e := newEnv(t)
	e.twoNames(holds("r3", "g", nil, "a", "b", "c"))
	e.titled("C", 4, "d", fields{"ALBUMVERSION": {"Bonus"}})
	e.titled("Copy", 3, "c", fields{"ALBUMVERSION": {"Copy"}})
	e.scan()
	gaps, _ := e.store.AlbumGaps(e.ctx)
	chosen := []string{e.idOf("A"), e.idOf("B")}
	gaps = slices.DeleteFunc(gaps, func(a store.AlbumGap) bool { return !slices.Contains(chosen, a.ID) })
	if err := e.job.Search(e.ctx, gaps, ""); err != nil {
		t.Fatal(err)
	}
	if a := e.of("Low Tide"); len(a.Beside) != 2 {
		t.Errorf("%+v", a)
	}
	e.work()
	if a := e.only(); !a.Joins || !slices.Equal(names(a.Beside), []string{e.idOf("C")}) {
		t.Errorf("%+v", a)
	}
}

// ── the run ─────────────────────────────────────────────────────────────────

func TestARunFromBeforeThereWereJoinedAlbumsLoads(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.scan()
	id := e.idOf("One")
	if err := e.store.ReplaceBulkRun(e.ctx, store.BulkRun{ID: "x", CreatedAt: 1, Searching: true}, []store.BulkAlbum{{AlbumID: id,
		Shown: []byte(`{"id": "` + id + `", "name": "One", "songs": 1, "state": "found", "release": "r1", "clear": true, "doubts": null, "judged": ` + strconv.Itoa(importing.Judging) + `,
			"missing": {"fields": ["date"], "songs": 1}, "all": {"fields": ["date"], "songs": 1}}`)}}); err != nil {
		t.Fatal(err)
	}
	e.restart()
	a := e.only()
	if a.State != Found || a.Parts == nil || a.Akin == nil || a.Beside == nil || e.run().State != RunReady {
		t.Errorf("%+v", a)
	}
}

// The page asks for what changed again and again, while albums become one or
// fall apart, and has to end up with the albums there are.
func TestThePageKeepsUpWithAlbumsThatComeAndGo(t *testing.T) {
	e := newEnv(t)
	e.tide()
	e.titled("C", 1, "e", fields{"ALBUM": {"Ebb"}})
	e.titled("D", 2, "f", fields{"ALBUM": {"Ebb"}, "ALBUMVERSION": {"B"}})
	e.titled("E", 1, "g", fields{"ALBUM": {"Neap"}})
	e.titled("F", 2, "h", fields{"ALBUM": {"Spring"}})
	e.scan()
	low := holds("r2", "g", nil, "d", "a", "b", "c")
	e.mb.match["Low Tide"], e.mb.match["Low Tide (Deluxe)"] = low, low
	late := holds("r6", "g6", nil, "g", "h")
	e.mb.match["Neap"], e.mb.match["Spring"] = late, late

	page, rev := map[string]Album{}, ""
	look := func() *Run {
		t.Helper()
		r, err := e.job.Status(e.ctx, rev)
		if err != nil {
			t.Fatal(err)
		}
		if r.Full {
			clear(page)
		}
		for _, a := range r.Albums {
			page[a.ID] = a
		}
		if len(page) != r.Total || r.Searched > r.Total {
			t.Fatalf("the page has %d albums: %+v", len(page), r)
		}
		rev = r.Rev
		return r
	}
	all, _ := e.store.AlbumGaps(e.ctx)
	if err := e.job.Search(e.ctx, all, ""); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(e.ctx)
	over := make(chan struct{})
	go func() { e.job.Run(ctx); close(over) }()
	defer func() { stop(); <-over }()
	until := func(state string) {
		t.Helper()
		for range 5000 {
			if look().State == state {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("not %s: %+v", state, page)
	}
	until(RunReady)
	// Low Tide, both of Ebb, and Neap with Spring.
	if len(page) != 4 {
		t.Fatalf("%+v", page)
	}
	e.writeAll(Missing)
	until(RunReady)
	e.undo()
	until(RunReady)
	full := e.run()
	for _, a := range full.Albums {
		if page[a.ID].State != a.State || (a.State != Undone && a.Name != "Ebb") {
			t.Errorf("%+v, on the page %+v", a, page[a.ID])
		}
	}
	if err := e.job.Split(e.ctx, e.of("Low Tide").ID); err != nil {
		t.Error(err)
	}
	until(RunReady)
	if len(page) != 5 {
		t.Errorf("%+v", page)
	}
}

func TestALargeLibraryIsComparedQuickly(t *testing.T) {
	e := newEnv(t)
	const albums, each = 4000, 10
	// Every second album lacks what the one before it has.
	if _, err := e.store.DB().Exec(`INSERT INTO album (id, library_id, key, name, order_name, album_artist, version, created_at, updated_at)
			WITH RECURSIVE a(n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM a WHERE n + 1 < ?1)
			SELECT 'al' || n, 1, n, 'Album ' || (n / 2), 'Album ' || (n / 2), 'Artist ' || (n / 2), n % 2, 0, 0 FROM a`, albums); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, album_id, title, order_title, artists, album_artist, album_artists,
				track, duration, created_at, updated_at)
			WITH RECURSIVE s(n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM s WHERE n + 1 < ?1 * ?2)
			SELECT n, 1, n, 0, 0, 'al' || (n / ?2), 'Song ' || (n % (2 * ?2)), '', '[{"Name": "Artist ' || (n / ?2 / 2) || '"}]', 'Artist ' || (n / ?2 / 2),
				'[{"Name": "Artist ' || (n / ?2 / 2) || '"}]', (n % (2 * ?2)) + 1, 200, 0, 0 FROM s`, albums, each); err != nil {
		t.Fatal(err)
	}
	gaps, err := e.store.AlbumGaps(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := e.job.Search(e.ctx, gaps[:len(gaps)/2], ""); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	t.Logf("%d songs took %s", albums*each, took)
	if took > 20*time.Second {
		t.Errorf("took %s", took)
	}
	start = time.Now()
	r := e.run()
	if took := time.Since(start); took > time.Second {
		t.Errorf("the status took %s", took)
	}
	found := 0
	for _, a := range r.Albums {
		if len(a.Parts) == 2 || len(a.Beside) == 1 {
			found++
		}
	}
	if found != len(r.Albums) {
		t.Errorf("%d of %d", found, len(r.Albums))
	}
}
