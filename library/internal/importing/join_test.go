package importing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// ── albums in several folders ───────────────────────────────────────────────

// part writes songs with these numbers of one album into a folder.
func (e *env) part(folder, album string, tracks ...int) {
	e.t.Helper()
	for _, n := range tracks {
		testmusic.Write(e.t, e.in, fmt.Sprintf("%s/%02d.flac", folder, n), tagged(fmt.Sprint("Song ", n), "Dave", album, n, ""))
	}
}

func (e *env) partWith(folder string, n int, more map[string]string) {
	e.t.Helper()
	t := tagged(fmt.Sprint("Song ", n), "Dave", "Low Tide", n, "")
	for k, v := range more {
		t[k] = []string{v}
	}
	testmusic.Write(e.t, e.in, fmt.Sprintf("%s/%02d.flac", folder, n), t)
}

// answers has parts be one album or not when asked for together, and each by
// itself be of a release group: that of its first song's folder.
func (e *env) answers(joins bool, groups map[string]string) {
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		if r.Together {
			if !joins {
				return nil, nil
			}
			m := matchOf(r, map[string][]string{"album": {"Low Tide"}, "albumartist": {"Dave"}, "mb_release": {"11111111-1111-4111-8111-111111111111"}})
			m.Joins = true
			return m, nil
		}
		group := ""
		for _, a := range e.job.albums {
			for _, s := range a.songs {
				if s.ID == r.Files[0].ID {
					group = groups[path0(s.Path)]
				}
			}
		}
		if group == "" {
			return nil, nil
		}
		m := matchOf(r, map[string][]string{})
		m.Release = json.RawMessage(`{"id": "r-` + path0(group) + fmt.Sprint(len(r.Files)) + `", "releaseGroup": "` + group + `"}`)
		return m, nil
	}
}

func path0(p string) string { first, _, _ := strings.Cut(p, "/"); return first }

func (e *env) asked() (together, alone int) {
	for _, r := range e.matcher.asked {
		if r.Together {
			together++
		} else {
			alone++
		}
	}
	return together, alone
}

func shape(all []Album) string {
	var out []string
	for _, a := range all {
		out = append(out, strings.Join(a.Folders, "+"))
	}
	return strings.Join(out, " ")
}

func TestFoldersThatCompleteEachOtherAreOneAlbum(t *testing.T) {
	e := newEnv(t)
	e.part("new/x", "Low Tide", 1, 3)
	e.part("other/y", "Low Tide", 2)
	e.part("z", "High Tide", 1)
	all := e.arrive()
	if shape(all) != "new/x+other/y z" || len(all[0].Songs()) != 3 || all[0].Folder != "new/x" || all[0].Name != "Low Tide" {
		t.Fatalf("%s %+v", shape(all), all)
	}
	// As any album: once, and not whether they are one.
	if together, alone := e.asked(); together != 0 || alone != 2 {
		t.Errorf("asked %d together, %d alone", together, alone)
	}
	again := e.arrive()
	if again[0].ID != all[0].ID || again[0].Revision != all[0].Revision || again[0].Matching != MatchNone || len(e.matcher.asked) != 2 {
		t.Errorf("another one after a look: %+v", again[0])
	}
}

func TestEditionsAreOneAlbumOnceAReleaseHoldsAllSongs(t *testing.T) {
	for _, joins := range []bool{true, false} {
		t.Run(fmt.Sprint(joins), func(t *testing.T) {
			e := newEnv(t)
			e.partWith("x", 1, map[string]string{"ALBUMVERSION": "Deluxe"})
			e.partWith("y", 2, nil)
			e.answers(joins, map[string]string{"x": "g", "y": "g"})
			all := e.arrive()
			together, alone := e.asked()
			if joins {
				if shape(all) != "x+y" || all[0].Matching != MatchFound || !all[0].Match.Clear || together != 1 || alone != 0 || len(all[0].Akin) != 0 {
					t.Errorf("%s %+v, asked %d and %d", shape(all), all, together, alone)
				}
			} else if shape(all) != "x y" || len(all[0].Akin) != 1 || all[0].Akin[0] != (Akin{all[1].ID, "Low Tide", "y"}) ||
				len(all[1].Akin) != 1 || together != 1 || alone != 2 {
				t.Errorf("%s %+v, asked %d and %d", shape(all), all, together, alone)
			}
			before := len(e.matcher.asked)
			if again := e.arrive(); shape(again) != shape(all) || again[0].Revision != all[0].Revision || len(e.matcher.asked) != before {
				t.Errorf("after a look %s, asked %d times more", shape(again), len(e.matcher.asked)-before)
			}
		})
	}
}

