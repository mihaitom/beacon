package sorting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/testmusic"
	"go.senan.xyz/taglib"
)

// connect stands in for connect and MusicBrainz.
type connect struct {
	// places are by a song's title.
	places map[string]Place
	titles map[string]string // by id
	looked []string
	asked  []PlacesRequest
	fields map[string]map[string][]string // by track
	err    error
	cover  error
	during func()
	// broken are the titles, or the release, connect fails on for good.
	broken  map[string]bool
	placing func()
}

func (c *connect) LookUp(_ context.Context, songs []Asked) error {
	if c.during != nil {
		c.during()
	}
	if c.err != nil {
		return c.err
	}
	for _, s := range songs {
		if c.broken[c.titles[s.ID]] {
			return ErrFailed
		}
	}
	for _, s := range songs {
		c.looked = append(c.looked, c.titles[s.ID])
	}
	return nil
}

func (c *connect) Places(_ context.Context, r PlacesRequest) (*Places, error) {
	c.asked = append(c.asked, r)
	if r.Songs == nil || r.There == nil {
		return nil, ErrFailed // connect takes no null for a list
	}
	if c.placing != nil {
		c.placing()
	}
	out := &Places{Compilations: "dissolve", Places: map[string]Place{}}
	for _, s := range r.Songs {
		p, ok := c.places[c.titles[s.ID]]
		if !ok {
			p = Place{Why: "best"}
		}
		out.Places[s.ID] = p
	}
	return out, c.err
}

func (c *connect) Fields(_ context.Context, release string, songs map[string]Chosen) (*Fields, error) {
	if c.err != nil {
		return nil, c.err
	}
	if c.broken[release] {
		return nil, ErrFailed
	}
	out := &Fields{Fields: map[string]map[string][]string{}}
	out.Release.ID = release
	for id, s := range songs {
		if f := c.fields[s.Track]; f != nil {
			out.Fields[id] = f
		}
	}
	return out, nil
}

func (c *connect) Cover(context.Context, string, string, string, string) ([]byte, error) {
	if c.cover != nil {
		return nil, c.cover
	}
	var b bytes.Buffer
	err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 2)), nil)
	return b.Bytes(), err
}

type env struct {
	t     *testing.T
	ctx   context.Context
	store *store.Store
	sc    *scanner.Scanner
	tags  *tagging.Job
	mb    *connect
	job   *Job
	root  string
	busy  atomic.Bool
}

