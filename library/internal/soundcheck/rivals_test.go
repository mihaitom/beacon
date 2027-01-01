package soundcheck

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/store"
)

func byID(songs []store.Rival, id string) store.Rival {
	return songs[slices.IndexFunc(songs, func(s store.Rival) bool { return s.ID == id })]
}

func TestWhoseTheTagsAreIsToldByTheLength(t *testing.T) {
	const differ, alike = 0.05, 0.5
	// Songs are 100 s long by their track.
	group := func(likeness float64, durations ...float64) []store.Rival {
		var out []store.Rival
		for i, d := range durations {
			one := store.Rival{ID: fmt.Sprint(i), Recording: "rec", Duration: d}
			for other := range durations {
				if other != i {
					one.Pairs = append(one.Pairs, store.RivalPair{Song: one.ID, Other: fmt.Sprint(other), Likeness: likeness})
				}
			}
			out = append(out, one)
		}
		return out
	}
	accepted := group(differ, 100, 140)
	accepted[1].Accepted = true
	neither := group(differ, 120, 140)
	neither[1].Accepted = true
	said := func(of int, durations ...float64) []store.Rival {
		songs := group(differ, durations...)
		songs[of].Accepted = true
		return songs
	}
	both := group(differ, 100, 140)
	both[0].Accepted, both[1].Accepted = true, true
	for name, c := range map[string]struct {
		group []store.Rival
		want  string
	}{
		"one fits":               {group(differ, 101, 140), "1 sure of 0"},
		"one of three fits":      {group(differ, 130, 99, 140), "0 sure of 1 2 sure of 1"},
		"both fit":               {group(differ, 100.5, 102.5), "0 1"},
		"hardly worse":           {group(differ, 102.8, 103.2), "0 1"},
		"none fits":              {group(differ, 120, 140), "0 1"},
		"nearly the same":        {group(alike, 100, 140), "1 of 0"},
		"somebody said so":       {accepted, ""},
		"said so, and none fits": {neither, "0 sure of 1"},
		// Those as long as their track are what they were before.
		"said so of a near one":           {said(1, 102.5, 104), "0"},
		"said so beside two that fit":     {said(2, 100, 101, 140), "0 1"},
		"said so of one without a length": {said(1, 100, 0), "0"},
		"somebody said so of both":        {both, ""},
	} {
		lengths := map[string]float64{}
		for _, song := range c.group {
			lengths[song.ID] = 100
		}
		got := ""
		for _, found := range whoseTags(c.group, lengths) {
			got += " " + found.ID
			if fit := math.Abs(byID(c.group, found.ID).Duration-100) <= fits; found.Asks == fit {
				t.Errorf("%s: asks about %s: %v", name, found.ID, found.Asks)
			}
			if found.Sure {
				got += " sure"
			}
			if found.Owner != "" {
				got += " of " + found.Owner
			}
		}
		if got != "" {
			got = got[1:]
		}
		if got != c.want {
			t.Errorf("%s: %q, not %q", name, got, c.want)
		}
	}
	if found := whoseTags(group(differ, 100, 140), nil); len(found) != 2 || found[0].Sure || found[1].Sure {
		t.Errorf("without a length: %+v", found)
	}
}

// rivals are songs tagged as one recording, each heard as a sound of its own.
func rivals(t *testing.T, durations map[string]float64) *env {
	e := newEnv(t)
	for title := range durations {
		e.song(title, store.SoundSame, title)
	}
	e.check(false)
	e.exec(`UPDATE song SET mbz_recording_id = 'REC', mbz_release_track_id = 'track'`)
	e.exec(`UPDATE song_sound SET acoustid = song_id, songs = '[{"id": "rec", "title": "Yesterday"}, {"id": "mix", "title": "Yesterday (mix)"}]'`)
	for title, d := range durations {
		e.exec(`UPDATE song SET duration = ? WHERE id = ?`, d, title)
		e.exec(`UPDATE song_sound SET duration = ? WHERE song_id = ?`, d, title)
	}
	e.exec(`UPDATE sound_check SET recording = 'REC', duration = (SELECT duration FROM song WHERE id = song_id)`)
	e.job.forget = func() {}
	e.job.likeness = func(context.Context, store.DuplicateCandidate, store.DuplicateCandidate) (float64, error) {
		return 0.05, nil
	}
	e.job.lengths = lengthOf(100)
	return e
}