// Named differently, only what was found for each says that they are akin.
func TestTwoFoundInOneReleaseGroupAreAskedForTogether(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide (Deluxe Edition)", 2)
	e.answers(true, map[string]string{"x": "g", "y": "g"})
	if all := e.arrive(); shape(all) != "x+y" || all[0].Match.release().ID != "r1" {
		t.Errorf("%s", shape(all))
	}
	if together, alone := e.asked(); together != 1 || alone != 2 {
		t.Errorf("asked %d together, %d alone", together, alone)
	}
}

func TestCopiesAndSinglesStayAlbumsOfTheirOwn(t *testing.T) {
	t.Run("copy", func(t *testing.T) {
		e := newEnv(t)
		e.part("x", "Low Tide", 1, 2)
		e.part("y", "Low Tide", 1, 2)
		if all := e.arrive(); shape(all) != "x y" || len(all[0].Akin) != 0 {
			t.Errorf("%s", shape(all))
		}
	})
	t.Run("copy without tags", func(t *testing.T) {
		e := newEnv(t)
		testmusic.Write(t, e.in, "Dave - Low Tide [FLAC]/01 Song.flac", nil)
		testmusic.Write(t, e.in, "Dave - Low Tide [MP3]/01 Song.mp3", nil)
		if all := e.arrive(); len(all) != 2 || len(all[0].Akin) != 0 {
			t.Errorf("%s", shape(all))
		}
	})
	t.Run("single", func(t *testing.T) {
		e := newEnv(t)
		e.partWith("x", 1, map[string]string{"MUSICBRAINZ_RELEASEGROUPID": "g1"})
		e.partWith("y", 2, map[string]string{"MUSICBRAINZ_RELEASEGROUPID": "g2"})
		e.answers(true, nil)
		if all := e.arrive(); shape(all) != "x y" {
			t.Errorf("%s", shape(all))
		}
	})
}

func TestAlbumsNamedOnlyByTheirFolderAreAskedForFirst(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.in, "a/Dave - Low Tide/Song 1.flac", nil)
	testmusic.Write(t, e.in, "b/Dave - Low Tide/Song 2.flac", nil)
	if all := e.arrive(); len(all) != 2 || len(all[0].Akin) != 1 {
		t.Errorf("%s: joined without a reason in their tags", shape(all))
	}
}

func TestDiscsInFoldersApartAreNoCopies(t *testing.T) {
	e := newEnv(t)
	for n, disc := range []string{"a/Tide CD1", "b/Tide CD2"} {
		testmusic.Write(t, e.in, disc+"/01.flac", tagged(fmt.Sprint("First of ", n), "Dave", fmt.Sprintf("Low Tide (CD %d)", n+1), 1, ""))
	}
	e.answers(true, nil)
	if all := e.arrive(); len(all) != 1 {
		t.Errorf("%s", shape(all))
	}
}

func TestAThirdPartJoinsTheOthers(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2)
	first := e.only()
	e.part("z", "Low Tide", 3)
	if a := e.only(); len(a.Folders) != 3 || a.ID == first.ID || len(a.Songs()) != 3 {
		t.Errorf("%+v", a)
	}
}

