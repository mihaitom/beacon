package tagbulk

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/mihaitom/beacon/library/internal/importing"
)

// listening is musicbrainz with AcoustID beside it.
type listening struct {
	*musicbrainz
	heard []importing.SongSound
	// knows: AcoustID has something under the ids files name.
	knows bool
	err   error
}

const oldSound, newSound = "191a993d-fa2b-4bab-b6ac-008e7272f4f3", "5246588e-2a56-4e3b-b407-2c8553eb83a3"

func (l *listening) Listen(_ context.Context, songs []importing.SongSound) (map[string]importing.Sound, error) {
	if l.err != nil {
		return nil, l.err
	}
	l.heard = append(l.heard, songs...)
	out := map[string]importing.Sound{}
	for _, s := range songs {
		sound := importing.Sound{ID: newSound, Sure: true, Songs: json.RawMessage(`[]`)}
		if s.AcoustID != "" {
			if sound.ID = s.AcoustID; !l.knows {
				sound = importing.Sound{Songs: json.RawMessage(`[]`)}
			}
		}
		out[s.ID] = sound
	}
	return out, nil
}

// known and fresh are how many songs were looked up by either way.
func (l *listening) count() (known, fresh int) {
	for _, s := range l.heard {
		if s.AcoustID != "" {
			known++
		}
		if s.Fingerprint != "" {
			fresh++
		}
	}
	return known, fresh
}

// listensWith: songs as short as these have no fingerprint of their own.
func (e *env) listensWith(l *listening) {
	e.job.matcher = l
	e.job.fingerprint = func(_ context.Context, path string) (string, error) { return "AQ" + path, nil }
}

// listen has an album of two songs searched for, of which one names its
// AcoustID.
func (e *env) listen(l *listening, how string) {
	e.t.Helper()
	l.musicbrainz = e.mb
	e.listensWith(l)
	e.album("One", map[string][]string{"ACOUSTID_ID": {oldSound}}, nil)
	e.scan()
	if e.mb.match["One"] == nil {
		e.mb.match["One"] = says("r1", year)
	}
	all, err := e.store.AlbumGaps(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.job.Search(e.ctx, all, how); err != nil {
		e.t.Fatal(err)
	}
	e.work()
}

func TestSongsAreHeardAsTheRunWasAskedTo(t *testing.T) {
	for _, c := range []struct {
		how          string
		knows        bool
		known, fresh int
		sounds       []string
	}{
		{"", true, 0, 0, nil},
		{ListenKnown, true, 1, 1, []string{oldSound, newSound}},
		// An id AcoustID no longer has says nothing about the song.
		{ListenKnown, false, 1, 2, []string{newSound, newSound}},
		{ListenAll, true, 0, 2, []string{newSound, newSound}},
	} {
		e, l := newEnv(t), &listening{knows: c.knows}
		e.listen(l, c.how)
		if known, fresh := l.count(); known != c.known || fresh != c.fresh {
			t.Errorf("%q: %d known, %d fresh", c.how, known, fresh)
		}
		if len(e.mb.asked) != 1 || len(e.mb.asked[0].Sounds) != len(c.sounds) {
			t.Fatalf("%q: %+v", c.how, e.mb.asked)
		}
		for i, want := range c.sounds {
			if got := e.mb.asked[0].Sounds[e.mb.asked[0].Files[i].ID].ID; got != want {
				t.Errorf("%q: song %d is %s", c.how, i, got)
			}
		}
	}
}

// The AcoustIDs of another album's files are as wrong as their other tags.
func TestAcoustIDsAreNotTrustedWhereTheLengthsAreOthers(t *testing.T) {
	e, l := newEnv(t), &listening{knows: true}
	e.mb.match["One"] = func(r importing.MatchRequest) (*importing.Match, error) {
		m, err := says("r1", year)(r)
		m.Clear, m.Doubts = false, []importing.Doubt{{Kind: importing.DoubtLengths, Have: 2, Of: 2}}
		return m, err
	}
	e.listen(l, ListenKnown)
	if known, fresh := l.count(); known != 1 || fresh != 2 {
		t.Errorf("%d known, %d fresh", known, fresh)
	}
	if len(e.mb.asked) != 2 {
		t.Fatalf("%+v", e.mb.asked)
	}
	for _, s := range e.mb.asked[1].Sounds {
		if s.ID != newSound {
			t.Errorf("still by the old id: %+v", e.mb.asked[1].Sounds)
		}
	}
	if first := e.mb.asked[0]; first.Sounds[first.Files[0].ID].ID != oldSound {
		t.Errorf("the first question changed afterwards: %+v", first.Sounds)
	}
}

func TestWithoutAKeyTheSearchStopsAndSaysWhy(t *testing.T) {
	e, l := newEnv(t), &listening{err: importing.ErrSoundKey}
	e.listen(l, ListenAll)
	e.is("One", Waiting, "")
	if r := e.run(); r.State != RunStopped || !r.KeyNeeded || r.Listen != ListenAll {
		t.Fatalf("%+v", r)
	}
	// The choice outlives a restart, and with a key it goes on.
	l.err = nil
	e.restart()
	e.listensWith(l)
	if err := e.job.Resume(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.run().KeyNeeded {
		t.Error("still said")
	}
	e.work()
	e.is("One", Found, "")
	if _, fresh := l.count(); fresh != 2 {
		t.Errorf("%d heard", fresh)
	}
}

func TestAnAlbumWaitsWhileAcoustIDIsAway(t *testing.T) {
	e, l := newEnv(t), &listening{err: errors.New("away")}
	e.listen(l, ListenAll)
	e.is("One", Unavailable, "")
	if r := e.run(); r.State != RunSearching || r.KeyNeeded {
		t.Errorf("%+v", r)
	}
}

func TestTheAcoustIDIsWrittenAndFillsInOnlyWhereMissing(t *testing.T) {
	e, l := newEnv(t), &listening{knows: true}
	e.mb.match["One"] = says("r1", map[string][]string{"acoustid": {newSound}})
	e.listen(l, ListenAll)
	if a := e.of("One"); a.Missing.Songs != 1 || a.All.Songs != 2 {
		t.Fatalf("%+v", a)
	}
	e.write(Missing, "One")
	e.work()
	songs, err := e.tags.Read(e.ctx, nil, []string{e.of("One").ID})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range songs {
		got = append(got, s.Fields["acoustid"]...)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{oldSound, newSound}) {
		t.Errorf("%v", got)
	}
}

// What was heard once is used by every run, but the one that hears all anew.
func TestSongsHeardBeforeAreNotHeardAgain(t *testing.T) {
	for how, fresh := range map[string]int{"": 0, ListenKnown: 0, ListenAll: 2} {
		e, l := newEnv(t), &listening{knows: true}
		e.listen(l, ListenAll)
		l.heard, e.mb.asked = nil, nil
		all, err := e.store.AlbumGaps(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.job.Search(e.ctx, all, how); err != nil {
			t.Fatal(err)
		}
		e.work()
		if known, n := l.count(); known != 0 || n != fresh {
			t.Errorf("%q: %d known, %d fresh", how, known, n)
		}
		if len(e.mb.asked) != 1 || len(e.mb.asked[0].Sounds) != 2 {
			t.Fatalf("%q: %+v", how, e.mb.asked)
		}
		for _, s := range e.mb.asked[0].Sounds {
			if s.ID != newSound || !s.Sure {
				t.Errorf("%q: %+v", how, s)
			}
		}
	}
}
