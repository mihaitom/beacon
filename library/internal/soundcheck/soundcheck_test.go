package soundcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/store"
)

// acoustid stands in for connect: it hears "Yesterday" in every song and says
// what `tagged` has for its title.
type acoustid struct {
	importing.Matcher
	mu     sync.Mutex
	tagged map[string]string
	asked  []importing.SongSound
	// answer is called before each answer, and may refuse it.
	answer func(n int) error
	calls  int
	// refuses is a title every question with it fails over.
	refuses string
	// probed is what is said to a question about nobody.
	probed error
	// unjudged is why songs are not judged by what was heard before.
	unjudged error
	judged   int
}

func (a *acoustid) Judge(_ context.Context, songs []importing.HeardSong) (map[string]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]string{}
	for _, s := range songs {
		if !s.Sound.Sure || len(s.Sound.Songs) == 0 {
			return nil, errors.New("nothing was heard in it")
		}
		out[s.ID] = a.tagged[s.Title]
		a.judged++
	}
	return out, a.unjudged
}

func (a *acoustid) Listen(_ context.Context, songs []importing.SongSound) (map[string]importing.Sound, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if songs[0].Fingerprint == "" {
		return nil, a.probed
	}
	a.calls++
	for _, s := range songs {
		if a.refuses != "" && s.Title == a.refuses {
			return nil, errors.New("it stumbles over that one")
		}
	}
	if a.answer != nil {
		if err := a.answer(a.calls); err != nil {
			return nil, err
		}
	}
	out := map[string]importing.Sound{}
	for _, s := range songs {
		a.asked = append(a.asked, s)
		sound := importing.Sound{ID: "x", Sure: true, Tagged: a.tagged[s.Title], Songs: json.RawMessage(
			`[{"title": ""}, {"title": "Yesterday", "artists": [{"name": "A"}, {"name": "B"}]}, {"title": "No", "artists": []}]`)}
		if s.Title == "Rare" {
			sound = importing.Sound{Songs: json.RawMessage(`[]`)}
		}
		out[s.ID] = sound
	}
	return out, nil
}

func (a *acoustid) titles() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, s := range a.asked {
		out = append(out, s.Title)
	}
	slices.Sort(out)
	a.asked = nil
	return out
}

type env struct {
	*testing.T
	store *store.Store
	root  string
	ears  *acoustid
	job   *Job
}

func newEnv(t *testing.T) *env {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{T: t, store: st, root: t.TempDir(), ears: &acoustid{tagged: map[string]string{}}}
	if _, err := st.EnsureLibrary(ctx, "Music", e.root); err != nil {
		t.Fatal(err)
	}
	e.job = e.newJob()
	return e
}

func (e *env) newJob() *Job {
	j := New(e.store, e.ears, slog.New(slog.NewTextHandler(io.Discard, nil)))
	j.patience = time.Millisecond
	j.able = func() bool { return true }
	j.fingerprint = func(_ context.Context, path string) (string, error) {
		body, err := os.ReadFile(path)
		if string(body) == "short" {
			err = duplicates.ErrTooShort
		}
		if err == nil && len(body) == 0 {
			err = errors.New("nothing to be heard")
		}
		return string(body), err
	}
	return j
}

