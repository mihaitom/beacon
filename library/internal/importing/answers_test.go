package importing

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// kept is how many answers are in the database.
func (e *env) kept() int {
	e.t.Helper()
	all, err := e.store.ImportAnswers(e.ctx, time.Time{}, time.Time{})
	if err != nil {
		e.t.Fatal(err)
	}
	return len(all)
}

// found has MusicBrainz know every album.
func (e *env) found() {
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		m := matchOf(r, map[string][]string{"genre": {"Rock"}})
		m.Release = json.RawMessage(fmt.Sprintf(`{"id":"r-%[1]s","title":"%[1]s"}`, r.Files[0].Album))
		return m, nil
	}
}

func TestARestartAsksNothingAgain(t *testing.T) {
	e := newEnv(t)
	e.part("found", "Low Tide", 1, 2)
	e.part("unknown", "Nobody Has This", 1)
	e.partWith("x", 5, map[string]string{"ALBUM": "Parts", "ALBUMVERSION": "A"})
	e.partWith("y", 6, map[string]string{"ALBUM": "Parts", "ALBUMVERSION": "B"})
	e.partWith("p", 5, map[string]string{"ALBUM": "Apart", "ALBUMVERSION": "A"})
	e.partWith("q", 6, map[string]string{"ALBUM": "Apart", "ALBUMVERSION": "B"})
	// Of the same album as x and y by what is found only, and not one with them.
	e.partWith("z", 7, map[string]string{"ALBUM": "Other Name"})
	// One without asking, and two albums in a folder.
	e.part("s1", "Sure", 1)
	e.part("s2", "Sure", 2)
	e.part("two", "First", 1)
	e.partWith("two", 2, map[string]string{"ALBUM": "Second"})
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		album := r.Files[0].Album
		if r.Together && slices.ContainsFunc(r.Files, func(f MatchFile) bool { return f.Album == "Other Name" }) {
			return nil, nil
		}
		if album == "Nobody Has This" || (album == "Apart" && r.Together) {
			return nil, nil
		}
		m := matchOf(r, map[string][]string{"album": {album}, "albumartist": {"Dave"}, "genre": {"Rock"}})
		m.Joins = r.Together
		m.Release = json.RawMessage(fmt.Sprintf(`{"id":"r-%[1]s","releaseGroup":"g-%[1]s","title":"%[1]s"}`, strings.Replace(album, "Other Name", "Parts", 1)))
		return m, nil
	}
	before := e.arrive()
	if shape(before) != "found p q s1+s2 two two unknown x+y z" {
		t.Fatal(shape(before))
	}
	if len(before[len(before)-1].Akin) != 1 {
		t.Fatalf("%+v", before)
	}
	e.matcher.asked = nil
	for range 2 {
		e.restart()
		after := e.arrive()
		if len(e.matcher.asked) != 0 {
			t.Fatalf("asked %d times", len(e.matcher.asked))
		}
		if shape(after) != shape(before) {
			t.Fatal(shape(after))
		}
		for i, a := range after {
			b := before[i]
			if a.ID != b.ID || a.Matching != b.Matching || a.Revision != b.Revision || len(a.Akin) != len(b.Akin) || (a.Match == nil) != (b.Match == nil) {
				t.Errorf("%+v, was %+v", a, b)
			}
			if a.Match != nil && (!maps.Equal(a.Match.as, b.Match.as) || string(a.Match.Release) != string(b.Match.Release)) {
				t.Errorf("%s: %+v, was %+v", a.Name, a.Match, b.Match)
			}
		}
	}
	rows := e.kept()
	// And it is taken in with what was found.
	a := e.arrive()[0]
	e.take(Take{ID: a.ID, Revision: a.Revision, Matched: true})
	e.arrive()
	if n := e.kept(); n != rows-1 {
		t.Errorf("%d kept, of an album that left as well", n)
	}
}

func TestThatAnAlbumIsIncompleteIsKept(t *testing.T) {
	e := newEnv(t)
	e.part("few", "Low Tide", 1)
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		m := matchOf(r, map[string][]string{"genre": {"Rock"}})
		m.Clear, m.Incomplete = false, true
		return m, nil
	}
	for range 2 {
		if a := e.arrive(); len(a) != 1 || a[0].Match == nil || !a[0].Match.Incomplete {
			t.Fatalf("%+v", a)
		}
		e.restart()
	}
}