// What was shown to be one stays that while a third part is asked about, and
// when it turns out not to belong there.
func TestProvenPartsStayJoinedBesideADoubtfulThird(t *testing.T) {
	e := newEnv(t)
	e.partWith("x", 1, map[string]string{"ALBUMVERSION": "A"})
	e.partWith("y", 2, map[string]string{"ALBUMVERSION": "B"})
	e.answers(true, nil)
	e.only()
	e.partWith("z", 3, map[string]string{"ALBUMVERSION": "C"})
	e.answers(false, nil)
	all := e.arrive()
	if shape(all) != "x+y z" || len(all[0].Akin) != 1 || all[1].Akin[0].ID != all[0].ID || all[0].Matching != MatchFound {
		t.Errorf("%s %+v", shape(all), all)
	}
}

// Two tagged alike are one without asking, whatever becomes of a third.
func TestACertainPairDoesNotWaitForADoubtfulThird(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2)
	e.partWith("z", 3, map[string]string{"ALBUMVERSION": "Deluxe"})
	if all := e.arrive(); shape(all) != "x+y z" || len(all[1].Akin) != 1 {
		t.Errorf("%s %+v", shape(all), all)
	}
}

func TestNoAnswerAboutPartsSaysNothing(t *testing.T) {
	e := newEnv(t)
	e.partWith("x", 1, map[string]string{"ALBUMVERSION": "Deluxe"})
	e.partWith("y", 2, nil)
	e.answers(true, nil)
	answers, away := e.matcher.match, true
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		if away && r.Together {
			return nil, errors.New("503")
		}
		return answers(r)
	}
	all := e.arrive()
	if shape(all) != "x y" || all[0].Matching != MatchUnavailable || len(all[0].Akin) != 0 || len(e.matcher.asked) != 1 {
		t.Fatalf("%s %+v, asked %d times", shape(all), all, len(e.matcher.asked))
	}
	e.now = e.now.Add(askAgain + time.Minute)
	away = false
	if all := e.arrive(); shape(all) != "x+y" {
		t.Errorf("%s", shape(all))
	}
}

// If only that question never gets an answer, the parts are matched anyway.
func TestPartsAreNotHeldForever(t *testing.T) {
	e := newEnv(t)
	e.partWith("x", 1, map[string]string{"ALBUMVERSION": "Deluxe"})
	e.partWith("y", 2, nil)
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		if r.Together {
			return nil, errors.New("503")
		}
		return matchOf(r, nil), nil
	}
	for range triesTogether {
		e.arrive()
		e.now = e.now.Add(askAgain + time.Minute)
	}
	if all := e.arrive(); shape(all) != "x y" || all[0].Matching != MatchFound || all[1].Matching != MatchFound {
		t.Errorf("%s %+v", shape(all), all)
	}
}

func TestAnAlbumWaitsForItsOtherPartToArrive(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("Low Tide (1999) [FLAC]", "Low Tide", 2)
	write(t, e.in, "Low Tide (1999) [FLAC]/03.flac.part", "half")
	all := e.arrive()
	if len(e.matcher.asked) != 0 || all[1].Matching != MatchWaiting || all[1].State != Ready {
		t.Fatalf("asked %d times: %+v", len(e.matcher.asked), all)
	}
	// A download given up holds nobody up for good.
	e.now = e.now.Add(holdFor)
	e.arrive()
	if len(e.matcher.asked) != 1 {
		t.Errorf("asked %d times", len(e.matcher.asked))
	}
	os.Remove(filepath.Join(e.in, "Low Tide (1999) [FLAC]/03.flac.part"))
	if a := e.only(); len(a.Folders) != 2 {
		t.Errorf("%+v", a)
	}
}

// ── by hand ─────────────────────────────────────────────────────────────────

// restart is the job after a stop: only the store is left.
func (e *env) restart() {
	log := e.job.log
	old := e.job
	e.job = New(e.in, e.store, old.tagging, e.matcher, func() {}, old.scannedAt, log)
	e.job.now, e.job.pause, e.job.free = old.now, 0, old.free
	e.job.WithCopies(old.copies, old.whileIdle)
}