func newEnv(t *testing.T) *env {
	t.Helper()
	testmusic.Require(t)
	e := &env{t: t, ctx: context.Background(), root: t.TempDir(),
		mb: &connect{places: map[string]Place{}, titles: map[string]string{}, fields: map[string]map[string][]string{}}}
	var err error
	if e.store, err = store.Open(e.ctx, filepath.Join(t.TempDir(), "library.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.store.Close() })
	if _, err := e.store.EnsureLibrary(e.ctx, "Music", e.root); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.sc = scanner.New(e.store, 2, log)
	e.tags = tagging.New(e.store, e.sc, t.TempDir(), log)
	e.restart()
	return e
}

// restart is the service started again on the same database.
func (e *env) restart() {
	e.t.Helper()
	if err := e.tags.Recover(e.ctx); err != nil {
		e.t.Fatal(err)
	}
	e.job = New(e.store, e.tags, e.mb, slog.New(slog.NewTextHandler(io.Discard, nil))).WithRules(Rules{
		Guard: func(f func() error) error {
			if e.busy.Load() {
				return scanner.ErrBusy
			}
			return e.sc.WhileIdle(e.ctx, f)
		},
		Busy: func(err error) bool { return errors.Is(err, scanner.ErrBusy) },
		Name: func(err error) (string, string) { return tagging.ErrorKey(err), tagging.Detail(err) },
	})
	e.job.turn.Patience = time.Millisecond
	if err := e.job.Load(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

// sampler writes a compilation of these songs, by the artist of each.
func (e *env) sampler(name, release string, songs ...[2]string) {
	e.t.Helper()
	for i, s := range songs {
		testmusic.Write(e.t, e.root, name+"/"+strconv.Itoa(i+1)+".flac", map[string][]string{
			"TITLE": {s[0]}, "ARTIST": {s[1]}, "ALBUM": {name}, "ALBUMARTIST": {"Various Artists"}, "COMPILATION": {"1"},
			"TRACKNUMBER": {strconv.Itoa(i + 1)}, "MUSICBRAINZ_ALBUMID": {release}, "MUSICBRAINZ_TRACKID": {"rec-" + s[0]},
			"DATE": {"1999"}, "LABEL": {"K-tel"}, "GENRE": {"Pop"}})
	}
}

func (e *env) scan() {
	e.t.Helper()
	if err := e.sc.Run(e.ctx); err != nil {
		e.t.Fatal(err)
	}
	for title, id := range e.ids() {
		e.mb.titles[id] = title
	}
}

func (e *env) ids() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	gaps, err := e.store.AlbumGaps(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	var albums []string
	for _, a := range gaps {
		albums = append(albums, a.ID)
	}
	songs, err := e.store.TagSongs(e.ctx, nil, albums)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, s := range songs {
		out[s.Title] = s.ID
	}
	return out
}

func (e *env) artist(name string) string {
	e.t.Helper()
	libs, err := e.store.Libraries(e.ctx)
	e.ok(err)
	all, err := e.store.Artists(e.ctx, store.Libraries{libs[0].ID})
	if err != nil {
		e.t.Fatal(err)
	}
	for _, a := range all {
		if a.Name == name {
			return a.ID
		}
	}
	e.t.Fatalf("no artist %q", name)
	return ""
}

func (e *env) start(artist string, o Options) *Run {
	e.t.Helper()
	e.ok(e.job.Start(e.ctx, []Of{{e.artist(artist), artist}}, o))
	return e.work()
}

// work does all there is to do now.
func (e *env) work() *Run {
	e.t.Helper()
	for more := true; more; {
		more, _ = e.job.step(e.ctx)
	}
	e.job.regroup(e.ctx, true)
	return e.status()
}

func (e *env) status() *Run {
	e.t.Helper()
	run, err := e.job.Status(e.ctx, "")
	e.ok(err)
	return run
}

func (e *env) ok(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (r *Run) song(title string) *Song {
	for _, s := range r.Songs {
		if s.Title == title {
			return s
		}
	}
	return &Song{}
}

func (e *env) file(path string) map[string][]string {
	e.t.Helper()
	tags, err := taglib.ReadTags(filepath.Join(e.root, path))
	e.ok(err)
	return tags
}

func (e *env) is(path, key string, want ...string) {
	e.t.Helper()
	if got := e.file(path)[key]; !slices.Equal(got, want) {
		e.t.Errorf("%s of %s is %q, not %q", key, path, got, want)
	}
}

func to(release, track, album string) Place {
	return Place{Why: moves, To: &Target{Release: release, Track: track, Album: album, Of: 10}}
}

// hits is a sampler with a song that has an album, and one that has none.
func hits(t *testing.T) *env {
	e := newEnv(t)
	e.sampler("Hits", "hits", [2]string{"Crazy", "Patsy"}, [2]string{"Obscure", "DJ"})
	e.scan()
	e.mb.places["Crazy"] = to("showcase", "t1", "Showcase")
	e.mb.places["Obscure"] = Place{Why: alone, By: &Artist{ID: "dj", Name: "DJ", Sort: "DJ"}}
	e.mb.fields["t1"] = map[string][]string{"title": {"Crazy"}, "artist": {"Patsy"}, "album": {"Showcase"},
		"albumartist": {"Patsy"}, "track": {"4"}, "mb_release": {"showcase"}, "date": {"1961"}}
	return e
}

func TestSongsGoWhereTheyBelongAndBack(t *testing.T) {
	e := hits(t)
	before := []map[string][]string{e.file("Hits/1.flac"), e.file("Hits/2.flac")}
	ids := e.ids()
	run := e.start("Various Artists", Options{Alone: "Single songs"})
	if run.State != Ready || run.Looked != 2 || run.Compilations != "dissolve" {
		t.Fatalf("%+v", run)
	}
	e.ok(e.job.Write(e.ctx, false))
	run = e.work()
	if run.State != Ready || run.Done != 2 || run.song("Crazy").State != Written || run.song("Obscure").State != Written {
		t.Fatalf("%+v %+v", run.song("Crazy"), run.song("Obscure"))
	}
	e.is("Hits/1.flac", "ALBUM", "Showcase")
	e.is("Hits/1.flac", "ALBUMARTIST", "Patsy")
	e.is("Hits/1.flac", "TRACKNUMBER", "4")
	e.is("Hits/1.flac", "GENRE", "Pop") // of the song, not of the sampler
	e.is("Hits/1.flac", "COMPILATION")
	e.is("Hits/1.flac", "LABEL")
	e.is("Hits/2.flac", "ALBUM", "Single songs")
	e.is("Hits/2.flac", "ALBUMARTIST", "DJ")
	e.is("Hits/2.flac", "MUSICBRAINZ_ALBUMID")
	e.is("Hits/2.flac", "MUSICBRAINZ_TRACKID", "rec-Obscure")
	e.is("Hits/2.flac", "DATE", "1999")
	e.is("Hits/2.flac", "TRACKNUMBER")
	if after := e.ids(); after["Crazy"] != ids["Crazy"] || after["Obscure"] != ids["Obscure"] {
		t.Error("the songs are other ones than before")
	}
	albums, err := e.store.SongsToSort(e.ctx, []string{e.artist("Patsy")}, false)
	if err != nil || len(albums) != 1 || albums[0].Album != "Showcase" {
		t.Errorf("Patsy has %+v, %v", albums, err)
	}

	e.ok(e.job.Undo(e.ctx))
	run = e.work()
	if run.song("Crazy").State != Undone || run.song("Obscure").State != Undone {
		t.Fatalf("%+v", run.song("Crazy"))
	}
	for i, want := range before {
		got := e.file("Hits/" + strconv.Itoa(i+1) + ".flac")
		for key, values := range want {
			if !slices.Equal(got[key], values) {
				t.Errorf("%s is %q after the undo, was %q", key, got[key], values)
			}
		}
	}
}

func TestOnlySongsWithAPlaceAreWritten(t *testing.T) {
	e := hits(t)
	e.mb.places["Obscure"] = Place{Why: "best", Maybe: &Target{Release: "long", Track: "t2", Album: "Long"}}
	e.mb.fields["t2"] = map[string][]string{"album": {"Long"}, "mb_release": {"long"}}
	run := e.start("Various Artists", Options{})
	e.ok(e.job.Choose(e.ctx, []string{run.song("Crazy").ID}, Skip))
	e.ok(e.job.Write(e.ctx, false))
	if run = e.status(); run.State != Ready {
		t.Fatalf("something is written: %+v", run)
	}
	e.ok(e.job.Choose(e.ctx, []string{run.song("Crazy").ID, run.song("Obscure").ID}, Take))
	run = e.status()
	if run.song("Crazy").Choice != Skip || run.song("Obscure").Choice != Take {
		t.Fatalf("%+v", run.song("Crazy"))
	}
	e.ok(e.job.Write(e.ctx, false))
	e.work()
	e.is("Hits/1.flac", "ALBUM", "Hits")
	e.is("Hits/2.flac", "ALBUM", "Long")
}

func TestWhatIsLeftWhereItIsStaysSoInALaterRun(t *testing.T) {
	e := hits(t)
	e.mb.places["Obscure"] = Place{Why: "best", Maybe: &Target{Release: "long", Track: "t2", Album: "Long"}}
	run := e.start("Various Artists", Options{})
	ids := []string{run.song("Crazy").ID, run.song("Obscure").ID}
	e.ok(e.job.Choose(e.ctx, ids, Skip))
	run = e.start("Various Artists", Options{})
	if run.song("Crazy").Choice != Skip || run.song("Obscure").Choice != Skip {
		t.Fatalf("asked again: %+v", run)
	}
	// Decided anew, and that is kept as well.
	e.ok(e.job.Choose(e.ctx, ids[1:], ""))
	run = e.start("Various Artists", Options{})
	if run.song("Crazy").Choice != Skip || run.song("Obscure").Choice != "" {
		t.Fatalf("%+v", run)
	}
	// Another album is another question.
	e.mb.places["Crazy"] = Place{Why: moves, To: &Target{Release: "other", Track: "t9", Album: "Other"}}
	if run = e.start("Various Artists", Options{}); run.song("Crazy").Choice != "" {
		t.Fatalf("%+v", run.song("Crazy"))
	}
}

func TestARestartGoesOn(t *testing.T) {
	e := hits(t)
	e.ok(e.job.Start(e.ctx, []Of{{e.artist("Various Artists"), "Various Artists"}}, Options{Alone: "Single songs"}))
	e.job.step(e.ctx) // looked up, not placed
	e.restart()
	e.work()
	if len(e.mb.looked) != 2 {
		t.Errorf("looked up %q", e.mb.looked)
	}
	e.ok(e.job.Write(e.ctx, false))
	e.job.step(e.ctx) // one album of two
	e.restart()
	run := e.work()
	if run.song("Crazy").State != Written || run.song("Obscure").State != Written || run.song("Obscure").By == nil {
		t.Fatalf("%+v %+v", run.song("Crazy"), run.song("Obscure"))
	}
}

func TestMusicBrainzAwayIsWaitedFor(t *testing.T) {
	e := hits(t)
	e.mb.err = errors.New("away")
	run := e.start("Various Artists", Options{})
	if run.State != Looking || !run.Waiting {
		t.Fatalf("%+v", run)
	}
	e.mb.err = nil
	if run = e.work(); run.State != Ready || run.Waiting {
		t.Fatalf("%+v", run)
	}
	e.mb.err = errors.New("away")
	e.ok(e.job.Write(e.ctx, false))
	if run = e.work(); run.State != Writing || !run.Waiting || run.song("Crazy").State != Queued {
		t.Fatalf("%+v", run)
	}
	e.mb.err = nil
	if run = e.work(); run.song("Crazy").State != Written {
		t.Fatalf("%+v", run.song("Crazy"))
	}
}

func TestWhatCannotBeWrittenSaysWhy(t *testing.T) {
	for want, spoil := range map[string]func(*env, *Run){
		KeyTrackGone: func(e *env, _ *Run) { delete(e.mb.fields, "t1") },
		KeyNoCover:   func(e *env, _ *Run) { e.mb.cover = errors.New("away") },
		KeyChanged: func(e *env, _ *Run) {
			e.ok(taglib.WriteTags(filepath.Join(e.root, "Hits/1.flac"), map[string][]string{"MUSICBRAINZ_ALBUMID": {"other"}}, 0))
			e.scan()
		},
	} {
		t.Run(want, func(t *testing.T) {
			e := hits(t)
			spoil(e, e.start("Various Artists", Options{Alone: "Single songs"}))
			e.ok(e.job.Write(e.ctx, false))
			run := e.work()
			if s := run.song("Crazy"); s.State != Failed || s.Error != want {
				t.Errorf("%+v", s)
			}
			if run.song("Obscure").State != Written {
				t.Error("the other album was left as well")
			}
			e.is("Hits/1.flac", "ALBUM", "Hits")
		})
	}
}

func TestASongCorrectedDuringTheWritingIsLeft(t *testing.T) {
	for name, tags := range map[string]map[string][]string{
		"title":     {"TITLE": {"Really Another"}},
		"recording": {"MUSICBRAINZ_TRACKID": {"another"}},
		"artist":    {"ARTIST": {"Right Artist"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := hits(t)
			song := filepath.Join(e.root, "Hits/1.flac")
			e.ok(taglib.WriteTags(song, map[string][]string{"MUSICBRAINZ_TRACKID": {"first"}}, 0))
			e.scan()
			e.start("Various Artists", Options{Alone: "Single songs"})
			e.ok(e.job.Write(e.ctx, false))
			e.ok(taglib.WriteTags(song, tags, 0))
			run := e.work()
			if s := run.song("Crazy"); s.State != Failed || s.Error != KeyChanged {
				t.Errorf("%+v", s)
			}
			e.is("Hits/1.flac", "ALBUM", "Hits")
		})
	}
}

// The library knows only the first of several, and joins several artists.
func TestASongWithSeveralValuesIsWritten(t *testing.T) {
	e := hits(t)
	e.retag("Hits/1.flac", map[string][]string{"MUSICBRAINZ_TRACKID": {"first", "second"}, "ARTIST": {"Patsy", "Guest"}})
	e.start("Various Artists", Options{Alone: "Single songs"})
	e.ok(e.job.Write(e.ctx, false))
	if s := e.work().song("Crazy"); s.State != Written {
		t.Errorf("%+v", s)
	}
}

func TestAnArtistCorrectedBeforeTheWritingCounts(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.retag("Hits/1.flac", map[string][]string{"ARTIST": {"Right Artist"}})
	if s := e.status().song("Crazy"); s.Why != Changed || s.Artist != "Right Artist" {
		t.Errorf("%+v", s)
	}
}

func TestStopLeavesTheRest(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{Alone: "Single songs"})
	e.ok(e.job.Write(e.ctx, false))
	e.busy.Store(true) // a scan is under way
	done := make(chan struct{})
	go func() { defer close(done); e.job.step(e.ctx) }()
	time.Sleep(20 * time.Millisecond)
	if err := e.job.Discard(e.ctx); !errors.Is(err, ErrBusy) {
		t.Errorf("discarded while writing: %v", err)
	}
	e.ok(e.job.Stop(e.ctx))
	<-done
	e.busy.Store(false)
	run := e.work()
	if run.State != Ready || run.song("Crazy").State != "" || e.job.Writing() {
		t.Fatalf("%+v", run)
	}
	e.is("Hits/1.flac", "ALBUM", "Hits")
	e.ok(e.job.Write(e.ctx, false))
	if run = e.work(); run.song("Crazy").State != Written {
		t.Fatal("not written the second time")
	}
}

func TestOtherOptionsPlaceTheSongsAnew(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.ok(e.job.SetOptions(e.ctx, Options{Compilations: "gather", Whole: true, Fresh: true, Alone: "Single songs"}))
	run := e.work()
	last := e.mb.asked[len(e.mb.asked)-1]
	if run.State != Ready || len(e.mb.looked) != 2 || last.Compilations != "gather" || !last.Whole || !last.Fresh || !last.Alone {
		t.Fatalf("%+v %q", last, e.mb.looked)
	}
}

func TestOnlyWhatChangedIsTold(t *testing.T) {
	e := hits(t)
	run := e.start("Various Artists", Options{})
	e.ok(e.job.Choose(e.ctx, []string{run.song("Crazy").ID}, Skip))
	since, err := e.job.Status(e.ctx, run.Rev)
	if err != nil || since.Full || len(since.Songs) != 1 || since.Songs[0].Title != "Crazy" {
		t.Fatalf("%+v %v", since, err)
	}
}

func TestStartedAnewForgetsAnAnswerStillToCome(t *testing.T) {
	e := hits(t)
	testmusic.Write(t, e.root, "Own/1.flac", map[string][]string{"TITLE": {"Own"}, "ARTIST": {"Patsy"}, "ALBUM": {"Own"},
		"MUSICBRAINZ_TRACKID": {"rec-Own"}})
	e.scan()
	e.mb.during = func() {
		e.mb.during = nil
		e.ok(e.job.Start(e.ctx, []Of{{e.artist("Patsy"), "Patsy"}}, Options{}))
	}
	run := e.start("Various Artists", Options{})
	// By Patsy on a sampler of others.
	if run.Artist != "Patsy" || run.Total != 2 || run.song("Obscure").ID != "" || run.song("Crazy").Why != moves {
		t.Fatalf("%+v", run)
	}
}

func TestSongsThatSoundDifferentAreLeftOut(t *testing.T) {
	e := hits(t)
	songs, err := e.store.SongsToHear(e.ctx)
	e.ok(err)
	songs = slices.DeleteFunc(songs, func(s store.SoundSong) bool { return s.Title != "Crazy" })
	e.ok(e.store.SaveSoundChecks(e.ctx, []store.SoundCheck{{Song: songs[0], Verdict: store.SoundOther, HeardTitle: "Another"}}))
	run := e.start("Various Artists", Options{})
	if run.song("Crazy").Why != Strange || slices.Contains(e.mb.looked, "Crazy") {
		t.Fatalf("%+v, looked up %q", run.song("Crazy"), e.mb.looked)
	}
}

func TestTakenBackInTheHistoryIsNoted(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.ok(e.job.Write(e.ctx, false))
	s := e.work().song("Crazy")
	_, err := e.job.patiently(e.ctx, func(g tagging.Guard) (string, error) {
		// The run is over, so nothing halts it but its state.
		return e.tags.Undo(e.ctx, e.ctx, g, s.ChangeID, agreed, "", false)
	})
	e.ok(err)
	if got := e.status().song("Crazy"); got.State != Undone {
		t.Fatalf("%+v", got)
	}
}

func TestDiscardedWhileMusicBrainzIsAsked(t *testing.T) {
	e := hits(t)
	e.mb.during = func() { e.ok(e.job.Discard(e.ctx)) }
	if run := e.start("Various Artists", Options{}); run != nil {
		t.Fatalf("%+v", run)
	}
}

func TestNothingIsWrittenWhileSongsAreStillPlaced(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.ok(e.job.SetOptions(e.ctx, Options{Alone: "Single songs"}))
	e.ok(e.job.Write(e.ctx, false))
	if run := e.status(); run.State != Looking || run.song("Crazy").State != "" {
		t.Fatalf("%+v", run)
	}
}

func TestTheCoverIsThatOfTheNewAlbum(t *testing.T) {
	e := hits(t)
	var b bytes.Buffer
	e.ok(jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 9, 9)), nil))
	for _, file := range []string{"Hits/1.flac", "Hits/2.flac"} {
		e.ok(taglib.WriteImage(filepath.Join(e.root, file), b.Bytes()))
	}
	e.scan()
	e.start("Various Artists", Options{Alone: "Single songs"})
	e.ok(e.job.Write(e.ctx, false))
	e.work()
	found, err := taglib.ReadImage(filepath.Join(e.root, "Hits/1.flac"))
	if err != nil || len(found) == 0 || bytes.Equal(found, b.Bytes()) {
		t.Errorf("the album's songs have %d bytes, %v", len(found), err)
	}
	if left, _ := taglib.ReadImage(filepath.Join(e.root, "Hits/2.flac")); len(left) > 0 {
		t.Error("a song set aside keeps the compilation's cover")
	}
}

// both has the two songs of a sampler go to one album.
func both(t *testing.T) *env {
	e := hits(t)
	e.mb.places["Obscure"] = to("showcase", "t2", "Showcase")
	e.mb.fields["t2"] = map[string][]string{"album": {"Showcase"}, "track": {"5"}, "mb_release": {"showcase"}}
	return e
}

func (e *env) written() *Run {
	e.t.Helper()
	e.start("Various Artists", Options{})
	e.ok(e.job.Write(e.ctx, false))
	return e.work()
}

func (e *env) failed(run *Run, title, key string) {
	e.t.Helper()
	if s := run.song(title); s.State != Failed || s.Error != key {
		e.t.Errorf("%s is %q with %q, not failed with %q", title, s.State, s.Error, key)
	}
}

func TestAnAlbumConnectFailsOnHoldsUpNoOther(t *testing.T) {
	e := hits(t)
	e.mb.places["Obscure"] = to("other", "t2", "Other")
	e.mb.fields["t2"] = map[string][]string{"album": {"Other"}, "mb_release": {"other"}}
	e.mb.broken = map[string]bool{"showcase": true}
	run := e.written()
	e.failed(run, "Crazy", KeyNoAnswer)
	if run.State != Ready || run.song("Obscure").State != Written {
		t.Fatalf("%+v", run.song("Obscure"))
	}
}

func TestASongConnectFailsOnHoldsUpNoOther(t *testing.T) {
	e := hits(t)
	e.mb.broken = map[string]bool{"Obscure": true}
	run := e.start("Various Artists", Options{})
	if run.State != Ready || run.song("Crazy").Why != moves || run.song("Obscure").Why != Unknown {
		t.Fatalf("%+v %+v", run.song("Crazy"), run.song("Obscure"))
	}
}

func TestStopsWhenAllTogetherFail(t *testing.T) {
	e := hits(t)
	e.mb.placing = func() { e.mb.err = ErrFailed }
	if run := e.start("Various Artists", Options{}); run.State != Stopped || run.Waiting {
		t.Fatalf("%+v", run)
	}
}

func TestLargeAlbumsAreWrittenInParts(t *testing.T) {
	e := both(t)
	e.job.atOnce = 1
	run := e.written()
	a, b := run.song("Crazy"), run.song("Obscure")
	if a.State != Written || b.State != Written || a.ChangeID == b.ChangeID {
		t.Fatalf("%+v %+v", a, b)
	}
}

func TestATrackIsGivenToOneSong(t *testing.T) {
	e := both(t)
	maybe := Place{Why: "best", Maybe: &Target{Release: "showcase", Track: "t1", Album: "Showcase"}}
	e.mb.places["Crazy"], e.mb.places["Obscure"] = maybe, maybe
	run := e.start("Various Artists", Options{})
	for _, title := range []string{"Crazy", "Obscure"} {
		e.ok(e.job.Choose(e.ctx, []string{run.song(title).ID}, Take))
	}
	if run = e.status(); run.song("Crazy").Choice != "" || run.song("Obscure").Choice != Take {
		t.Fatalf("%+v %+v", run.song("Crazy"), run.song("Obscure"))
	}
}

func TestOfManyTheClosestInLengthGetsTheTrack(t *testing.T) {
	e := both(t)
	maybe := Place{Why: "best", Maybe: &Target{Release: "showcase", Track: "t1", Album: "Showcase", Length: 200}}
	e.mb.places["Crazy"], e.mb.places["Obscure"] = maybe, maybe
	run := e.start("Various Artists", Options{})
	crazy, obscure := run.song("Crazy").ID, run.song("Obscure").ID
	e.job.at[crazy].Duration, e.job.at[obscure].Duration = 190, 100
	// Again, as with the button that is still there for the rest.
	for range 2 {
		e.ok(e.job.Choose(e.ctx, []string{crazy, obscure}, Take))
		if run = e.status(); run.song("Crazy").Choice != Take || run.song("Obscure").Choice != "" {
			t.Fatalf("%+v %+v", run.song("Crazy"), run.song("Obscure"))
		}
	}
	e.ok(e.job.Choose(e.ctx, []string{crazy}, ""))
	e.ok(e.job.Choose(e.ctx, []string{obscure}, Take))
	e.ok(e.job.Choose(e.ctx, []string{obscure, crazy}, Take))
	if run = e.status(); run.song("Crazy").Choice != "" || run.song("Obscure").Choice != Take {
		t.Errorf("one chosen by itself lost its track: %+v %+v", run.song("Crazy"), run.song("Obscure"))
	}
}

func TestATrackFilledSinceIsNotFilledTwice(t *testing.T) {
	zero, one := 0, 1
	for name, tags := range map[string]map[string][]string{
		"by its id":     {"MUSICBRAINZ_RELEASETRACKID": {"t1"}, "TRACKNUMBER": {"9"}},
		"by its number": {"TRACKNUMBER": {"1"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := hits(t)
			place := to("showcase", "t1", "Showcase")
			place.To.At = []*int{&one, &zero}
			e.mb.places["Crazy"] = place
			e.start("Various Artists", Options{})
			tags["TITLE"], tags["ALBUM"], tags["ARTIST"] = []string{"New"}, []string{"Showcase"}, []string{"Patsy"}
			tags["MUSICBRAINZ_ALBUMID"] = []string{"showcase"}
			testmusic.Write(t, e.root, "New/1.flac", tags)
			e.scan()
			e.ok(e.job.Write(e.ctx, false))
			e.failed(e.work(), "Crazy", KeyTaken)
			e.is("Hits/1.flac", "ALBUM", "Hits")
		})
	}
}

func TestAFileThatCannotBeWrittenIsLeft(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.ok(os.Truncate(filepath.Join(e.root, "Hits/1.flac"), 0))
	e.ok(e.job.Write(e.ctx, false))
	run := e.work()
	e.failed(run, "Crazy", KeyLocked)
	if run.song("Crazy").Detail == "" {
		t.Error("it does not say why")
	}
}

// The service ended after an album was written and before that was recorded.
func TestWrittenButNotRecordedCanBeUndone(t *testing.T) {
	e := hits(t)
	change := e.written().song("Crazy").ChangeID
	crazy := e.job.at[e.ids()["Crazy"]]
	crazy.State, crazy.ChangeID = Queued, ""
	e.job.run.State = Writing
	if got := e.work().song("Crazy"); got.State != Written || got.ChangeID != change {
		t.Fatalf("%+v, by %s", got, change)
	}
	e.ok(e.job.Undo(e.ctx))
	e.work()
	e.is("Hits/1.flac", "ALBUM", "Hits")
}

func TestOnlyWhatTheRunWroteIsUndone(t *testing.T) {
	e := hits(t)
	e.mb.places["Obscure"] = Place{Why: "best"}
	e.written()
	e.job.at[e.ids()["Crazy"]].ChangeID = ""
	e.ok(e.job.Undo(e.ctx))
	if run := e.status(); run.State != Ready || run.song("Crazy").State != Written {
		t.Fatalf("%+v", run.song("Crazy"))
	}
}

func TestSongsWrittenAreNotPlacedAnew(t *testing.T) {
	e := hits(t)
	e.mb.places["Obscure"] = Place{Why: "best"}
	e.written()
	e.mb.places["Crazy"] = Place{Why: "best"}
	e.ok(e.job.SetOptions(e.ctx, Options{Whole: true}))
	if run := e.work(); run.song("Crazy").State != Written || run.song("Crazy").Why != moves {
		t.Fatalf("%+v", run.song("Crazy"))
	}
	if last := e.mb.asked[len(e.mb.asked)-1]; len(last.Songs) != 1 {
		t.Errorf("asked about %+v", last.Songs)
	}
}

func TestOtherOptionsOverrideAnAnswerStillToCome(t *testing.T) {
	e := hits(t)
	e.mb.placing = func() {
		e.mb.placing = nil
		e.ok(e.job.SetOptions(e.ctx, Options{Whole: true}))
	}
	e.start("Various Artists", Options{})
	if len(e.mb.asked) != 2 || !e.mb.asked[1].Whole {
		t.Fatalf("asked %+v", e.mb.asked)
	}
}

func TestWhichAnswersAreWorthWaitingFor(t *testing.T) {
	status, body := 0, ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer server.Close()
	c := Connect{&importing.Connect{URL: server.URL, Client: server.Client()}}
	for _, one := range []struct {
		status       int
		body         string
		failed, gone bool
	}{
		{200, "{}", false, false}, {200, "<html>", true, false}, {404, "", false, true}, {422, "", true, false},
		{500, "", true, false}, {503, "", false, false}, {401, "", false, false},
	} {
		status, body = one.status, one.body
		_, err := c.Fields(context.Background(), "r", nil)
		if errors.Is(err, ErrFailed) != one.failed || errors.Is(err, ErrGone) != one.gone || (err == nil) != (one.body == "{}") {
			t.Errorf("%d %q is %v", one.status, one.body, err)
		}
	}
}

func TestOfTwoSongsForATrackOneIsWritten(t *testing.T) {
	e := both(t)
	e.mb.places["Obscure"] = to("showcase", "t1", "Showcase")
	run := e.written()
	a, b := run.song("Crazy"), run.song("Obscure")
	if a.State != Written {
		a, b = b, a
	}
	if a.State != Written || b.Error != KeyTaken {
		t.Fatalf("%+v %+v", a, b)
	}
}

func TestWhatElseIsOnTheAlbumsIsCounted(t *testing.T) {
	e := newEnv(t)
	e.sampler("Hits", "hits", [2]string{"Crazy", "Patsy"}, [2]string{"Obscure", "DJ"}, [2]string{"Sunrise", "DJ"})
	e.sampler("Loose", "", [2]string{"Lonely", "Patsy"}, [2]string{"Dawn", "DJ"})
	e.sampler("Showcase", "showcase", [2]string{"Around", "DJ"})
	testmusic.Write(t, e.root, "Own/1.flac", map[string][]string{"TITLE": {"Own"}, "ARTIST": {"Patsy"},
		"ALBUMARTIST": {"Patsy"}, "ALBUM": {"Own"}, "MUSICBRAINZ_ALBUMID": {"own"}, "MUSICBRAINZ_TRACKID": {"rec-Own"}})
	e.scan()
	for title := range e.ids() {
		e.mb.places[title] = to("showcase", "t-"+title, "Showcase")
	}
	run := e.start("Patsy", Options{})
	if len(run.Songs) != 3 {
		t.Fatalf("%d songs", len(run.Songs))
	}
	for title, others := range map[string]int{"Crazy": 2, "Lonely": 1, "Own": 0} {
		if s := run.song(title); s.Others != others || s.To == nil || s.To.Others != 1 {
			t.Errorf("%s: %d others, %+v", title, s.Others, s.To)
		}
	}
}

func TestATrackIsFreeWhenItsSongLeavesInTheSameRun(t *testing.T) {
	e := hits(t)
	e.sampler("Show", "showcase", [2]string{"Holder", "Patsy"})
	e.scan()
	zero, one := 0, 1
	place := to("showcase", "t1", "Showcase")
	place.To.At = []*int{&one, &zero}
	e.mb.places["Crazy"], e.mb.places["Obscure"] = place, Place{Why: "best"}
	e.mb.places["Holder"] = to("other", "t2", "Other")
	e.mb.fields["t2"] = map[string][]string{"album": {"Other"}, "mb_release": {"other"}}
	run := e.written()
	if run.song("Crazy").State != Written || run.song("Holder").State != Written {
		t.Fatalf("%+v %+v", run.song("Crazy"), run.song("Holder"))
	}
}

// retag is somebody writing other tags into a file while a result lies there.
func (e *env) retag(path string, tags map[string][]string) {
	e.t.Helper()
	abs, later := filepath.Join(e.root, path), time.Now().Add(time.Minute)
	e.ok(taglib.WriteTags(abs, tags, 0))
	e.ok(os.Chtimes(abs, later, later)) // or the scan sees no change
	e.scan()
}

func TestAResultFollowsWhatOthersChange(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.retag("Hits/1.flac", map[string][]string{"TITLE": {"Sunrise"}, "ALBUM": {"Home"}, "MUSICBRAINZ_TRACKID": {"rec-Sunrise"},
		"MUSICBRAINZ_ALBUMID": {"home"}})
	run := e.status()
	s := run.song("Sunrise")
	if s.Why != Changed || s.Album != "Home" || s.To != nil {
		t.Fatalf("%+v", s)
	}
	songs, err := e.store.SortSongs(e.ctx, []string{s.ID})
	if err != nil || s.AlbumID != songs[0].AlbumID {
		t.Fatalf("it leads to album %q, not %q (%v)", s.AlbumID, songs[0].AlbumID, err)
	}
	if again := e.status(); again.Rev != run.Rev || again.song("Sunrise").Why != Changed {
		t.Fatalf("%+v", again.song("Sunrise"))
	}

	e.mb.places["Sunrise"] = Place{Why: "best"}
	e.mb.looked = nil
	e.ok(e.job.Resume(e.ctx))
	if run = e.work(); run.State != Ready || run.song("Sunrise").Why != "best" || !slices.Equal(e.mb.looked, []string{"Sunrise"}) {
		t.Fatalf("%+v, looked up %q", run.song("Sunrise"), e.mb.looked)
	}
}

func TestASongPutRightIsNoLongerStrange(t *testing.T) {
	e := hits(t)
	songs, err := e.store.SongsToHear(e.ctx)
	e.ok(err)
	songs = slices.DeleteFunc(songs, func(s store.SoundSong) bool { return s.Title != "Crazy" })
	e.start("Various Artists", Options{})
	e.ok(e.store.SaveSoundChecks(e.ctx, []store.SoundCheck{{Song: songs[0], Verdict: store.SoundOther, HeardTitle: "Another"}}))
	if got := e.status().song("Crazy"); got.Why != Strange {
		t.Fatalf("%+v", got)
	}
	e.ok(e.store.SaveSoundChecks(e.ctx, []store.SoundCheck{{Song: songs[0], Verdict: store.SoundSame}}))
	if got := e.status().song("Crazy"); got.Why != Changed {
		t.Fatalf("%+v", got)
	}
}

func TestSongsWrittenLeadToTheirNewAlbum(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.ok(e.job.Write(e.ctx, false))
	s := e.work().song("Crazy")
	now, err := e.store.SortSongs(e.ctx, []string{s.ID})
	e.ok(err)
	if s.State != Written || s.Album != "Showcase" || s.AlbumID != now[0].AlbumID {
		t.Fatalf("%+v", s)
	}
	e.ok(e.job.Undo(e.ctx))
	if s = e.work().song("Crazy"); s.State != Undone || s.Why != moves || s.Album != "Hits" {
		t.Fatalf("%+v", s)
	}
}

func TestConnectIsToldWhichAlbumAReleaseIsAnEditionOf(t *testing.T) {
	e := newEnv(t)
	e.sampler("Hits", "REL-hits", [2]string{"One", "Ann"})
	testmusic.Write(t, e.root, "Own/1.flac", map[string][]string{"TITLE": {"Two"}, "ARTIST": {"Ann"}, "ALBUM": {"Own"},
		"MUSICBRAINZ_ALBUMID": {"REL-own"}, "MUSICBRAINZ_RELEASEGROUPID": {"GROUP-own"}})
	e.scan()
	e.start("Various Artists", Options{})
	if got := e.mb.asked[0].Groups; len(got) != 1 || got["rel-own"] != "group-own" {
		t.Fatalf("groups = %v", got)
	}
}

// The steps for tidying up count an artist as sorted once songs were written,
// not when it was asked for.
func TestAnArtistIsSortedOnceSomethingWasWritten(t *testing.T) {
	e := newEnv(t)
	for i := range 11 {
		e.sampler(fmt.Sprint("Hits ", i), fmt.Sprint("hits", i), [2]string{fmt.Sprint("Song ", i), "Patsy"})
	}
	e.scan()
	open := func() int {
		t.Helper()
		n, _, err := e.store.TidyArtistsCount(e.ctx, 0, nil)
		e.ok(err)
		return n.Open
	}
	if open() != 1 {
		t.Fatal("Various Artists is not scattered")
	}
	e.mb.places["Song 0"] = to("showcase", "t1", "Showcase")
	e.start("Various Artists", Options{})
	e.ok(e.job.Write(e.ctx, false)) // connect names no tags for it
	if run := e.work(); run.song("Song 0").State != Failed || open() != 1 {
		t.Errorf("sorted though it failed: %+v", run.song("Song 0"))
	}
	e.mb.fields["t1"] = map[string][]string{"title": {"Song 0"}, "artist": {"Patsy"}, "album": {"Showcase"},
		"albumartist": {"Patsy"}, "track": {"4"}, "mb_release": {"showcase"}}
	e.ok(e.job.Write(e.ctx, false))
	if run := e.work(); run.song("Song 0").State != Written || open() != 0 {
		t.Errorf("not sorted: %+v", run.song("Song 0"))
	}
	e.ok(e.job.Undo(e.ctx))
	if e.work(); open() != 1 {
		t.Error("still sorted after the undo")
	}
}

// heard has a verdict on Crazy, as the sound check does once AcoustID answered.
func (e *env) heard(title, artist, verdict string, anew bool) {
	e.t.Helper()
	songs, err := e.store.SongsToHear(e.ctx)
	e.ok(err)
	songs = slices.DeleteFunc(songs, func(s store.SoundSong) bool { return s.Title != title })
	if len(songs) != 1 {
		e.t.Fatalf("%q is not to be judged", title)
	}
	check := []store.SoundCheck{{Song: songs[0], Verdict: verdict, HeardTitle: "Crazy", HeardArtist: artist}}
	if anew {
		e.ok(e.store.SaveVerdicts(e.ctx, check))
	} else {
		e.ok(e.store.SaveSoundChecks(e.ctx, check))
	}
}

func TestASongMovedIsNotAskedAboutAgainByItsSound(t *testing.T) {
	for _, verdict := range []string{store.SoundOther, store.SoundSame} {
		t.Run(verdict, func(t *testing.T) {
			e := hits(t)
			count := func() store.TidyCount {
				n, _, _, _, err := e.store.TidySoundCount(e.ctx, 0)
				e.ok(err)
				return n
			}
			// Put right once, which it is to stay.
			e.heard("Crazy", "Patsy", store.SoundOther, false)
			count()
			e.ok(e.store.HearAgain(e.ctx, true))
			e.heard("Crazy", "Patsy", store.SoundSame, false)
			e.start("Various Artists", Options{})
			track := e.job.run.song("Crazy").To.Track
			e.mb.fields[track]["title"] = []string{"Crazy (club version)"}
			e.ok(e.job.Write(e.ctx, false))
			e.work()

			// Its new tags are still judged, and what they come to is known.
			e.heard("Crazy (club version)", "Patsy", verdict, true)
			left := 0
			if verdict == store.SoundOther {
				left = 1
			}
			if n := count(); n.Open != 0 || n.Left != left || n.Right != 1-left {
				t.Fatalf("%+v", n)
			}

			e.ok(e.job.Undo(e.ctx))
			e.work()
			e.heard("Crazy", "Patsy", store.SoundSame, true)
			if n := count(); n.Open != 0 || n.Left != 0 || n.Right != 1 {
				t.Fatalf("%+v", n)
			}
		})
	}
}

func TestASongJudgedBeforeItsMoveIsNotedIsLeftToo(t *testing.T) {
	e := hits(t)
	e.heard("Crazy", "Patsy", store.SoundOther, false)
	e.ok(e.store.KeepTagsHeard(e.ctx, []string{e.ids()["Crazy"]}))
	n, _, _, _, err := e.store.TidySoundCount(e.ctx, 0)
	e.ok(err)
	if n.Open != 0 || n.Left != 1 {
		t.Fatalf("%+v", n)
	}
}

func TestAHardlinkedSongHoldsUpNoOtherAndGoesWhenAllowed(t *testing.T) {
	e := both(t)
	if err := os.Link(filepath.Join(e.root, "Hits/1.flac"), filepath.Join(t.TempDir(), "seed.flac")); err != nil {
		t.Skip("no hardlinks here:", err)
	}
	run := e.written()
	e.failed(run, "Crazy", KeyLocked)
	if s := run.song("Obscure"); s.State != Written {
		t.Fatalf("%+v", s)
	}
	e.ok(e.job.Write(e.ctx, true))
	if s := e.work().song("Crazy"); s.State != Written {
		t.Fatalf("%+v", s)
	}
	e.is("Hits/1.flac", "ALBUM", "Showcase")
}

// TestAFileThatFailsAsItIsWrittenHoldsUpNoOther: it was fine when it was read.
func TestAFileThatFailsAsItIsWrittenHoldsUpNoOther(t *testing.T) {
	e := both(t)
	e.start("Various Artists", Options{})
	e.ok(e.job.Write(e.ctx, false))
	linked := false
	guard := e.job.turn.Rules.Guard
	e.job.turn.Rules.Guard = func(f func() error) error {
		linked = linked || os.Link(filepath.Join(e.root, "Hits/1.flac"), filepath.Join(t.TempDir(), "seed.flac")) == nil
		return guard(f)
	}
	run := e.work()
	if !linked {
		t.Skip("no hardlinks here")
	}
	e.failed(run, "Crazy", tagging.KeyHardlinked)
	if s := run.song("Crazy"); !strings.HasPrefix(s.Detail, "Hits/1.flac\n") {
		t.Errorf("%q", s.Detail)
	}
	if s := run.song("Obscure"); s.State != Written || s.ChangeID == "" {
		t.Fatalf("%+v", s)
	}
}

func TestSongsOfOneAlbumThatAllRefuseSayWhyEach(t *testing.T) {
	e := both(t)
	e.start("Various Artists", Options{})
	e.ok(e.job.Write(e.ctx, false))
	guard, first := e.job.turn.Rules.Guard, true
	e.job.turn.Rules.Guard = func(f func() error) error {
		if first {
			first = false
			e.ok(os.Remove(filepath.Join(e.root, "Hits/1.flac")))
			e.ok(os.WriteFile(filepath.Join(e.root, "Hits/2.flac"), []byte("nothing"), 0o644))
		}
		return guard(f)
	}
	run := e.work()
	seen := map[string]bool{}
	for _, s := range run.Songs {
		file, _, _ := strings.Cut(s.Detail, "\n")
		if s.State != Failed || s.Error == "" || seen[file] {
			t.Errorf("%s: %s, %s, %q", s.Title, s.State, s.Error, s.Detail)
		}
		seen[file] = true
	}
	if len(seen) != 2 {
		t.Errorf("%v", seen)
	}
}