type lengthOf float64

// Versions has another version for every one.
func (l lengthOf) Versions(_ context.Context, songs []importing.RivalSong) ([]string, error) {
	var out []string
	for _, s := range songs {
		out = append(out, s.ID)
	}
	return out, nil
}

// noVersion has one for those named alone.
type noVersion struct {
	lengthOf
	but   []string
	asked *[]importing.RivalSong
}

func (n noVersion) Versions(_ context.Context, songs []importing.RivalSong) ([]string, error) {
	if n.asked != nil {
		*n.asked = append(*n.asked, songs...)
	}
	return n.but, nil
}

func (l lengthOf) Lengths(_ context.Context, songs []importing.TaggedTrack) (map[string]float64, error) {
	if l == 0 {
		return nil, errors.New("MusicBrainz is away")
	}
	out := map[string]float64{}
	for _, s := range songs {
		if s.Recording == "rec" && s.Track == "track" {
			out[s.ID] = float64(l)
		}
	}
	return out, nil
}

func (e *env) listed() []string {
	e.Helper()
	songs, err := e.store.OtherSongs(e.Context(), 100)
	if err != nil {
		e.Fatal(err)
	}
	var out []string
	for _, s := range songs {
		if s.Rival == nil {
			e.Fatalf("%s without the other file", s.ID)
		}
		out = append(out, fmt.Sprintf("%s for %s sure=%v alike=%v", s.ID, s.Rival.ID, s.Rival.Sure, s.Rival.Alike))
	}
	slices.Sort(out)
	return out
}