func (e *env) split(id string) {
	e.t.Helper()
	if err := e.job.Split(e.ctx, id); err != nil {
		e.t.Fatal(err)
	}
}

func TestWhatWasTakenApartStaysApart(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2)
	e.answers(false, map[string]string{"x": "g", "y": "g"})
	e.split(e.only().ID)
	apart := func(when string) {
		t.Helper()
		all := e.arrive()
		if shape(all) != "x y" || len(all[0].Akin) != 0 || all[0].Matching != MatchFound {
			t.Errorf("%s: %s %+v", when, shape(all), all)
		}
	}
	apart("at once")
	e.restart()
	apart("after a restart")
	if err := e.job.Split(e.ctx, e.arrive()[0].ID); !errors.Is(err, ErrNothing) {
		t.Errorf("one with no parts: %v", err)
	}
	// Whichever a third one belongs to, not all three are one.
	e.part("z", "Low Tide", 3, 4)
	if all := e.arrive(); len(all) != 2 || slices.ContainsFunc(all, func(a Album) bool { return slices.Contains(a.Folders, "x") && slices.Contains(a.Folders, "y") }) {
		t.Errorf("with a third: %s", shape(all))
	}
}

func TestJoiningByHandHoldsAndIsAskedForTogether(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Something Else", 2)
	all := e.arrive()
	id, err := e.job.Join(e.ctx, []string{all[0].ID, all[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	e.matcher.asked = nil
	a := e.only()
	if a.ID != id || shape([]Album{a}) != "x+y" || a.Matching != MatchNone {
		t.Fatalf("%s %+v", id, a)
	}
	if together, alone := e.asked(); together != 1 || alone != 1 || !e.matcher.asked[0].Together {
		t.Errorf("asked %d together, %d alone", together, alone)
	}
	e.answers(true, nil)
	e.now = e.now.Add(noneKept + time.Hour)
	e.restart()
	e.matcher.asked = nil
	if a := e.only(); a.ID != id || a.Matching != MatchFound || len(e.matcher.asked) != 1 {
		t.Errorf("after a restart: %+v, asked %d times", a, len(e.matcher.asked))
	}
	// The other way round holds as well.
	e.split(id)
	if all := e.arrive(); shape(all) != "x y" {
		t.Errorf("%s", shape(all))
	}
	all = e.arrive()
	if again, err := e.job.Join(e.ctx, []string{all[1].ID, all[0].ID}); err != nil || again != id {
		t.Errorf("%s, %v", again, err)
	}
}

func TestWhatCannotBeJoinedIsRefused(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1, 2)
	e.part("y", "Low Tide", 2, 3)
	e.part("z", "Other", 9)
	all := e.arrive()
	join := func(want error, ids ...string) {
		t.Helper()
		if _, err := e.job.Join(e.ctx, ids); !errors.Is(err, want) {
			t.Errorf("%v, want %v", err, want)
		}
	}
	join(ErrOverlap, all[0].ID, all[1].ID)
	join(ErrNothing, all[0].ID, all[0].ID)
	join(ErrNothing)
	join(ErrGone, all[0].ID, "gone")
	if err := e.ask(Take{ID: all[2].ID, Revision: all[2].Revision}); err != nil {
		t.Fatal(err)
	}
	join(ErrBusy, all[0].ID, all[2].ID)
	if err := e.job.Split(e.ctx, all[2].ID); !errors.Is(err, ErrBusy) {
		t.Errorf("%v", err)
	}
	if err := e.job.Split(e.ctx, "gone"); !errors.Is(err, ErrGone) {
		t.Errorf("%v", err)
	}
	if rows, _ := e.store.ImportJoins(e.ctx); len(rows) != 0 {
		t.Errorf("%v", rows)
	}
}

// Files that came since can be ones the other part has.
func TestJoinedByHandHoldsOnlyWhileNoSongIsThereTwice(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Other", 2)
	all := e.arrive()
	if _, err := e.job.Join(e.ctx, []string{all[0].ID, all[1].ID}); err != nil {
		t.Fatal(err)
	}
	e.part("x", "Low Tide", 2)
	if all := e.arrive(); shape(all) != "x y" {
		t.Errorf("%s", shape(all))
	}
}

func TestADecisionIsForgottenWithItsFolder(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2)
	e.split(e.only().ID)
	rows := func() int {
		t.Helper()
		all, err := e.store.ImportJoins(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	// A share that is away shows an empty folder.
	away := e.in + "-away"
	if err := os.Rename(e.in, away); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(e.in, 0o755)
	e.arrive()
	if rows() != 1 {
		t.Error("forgotten while the share was away")
	}
	os.Remove(e.in)
	os.Rename(away, e.in)
	if all := e.arrive(); shape(all) != "x y" {
		t.Errorf("%s", shape(all))
	}
	os.RemoveAll(filepath.Join(e.in, "y"))
	e.arrive()
	if rows() != 0 {
		t.Error("kept for a folder that is gone")
	}
	e.part("y", "Low Tide", 2)
	if a := e.only(); len(a.Folders) != 2 {
		t.Errorf("%+v", a)
	}
}

// ── taking them in ──────────────────────────────────────────────────────────

func (e *env) albums() map[string]string {
	e.t.Helper()
	names, err := e.store.AlbumNames(e.ctx, e.lib.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]string{}
	for id, a := range names {
		out[id] = a.Name
	}
	return out
}

func TestAJoinedAlbumIsTakenInAsOne(t *testing.T) {
	e := newEnv(t)
	e.partWith("x", 1, map[string]string{"ALBUMVERSION": "Deluxe"})
	e.partWith("y", 2, nil)
	e.partWith("y", 3, nil)
	write(t, e.in, "x/cover.jpg", "one picture")
	write(t, e.in, "y/cover.jpg", "another picture")
	write(t, e.in, "x/back.jpg", "the same")
	write(t, e.in, "y/back.jpg", "the same")
	write(t, e.in, "x/01.lrc", "words")
	write(t, e.in, "y/02.lrc", "more words")
	write(t, e.in, "y/Scans/booklet.pdf", "pages")
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		if !r.Together {
			return nil, nil
		}
		m := matchOf(r, map[string][]string{"album": {"Low Tide"}, "albumartist": {"Dave"}, "albumversion": {},
			"mb_release": {"11111111-1111-4111-8111-111111111111"}})
		m.Joins = true
		return m, nil
	}
	a := e.only()
	if n := len(a.Beside()); n != 7 {
		t.Errorf("%d files beside", n)
	}
	e.take(Take{ID: a.ID, Revision: a.Revision, Matched: true})
	at := "Dave/Low Tide/"
	e.holds(e.root, at+"01 Song 1.flac", at+"02 Song 2.flac", at+"03 Song 3.flac", at+"01 Song 1.lrc", at+"02 Song 2.lrc",
		at+"cover.jpg", at+"cover_1.jpg", at+"back.jpg", at+"Scans/booklet.pdf")
	if got, _ := os.ReadFile(filepath.Join(e.root, at, "cover.jpg")); string(got) != "another picture" {
		t.Errorf("the cover is that of the smaller part: %q", got)
	}
	if entries, _ := os.ReadDir(e.in); len(entries) != 0 || len(e.rows()) != 0 {
		t.Errorf("left: %v %v", entries, e.rows())
	}
	e.scan()
	if names := e.albums(); len(names) != 1 {
		t.Errorf("%v", names)
	}
}

func TestAJoinedAlbumCanKeepItsTags(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2)
	write(t, e.in, "x/cover.jpg", "picture")
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "Dave/Low Tide/01 Song 1.flac", "Dave/Low Tide/02 Song 2.flac", "Dave/Low Tide/cover.jpg")
	e.holds(e.in)
	e.scan()
	if names := e.albums(); len(names) != 1 {
		t.Errorf("%v", names)
	}
}