// What the judging may think differently of by now is asked for once more,
// and only that: here the doubtful alone, then all of them.
func TestAlbumsOfAnEarlierJudgingAreAskedForAgain(t *testing.T) {
	e := newEnv(t)
	for i, name := range []string{"Clear", "Incomplete", "Doubtful"} {
		e.part(name, name, i+1)
	}
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		m := matchOf(r, map[string][]string{"genre": {"Rock"}})
		m.Release = json.RawMessage(fmt.Sprintf(`{"id":"r-%[1]s","title":"%[1]s"}`, r.Files[0].Album))
		m.Clear, m.Incomplete = r.Files[0].Album == "Clear", r.Files[0].Album == "Incomplete"
		return m, nil
	}
	e.arrive()
	e.matcher.asked = nil
	e.restart()
	e.arrive()
	if len(e.matcher.asked) != 0 {
		t.Fatalf("%+v", e.matcher.asked)
	}
	for key, k := range e.job.matched {
		m := k.match
		if m.Judged = 0; m.Clear || m.Incomplete {
			m.Judged = Judging
		}
		e.job.keepAnswer(e.ctx, key, nil, m)
	}
	for range 2 {
		e.restart()
		e.arrive()
		if len(e.matcher.asked) != 1 || e.matcher.asked[0].Files[0].Album != "Doubtful" {
			t.Fatalf("%+v", e.matcher.asked)
		}
	}
	for key, k := range e.job.matched {
		m := k.match
		m.Judged = min(fewerDoubts, moreDoubts) - 1
		e.job.keepAnswer(e.ctx, key, nil, m)
	}
	e.matcher.asked = nil
	e.restart()
	e.arrive()
	if len(e.matcher.asked) != 3 {
		t.Fatalf("%+v", e.matcher.asked)
	}
}

func TestOnlyWhatChangedIsAskedForAfterARestart(t *testing.T) {
	e := newEnv(t)
	e.part("x", "One", 1)
	e.part("y", "Two", 1)
	e.found()
	e.arrive()
	e.part("y", "Two", 2)
	e.matcher.asked = nil
	e.restart()
	e.arrive()
	if len(e.matcher.asked) != 1 || e.matcher.asked[0].Files[0].Album != "Two" {
		t.Errorf("asked for %+v", e.matcher.asked)
	}
	if n := e.kept(); n != 2 {
		t.Errorf("%d kept", n)
	}
}

func TestNoAnswerIsNotKept(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.matcher.match = func(MatchRequest) (*Match, error) { return nil, os.ErrDeadlineExceeded }
	e.arrive()
	if n := e.kept(); n != 0 {
		t.Fatalf("%d kept", n)
	}
	e.found()
	e.restart()
	if a := e.only(); a.Matching != MatchFound {
		t.Errorf("%+v", a)
	}
}

func TestAnAlbumNobodyHadIsAskedForAgainInAWhile(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.only()
	e.found()
	e.now = e.now.Add(noneKept + time.Hour)
	e.restart()
	if a := e.only(); a.Matching != MatchFound {
		t.Errorf("%+v", a)
	}
}

func TestAnAlbumOnlyAShopHasIsAskedForAgainInAWhile(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		if !r.Shops {
			t.Error("the shops are not to be asked")
		}
		m := matchOf(r, map[string][]string{"genre": {"Rock"}})
		m.Release = json.RawMessage(`{"id":"deezer:1","source":"deezer"}`)
		return m, nil
	}
	if a := e.only(); a.Match.ReleaseID() != "deezer:1" {
		t.Fatalf("%+v", a)
	}
	e.found()
	e.restart()
	if a := e.only(); a.Match.ReleaseID() != "deezer:1" {
		t.Fatalf("%+v", a)
	}
	e.now = e.now.Add(noneKept + time.Hour)
	e.restart()
	if a := e.only(); a.Match.fromShop() {
		t.Errorf("%+v", a)
	}
}