func TestAFileWithTheTagsOfAnotherOneIsListed(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "Mix": 140})
	compared := 0
	e.job.likeness = func(context.Context, store.DuplicateCandidate, store.DuplicateCandidate) (float64, error) {
		compared++
		return 0.05, nil
	}
	e.job.findRivals(t.Context())
	want := []string{"Mix for Real sure=true alike=false"}
	if got := e.listed(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if st, _ := e.job.Status(t.Context()); st.Other != 1 {
		t.Errorf("%d counted", st.Other)
	}
	// The other one is no second file of it, though filed under the same song.
	heard := []store.HeardAs{{ID: "Mix", AcoustID: "Mix", Recordings: []string{"rec", "mix"}, Duration: 100}}
	if there, err := e.store.HeardThere(t.Context(), heard); err != nil || len(there) != 0 {
		t.Errorf("there: %v %v", there, err)
	}

	// Nor is what it sounds like to be trusted when its songs are sorted.
	if sounds, err := e.store.SoundsAsTagged(t.Context(), []string{"Real", "Mix"}); err != nil || len(sounds) != 1 || sounds["Real"].ID == "" {
		t.Errorf("as tagged: %v %v", sounds, err)
	}

	// Compared once, also after a restart.
	e.job.settled = false
	e.job.findRivals(t.Context())
	if compared != 1 || !slices.Equal(e.listed(), want) {
		t.Errorf("compared %d times: %v", compared, e.listed())
	}

	// Off the list with either file tagged anew, or the other one gone.
	for _, change := range []string{
		`UPDATE song SET mbz_recording_id = 'mix' WHERE id = 'Mix'`,
		`UPDATE song SET mbz_recording_id = 'mix' WHERE id = 'Real'`,
		`UPDATE song SET missing = 1 WHERE id = 'Real'`,
	} {
		e.exec(change)
		if got := e.listed(); len(got) != 0 {
			t.Errorf("%s: %v", change, got)
		}
		e.exec(`UPDATE song SET missing = 0, mbz_recording_id = 'REC'`)
	}

	// Its tags being right, they are not the other one's.
	if err := e.store.AcceptSound(t.Context(), []string{"Mix"}, true); err != nil {
		t.Fatal(err)
	}
	if got := e.listed(); len(got) != 0 {
		t.Errorf("accepted, and still %v", got)
	}
	e.job.findRivals(t.Context())
	// The other one is as long as its track, and stays the right one.
	if got := e.listed(); len(got) != 0 {
		t.Errorf("asked about the next: %v", got)
	}
	if _, _, versions := e.sounds(); len(versions) != 0 {
		t.Errorf("another version: %v", versions)
	}
	left := func() (out []string) {
		songs, err := e.store.LeftSounds(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range songs {
			out = append(out, s.ID)
		}
		return out
	}
	if n, _, _, _, err := e.store.TidySoundCount(t.Context(), 0); err != nil || n.Left != 1 || n.Open != 0 || n.Right+n.Fine != 1 {
		t.Errorf("counted %+v %v", n, err)
	}
	if got := left(); !slices.Equal(got, []string{"Mix"}) {
		t.Errorf("to be taken back: %v", got)
	}
	// Taken back it is there at once, and the right one off the list again.
	if err := e.store.AcceptSound(t.Context(), []string{"Mix"}, false); err != nil {
		t.Fatal(err)
	}
	if got := e.listed(); !slices.Contains(got, want[0]) || len(left()) != 0 {
		t.Errorf("taken back: %v, left %v", got, left())
	}
	e.job.findRivals(t.Context())
	if got := e.listed(); !slices.Equal(got, want) {
		t.Errorf("taken back: %v", got)
	}
}

func TestACopyOfTheOtherFileIsNoSecondOneOfTheSongEither(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "Mix": 140, "Copy": 100})
	// Never compared itself, as its tags name something else.
	e.exec(`UPDATE song SET mbz_recording_id = 'else' WHERE id = 'Copy'`)
	e.exec(`UPDATE sound_check SET recording = 'else' WHERE song_id = 'Copy'`)
	e.exec(`UPDATE song_sound SET acoustid = 'Real', songs = '[{"id": "rec", "title": "Yesterday"}]' WHERE song_id = 'Copy'`)
	heard := []store.HeardAs{{ID: "Mix", AcoustID: "Mix", Recordings: []string{"rec"}, Duration: 100}}
	there := func() (out []string) {
		found, err := e.store.HeardThere(t.Context(), heard)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range found["Mix"] {
			out = append(out, s.ID)
		}
		return out
	}
	if got := there(); !slices.Contains(got, "Copy") {
		t.Fatalf("before they were compared: %v", got)
	}
	e.job.findRivals(t.Context())
	if got := there(); len(got) != 0 {
		t.Errorf("there: %v", got)
	}
}

func TestTheFileTheTagsBelongToIsNamed(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "AMix": 140, "BMix": 150})
	e.job.findRivals(t.Context())
	if got := e.listed(); !slices.Equal(got, []string{"AMix for Real sure=true alike=false", "BMix for Real sure=true alike=false"}) {
		t.Error(got)
	}
	// Gone, they are nobody's that is known until they are looked at again.
	e.exec(`UPDATE song SET missing = 1 WHERE id = 'Real'`)
	if got := e.listed(); !slices.Equal(got, []string{"AMix for BMix sure=false alike=false", "BMix for AMix sure=false alike=false"}) {
		t.Error(got)
	}
}

