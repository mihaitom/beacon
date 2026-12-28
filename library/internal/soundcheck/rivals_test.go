package soundcheck

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/store"
)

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
	both := group(differ, 100, 140)
	both[0].Accepted, both[1].Accepted = true, true
	for name, c := range map[string]struct {
		group []store.Rival
		want  string
	}{
		"one fits":                 {group(differ, 101, 140), "1 sure"},
		"one of three fits":        {group(differ, 130, 99, 140), "0 sure 2 sure"},
		"both fit":                 {group(differ, 100.5, 102.5), "0 1"},
		"hardly worse":             {group(differ, 102.8, 103.2), "0 1"},
		"none fits":                {group(differ, 120, 140), "0 1"},
		"nearly the same":          {group(alike, 100, 140), "1"},
		"somebody said so":         {accepted, "0 sure"},
		"somebody said so of both": {both, ""},
	} {
		lengths := map[string]float64{}
		for _, song := range c.group {
			lengths[song.ID] = 100
		}
		got := ""
		for _, found := range whoseTags(c.group, lengths) {
			got += " " + found.ID
			if found.Sure {
				got += " sure"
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
	e.job.lengths = lengthOf(100)
	return e
}

type lengthOf float64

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
	if got := e.listed(); !slices.Equal(got, []string{"Real for Mix sure=true alike=false"}) {
		t.Error(got)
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
	var broken error = errors.New("the share is away")
	e.job.likeness = func(context.Context, store.DuplicateCandidate, store.DuplicateCandidate) (float64, error) {
		return 0, broken
	}
	e.job.findRivals(t.Context())
	if got := e.listed(); len(got) != 0 {
		t.Errorf("unread: %v", got)
	}
	broken, e.job.lengths = nil, lengthOf(0)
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