// Of a part with a song that stays nothing but its cover goes along, and
// that only where the album has none.
func TestAFolderNotTakenInFullKeepsWhatIsItsOwn(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2, 3)
	for _, f := range []string{"x/cover.jpg", "y/cover.jpg", "x/notes.txt", "y/notes.txt"} {
		write(t, e.in, f, f)
	}
	a := e.only()
	songs := a.Songs()
	e.take(Take{ID: a.ID, Revision: a.Revision, Songs: []string{songs[0].ID, songs[1].ID}})
	e.holds(e.root, "Dave/Low Tide/01 Song 1.flac", "Dave/Low Tide/02 Song 2.flac", "Dave/Low Tide/cover.jpg", "Dave/Low Tide/notes.txt")
	e.holds(e.in, "y/03.flac", "y/cover.jpg", "y/notes.txt")
}

func TestAJoinedAlbumThatFailsLeavesBothFolders(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2)
	write(t, e.in, "x/cover.jpg", "picture")
	write(t, e.in, "y/cover.jpg", "picture")
	a := e.only()
	e.pattern("{title}/{track}")
	write(t, e.root, "Song 2", "in the way")
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "Song 2")
	e.holds(e.in, "x/01.flac", "x/cover.jpg", "y/02.flac", "y/cover.jpg")
	still := e.only()
	if still.State != Failed || still.Error == "" || still.ID != a.ID || still.Revision != a.Revision || len(e.rows()) != 0 {
		t.Fatalf("%+v %v", still, e.rows())
	}
	e.pattern("{title}")
	os.Remove(filepath.Join(e.root, "Song 2"))
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.in)
}