func TestTagsSaidToBeRightStaySoWithOtherArtists(t *testing.T) {
	for change, stays := range map[string]bool{
		`artists = '[{"name": "A & B"}]'`:                       true,
		`artists = '[{"name": "A & B"}]', title = 'Tomorrow'`:   false,
		`artists = '[{"name": "A & B"}]', artist = 'C'`:         false,
		`mbz_recording_id = 'mix'`:                              false,
		`mbz_recording_id = 'rec', artists = '[{"name": "C"}]'`: true,
	} {
		for name, settle := range map[string]func(e *env) error{
			"by the recording": func(e *env) error { return e.store.SettleSounds(t.Context()) },
			"by the names": func(e *env) error {
				songs, err := e.store.SongsToHear(t.Context())
				if err != nil || len(songs) != 1 {
					return fmt.Errorf("%d songs, %v", len(songs), err)
				}
				return e.store.SaveVerdicts(t.Context(), []store.SoundCheck{{Song: songs[0], Verdict: store.SoundSame}})
			},
		} {
			e := rivals(t, map[string]float64{"Real": 100, "Mix": 140})
			e.job.findRivals(t.Context())
			if err := e.store.AcceptSound(t.Context(), []string{"Mix"}, true); err != nil {
				t.Fatal(err)
			}
			e.exec(`UPDATE song SET ` + change + ` WHERE id = 'Mix'`)
			if err := settle(e); err != nil {
				t.Fatal(name, err)
			}
			var accepted, judged bool
			if err := e.store.DB().QueryRow(`SELECT c.accepted, c.artists = s.artists AND c.title = s.title FROM sound_check c JOIN song s ON s.id = c.song_id
				WHERE s.id = 'Mix'`).Scan(&accepted, &judged); err != nil || !judged || accepted != stays {
				t.Errorf("%s, %s: accepted %v, judged %v, %v", change, name, accepted, judged, err)
			}
		}
	}
}

func TestAnUnreadableFileHoldsUpNoOther(t *testing.T) {
	songs := map[string]float64{"Real": 100, "Mix": 140}
	for i := range 6 {
		songs[fmt.Sprint("Broken", i)] = 150
	}
	e := rivals(t, songs)
	var tried atomic.Int32
	e.job.likeness = func(_ context.Context, a, b store.DuplicateCandidate) (float64, error) {
		tried.Add(1)
		if strings.Contains(a.ID+b.ID, "Broken") {
			return 0, errors.New("nothing to be decoded")
		}
		return 0.05, nil
	}
	e.job.findRivals(t.Context())
	want := []string{"Mix for Real sure=true alike=false"}
	if got := e.listed(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	e.exec(`UPDATE song SET duration = 90 WHERE id = 'Real'`)
	e.exec(`UPDATE song_sound SET duration = 90 WHERE song_id = 'Real'`)
	e.exec(`UPDATE sound_check SET duration = 90 WHERE song_id = 'Real'`)
	// Not tried over and over, and what is decided is still heeded.
	tried.Store(0)
	if err := e.store.AcceptSound(t.Context(), []string{"Mix"}, true); err != nil {
		t.Fatal(err)
	}
	e.job.findRivals(t.Context())
	if got := e.listed(); tried.Load() != 0 || !slices.Equal(got, []string{"Real for Mix sure=true alike=false"}) {
		t.Errorf("tried %d again, listed %v", tried.Load(), got)
	}
	for p := range e.job.unread {
		e.job.unread[p] = time.Now().Add(-2 * unreadFor)
	}
	e.job.findRivals(t.Context())
	if tried.Load() == 0 {
		t.Error("never tried again")
	}
}

func TestACheckThatStartsComesFirst(t *testing.T) {
	songs := map[string]float64{}
	for i := range 7 { // 21 pairs, all in one go
		songs[fmt.Sprint(i)] = 100
	}
	e := rivals(t, songs)
	var tried atomic.Int32
	e.job.likeness = func(context.Context, store.DuplicateCandidate, store.DuplicateCandidate) (float64, error) {
		tried.Add(1)
		e.job.mu.Lock()
		defer e.job.mu.Unlock()
		e.job.running = true
		return 0.05, nil
	}
	e.job.findRivals(t.Context())
	if n := tried.Load(); n == 0 || n > 2*fingerprintsAtOnce {
		t.Errorf("%d pairs compared beside a check", n)
	}
	if got := e.listed(); len(got) != 0 {
		t.Errorf("settled half way: %v", got)
	}
}

func TestSongsThatSoundTheSameAreNoRivals(t *testing.T) {
	for likeness, want := range map[float64]int{0.9: 0, 0.5: 1, -1: 0} {
		e := rivals(t, map[string]float64{"Real": 100, "Copy": 104})
		e.job.likeness = func(context.Context, store.DuplicateCandidate, store.DuplicateCandidate) (float64, error) {
			return likeness, nil
		}
		e.job.findRivals(t.Context())
		if got := e.listed(); len(got) != want {
			t.Errorf("%v: %v", likeness, got)
		}
		// On another release it may be mastered anew.
		e.exec(`UPDATE song SET mbz_release_track_id = id`)
		e.job.findRivals(t.Context())
		if got := e.listed(); len(got) != 0 {
			t.Errorf("%v on two releases: %v", likeness, got)
		}
	}
}

func TestRivalsAreLookedForAgainAfterAFailure(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "Mix": 140})
	away := true
	e.job.reachable = func(string) bool { return !away }
	e.job.findRivals(t.Context())
	if got := e.listed(); len(got) != 0 {
		t.Errorf("unread: %v", got)
	}
	away, e.job.lengths = false, lengthOf(0)
	e.job.findRivals(t.Context())
	if got := e.listed(); len(got) != 0 {
		t.Errorf("without a length: %v", got)
	}
	e.job.lengths = lengthOf(100)
	e.job.findRivals(t.Context())
	if got := e.listed(); len(got) != 1 {
		t.Errorf("in the end: %v", got)
	}
}