// The week also ends while Beacon runs, and what is shown stays until there
// is another answer.
func TestWhatMayBeAddedIsAskedForAgainWithoutARestart(t *testing.T) {
	for name, first := range map[string]*Match{
		"none":     nil,
		"shop":     {Release: json.RawMessage(`{"id":"deezer:1","source":"deezer"}`)},
		"unlikely": {Release: json.RawMessage(`{"id":"single"}`), Unlikely: true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.album()
			e.matcher.match = func(MatchRequest) (*Match, error) { return first, nil }
			before := e.only()
			e.restart() // the week counts from the asking
			e.matcher.asked = nil
			if e.only(); len(e.matcher.asked) != 0 {
				t.Fatal("asked again at once")
			}
			e.now = e.now.Add(noneKept + time.Hour)
			e.matcher.match = func(MatchRequest) (*Match, error) { return nil, errors.New("away") }
			if a := e.only(); len(e.matcher.asked) != 1 || a.Matching != before.Matching || a.Revision != before.Revision {
				t.Fatalf("asked %d times, %+v", len(e.matcher.asked), a)
			}
			e.found()
			e.now = e.now.Add(askAgain + time.Minute)
			if a := e.only(); a.Match == nil || a.Match.ReleaseID() != "r-Low Tide" {
				t.Fatalf("%+v", a)
			}
			e.matcher.asked = nil
			e.now = e.now.Add(noneKept + time.Hour)
			if e.only(); len(e.matcher.asked) != 0 {
				t.Error("a sure one was asked for again")
			}
		})
	}
}

func TestAShopIsNotAskedAgainAboutAnAlbumItHas(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		m := matchOf(r, map[string][]string{"genre": {"Rock"}})
		m.Clear = false
		m.Release = json.RawMessage(`{"id":"deezer:1","source":"deezer"}`)
		return m, nil
	}
	e.only()
	for i, other := range []*Match{nil, {Release: json.RawMessage(`{"id":"single"}`), Unlikely: true}} {
		e.matcher.match = func(MatchRequest) (*Match, error) { return other, nil }
		e.matcher.asked = nil
		e.now = e.now.Add(noneKept + time.Hour)
		if i == 1 {
			e.restart()
		}
		a := e.only()
		if len(e.matcher.asked) != 1 || !e.matcher.asked[0].ShopFound || a.Match.ReleaseID() != "deezer:1" {
			t.Fatalf("%+v, asked %+v", a, e.matcher.asked)
		}
	}
	// The week begins anew.
	e.matcher.asked = nil
	e.restart()
	if e.only(); len(e.matcher.asked) != 0 {
		t.Error("asked again at once")
	}
}

func TestWhatWasFoundWithAShopAwayIsNotKept(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		m := matchOf(r, map[string][]string{"genre": {"Rock"}})
		m.Clear = false
		return m, ErrShopsAway
	}
	if a := e.only(); a.Matching != MatchFound || e.kept() != 0 {
		t.Fatalf("%+v, %d kept", a, e.kept())
	}
	e.found()
	e.now = e.now.Add(askShopsAgain + time.Minute)
	if a := e.only(); a.Match.ReleaseID() != "r-Low Tide" || e.kept() != 1 {
		t.Fatalf("%+v, %d kept", a, e.kept())
	}
}

func TestADoubtfulMatchFromBeforeTheShopsIsAskedForOnceMore(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		m := matchOf(r, map[string][]string{"genre": {"Rock"}})
		m.Clear = false
		return m, nil
	}
	e.only()
	for key, k := range e.job.matched {
		k.match.Shops = false
		e.job.keepAnswer(e.ctx, key, nil, k.match)
	}
	e.matcher.asked = nil
	for range 2 {
		e.restart()
		e.only()
	}
	if len(e.matcher.asked) != 1 {
		t.Errorf("asked %d times", len(e.matcher.asked))
	}
}

func TestAMatchLeavesNothingOfAnotherArtist(t *testing.T) {
	const id = "0000000a-0000-4000-8000-00000000000a"
	s := &song{}
	s.ID, s.Locked = "s", "read_only" // it has no file to be described by
	s.Fields = map[string][]string{"artist": {"Jay-Z"}, "artistsort": {"Z"}, "mb_artist": {id}, "albumartist": {"Gull"},
		"mb_albumartist": {id}, "albumartistsort": {"Gull"}, "title": {"One"}, "mb_recording": {id}, "mb_release": {id}, "compilation": {"1"}}
	m := &Match{Release: json.RawMessage(`{"id":"deezer:1","source":"deezer"}`), Fields: map[string]map[string][]string{
		"s": {"artist": {"JAY Z"}, "albumartist": {"Piers"}, "title": {"One"}}}}
	check := func(want ...string) {
		t.Helper()
		m.as = nil
		m.describe([]*song{s})
		var gone []string
		for field, values := range m.fieldsOf(s) {
			if len(values) == 0 {
				gone = append(gone, field)
			}
		}
		if slices.Sort(gone); !slices.Equal(gone, want) {
			t.Errorf("%v, want %v", gone, want)
		}
	}
	check("albumartistsort", "compilation", "mb_albumartist", "mb_release")
	m.Release = json.RawMessage(`{"id":"r1"}`)
	m.Fields["s"]["mb_release"], m.Fields["s"]["mb_albumartist"] = []string{"r1"}, []string{"a1"}
	check("albumartistsort", "compilation")
	s.Fields["barcode"], s.Fields["label"], s.Fields["date"] = []string{"123"}, []string{"Old"}, []string{"1999"}
	check("albumartistsort", "barcode", "compilation", "label")
	s.Fields["mb_release"] = []string{"r1"}
	check("albumartistsort", "compilation")
}