func TestAnAlbumThatFailedCanBeTakenApart(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2)
	a := e.only()
	e.pattern("{title}/{track}")
	write(t, e.root, "Song 2", "in the way")
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.split(a.ID)
	if all := e.arrive(); shape(all) != "x y" || all[0].State != Ready || all[0].Error != "" {
		t.Errorf("%s %+v", shape(all), all)
	}
}

func TestPartsOnTheirWayAreLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	a := e.only()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
		t.Fatal(err)
	}
	e.part("y", "Low Tide", 2)
	e.part("z", "Low Tide", 3)
	// With one in line the folder is not looked at.
	line := e.job.queue
	e.job.queue = nil
	all := e.arrive()
	if shape(all) != "x y+z" || all[0].State != Queued {
		t.Fatalf("%s %+v", shape(all), all)
	}
	// And a joined one in line stays what it was asked for as.
	if err := e.ask(Take{ID: all[1].ID, Revision: all[1].Revision}); err != nil {
		t.Fatal(err)
	}
	e.job.queue = append(line, e.job.queue...)
	e.job.Stop()
	if a := e.only(); len(a.Folders) != 3 || a.State != Ready {
		t.Errorf("%+v", a)
	}
}

func TestAJoinedAlbumThatChangedIsNotTakenInAsItWas(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	a := e.only()
	e.part("y", "Low Tide", 2)
	e.arrive()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); !errors.Is(err, ErrGone) {
		t.Errorf("a part of one by now: %v", err)
	}
	b := e.only()
	one := b.Songs()[0]
	if err := e.ask(Take{ID: b.ID, Revision: a.Revision}); !errors.Is(err, tagwrite.ErrChanged) {
		t.Errorf("%v", err)
	}
	e.take(Take{ID: b.ID, Revision: b.Revision, Changes: []tagging.Change{{ID: one.ID, Revision: one.Revision, Fields: map[string][]string{"title": {"Uno"}}}}})
	e.holds(e.root, "Dave/Low Tide/01 Uno.flac", "Dave/Low Tide/02 Song 2.flac")
}

// ── many ────────────────────────────────────────────────────────────────────