func (e *env) sounds() (n store.TidyCount, versions int, listed []string) {
	e.Helper()
	n, _, versions, _, err := e.store.TidySoundCount(e.Context(), 0)
	if err != nil {
		e.Fatal(err)
	}
	songs, err := e.store.OtherVersions(e.Context())
	if err != nil {
		e.Fatal(err)
	}
	for _, s := range songs {
		listed = append(listed, s.ID)
	}
	slices.Sort(listed)
	return n, versions, listed
}

func TestNobodyIsAskedWhereNothingBetterIsKnown(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "Mix": 140, "Edit": 80})
	var asked []importing.RivalSong
	e.job.lengths = noVersion{lengthOf(100), []string{"Edit"}, &asked}
	e.job.findRivals(t.Context())
	if got := e.listed(); !slices.Equal(got, []string{"Edit for Real sure=true alike=false"}) {
		t.Error(got)
	}
	if n, versions, listed := e.sounds(); n != (store.TidyCount{Open: 1, Fine: 1}) || versions != 1 || !slices.Equal(listed, []string{"Mix"}) {
		t.Errorf("counted %+v, versions %d: %v", n, versions, listed)
	}
	if st, _ := e.job.Status(t.Context()); st.Other != 1 {
		t.Errorf("%d counted", st.Other)
	}
	// The right one is not asked about, the others with all it takes.
	if len(asked) != 2 {
		t.Fatalf("asked about %+v", asked)
	}
	for _, s := range asked {
		if s.ID == "Real" || s.Title != s.ID || s.Artist == "" || s.Recording != "rec" || s.Duration == 0 || !strings.Contains(string(s.Sound.Songs), "mix") {
			t.Errorf("asked with %+v", s)
		}
	}
	// It is still no file of what its tags name.
	if sounds, err := e.store.SoundsAsTagged(t.Context(), []string{"Real", "Mix"}); err != nil || len(sounds) != 1 || sounds["Real"].ID == "" {
		t.Errorf("as tagged: %v %v", sounds, err)
	}
	heard := []store.HeardAs{{ID: "Edit", AcoustID: "Edit", Recordings: []string{"rec"}, Duration: 140}}
	if there, err := e.store.HeardThere(t.Context(), heard); err != nil || len(there) != 0 {
		t.Errorf("there: %v %v", there, err)
	}
	// One is known by now.
	e.job.settled, e.job.lengths = false, noVersion{lengthOf: 100, but: []string{"Mix"}}
	e.job.findRivals(t.Context())
	if got := e.listed(); !slices.Equal(got, []string{"Mix for Real sure=true alike=false"}) {
		t.Error(got)
	}
	if _, _, listed := e.sounds(); !slices.Equal(listed, []string{"Edit"}) {
		t.Errorf("no longer asked about: %v", listed)
	}
}