// song is one tagged so, whose file holds sound; "" for a broken one.
func (e *env) song(title, verdict, sound string) string {
	e.Helper()
	e.ears.tagged[title] = verdict
	if err := os.WriteFile(filepath.Join(e.root, title), []byte(sound), 0o600); err != nil {
		e.Fatal(err)
	}
	e.exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, artist, artists, created_at, updated_at, duration)
		VALUES (?, 1, ?, 1, 1, ?, '', 'A & B', '[{"name": "A"}, {"name": "B"}]', 0, 0, 100)`, title, title, title)
	return title
}

func (e *env) exec(query string, args ...any) {
	e.Helper()
	if _, err := e.store.DB().Exec(query, args...); err != nil {
		e.Fatal(err)
	}
}

// run lets a job work until it rests.
func (e *env) run(j *Job) Status {
	e.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); j.Run(ctx) }()
	defer func() { cancel(); <-done }()
	return e.until(j, func(s Status) bool { return !s.Running })
}

func (e *env) until(j *Job, is func(Status) bool) Status {
	e.Helper()
	for range 5000 {
		st, err := j.Status(context.Background())
		if err != nil {
			e.Fatal(err)
		}
		if is(st) {
			return st
		}
		time.Sleep(time.Millisecond)
	}
	e.Fatal("it did not come to that")
	return Status{}
}

func (e *env) check(again bool) Status {
	e.Helper()
	if err := e.job.Start(context.Background(), again); err != nil {
		e.Fatal(err)
	}
	return e.run(e.job)
}

func (e *env) others() []string {
	e.Helper()
	songs, err := e.store.OtherSongs(context.Background(), 100)
	if err != nil {
		e.Fatal(err)
	}
	var out []string
	for _, s := range songs {
		out = append(out, s.Title+" is "+s.HeardTitle+" by "+s.HeardArtist)
	}
	return out
}

func TestEverySongIsHeldAgainstItsTags(t *testing.T) {
	e := newEnv(t)
	e.song("Right", "same", "a")
	e.song("Wrong", "other", "b")
	e.song("Rare", "", "c")
	e.song("Doubtful", "", "d")
	e.song("Broken", "same", "")
	st := e.check(false)
	if want := (store.SoundCounts{Songs: 5, Checked: 5, Other: 1, Unknown: 1, Unreadable: 1}); st.SoundCounts != want {
		t.Errorf("%+v", st)
	}
	if got := e.others(); !slices.Equal(got, []string{"Wrong is Yesterday by A, B"}) {
		t.Error(got)
	}
	for _, s := range e.ears.asked {
		if s.AcoustID != "" || s.Fingerprint == "" || s.Artist != "A; B" || s.Duration != 100 {
			t.Errorf("asked with %+v", s)
		}
	}
}

func TestWhatWasChosenForASongIsKeptUntilItIsTaggedAnew(t *testing.T) {
	e := newEnv(t)
	e.song("Wrong", "other", "b")
	e.check(false)
	chosen := func() string {
		songs, err := e.store.OtherSongs(t.Context(), 10)
		if err != nil || len(songs) != 1 {
			t.Fatal(songs, err)
		}
		return string(songs[0].Choice)
	}
	if got := chosen(); got != "" {
		t.Errorf("at first %q", got)
	}
	if err := e.store.ChooseForSound(t.Context(), "Wrong", `{"kind":"clear"}`); err != nil {
		t.Fatal(err)
	}
	e.check(true)
	if got := chosen(); got != `{"kind":"clear"}` {
		t.Errorf("heard again: %q", got)
	}
	e.ears.tagged["Still wrong"] = "other"
	e.exec(`UPDATE song SET title = 'Still wrong' WHERE id = 'Wrong'`)
	e.check(false)
	if got := chosen(); got != "" {
		t.Errorf("with other tags: %q", got)
	}
}

func TestOnlyNewAndChangedSongsAreHeardTheNextTime(t *testing.T) {
	e := newEnv(t)
	for _, title := range []string{"One", "Two", "Three", "Four"} {
		e.song(title, "same", title)
	}
	e.check(false)
	e.ears.titles()
	e.song("New", "same", "new")
	// Measured: written, and still the same song.
	e.exec(`UPDATE song SET mtime = 9, size = 9 WHERE id = 'One'`)
	e.exec(`UPDATE song SET title = 'Two B' WHERE id = 'Two'`)
	e.exec(`UPDATE song SET duration = 300 WHERE id = 'Three'`)
	e.exec(`UPDATE song SET artist = 'C' WHERE id = 'Four'`)
	if st, _ := e.job.Status(t.Context()); st.Checked != 3 {
		t.Errorf("%d still hold", st.Checked)
	}
	e.check(false)
	if got := e.ears.titles(); !slices.Equal(got, []string{"New", "Three"}) {
		t.Error(got)
	}
	e.check(true)
	if got := e.ears.titles(); len(got) != 5 {
		t.Errorf("not all anew: %v", got)
	}
}

func TestASongTaggedAsWhatWasHeardIsNotHeardAgain(t *testing.T) {
	e := newEnv(t)
	for _, title := range []string{"Right now", "Another one", "Unsure", "Longer", "Nameless"} {
		e.song(title, store.SoundOther, "x")
	}
	e.check(false)
	e.ears.titles()
	e.ears.unjudged = errors.New("connect is away")
	e.exec(`UPDATE song_sound SET songs = '[{"id": "rec-1", "title": "Yesterday"}]'`)
	e.exec(`UPDATE song_sound SET sure = 0 WHERE song_id = 'Unsure'`)
	e.exec(`UPDATE sound_check SET choice = '{}', accepted = 1 WHERE song_id = 'Right now'`)
	e.exec(`UPDATE song SET title = 'New ' || title, mbz_recording_id = 'REC-1'`)
	e.exec(`UPDATE song SET mbz_recording_id = 'rec-2' WHERE id = 'Another one'`)
	e.exec(`UPDATE song SET duration = 160 WHERE id = 'Longer'`)
	e.exec(`UPDATE song SET untitled = 1 WHERE id = 'Nameless'`)

	status, err := e.job.Status(t.Context())
	if err != nil || status.Checked != 1 || status.Other != 0 {
		t.Fatalf("%+v %v", status, err)
	}
	var verdict, choice string
	var accepted bool
	if err := e.store.DB().QueryRow(`SELECT verdict, choice, accepted FROM sound_check WHERE song_id = 'Right now'`).
		Scan(&verdict, &choice, &accepted); err != nil || verdict != store.SoundSame || choice != "" || accepted {
		t.Errorf("%s %q %v %v", verdict, choice, accepted, err)
	}
	e.check(false)
	if got := e.ears.titles(); slices.Contains(got, "New Right now") || len(got) != 4 {
		t.Errorf("heard again: %v", got)
	}
	// Asked for everything, it is heard like the others.
	e.check(true)
	if got := e.ears.titles(); len(got) != 5 {
		t.Errorf("heard: %v", got)
	}
}

func TestSongsTaggedAnewAreJudgedByWhatWasHeard(t *testing.T) {
	e := newEnv(t)
	for _, title := range []string{"Same", "Other", "Longer", "Anew", "Rare", "Unsure"} {
		e.song(title, store.SoundSame, "x")
	}
	e.ears.tagged["Unsure"] = ""
	e.check(false)
	e.ears.titles()
	e.exec(`UPDATE song_sound SET sure = 0 WHERE song_id = 'Unsure'`)
	e.exec(`UPDATE song SET title = 'New ' || title, mbz_recording_id = 'not heard'`)
	e.exec(`UPDATE song SET duration = 160 WHERE id = 'Longer'`)
	e.exec(`UPDATE sound_check SET again = 1 WHERE song_id = 'Anew'`)
	e.ears.tagged["New Same"], e.ears.tagged["New Other"] = store.SoundSame, store.SoundOther

	e.ears.unjudged = errors.New("connect is away")
	if st, _ := e.job.Status(t.Context()); st.Checked != 2 || st.Unknown != 1 {
		t.Errorf("with connect away: %+v", st)
	}
	e.ears.unjudged = nil
	st := e.until(e.job, func(s Status) bool { return s.Checked == 4 })
	if got := e.others(); st.Unknown != 1 || !slices.Equal(got, []string{"New Other is Yesterday by A, B"}) {
		t.Errorf("%+v, others %v", st, got)
	}
	e.check(false)
	if got := e.ears.titles(); !slices.Equal(got, []string{"New Anew", "New Longer"}) {
		t.Errorf("heard again: %v", got)
	}
}

func TestSongsTaggedAnewAreJudgedWithNobodyAsking(t *testing.T) {
	e := newEnv(t)
	e.song("Old", store.SoundSame, "x")
	e.check(false)
	e.ears.tagged["New"] = store.SoundSame
	e.exec(`UPDATE song SET title = 'New'`)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.job.Run(ctx) }()
	defer func() { stop(); <-done }()
	for range 5000 {
		if n, _ := e.store.SoundCounts(t.Context()); n.Checked == 1 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Error("still waiting")
}

func TestAnAcceptedSongStaysOffTheListUntilItIsAnother(t *testing.T) {
	e := newEnv(t)
	e.song("Wrong", "other", "a")
	e.check(false)
	if err := e.store.AcceptSound(t.Context(), []string{"Wrong"}, true); err != nil {
		t.Fatal(err)
	}
	e.check(true)
	if got := e.others(); got != nil {
		t.Errorf("listed again: %v", got)
	}
	e.ears.tagged["Wrong too"] = "other"
	e.exec(`UPDATE song SET title = 'Wrong too'`)
	e.check(false)
	if got := e.others(); len(got) != 1 {
		t.Errorf("with other tags: %v", got)
	}
}

func TestACheckGoesOnAfterARestart(t *testing.T) {
	e := newEnv(t)
	for i := range atOnce + 1 {
		e.song(fmt.Sprintf("S%02d", i), "same", "x")
	}
	// The service stops while the second batch is asked about.
	ctx, stop := context.WithCancel(t.Context())
	e.ears.answer = func(n int) error {
		if n == 2 {
			stop()
			return errors.New("cut off")
		}
		return nil
	}
	if err := e.job.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	e.job.Run(ctx)
	if got := e.ears.titles(); len(got) != atOnce {
		t.Fatalf("%d before the restart", len(got))
	}
	again, cancel := context.WithCancel(t.Context())
	done, j := make(chan struct{}), e.newJob()
	go func() { defer close(done); j.Run(again) }()
	e.until(j, func(s Status) bool { return !s.Running && s.Checked == atOnce+1 })
	cancel()
	<-done
	if got := e.ears.titles(); len(got) != 1 {
		t.Errorf("heard again: %v", got)
	}
	// Through, so the next restart begins nothing.
	if on, _ := e.store.SoundCheckRunning(t.Context()); on {
		t.Error("still to go on")
	}
}

func TestAStoppedCheckNeverWaitsToGoOn(t *testing.T) {
	e := newEnv(t)
	ctx, stop := context.WithCancel(t.Context())
	stop()
	// The pause is over as well, so either could be seen first.
	for range 10000 {
		if e.job.wait(ctx, forAnswers, 0) {
			t.Fatal("went on")
		}
	}
}

func TestStopHoldsItAndStartGoesOn(t *testing.T) {
	e := newEnv(t)
	for i := range atOnce + 1 {
		e.song(fmt.Sprintf("S%02d", i), "same", "x")
	}
	e.ears.answer = func(n int) error {
		if n > 1 {
			return errors.New("away")
		}
		return nil
	}
	e.ears.probed = errors.New("away")
	if err := e.job.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.job.Run(ctx) }()
	defer func() { cancel(); <-done }()
	e.until(e.job, func(s Status) bool { return s.Checked == atOnce && s.Waiting })
	if err := e.job.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.job.Status(t.Context()); st.Running || st.Waiting {
		t.Errorf("%+v", st)
	}
	if on, _ := e.store.SoundCheckRunning(t.Context()); on {
		t.Error("a restart would go on")
	}
	e.ears.mu.Lock()
	e.ears.answer, e.ears.probed = nil, nil
	e.ears.mu.Unlock()
	if err := e.job.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	e.until(e.job, func(s Status) bool { return !s.Running && s.Checked == atOnce+1 })
}

func TestWithoutAKeyItStopsAndSaysWhy(t *testing.T) {
	e := newEnv(t)
	e.song("One", "same", "a")
	e.ears.answer = func(int) error { return importing.ErrSoundKey }
	if st := e.check(false); !st.KeyNeeded || st.Checked != 0 {
		t.Errorf("%+v", st)
	}
	e.ears.answer = nil
	if st := e.check(false); st.KeyNeeded || st.Checked != 1 {
		t.Errorf("%+v", st)
	}
	// Known before anything starts: the results there are still count.
	e.ears.probed = importing.ErrSoundKey
	if st := e.check(true); !st.KeyNeeded || st.Checked != 1 {
		t.Errorf("%+v", st)
	}
}

func TestAMissingFolderIsWaitedForAndAMissingFileLeftOut(t *testing.T) {
	e := newEnv(t)
	e.song("Here", "same", "a")
	e.song("Gone", "same", "b")
	if err := os.Remove(filepath.Join(e.root, "Gone")); err != nil {
		t.Fatal(err)
	}
	if st := e.check(false); st.Checked != 1 || st.Unreadable != 0 {
		t.Errorf("%+v", st)
	}
	var away atomic.Int32
	away.Store(3)
	read := e.job.fingerprint
	e.job.fingerprint = func(ctx context.Context, path string) (string, error) {
		if away.Load() > 0 && strings.HasSuffix(path, "Here") {
			return "", os.ErrNotExist
		}
		return read(ctx, path)
	}
	e.job.reachable = func(string) bool { return away.Add(-1) < 0 }
	if st := e.check(true); st.Checked != 1 || st.Unreadable != 0 || away.Load() > 0 {
		t.Errorf("%+v, away %d", st, away.Load())
	}
}

func TestASongAcoustIDStumblesOverDoesNotHoldTheOthers(t *testing.T) {
	e := newEnv(t)
	for _, title := range []string{"A", "Bad", "C"} {
		e.song(title, "same", title)
	}
	e.song("Skit", "same", "short")
	e.ears.refuses = "Bad"
	if st := e.check(false); st.Checked != 4 || st.Unreadable != 1 || st.Unknown != 1 {
		t.Errorf("%+v", st)
	}
	// With the service away it is not the song's doing.
	e.exec(`UPDATE sound_check SET again = 1`)
	e.ears.probed = errors.New("away")
	if err := e.job.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.job.Run(ctx) }()
	defer func() { cancel(); <-done }()
	time.Sleep(50 * time.Millisecond)
	if st, _ := e.job.Status(t.Context()); !st.Running {
		t.Errorf("given up: %+v", st)
	}
}

func TestAnUnreadableFileIsTriedAgain(t *testing.T) {
	e := newEnv(t)
	e.song("Broken", "same", "")
	if st := e.check(false); st.Unreadable != 1 || st.Checked != 1 {
		t.Fatalf("%+v", st)
	}
	if err := os.WriteFile(filepath.Join(e.root, "Broken"), []byte("whole"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := e.check(false); st.Unreadable != 0 || st.Checked != 1 {
		t.Errorf("not at the next start: %+v", st)
	}
	// Once a scan has seen another file it counts as to be checked by itself.
	e.exec(`UPDATE sound_check SET verdict = 'unreadable'`)
	e.exec(`UPDATE song SET mtime = 9`)
	if st, _ := e.job.Status(t.Context()); st.Unreadable != 0 || st.Checked != 0 {
		t.Errorf("%+v", st)
	}
}

func TestAnotherRecordingOrOtherArtistsAreJudgedAnew(t *testing.T) {
	e := newEnv(t)
	e.song("One", "other", "a")
	for _, change := range []string{`mbz_recording_id = 'r'`, `artists = '[{"name": "A & B"}]'`} {
		e.check(false)
		e.ears.titles()
		e.ears.judged = 0
		e.exec(`UPDATE song SET ` + change)
		e.check(false)
		if got := e.ears.titles(); len(got) != 0 || e.ears.judged != 1 {
			t.Errorf("%s: heard %v, judged %d", change, got, e.ears.judged)
		}
	}
}

func TestAnAwayFolderDoesNotHoldTheOtherLibraries(t *testing.T) {
	e := newEnv(t)
	e.song("Away", "same", "a")
	other := t.TempDir()
	lib, err := e.store.EnsureLibrary(t.Context(), "Other", other)
	if err != nil {
		t.Fatal(err)
	}
	e.song("There", "same", "b")
	e.exec(`UPDATE song SET library_id = ? WHERE id = 'There'`, lib.ID)
	if err := os.WriteFile(filepath.Join(other, "There"), []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.root, "Away")); err != nil {
		t.Fatal(err)
	}
	e.job.reachable = func(root string) bool { return root == other }
	if err := e.job.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.job.Run(ctx) }()
	defer func() { cancel(); <-done }()
	e.until(e.job, func(s Status) bool { return s.Running && s.Waiting && s.Checked == 1 })
}

func TestACheckThatFailsSaysSo(t *testing.T) {
	e := newEnv(t)
	e.song("One", "same", "a")
	e.job.able = func() bool { return false }
	if st := e.check(false); st.Failure != NoFingerprints || st.Unreadable != 0 {
		t.Errorf("%+v", st)
	}
	e.job.able = func() bool { return true }
	e.exec(`CREATE TRIGGER broken BEFORE INSERT ON sound_check BEGIN SELECT RAISE(ABORT, 'disk'); END`)
	if st := e.check(false); st.Failure != Failed {
		t.Errorf("%+v", st)
	}
	e.exec(`DROP TRIGGER broken`)
	if st := e.check(false); st.Failure != "" || st.Checked != 1 {
		t.Errorf("%+v", st)
	}
}

func TestWithoutConnectThereIsNothingToStart(t *testing.T) {
	e := newEnv(t)
	j := New(e.store, nil, e.job.log)
	if err := j.Start(t.Context(), false); !errors.Is(err, ErrUnavailable) {
		t.Error(err)
	}
}

func TestWhatWasHeardIsKeptForAsLongAsItIsTheSameSound(t *testing.T) {
	e := newEnv(t)
	e.song("Same", store.SoundSame, "1")
	e.song("Rare", "", "2")
	e.check(false)
	kept := func() map[string]store.Sound {
		sounds, err := e.store.Sounds(context.Background(), []string{"Same", "Rare"})
		if err != nil {
			t.Fatal(err)
		}
		return sounds
	}
	got := kept()
	if len(got) != 1 || got["Same"].ID != "x" || !got["Same"].Sure || !strings.Contains(string(got["Same"].Songs), "Yesterday") {
		t.Fatalf("%+v", got)
	}
	e.exec(`UPDATE song SET title = 'Other', mtime = 2 WHERE id = 'Same'`)
	if len(kept()) != 1 {
		t.Error("gone with the old title")
	}
	e.exec(`UPDATE song SET duration = 200 WHERE id = 'Same'`)
	if len(kept()) != 0 {
		t.Error("kept for another file")
	}
}

// At a start of Beacon connect is not there yet when the first songs are heard.
func TestAShortOutageIsNotWaitedOutForLong(t *testing.T) {
	e := newEnv(t)
	e.song("Song", store.SoundSame, "1")
	e.ears.answer = func(n int) error {
		if n <= 2 {
			return errors.New("connection refused")
		}
		return nil
	}
	e.job.patience = 640 * time.Millisecond // so 20 and 40 before it answers
	began := time.Now()
	if st := e.check(false); st.Checked != 1 || st.Unreadable != 0 {
		t.Errorf("%+v", st)
	}
	if took := time.Since(began); took >= e.job.patience {
		t.Errorf("only after %v", took)
	}
}