func TestThousandsOfAlbumsAreArrangedQuickly(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	fresh := func() map[string]*Album {
		out := map[string]*Album{}
		for i := range 8000 {
			// A quarter of them are albums in two folders.
			name, dir := fmt.Sprint("Album ", i), fmt.Sprint("f", i)
			if i < 4000 {
				name = fmt.Sprint("Album ", i/2)
			}
			in := &folder{path: dir}
			for n := range 6 {
				track := n + 1
				if i < 4000 && i%2 == 1 {
					track += 6
				}
				f := &file{rel: fmt.Sprintf("%s/%d.flac", dir, n), mod: now, size: 1}
				f.shown = f.rel
				f.song = &song{file: f, Song: Song{ID: songID(f.rel), Path: f.rel}, track: tags.Track{Title: fmt.Sprint("Song ", track), Album: name,
					DisplayAlbumArtist: "Dave", DisplayArtist: "Dave", Track: track}}
				in.songs = append(in.songs, f)
			}
			for _, a := range e.job.settled(in) {
				out[a.ID] = a
			}
		}
		return out
	}
	took := func(what string, most time.Duration, f func()) {
		start := time.Now()
		f()
		t.Logf("%s: %s", what, time.Since(start))
		if d := time.Since(start); d > most {
			t.Errorf("%s took %s", what, d)
		}
	}
	e.job.albums = fresh()
	took("the first time", 5*time.Second, func() { e.job.arrange(map[string]*Album{}) })
	if len(e.job.albums) != 6000 {
		t.Fatalf("%d albums", len(e.job.albums))
	}
	was := e.job.albums
	took("after an answer", 500*time.Millisecond, func() { e.job.arrange(was) })
	e.job.albums = fresh()
	took("after a look", 2*time.Second, func() { e.job.arrange(was) })
}

// Looks, answers and hands at work at once: for the race detector.
func TestJoiningWhileTheJobRuns(t *testing.T) {
	e := newEnv(t)
	for i := range 6 {
		e.partWith(fmt.Sprint("f", i), i+1, map[string]string{"ALBUMVERSION": fmt.Sprint(i % 2)})
	}
	e.job.now, e.job.settle, e.job.shown = time.Now, 0, 0
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		m := matchOf(r, nil)
		m.Joins = r.Together
		return m, nil
	}
	ctx, stop := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { e.job.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	until := func(want string, ok func([]Album) bool) []Album {
		t.Helper()
		for range 1000 {
			if all := e.job.Status().Albums; ok(all) {
				return all
			}
			wake(e.job.lookNow)
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("never %s: %s", want, shape(e.job.Status().Albums))
		return nil
	}
	one := func(all []Album) bool {
		return len(all) == 1 && len(all[0].Folders) == 6 && all[0].Matching == MatchFound
	}
	all := until("one album", one)
	for range 5 {
		e.split(all[0].ID)
		all = until("six", func(all []Album) bool { return len(all) == 6 })
		var ids []string
		for _, a := range all {
			ids = append(ids, a.ID)
		}
		if _, err := e.job.Join(e.ctx, ids); err != nil {
			t.Fatal(err)
		}
		all = until("one again", one)
	}
	if err := e.ask(Take{ID: all[0].ID, Revision: all[0].Revision, Matched: true}); err != nil {
		t.Fatal(err)
	}
	until("taken in", func(all []Album) bool { return len(all) == 0 })
	if n := len(files(t, e.root)); n != 6 {
		t.Errorf("%d files", n)
	}
	e.holds(e.in)
}

// One that may belong with an album that waits, waits with it.
func TestPartsAreAskedForOnceAllHaveArrived(t *testing.T) {
	e := newEnv(t)
	e.partWith("x", 1, map[string]string{"ALBUM": "Low Tide (Deluxe)", "MUSICBRAINZ_RELEASEGROUPID": "g"})
	e.partWith("y", 2, map[string]string{"ALBUM": "Flut", "MUSICBRAINZ_RELEASEGROUPID": "g"})
	e.partWith("Low Tide", 3, map[string]string{"MUSICBRAINZ_RELEASEGROUPID": "g"})
	write(t, e.in, "Low Tide/04.flac.part", "half")
	e.answers(true, nil)
	if e.arrive(); len(e.matcher.asked) != 0 {
		t.Errorf("asked %d times", len(e.matcher.asked))
	}
	os.Remove(filepath.Join(e.in, "Low Tide/04.flac.part"))
	if a := e.only(); len(a.Folders) != 3 || len(e.matcher.asked) != 1 {
		t.Errorf("%+v, asked %d times", a.Folders, len(e.matcher.asked))
	}
}

func TestAnotherPartIsAddedByHand(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2)
	e.part("z", "Flut", 3)
	all := e.arrive()
	if _, err := e.job.Join(e.ctx, []string{all[1].ID, all[0].ID}); err != nil {
		t.Fatal(err)
	}
	if a := e.only(); shape([]Album{a}) != "x+y+z" || a.Name != "Low Tide" {
		t.Errorf("%+v", a)
	}
}