func TestNobodyIsAskedAboutSongsAsLongAsTheirTrack(t *testing.T) {
	e := rivals(t, map[string]float64{"One": 100, "Other": 102})
	e.job.findRivals(t.Context())
	if got := e.listed(); len(got) != 0 {
		t.Error(got)
	}
	if n, versions, listed := e.sounds(); n != (store.TidyCount{}) || versions != 2 || len(listed) != 2 {
		t.Errorf("counted %+v, versions %d: %v", n, versions, listed)
	}
	// Nor is anybody once one of them is said to be right.
	if err := e.store.AcceptSound(t.Context(), []string{"One"}, true); err != nil {
		t.Fatal(err)
	}
	e.job.findRivals(t.Context())
	if got := e.listed(); len(got) != 0 {
		t.Error(got)
	}
	if _, _, listed := e.sounds(); !slices.Equal(listed, []string{"Other"}) {
		t.Errorf("another version: %v", listed)
	}
}

func TestASongHeardAsAnotherOneIsAskedAboutWhateverWasFound(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "Mix": 140})
	e.job.lengths = noVersion{lengthOf: 100}
	e.job.findRivals(t.Context())
	if _, versions, _ := e.sounds(); versions != 1 {
		t.Fatalf("%d versions", versions)
	}
	e.exec(`UPDATE sound_check SET verdict = 'other' WHERE song_id = 'Mix'`)
	n, versions, listed := e.sounds()
	if n.Open != 1 || versions != 0 || len(listed) != 0 || len(e.listed()) != 1 {
		t.Errorf("counted %+v, versions %d: %v", n, versions, listed)
	}
}

func TestANewOneIsKeptApartWhileMusicBrainzIsAway(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "Mix": 140})
	e.job.lengths = awayFor{100}
	e.job.findRivals(t.Context())
	if got := e.listed(); !slices.Equal(got, []string{"Mix for Real sure=true alike=false"}) || e.job.settled {
		t.Errorf("%v, settled %v", got, e.job.settled)
	}
	// One that is known to have no better version is not asked about again.
	e.job.lengths = noVersion{lengthOf: 100}
	e.job.findRivals(t.Context())
	e.job.settled, e.job.lengths = false, awayFor{100}
	e.job.findRivals(t.Context())
	if got := e.listed(); len(got) != 0 {
		t.Errorf("asked about again: %v", got)
	}
}

func TestAnotherVersionMayBecomeKnownLater(t *testing.T) {
	for name, change := range map[string]func(e *env){
		"to AcoustID":    func(e *env) { e.exec(`UPDATE song_sound SET heard_at = heard_at + 60 WHERE song_id = 'Mix'`) },
		"to MusicBrainz": func(e *env) { e.job.settledAt = e.job.settledAt.Add(-settledFor) },
	} {
		e := rivals(t, map[string]float64{"Real": 100, "Mix": 140})
		e.job.lengths = noVersion{lengthOf: 100}
		e.job.findRivals(t.Context())
		e.job.lengths = noVersion{lengthOf: 100, but: []string{"Mix"}}
		e.job.findRivals(t.Context())
		if got := e.listed(); len(got) != 0 {
			t.Fatalf("%s: looked up with nothing new: %v", name, got)
		}
		change(e)
		e.job.findRivals(t.Context())
		if got := e.listed(); len(got) != 1 {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestAStartedCheckDoesNotWaitForMusicBrainz(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "Mix": 140})
	var asked []importing.RivalSong
	e.job.lengths = noVersion{lengthOf: 100, asked: &asked}
	groups, err := e.store.Rivals(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	e.job.running = true
	found := []store.RivalFound{{ID: "Mix", Recording: "rec", Asks: true}}
	if err := e.job.askWhereBetter(t.Context(), groups, found); !errors.Is(err, errStarted) || len(asked) != 0 {
		t.Errorf("%v, asked about %d", err, len(asked))
	}
}

func TestAllAreAskedAboutUntilMusicBrainzAnswers(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "Mix": 140})
	e.job.findRivals(t.Context())
	e.job.settled, e.job.lengths = false, awayFor{100}
	e.job.findRivals(t.Context())
	if got := e.listed(); len(got) != 1 || e.job.settled {
		t.Errorf("%v, settled %v", got, e.job.settled)
	}
}

// awayFor knows the lengths only.
type awayFor struct{ lengthOf }

func (awayFor) Versions(context.Context, []importing.RivalSong) ([]string, error) {
	return nil, errors.New("MusicBrainz is away")
}