// A share that is not mounted shows an empty folder.
func TestAnswersOutlastAShareThatIsAway(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.found()
	e.only()
	away := e.in + "-away"
	if err := os.Rename(e.in, away); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e.in, 0o755); err != nil {
		t.Fatal(err)
	}
	e.restart()
	e.arrive()
	if err := os.Remove(e.in); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(away, e.in); err != nil {
		t.Fatal(err)
	}
	e.matcher.asked = nil
	if a := e.only(); a.Matching != MatchFound || len(e.matcher.asked) != 0 {
		t.Errorf("%+v, asked %d times", a, len(e.matcher.asked))
	}
}

// Nor does one that drops out while the songs are read.
func TestAnswersOutlastAFileThatCannotBeRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	e := newEnv(t)
	testmusic.Write(t, e.in, "drop/one.flac", tagged("One", "A", "Low Tide", 1, "1999"))
	e.part("other", "Other", 1)
	e.found()
	e.arrive()
	song := filepath.Join(e.in, "drop/one.flac")
	os.Chmod(song, 0)
	e.restart()
	e.arrive()
	os.Chmod(song, 0o644)
	e.matcher.asked = nil
	e.now = e.now.Add(askAgain + time.Minute)
	e.arrive()
	if len(e.matcher.asked) != 0 {
		t.Errorf("asked %d times", len(e.matcher.asked))
	}
}

// A shop has no ids: with the barcode of the files it is the release they
// name all the same.
func TestAShopsMatchIsTheReleaseItsBarcodeSays(t *testing.T) {
	with := func(change map[string][]string) map[string][]string {
		out := map[string][]string{"title": {"One"}, "barcode": {"0111"}, "mb_release": {"r1"}, "mb_releasetrack": {"t1"},
			"mb_releasegroup": {"g1"}, "label": {"Old"}}
		maps.Copy(out, change)
		return out
	}
	noCode := map[string][]string{"barcode": nil}
	for name, c := range map[string]struct {
		songs []map[string][]string
		match map[string][]string
		want  string
	}{
		"the same":         {[]map[string][]string{with(nil)}, nil, "[r1 t1 Old]"},
		"another song":     {[]map[string][]string{with(map[string][]string{"title": {"Two"}})}, nil, "[r1 - Old]"},
		"one without code": {[]map[string][]string{with(noCode), with(nil)}, nil, "[r1 t1 Old]"},
		"one without ids":  {[]map[string][]string{{"title": {"One"}, "label": {"Old"}}, with(nil)}, nil, "[r1 - Old]"},
		"no code":          {[]map[string][]string{with(noCode)}, nil, "[- - -]"},
		"another code":     {[]map[string][]string{with(nil), with(map[string][]string{"barcode": {"222"}})}, nil, "[- - -]"},
		"two releases":     {[]map[string][]string{with(nil), with(map[string][]string{"mb_release": {"r2"}})}, nil, "[- - -]"},
		"ids of its own":   {[]map[string][]string{with(nil)}, map[string][]string{"mb_release": {"r3"}}, "[r3 - -]"},
	} {
		m := &Match{Fields: map[string]map[string][]string{}}
		var songs []*song
		for i, has := range c.songs {
			s := &song{}
			s.ID, s.Fields, s.Locked = string(rune('a'+i)), has, "read_only" // without a file
			songs = append(songs, s)
			m.Fields[s.ID] = map[string][]string{"title": {"One"}, "barcode": {"111"}}
			maps.Copy(m.Fields[s.ID], c.match)
		}
		m.describe(songs)
		then := maps.Clone(c.songs[0])
		maps.Copy(then, m.fieldsOf(songs[0]))
		var got []string
		for _, field := range []string{"mb_release", "mb_releasetrack", "label"} {
			got = append(got, cmp.Or(one(then, field), "-"))
		}
		if fmt.Sprint(got) != c.want {
			t.Errorf("%s: %v, not %s", name, got, c.want)
		}
	}
}