// A third part that came and went takes nothing of what was known before.
func TestAThirdPartThatIsGoneLeavesTheOthersJoined(t *testing.T) {
	e := newEnv(t)
	e.partWith("x", 1, map[string]string{"ALBUMVERSION": "A"})
	e.partWith("y", 2, map[string]string{"ALBUMVERSION": "B"})
	e.answers(true, nil)
	e.only()
	e.partWith("z", 3, map[string]string{"ALBUMVERSION": "C"})
	if all := e.arrive(); shape(all) != "x+y+z" {
		t.Fatal(shape(all))
	}
	if err := os.RemoveAll(filepath.Join(e.in, "z")); err != nil {
		t.Fatal(err)
	}
	asked := len(e.matcher.asked)
	for range 2 {
		if all := e.arrive(); shape(all) != "x+y" || all[0].Matching != MatchFound {
			t.Errorf("%s %+v", shape(all), all)
		}
	}
	if len(e.matcher.asked) != asked {
		t.Error("asked again")
	}
}

// Two joined already stay one when a third is said not to belong there, and
// that is not asked again.
func TestAlbumsSaidToBeApartAreNotAskedAboutAgain(t *testing.T) {
	e := newEnv(t)
	e.part("x", "Low Tide", 1)
	e.part("y", "Low Tide", 2)
	e.partWith("z", 3, map[string]string{"ALBUMVERSION": "Deluxe"})
	all := e.arrive()
	if shape(all) != "x+y z" || len(all[0].Akin) != 1 || len(all[1].Akin) != 1 {
		t.Fatalf("%s %+v", shape(all), all)
	}
	if err := e.job.Apart(e.ctx, []string{all[0].ID, all[0].ID}); !errors.Is(err, ErrNothing) {
		t.Errorf("one album apart from itself: %v", err)
	}
	if err := e.job.Apart(e.ctx, []string{all[0].ID, "gone"}); !errors.Is(err, ErrGone) {
		t.Errorf("one that left: %v", err)
	}
	if err := e.job.Apart(e.ctx, []string{all[0].ID, all[1].ID}); err != nil {
		t.Fatal(err)
	}
	if all = e.arrive(); shape(all) != "x+y z" || len(all[0].Akin) != 0 || len(all[1].Akin) != 0 {
		t.Errorf("%s %+v", shape(all), all)
	}
}

// Of three, two are said to be apart: whether the third belongs to one of
// them is still a question.
func TestTheThirdIsStillAskedAboutWhenTwoAreApart(t *testing.T) {
	e := newEnv(t)
	for n, version := range []string{"A", "B", "C"} {
		e.partWith(string(rune('x'+n)), n+1, map[string]string{"ALBUMVERSION": version})
	}
	all := e.arrive()
	if shape(all) != "x y z" || len(all[0].Akin) != 2 {
		t.Fatalf("%s %+v", shape(all), all)
	}
	if err := e.job.Apart(e.ctx, []string{all[0].ID, all[1].ID}); err != nil {
		t.Fatal(err)
	}
	all = e.arrive()
	if shape(all) != "x y z" || len(all[2].Akin) != 1 || len(all[0].Akin)+len(all[1].Akin) != 1 {
		t.Errorf("%s %+v", shape(all), all)
	}
}