func TestASongSomebodyChoseIsNotAskedAboutAgain(t *testing.T) {
	e := rivals(t, map[string]float64{"Real": 100, "Mix": 140})
	// Mix is a rival, Far sounds like another song.
	e.song("Far", store.SoundOther, "Far")
	e.check(false)
	e.exec(`UPDATE song SET mbz_release_track_id = 'track' WHERE id = 'Far'`)
	e.job.findRivals(t.Context())
	asked := func() (ids []string) {
		t.Helper()
		songs, err := e.store.OtherSongs(t.Context(), 9)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range songs {
			ids = append(ids, s.ID)
		}
		slices.Sort(ids)
		return ids
	}
	both := []string{"Far", "Mix"}
	if got := asked(); !slices.Equal(got, both) {
		t.Fatalf("asked about %v", got)
	}
	if n, _, _ := e.sounds(); n.Open != 2 {
		t.Fatalf("counted %+v before", n)
	}
	settle := func() {
		t.Helper()
		if err := e.store.SettleTracks(t.Context(), both); err != nil {
			t.Fatal(err)
		}
		e.job.settled = false
		e.job.findRivals(t.Context())
		if got := asked(); len(got) != 0 {
			t.Errorf("asked again about %v", got)
		}
	}
	settle()
	if n, versions, _ := e.sounds(); n.Right != 2 || n.Left != 0 || versions != 0 {
		t.Errorf("counted %+v, %d versions", n, versions)
	}
	// As another song it is a new question: tagged so, taken back, or with
	// another file in its place.
	for _, change := range [][2]string{
		{`mbz_release_track_id = 'other'`, `mbz_release_track_id = 'track'`},
		{`title = title || '!'`, `title = rtrim(title, '!')`},
		{`artist = artist || '!'`, `artist = rtrim(artist, '!')`},
		{`duration = duration + 5`, `duration = duration - 5`},
	} {
		e.exec(`UPDATE song SET ` + change[0] + ` WHERE id = 'Far'`)
		e.exec(`UPDATE sound_check SET title = s.title, artist = s.artist, duration = s.duration FROM song s WHERE s.id = song_id`)
		if got := asked(); !slices.Equal(got, []string{"Far"}) {
			t.Errorf("%s: asked about %v", change[0], got)
		}
		e.exec(`UPDATE song SET ` + change[1] + ` WHERE id = 'Far'`)
		e.exec(`UPDATE sound_check SET title = s.title, artist = s.artist, duration = s.duration FROM song s WHERE s.id = song_id`)
	}
	// Left as it is besides, and brought back.
	for _, leave := range []bool{true, false} {
		if err := e.store.AcceptSound(t.Context(), []string{"Far"}, leave); err != nil {
			t.Fatal(err)
		}
	}
	if got := asked(); !slices.Equal(got, []string{"Far"}) {
		t.Errorf("brought back: asked about %v", got)
	}
}

// Deezer and the iTunes Store have songs MusicBrainz does not know.
func TestASongOnAnAlbumOfAShopIsNotAskedAboutAgain(t *testing.T) {
	e := newEnv(t)
	for _, title := range []string{"Far", "Gone"} {
		e.song(title, store.SoundOther, title)
	}
	e.check(false)
	if got := e.others(); len(got) != 2 {
		t.Fatalf("asked about %v", got)
	}
	// Gone had its tags taken away, and is called by its file.
	e.exec(`UPDATE song SET untitled = 1 WHERE id = 'Gone'`)
	if err := e.store.SettleTracks(t.Context(), []string{"Far", "Gone"}); err != nil {
		t.Fatal(err)
	}
	if got := e.others(); len(got) != 1 || !strings.HasPrefix(got[0], "Gone") {
		t.Errorf("asked about %v", got)
	}
	// Another title is another question.
	e.exec(`UPDATE song SET title = 'Near' WHERE id = 'Far'`)
	e.ears.tagged["Near"] = store.SoundOther
	e.check(false)
	if got := e.others(); len(got) != 2 {
		t.Errorf("with another title asked about %v", got)
	}
}
