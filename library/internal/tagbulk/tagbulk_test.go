package tagbulk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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

// musicbrainz stands in for connect.
type musicbrainz struct {
	// match answers for an album by its name; without one there is none.
	match map[string]func(importing.MatchRequest) (*importing.Match, error)
	asked []importing.MatchRequest
	cover []byte
	// elsewhere is the answer about covers a release does not have itself.
	elsewhere    bool
	elsewhereErr error
	wondered     int
	// asking is called while an album is being asked for.
	asking func(ctx context.Context)
}

func (m *musicbrainz) Match(ctx context.Context, r importing.MatchRequest) (*importing.Match, error) {
	m.asked = append(m.asked, r)
	if m.asking != nil {
		m.asking(ctx)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	name := r.Album
	for _, f := range r.Files {
		if f.Album != "" {
			name = f.Album
		}
	}
	if f := m.match[name]; f != nil {
		return f(r)
	}
	return nil, nil
}

func (m *musicbrainz) Cover(context.Context, string, string, string, string) ([]byte, error) {
	if m.cover == nil {
		return nil, errors.New("away")
	}
	return m.cover, nil
}

func (m *musicbrainz) HasCover(context.Context, string, string, string) (bool, error) {
	m.wondered++
	return m.elsewhere, m.elsewhereErr
}

// says is a match giving every file these fields.
func says(release string, fields map[string][]string) func(importing.MatchRequest) (*importing.Match, error) {
	return func(r importing.MatchRequest) (*importing.Match, error) {
		m := &importing.Match{Release: json.RawMessage(`{"id": "` + release + `", "title": "T", "artist": "X"}`),
			Clear: true, Fields: map[string]map[string][]string{}}
		for _, f := range r.Files {
			m.Fields[f.ID] = fields
		}
		return m, nil
	}
}

// covered is says for a release with a cover.
func covered(release string, fields map[string][]string) func(importing.MatchRequest) (*importing.Match, error) {
	return func(r importing.MatchRequest) (*importing.Match, error) {
		m, err := says(release, fields)(r)
		m.Release = json.RawMessage(`{"id": "` + release + `", "title": "T", "artist": "X", "hasCover": true}`)
		return m, err
	}
}

type env struct {
	t     *testing.T
	ctx   context.Context
	store *store.Store
	sc    *scanner.Scanner
	tags  *tagging.Job
	mb    *musicbrainz
	job   *Job
	root  string
	clock time.Time
	busy  atomic.Bool
}

func newEnv(t *testing.T) *env {
	t.Helper()
	testmusic.Require(t)
	e := &env{t: t, ctx: context.Background(), root: t.TempDir(), clock: time.Now(),
		mb: &musicbrainz{match: map[string]func(importing.MatchRequest) (*importing.Match, error){}}}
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
		Guard: e.guard,
		Busy:  func(err error) bool { return errors.Is(err, scanner.ErrBusy) },
		Name: func(err error) (string, string) {
			var confirm *tagging.ConfirmError
			if errors.As(err, &confirm) {
				return "confirm", ""
			}
			return tagging.ErrorKey(err), tagging.Detail(err)
		},
	})
	e.job.now = func() time.Time { return e.clock }
	e.job.turn.Patience = time.Millisecond
	if err := e.job.Load(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) guard(f func() error) error {
	if e.busy.Load() {
		return scanner.ErrBusy
	}
	return e.sc.WhileIdle(e.ctx, f)
}

func (e *env) scan() {
	e.t.Helper()
	if err := e.sc.Run(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

// album writes an album's songs as FLAC, scanned by the next scan.
func (e *env) album(name string, songs ...map[string][]string) {
	e.t.Helper()
	for i, tags := range songs {
		all := map[string][]string{"TITLE": {"s" + strconv.Itoa(i+1)}, "ARTIST": {"X"}, "ALBUM": {name}, "TRACKNUMBER": {strconv.Itoa(i + 1)}}
		for k, v := range tags {
			all[k] = v
		}
		testmusic.Write(e.t, e.root, name+"/"+strconv.Itoa(i+1)+".flac", all)
	}
}

func (e *env) search(names ...string) {
	e.t.Helper()
	all, err := e.store.AlbumGaps(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	if len(names) > 0 {
		all = slices.DeleteFunc(all, func(a store.AlbumGap) bool { return !slices.Contains(names, a.Name) })
	}
	if err := e.job.Search(e.ctx, all, ""); err != nil {
		e.t.Fatal(err)
	}
	e.work()
}

// step does the next piece of work, false when there is none now.
func (e *env) step() bool {
	a, asking, _ := e.job.next(e.ctx)
	if a == nil || asking != nil {
		e.job.catchUp(e.ctx, 0)
	}
	switch {
	case a == nil:
		return false
	case asking != nil:
		e.job.search(asking, a)
	default:
		e.job.work(e.ctx, a)
	}
	return true
}

func (e *env) work() {
	e.t.Helper()
	for range 100 {
		if !e.step() {
			return
		}
	}
	e.t.Fatal("never done")
}

func (e *env) run() *Run {
	e.t.Helper()
	r, err := e.job.Status(e.ctx, "")
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) of(name string) Album {
	e.t.Helper()
	for _, a := range e.run().Albums {
		if a.Name == name {
			return a
		}
	}
	e.t.Fatalf("no album %s", name)
	return Album{}
}

func (e *env) write(mode string, names ...string) {
	e.t.Helper()
	ids := []string{}
	for _, n := range names {
		ids = append(ids, e.of(n).ID)
	}
	if err := e.job.Write(e.ctx, ids, mode); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) undo() {
	e.t.Helper()
	if err := e.job.Undo(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) has(rel, key string, want ...string) {
	e.t.Helper()
	got, err := taglib.ReadTags(filepath.Join(e.root, rel))
	if err != nil {
		e.t.Fatal(err)
	}
	if !slices.Equal(got[key], want) {
		e.t.Errorf("%s: %s is %v, want %v", rel, key, got[key], want)
	}
}

func (e *env) is(name, state, key string) {
	e.t.Helper()
	if a := e.of(name); a.State != state || a.Error != key {
		e.t.Errorf("%s: %s %q %q, want %s %q", name, a.State, a.Error, a.Detail, state, key)
	}
}

func picture(t *testing.T) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var year = map[string][]string{"date": {"1999"}}

// ── what is written ─────────────────────────────────────────────────────────

func TestMissingFillsOnlyGapsAndAllReplaces(t *testing.T) {
	e := newEnv(t)
	e.album("One", map[string][]string{"GENRE": {"Mine"}}, nil)
	e.album("Two", nil)
	e.scan()
	match := says("r1", map[string][]string{"genre": {"Rock"}, "date": {"1999"}, "title": {"s1"}})
	e.mb.match["One"], e.mb.match["Two"] = match, match
	e.search()
	a := e.of("One")
	if a.State != Found || !a.Clear || a.Release != "r1" || a.Songs != 2 ||
		!slices.Equal(a.Missing.Fields, []string{"date", "genre"}) || a.Missing.Songs != 2 ||
		!slices.Equal(a.All.Fields, []string{"date", "genre", "title"}) {
		t.Fatalf("%+v", a)
	}
	e.write(Missing, "One")
	e.write(All, "Two")
	if r := e.run(); r.State != RunWriting || r.Writing != (Progress{0, 2}) {
		t.Errorf("%+v", r)
	}
	e.work()
	e.is("One", Written, "")
	e.has("One/1.flac", "GENRE", "Mine")
	e.has("One/1.flac", "DATE", "1999")
	e.has("One/2.flac", "GENRE", "Rock")
	e.has("One/2.flac", "TITLE", "s2")
	e.has("Two/1.flac", "GENRE", "Rock")
	if r := e.run(); r.State != RunReady || r.Writing != (Progress{}) || r.Undoable != 2 {
		t.Errorf("%+v", r)
	}
	// Found again, there is nothing left to do.
	e.search("One")
	if a := e.of("One"); len(a.Missing.Fields) != 0 || a.Missing.Songs != 0 {
		t.Errorf("%+v", a.Missing)
	}
}

func TestAFieldThatBelongsToAnotherFollowsIt(t *testing.T) {
	match := map[string][]string{
		"artist": {"Miles Davis"}, "artists": {"Miles Davis"}, "mb_artist": {"id-a"},
		"albumartist": {"Various"}, "compilation": {"1"},
		"track": {"3"}, "tracktotal": {"9"}, "date": {"1959"},
		"mb_release": {"rel"}, "mb_releasegroup": {"grp"}, "barcode": {"123"},
	}
	for name, c := range map[string]struct {
		has  map[string][]string
		want []string
	}{
		"nothing there": {nil, []string{"albumartist", "artist", "artists", "barcode", "compilation", "date",
			"mb_artist", "mb_release", "mb_releasegroup", "track", "tracktotal"}},
		"the same artist": {map[string][]string{"artist": {" Miles  Davis"}, "albumartist": {"Various"}, "track": {"03"}, "mb_release": {"REL"}},
			[]string{"artists", "barcode", "compilation", "date", "mb_artist", "mb_releasegroup", "tracktotal"}},
		"another artist": {map[string][]string{"artist": {"M. Davis"}, "albumartist": {"DJ"}, "track": {"4"}, "mb_release": {"other"}},
			[]string{}},
		"another edition by its barcode": {map[string][]string{"barcode": {"124"}},
			[]string{"albumartist", "artist", "artists", "compilation", "mb_artist", "mb_releasegroup", "track"}},
		"the same barcode": {map[string][]string{"barcode": {"0 12-3"}, "track": {"3"}, "albumartist": {"DJ"}, "artist": {"M. Davis"}},
			[]string{"date", "mb_release", "mb_releasegroup", "tracktotal"}},
		"another id alone": {map[string][]string{"mb_artist": {"id-b"}, "mb_releasegroup": {"other"}, "tracktotal": {"8"}},
			[]string{"albumartist", "barcode", "compilation", "date", "track"}},
	} {
		got := wanted(c.has, match, Missing)
		fields := []string{}
		for f := range got {
			fields = append(fields, f)
		}
		slices.Sort(fields)
		if !slices.Equal(fields, c.want) {
			t.Errorf("%s:\n%v, want\n%v", name, fields, c.want)
		}
	}
	if got := wanted(map[string][]string{"artist": {"M. Davis"}}, match, All); len(got) != len(match) {
		t.Errorf("%v", got)
	}
}

func TestAShopsMatchTakesNothingFromTheReleaseItIs(t *testing.T) {
	e := newEnv(t)
	e.titled("A", 1, "a", of("r1", fields{"BARCODE": {"0111"}, "LABEL": {"Old"}, "GENRE": {"Pop"}}))
	e.titled("A", 2, "b", of("r1", fields{"LABEL": {"Old"}, "GENRE": {"Pop"}}))
	e.scan()
	e.mb.match["Low Tide"] = func(r importing.MatchRequest) (*importing.Match, error) {
		m := &importing.Match{Release: json.RawMessage(`{"id": "deezer:1", "source": "deezer"}`), Clear: true, Fields: map[string]fields{}}
		for _, f := range r.Files {
			m.Fields[f.ID] = fields{"album": {"Low Tide"}, "barcode": {"111"}, "genre": {"Rock"}}
		}
		return m, nil
	}
	e.search()
	e.writeAll(All)
	e.work()
	for _, song := range []string{"A/a.flac", "A/b.flac"} {
		e.has(song, "GENRE", "Rock")
		e.has(song, "MUSICBRAINZ_ALBUMID", "r1")
		e.has(song, "LABEL", "Old")
	}
	e.grouped("A")
}

func TestNothingOfTheOldNamesOrEditionStaysBesideTheNew(t *testing.T) {
	match := map[string][]string{"title": {"Crazy"}, "album": {"Showcase"}, "albumartist": {"Patsy"}, "mb_release": {"r2"},
		"mb_releasetrack": {"t2"}, "mb_recording": {"c2"}, "mb_releasegroup": {"g2"}}
	has := map[string][]string{"title": {"Crazy"}, "titlesort": {"Crazy, The"}, "album": {"Hits"}, "albumsort": {"Hits, The"},
		"albumartist": {"Various Artists"}, "compilation": {"1"}, "releasetype": {"compilation"}, "genre": {"Pop"},
		"mb_release": {"r1"}, "barcode": {"123"}, "label": {"Old"}, "date": {"1999"}}
	gone := func(fields map[string][]string) []string {
		out := []string{}
		for field, values := range fields {
			if len(values) == 0 {
				out = append(out, field)
			}
		}
		slices.Sort(out)
		return out
	}
	check := func(what string, got map[string][]string, want ...string) {
		t.Helper()
		if want == nil {
			want = []string{}
		}
		if !slices.Equal(gone(got), want) {
			t.Errorf("%s takes away %v, not %v", what, gone(got), want)
		}
	}
	check("all", wanted(has, match, All), "albumsort", "barcode", "compilation", "label")
	check("missing", wanted(has, match, Missing))
	check("a song moved", Moved(has, match), "albumsort", "barcode", "compilation", "date", "label", "releasetype")
	check("a song joined", wantedAsOne(has, match, nil, Missing), "albumsort", "barcode", "compilation", "date", "label")
	check("a song not on it", wanted(has, nil, All))

	has["originaldate"] = []string{"1998"}
	check("with another year", wanted(has, match, All), "albumsort", "barcode", "compilation", "date", "label")

	has["mb_release"], has["album"], has["albumartist"] = match["mb_release"], match["album"], []string{"PATSY"}
	check("the same edition", wanted(has, match, All))
}

// What a format cannot hold would otherwise be offered again every time.
func TestAValueTheFormatCannotHoldIsNoChange(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.root, "One")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	song := filepath.Join(dir, "1.wma")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=1", "-metadata", "title=s1",
		"-metadata", "artist=X", "-metadata", "album=One", "-metadata", "track=1", song).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	if err := taglib.WriteTags(song, map[string][]string{"ARTISTS": {"X"}}, 0); err != nil {
		t.Fatal(err)
	}
	e.scan()
	e.mb.match["One"] = says("r1", map[string][]string{"genre": {"Rock", "Pop"}, "artist": {"A & B"}, "artists": {"A", "B"}})
	e.search()
	e.write(All, "One")
	e.work()
	e.is("One", Written, "")
	e.has("One/1.wma", "GENRE", "Rock")
	// The names of the old artist do not stay beside the new one.
	e.has("One/1.wma", "ARTISTS")
	e.search()
	if a := e.of("One"); !a.All.empty() || a.All.Songs != 0 {
		t.Errorf("offered again: %+v", a.All)
	}
	testmusic.Write(t, e.root, "One/2.flac", testmusic.Song("s2", "A & B", "One", 2))
	e.scan()
	e.search()
	if a := e.of("One"); a.Songs != 2 || a.All.Songs != 1 {
		t.Errorf("counted with the other: %+v", a.All)
	}
}

func TestACoverOnlyWhereThereIsNone(t *testing.T) {
	e := newEnv(t)
	e.mb.cover = picture(t)
	e.album("Bare", nil, nil)
	e.album("Folder", nil)
	if err := os.WriteFile(filepath.Join(e.root, "Folder/cover.jpg"), picture(t), 0o644); err != nil {
		t.Fatal(err)
	}
	e.album("Half", nil, nil)
	if err := taglib.WriteImage(filepath.Join(e.root, "Half/1.flac"), picture(t)); err != nil {
		t.Fatal(err)
	}
	e.album("Late", nil)
	e.scan()
	// The next scan will know, the file does already.
	if err := taglib.WriteImage(filepath.Join(e.root, "Late/1.flac"), picture(t)); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"Bare", "Folder", "Half", "Late"} {
		e.mb.match[n] = covered("r-"+n, nil)
	}
	e.search()
	if a := e.of("Bare"); !a.Missing.Cover || a.Missing.Songs != 2 || !a.All.Cover {
		t.Errorf("%+v", a)
	}
	for _, n := range []string{"Folder", "Half", "Late"} {
		if a := e.of(n); !a.Missing.empty() || !a.All.empty() {
			t.Errorf("%+v", a)
		}
	}
	before := e.of("Bare").CoverArt
	e.write(Missing, "Bare", "Folder", "Half")
	e.work()
	e.is("Bare", Written, "")
	e.is("Folder", Found, "")
	if img, _ := taglib.ReadImage(filepath.Join(e.root, "Bare/2.flac")); !bytes.Equal(img, e.mb.cover) {
		t.Error("no cover written")
	}
	if e.of("Bare").CoverArt == before {
		t.Error("the page keeps showing the old one")
	}
}

func TestACoverFromElsewhereWhereTheReleaseHasNone(t *testing.T) {
	e := newEnv(t)
	e.mb.cover, e.mb.elsewhere = picture(t), true
	e.album("Bare", nil)
	e.album("Folder", nil)
	if err := os.WriteFile(filepath.Join(e.root, "Folder/cover.jpg"), picture(t), 0o644); err != nil {
		t.Fatal(err)
	}
	e.album("Own", nil)
	e.scan()
	e.mb.match["Bare"], e.mb.match["Folder"], e.mb.match["Own"] = says("r1", nil), says("r2", nil), covered("r3", nil)
	e.search()
	if a := e.of("Bare"); !a.Missing.Cover || !a.All.Cover {
		t.Errorf("%+v", a)
	}
	if a := e.of("Folder"); a.Missing.Cover || e.mb.wondered != 1 {
		t.Errorf("asked %d times, %+v", e.mb.wondered, a)
	}
	e.write(Missing, "Bare")
	e.work()
	e.is("Bare", Written, "")
	if img, _ := taglib.ReadImage(filepath.Join(e.root, "Bare/1.flac")); !bytes.Equal(img, e.mb.cover) {
		t.Error("no cover written")
	}
}

// gaps are the albums that still lack something, and those that lack only
// what nobody has.
func (e *env) gaps() (open, nothingMore []string) {
	e.t.Helper()
	all, err := e.store.AlbumGaps(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, a := range all {
		switch {
		case a.Incomplete():
			open = append(open, a.Name)
		case a.Searched:
			nothingMore = append(nothingMore, a.Name)
		}
	}
	slices.Sort(open)
	slices.Sort(nothingMore)
	return open, nothingMore
}

func (e *env) nothingMoreFor(when string, want ...string) {
	e.t.Helper()
	if _, got := e.gaps(); !slices.Equal(got, want) {
		e.t.Errorf("%s: nothing more for %v, want %v", when, got, want)
	}
}

func TestAnAlbumNobodyHasMoreForIsNoLongerIncomplete(t *testing.T) {
	e := newEnv(t)
	dated := map[string][]string{"DATE": {"1990"}}
	e.album("Unknown", dated)
	e.album("Empty", dated)
	e.album("Year", nil) // MusicBrainz has its year, not its genre
	e.album("Numbers", dated, map[string][]string{"DATE": {"1990"}, "TRACKNUMBER": {"1"}})
	e.album("Tidy", map[string][]string{"DATE": {"1990"}, "GENRE": {"Rock"}})
	for _, n := range []string{"Empty", "Tidy"} {
		if err := taglib.WriteImage(filepath.Join(e.root, n, "1.flac"), picture(t)); err != nil {
			t.Fatal(err)
		}
	}
	e.scan()
	for _, n := range []string{"Empty", "Numbers", "Tidy"} {
		e.mb.match[n] = says("r-"+n, nil)
	}
	e.mb.match["Year"] = says("r-year", year)
	e.nothingMoreFor("before a search")
	e.search()
	e.nothingMoreFor("searched", "Empty", "Unknown")
	if open, _ := e.gaps(); !slices.Equal(open, []string{"Numbers", "Year"}) {
		t.Errorf("open: %v", open)
	}
	if n, _, err := e.store.TidyTagsCount(e.ctx, nil); err != nil || n != (store.TidyCount{Fine: 1, Open: 2, NothingMore: 2}) {
		t.Errorf("%+v %v", n, err)
	}

	// What was found is written: the rest nobody has. Taken back, it is open.
	e.write(Missing, "Year")
	e.work()
	e.nothingMoreFor("written", "Empty", "Unknown", "Year")
	e.undo()
	e.work()
	e.nothingMoreFor("taken back", "Empty", "Unknown")

	// Searched again, there is something by now.
	e.mb.match["Empty"] = says("r-Empty", map[string][]string{"genre": {"Rock"}})
	e.search("Empty")
	e.nothingMoreFor("found after all", "Unknown")
}

func TestWithoutAnAnswerAboutTheCoverAnAlbumStaysIncomplete(t *testing.T) {
	e := newEnv(t)
	e.mb.elsewhereErr = errors.New("busy")
	e.album("Bare", nil)
	e.scan()
	e.mb.match["Bare"] = says("r1", nil)
	e.search()
	e.is("Bare", Found, "")
	e.nothingMoreFor("no answer")
	e.mb.elsewhereErr = nil
	e.search()
	e.nothingMoreFor("answered", "Bare")
}

func TestARunFromBeforeSaysWhatNobodyHas(t *testing.T) {
	e := newEnv(t)
	for _, n := range []string{"Bare", "Pictured", "Left"} {
		e.album(n, nil)
		if n != "Bare" {
			if err := taglib.WriteImage(filepath.Join(e.root, n, "1.flac"), picture(t)); err != nil {
				t.Fatal(err)
			}
		}
		e.mb.match[n] = says("r-"+n, nil)
	}
	e.scan()
	e.mb.elsewhereErr = errors.New("nobody asked then")
	e.search()
	if _, err := e.store.DB().Exec(`DELETE FROM tidy_item`); err != nil {
		t.Fatal(err)
	}
	if err := e.store.LeaveTidy(e.ctx, store.TidyTags, e.of("Left").ID, true); err != nil {
		t.Fatal(err)
	}
	e.restart()
	// Whether somebody has a cover for the other one was never asked.
	e.nothingMoreFor("started", "Pictured")
}

func TestACoverNobodyHasKeepsNothingElseBack(t *testing.T) {
	e := newEnv(t)
	e.album("Bare", nil)
	e.album("More", nil)
	e.scan()
	e.mb.match["Bare"], e.mb.match["More"] = covered("r1", nil), covered("r2", year)
	e.search()
	e.write(Missing, "Bare", "More")
	e.work()
	e.is("Bare", Failed, "cover_unreachable")
	e.is("More", Failed, "cover_left")
	e.has("More/1.flac", "DATE", "1999")

	// Looked for again, only the picture is left to write.
	e.mb.cover = picture(t)
	e.write(Missing, "More")
	e.work()
	if a := e.of("More"); a.State != Found || !a.Missing.Cover || len(a.Missing.Fields) > 0 {
		t.Fatalf("%+v", a)
	}
	e.write(Missing, "More")
	e.work()
	e.is("More", Written, "")
	if img, _ := taglib.ReadImage(filepath.Join(e.root, "More/1.flac")); len(img) == 0 {
		t.Error("no cover")
	}
	// It took two changes, and both are taken back.
	e.undo()
	e.work()
	e.is("More", Undone, "")
	e.has("More/1.flac", "DATE")
	if img, _ := taglib.ReadImage(filepath.Join(e.root, "More/1.flac")); len(img) > 0 {
		t.Error("the cover stayed")
	}
}

// away takes the music out of reach, as a share that is not mounted.
func (e *env) away() (back func()) {
	e.t.Helper()
	kept := e.root + ".away"
	if err := errors.Join(os.Rename(e.root, kept), os.Mkdir(e.root, 0o755)); err != nil {
		e.t.Fatal(err)
	}
	return func() {
		if err := errors.Join(os.Remove(e.root), os.Rename(kept, e.root)); err != nil {
			e.t.Fatal(err)
		}
		e.clock = e.clock.Add(outage + time.Second)
	}
}

func TestAShareThatIsAwayIsWaitedFor(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	back := e.away()
	e.search()
	e.is("One", Waiting, "")
	e.is("Two", Waiting, "")
	if r := e.run(); !r.Unreachable || r.State != RunSearching {
		t.Errorf("%+v", r)
	}
	back()
	e.work()
	e.is("One", Found, "")
	if e.run().Unreachable {
		t.Error("still away")
	}

	// Gone while MusicBrainz is asked.
	e.mb.asking = func(context.Context) { back = e.away(); e.mb.asking = nil }
	e.search("Two")
	e.is("Two", Waiting, "")
	back()
	e.work()
	e.is("Two", Found, "")

	back = e.away()
	e.write(Missing, "Two")
	e.work()
	e.is("Two", Queued, "")
	back()
	e.work()
	e.is("Two", Written, "")
}

func TestAnAlbumNobodyCanReadFailsAlone(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["Two"] = says("r2", year)
	if err := os.Remove(filepath.Join(e.root, "One/1.flac")); err != nil {
		t.Fatal(err)
	}
	e.search()
	e.is("One", Failed, "unreadable")
	e.is("Two", Found, "")
	if a := e.of("One"); a.Retry != RetrySearch {
		t.Errorf("%+v", a)
	}
}

func TestLockedSongsAreLeftOut(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil, nil)
	if err := os.Link(filepath.Join(e.root, "One/2.flac"), filepath.Join(t.TempDir(), "seed.flac")); err != nil {
		t.Skip(err)
	}
	e.scan()
	e.mb.match["One"] = says("r1", year)
	e.search()
	if a := e.of("One"); a.Locked != 1 || a.Missing.Songs != 1 {
		t.Fatalf("%+v", a)
	}
	e.write(All, "One")
	e.work()
	e.is("One", Written, "")
	e.has("One/1.flac", "DATE", "1999")
	e.has("One/2.flac", "DATE")
}

// ── what is not ─────────────────────────────────────────────────────────────

func TestAlbumsAreNeverRegrouped(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.album("Three", nil)
	e.scan()
	e.mb.match["One"] = says("r1", map[string][]string{"album": {"Two"}, "date": {"1999"}})
	e.search("One")
	if a := e.of("One"); !a.All.Regroups || a.Missing.Regroups {
		t.Fatalf("%+v", a)
	}
	e.write(All, "One")
	e.work()
	e.is("One", Failed, "confirm")
	e.has("One/1.flac", "ALBUM", "One")
	e.has("One/1.flac", "DATE")
	// Asked for in the other way it can still go.
	e.write(Missing, "One")
	e.work()
	e.is("One", Written, "")

	// Harmless when it was looked for, not any more when written.
	e.mb.match["Three"] = says("r3", map[string][]string{"album": {"Later"}})
	e.search("Three")
	e.album("Later", nil)
	e.scan()
	e.write(All, "Three")
	e.work()
	e.is("Three", Failed, "confirm")
	e.has("Three/1.flac", "ALBUM", "Three")
}

func TestAChangedFileFailsOnlyItsAlbum(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil, nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	e.search()
	if err := taglib.WriteTags(filepath.Join(e.root, "One/2.flac"), map[string][]string{"COMMENT": {"by hand, and long enough to show"}}, 0); err != nil {
		t.Fatal(err)
	}
	e.write(Missing, "One", "Two")
	e.work()
	e.is("One", Failed, tagging.KeyChanged)
	e.is("Two", Written, "")
	e.has("One/1.flac", "DATE")
	if r := e.run(); r.Undoable != 1 {
		t.Errorf("%d to undo", r.Undoable)
	}

	// Trying again reads the files anew, and asks before it writes.
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.write(Missing, "One")
	e.work()
	e.is("One", Found, "")
	e.write(Missing, "One")
	e.work()
	e.is("One", Written, "")
	e.has("One/2.flac", "COMMENT", "by hand, and long enough to show")
}

func TestAnAlbumGoneMeanwhileIsNoReasonToStop(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["Two"] = says("r2", year)
	all, _ := e.store.AlbumGaps(e.ctx)
	if err := e.job.Search(e.ctx, all, ""); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(e.root, "One"))
	e.scan()
	e.work()
	e.is("One", Failed, tagging.KeyFailed) // named by the API's rules, see its tests
	e.is("Two", Found, "")
}

// ── searching ───────────────────────────────────────────────────────────────

func TestFilesWithoutAnAlbumAreLookedForByTheirFolder(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.root, "Miles Davis - Tutu (1986)/1.flac", nil)
	e.scan()
	e.search()
	if len(e.mb.asked) != 1 || e.mb.asked[0].Artist != "Miles Davis" || e.mb.asked[0].Album != "Tutu" {
		t.Errorf("%+v", e.mb.asked)
	}
}

func TestWithoutAnAnswerOthersGoFirstAndItIsAskedAgain(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	away := func(importing.MatchRequest) (*importing.Match, error) { return nil, errors.New("away") }
	e.mb.match["One"], e.mb.match["Two"] = away, says("r2", year)
	e.search()
	e.is("One", Unavailable, "")
	if len(e.mb.asked) != 1 {
		t.Fatal("asked on at once, as if the next one had it easier")
	}
	e.clock = e.clock.Add(askAgain + time.Second)
	e.step()
	e.is("Two", Found, "")
	if r := e.run(); r.State != RunSearching || r.Searched != 1 {
		t.Errorf("%+v", r)
	}
	// The only one without: at some point that is how it is.
	for range maxTries {
		e.is("One", Unavailable, "")
		e.clock = e.clock.Add(askAgain + time.Second)
		e.job.answered = e.clock.Add(-time.Second)
		e.work()
	}
	e.is("One", Failed, "musicbrainz_unreachable")
	if r := e.run(); r.State != RunReady {
		t.Errorf("%+v", r)
	}
}

func TestAnOutageGivesNoAlbumUp(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.scan()
	e.mb.match["One"] = func(importing.MatchRequest) (*importing.Match, error) { return nil, errors.New("away") }
	e.search()
	for range 5 {
		e.clock = e.clock.Add(askAgain + time.Second)
		e.work()
	}
	e.is("One", Unavailable, "")
	e.mb.match["One"] = says("r1", year)
	e.clock = e.clock.Add(askAgain + time.Second)
	e.work()
	e.is("One", Found, "")
}

func TestStopResumeAndPuttingAside(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.album("Three", nil)
	e.scan()
	// The answer comes after Stop: it is not taken, and asked for again.
	e.mb.asking = func(context.Context) {
		if len(e.mb.asked) == 2 {
			if err := e.job.Stop(e.ctx); err != nil {
				t.Error(err)
			}
		}
	}
	e.search()
	if r := e.run(); r.State != RunStopped || r.Searched != 1 || r.Total != 3 {
		t.Fatalf("%+v", r)
	}
	e.restart()
	e.work()
	if r := e.run(); r.State != RunStopped || r.Searched != 1 {
		t.Fatalf("a stop is forgotten: %+v", r)
	}
	i := slices.IndexFunc(e.run().Albums, func(a Album) bool { return a.State == Waiting })
	aside := e.run().Albums[i]
	if err := e.job.Done(e.ctx, []string{aside.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Resume(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.work()
	e.is(aside.Name, Done, "")
	if r := e.run(); r.State != RunReady || r.Searched != 3 || len(e.mb.asked) != 3 {
		t.Errorf("%+v, asked %d", r, len(e.mb.asked))
	}
}

func TestAnAnswerDoesNotBringBackWhatWasPutAside(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.scan()
	e.mb.match["One"] = says("r1", year)
	e.mb.asking = func(context.Context) {
		if err := e.job.Done(e.ctx, []string{e.of("One").ID}); err != nil {
			t.Error(err)
		}
	}
	e.search()
	e.is("One", Done, "")
}

func TestWhatWasPutAsideCanComeBack(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.album("Three", nil)
	e.scan()
	for i, name := range []string{"One", "Two", "Three"} {
		e.mb.match[name] = says(fmt.Sprint("r", i), year)
	}
	e.search()
	one, two, three := e.of("One").ID, e.of("Two").ID, e.of("Three").ID
	if err := e.job.Done(e.ctx, []string{one, two}); err != nil {
		t.Fatal(err)
	}
	// Whoever stopped the run before still gets it searched for.
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	asked := len(e.mb.asked)
	if err := e.job.Back(e.ctx, []string{one, three}); err != nil {
		t.Fatal(err)
	}
	e.is("One", Waiting, "")
	e.is("Two", Done, "")
	e.is("Three", Found, "")
	e.work()
	e.is("One", Found, "")
	if n := len(e.mb.asked) - asked; n != 1 {
		t.Errorf("asked %d times", n)
	}
}

// ── one after the other ─────────────────────────────────────────────────────

func TestWritingComesBeforeSearching(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	first := ""
	e.mb.asking = func(ctx context.Context) {
		if len(e.mb.asked) == 2 {
			for _, a := range e.run().Albums {
				if a.State == Found {
					first = a.Name
				}
			}
			e.write(Missing, first)
			if ctx.Err() == nil {
				t.Error("the search does not give way")
			}
			if r := e.run(); r.State != RunWriting {
				t.Errorf("%+v", r)
			}
		}
	}
	e.search()
	e.is(first, Written, "")
	if r := e.run(); r.State != RunReady || r.Searched != 2 {
		t.Errorf("the search does not go on: %+v", r)
	}
}

func TestAWriteWaitsForAScanAndCanBeCalledOff(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	e.search()
	e.busy.Store(true)
	e.write(Missing, "One", "Two")
	ctx, stop := context.WithCancel(e.ctx)
	defer stop()
	go e.job.Run(ctx)
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 2000 {
			if ok() {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("not %s: %+v", what, e.run())
	}
	writing := func() bool {
		return slices.ContainsFunc(e.run().Albums, func(a Album) bool { return a.State == Writing })
	}
	until("waiting", writing)
	time.Sleep(20 * time.Millisecond)
	if !writing() {
		t.Fatalf("it did not wait: %+v", e.run())
	}
	if err := e.job.Discard(e.ctx); !errors.Is(err, ErrBusy) {
		t.Errorf("%v", err)
	}
	if err := e.job.Search(e.ctx, []store.AlbumGap{{ID: "x"}}, ""); !errors.Is(err, ErrBusy) {
		t.Errorf("%v", err)
	}
	if err := e.job.Undo(e.ctx); !errors.Is(err, ErrBusy) {
		t.Errorf("%v", err)
	}
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	until("called off", func() bool { return e.run().State == RunReady })
	e.is("One", Found, "")
	e.is("Two", Found, "")
	e.write(Missing, "One")
	e.busy.Store(false)
	until("written", func() bool { return e.of("One").State == Written })
	e.has("One/1.flac", "DATE", "1999")
}

func TestStopFinishesTheAlbumItIsAt(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	e.search()
	e.write(Missing, "One", "Two")
	guard := e.job.turn.Rules.Guard
	e.job.turn.Rules.Guard = func(f func() error) error {
		if err := e.job.Stop(e.ctx); err != nil {
			t.Error(err)
		}
		if r := e.run(); r.State != RunWriting || r.Writing.Total != 1 {
			t.Errorf("%+v", r)
		}
		return guard(f)
	}
	e.work()
	states := []string{e.of("One").State, e.of("Two").State}
	slices.Sort(states)
	if !slices.Equal(states, []string{Found, Written}) {
		t.Errorf("%v", states)
	}
}

// ── taking back ─────────────────────────────────────────────────────────────

func TestTheWholeRunIsTakenBack(t *testing.T) {
	e := newEnv(t)
	for _, n := range []string{"One", "Two", "Three"} {
		e.album(n, nil)
		e.mb.match[n] = says("r-"+n, year)
	}
	e.scan()
	e.search()
	e.write(Missing, "One", "Two")
	e.work()
	// One of them by itself, in the history.
	undo := func(change string) string {
		t.Helper()
		over := make(chan struct{})
		id, err := e.tags.Undo(e.ctx, e.ctx, func(f func() error) error { defer close(over); return e.guard(f) }, change, nil, "", false)
		if err != nil {
			t.Fatal(err)
		}
		<-over
		return id
	}
	first := undo(e.of("One").ChangeID)
	e.is("One", Undone, "")
	if r := e.run(); r.Undoable != 1 {
		t.Errorf("%+v", r)
	}
	undo(first)
	e.is("One", Written, "")

	e.undo()
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Done(e.ctx, []string{e.of("One").ID}); err != nil {
		t.Fatal(err)
	}
	e.is("One", Written, "")
	e.undo()
	if r := e.run(); r.State != RunUndoing || r.Writing.Total != 2 {
		t.Errorf("%+v", r)
	}
	if err := e.job.Write(e.ctx, []string{e.of("Three").ID}, Missing); !errors.Is(err, ErrBusy) {
		t.Errorf("%v", err)
	}
	e.work()
	e.is("One", Undone, "")
	e.is("Two", Undone, "")
	e.has("One/1.flac", "DATE")
	e.has("Two/1.flac", "DATE")
	e.undo()
	if r := e.run(); r.State != RunReady {
		t.Errorf("nothing to take back, and yet: %+v", r)
	}
}

// ── a restart ───────────────────────────────────────────────────────────────

func TestARestartGoesOnWhereItWas(t *testing.T) {
	e := newEnv(t)
	for _, n := range []string{"One", "Two", "Three"} {
		e.album(n, nil)
		e.mb.match[n] = says("r-"+n, year)
	}
	e.scan()
	all, _ := e.store.AlbumGaps(e.ctx)
	if err := e.job.Search(e.ctx, all, ""); err != nil {
		t.Fatal(err)
	}
	e.step()
	e.restart()
	if r := e.run(); r.State != RunSearching || r.Searched != 1 {
		t.Fatalf("%+v", r)
	}
	e.work()
	e.write(Missing, "One", "Two", "Three")

	// Stopped after the first files were written, before that was noted:
	// the history knows.
	a, _, _ := e.job.next(e.ctx)
	started := *a
	started.State = Writing
	e.job.replace(e.ctx, a, &started, nil)
	e.job.do(e.ctx, &started)
	// And one that had not begun.
	b, _, _ := e.job.next(e.ctx)
	begun := *b
	begun.State = Writing
	e.job.replace(e.ctx, b, &begun, nil)

	e.restart()
	e.is(a.Name, Written, "")
	e.is(b.Name, Queued, "")
	if r := e.run(); r.State != RunWriting || r.Writing.Total != 2 || r.Undoable != 1 {
		t.Errorf("%+v", r)
	}
	e.work()
	if r := e.run(); r.State != RunReady || r.Undoable != 3 {
		t.Errorf("%+v", r)
	}
	for _, n := range []string{"One", "Two", "Three"} {
		e.has(n+"/1.flac", "DATE", "1999")
	}
	// The same for an undo.
	e.undo()
	a, _, _ = e.job.next(e.ctx)
	started = *a
	started.State = Writing
	e.job.replace(e.ctx, a, &started, nil)
	e.job.do(e.ctx, &started)
	e.restart()
	e.is(a.Name, Undone, "")
	e.work()
	if r := e.run(); r.Undoable != 0 {
		t.Errorf("%+v", r)
	}
}

// What the judging may think differently of by now is looked for once more,
// and only that: at first it was the doubtful, then the sure.
func TestAlbumsOfAnEarlierJudgingAreLookedForAgain(t *testing.T) {
	e := newEnv(t)
	names := []string{"Clear", "Incomplete", "Doubtful", "Aside"}
	for _, n := range names {
		e.album(n, nil)
		e.mb.match[n] = func(r importing.MatchRequest) (*importing.Match, error) {
			m, err := says("r-"+n, year)(r)
			m.Clear, m.Incomplete = n == "Clear", n == "Incomplete"
			return m, err
		}
	}
	e.scan()
	e.search(names...)
	e.work()
	if err := e.job.Done(e.ctx, []string{e.of("Aside").ID}); err != nil {
		t.Fatal(err)
	}
	e.mb.asked = nil
	e.restart()
	e.work()
	if len(e.mb.asked) != 0 {
		t.Fatalf("%+v", e.mb.asked)
	}
	if _, err := e.job.change(e.ctx, func(a *album) *album {
		next := *a
		if next.Judged = 0; a.Clear || a.Incomplete {
			next.Judged = importing.Judging
		}
		return &next
	}); err != nil {
		t.Fatal(err)
	}
	e.mb.match["Doubtful"] = says("r-Doubtful", year)
	e.restart()
	e.is("Doubtful", Waiting, "")
	e.work()
	if len(e.mb.asked) != 1 || !e.of("Doubtful").Clear {
		t.Fatalf("%+v", e.mb.asked)
	}
	e.is("Aside", Done, "")

	e.mb.asked = nil
	if _, err := e.job.change(e.ctx, func(a *album) *album {
		next := *a
		next.Judged = importing.Judging - 1
		if a.Name == "Doubtful" {
			next.Clear = false
		}
		return &next
	}); err != nil {
		t.Fatal(err)
	}
	e.restart()
	e.is("Clear", Waiting, "")
	e.is("Incomplete", Waiting, "")
	e.is("Doubtful", Waiting, "")
}

// An older change of the album is not what became of this one.
func TestARestartKnowsWhichChangeWasItsOwn(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.scan()
	e.mb.match["One"] = says("r1", year)
	e.search()
	e.write(Missing, "One")
	e.work()
	e.mb.match["One"] = says("r1", map[string][]string{"genre": {"Rock"}})
	e.search()
	e.write(Missing, "One")
	a, _, _ := e.job.next(e.ctx)
	started, err := e.job.started(e.ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	e.job.replace(e.ctx, a, started, nil)
	e.restart()
	e.is("One", Queued, "")
	e.work()
	e.has("One/1.flac", "GENRE", "Rock")
}

func TestAWriteThatGotHalfwayCanBeTakenBack(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil, nil)
	e.scan()
	e.mb.match["One"] = says("r1", year)
	e.search()
	e.write(Missing, "One")
	a, _, _ := e.job.next(e.ctx)
	started := *a
	started.State = Writing
	e.job.replace(e.ctx, a, &started, nil)
	e.job.do(e.ctx, &started)
	if _, err := e.store.DB().Exec(`UPDATE tag_change SET state = 'partial', error = 'denied', detail = 'x'`); err != nil {
		t.Fatal(err)
	}
	e.restart()
	e.is("One", Failed, "denied")
	if r := e.run(); r.Undoable != 1 {
		t.Fatalf("%+v", r)
	}
	// Stop gives it back as it was.
	e.undo()
	e.is("One", Queued, "")
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.is("One", Failed, "denied")
	// Tried again it is looked for, and can still be taken back.
	if a := e.of("One"); a.Retry != RetrySearch {
		t.Errorf("%+v", a)
	}
	e.write(Missing, "One")
	e.work()
	e.is("One", Found, "")
	if r := e.run(); r.Undoable != 1 {
		t.Errorf("%+v", r)
	}
	e.undo()
	e.work()
	e.is("One", Undone, "")
	e.has("One/1.flac", "DATE")
}

func TestAnUndoThatFailedIsTriedAgainAsOne(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.scan()
	e.mb.match["One"] = says("r1", year)
	e.search()
	e.write(Missing, "One")
	e.work()
	real := e.job.turn.Rules.Guard
	e.job.turn.Rules.Guard = func(func() error) error { return errors.New("no") }
	e.undo()
	e.work()
	if a := e.of("One"); a.State != Failed || a.Retry != RetryUndo {
		t.Fatalf("%+v", a)
	}
	e.job.turn.Rules.Guard = real
	e.write(Missing, "One")
	e.work()
	e.is("One", Undone, "")
	e.has("One/1.flac", "DATE")
}

// ── what the page gets ──────────────────────────────────────────────────────

func TestOnlyWhatChangedIsAnswered(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"] = says("r1", year)
	e.search()
	r := e.run()
	if !r.Full || len(r.Albums) != 2 {
		t.Fatalf("%+v", r)
	}
	since := func(rev string) *Run {
		t.Helper()
		got, err := e.job.Status(e.ctx, rev)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := since(r.Rev); got.Full || len(got.Albums) != 0 || got.Rev != r.Rev {
		t.Errorf("%+v", got)
	}
	if err := e.job.Done(e.ctx, []string{e.of("Two").ID}); err != nil {
		t.Fatal(err)
	}
	if got := since(r.Rev); got.Full || len(got.Albums) != 1 || got.Albums[0].State != Done || got.Rev == r.Rev {
		t.Errorf("%+v", got)
	}
	e.restart()
	for _, rev := range []string{r.Rev, "x", e.job.rev.Nonce + ".999", e.job.rev.Nonce + ".-1"} {
		if got := since(rev); !got.Full || len(got.Albums) != 2 {
			t.Errorf("%s: %+v", rev, got)
		}
	}
	release, err := e.job.Release(e.ctx, e.of("One").ID)
	if err != nil || !bytes.Contains(release, []byte(`"r1"`)) {
		t.Errorf("%s %v", release, err)
	}
	if release, err = e.job.Release(e.ctx, "gone"); err != nil || string(release) != "null" {
		t.Errorf("%s %v", release, err)
	}
	if err := e.job.Discard(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.run() != nil {
		t.Error("still there")
	}
	e.restart()
	if e.run() != nil {
		t.Error("there again")
	}
}

// Taken back, but for a value somebody typed meanwhile.
func TestAnUndoSaysWhatItLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.scan()
	e.mb.match["One"] = says("r1", map[string][]string{"date": {"1999"}, "genre": {"Rock"}})
	e.search()
	e.write(Missing, "One")
	e.work()
	if err := taglib.WriteTags(filepath.Join(e.root, "One/1.flac"), map[string][]string{"GENRE": {"Jazz, and long enough to show"}}, 0); err != nil {
		t.Fatal(err)
	}
	e.scan()
	e.undo()
	e.work()
	e.is("One", Undone, "")
	if !e.of("One").Kept {
		t.Error("not said")
	}
	e.has("One/1.flac", "GENRE", "Jazz, and long enough to show")
	e.has("One/1.flac", "DATE")

	e.search()
	e.write(Missing, "One")
	e.work()
	e.undo()
	e.work()
	if a := e.of("One"); a.State != Undone || a.Kept {
		t.Errorf("%+v", a)
	}
}

func TestAnAlbumOfTooManySongsSaysSo(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	song, err := os.ReadFile(filepath.Join(e.root, "One/1.flac"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range importing.MaxMatched {
		if err := os.WriteFile(filepath.Join(e.root, "One", fmt.Sprintf("copy %d.flac", i)), song, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e.scan()
	e.mb.match["One"] = says("r1", year)
	e.search()
	e.is("One", Failed, keyTooMany)
}

func TestHardlinkedSongsAreWrittenOnceAllowed(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil, nil)
	if err := os.Link(filepath.Join(e.root, "One/2.flac"), filepath.Join(t.TempDir(), "seed.flac")); err != nil {
		t.Skip("no hardlinks here:", err)
	}
	e.scan()
	e.mb.match["One"] = says("r1", map[string][]string{"genre": {"Rock"}})
	e.search()
	if a := e.of("One"); a.Locked != 1 || a.Hardlinked != 1 || a.Missing.Songs != 1 {
		t.Fatalf("%+v", a)
	}
	if err := e.job.SetHardlinks(e.ctx, true); err != nil {
		t.Fatal(err)
	}
	e.restart() // it is kept
	e.work()
	if a := e.of("One"); !e.run().Hardlinks || a.Locked != 0 || a.Hardlinked != 1 || a.Missing.Songs != 2 {
		t.Fatalf("%+v", a)
	}
	e.write(Missing, "One")
	e.work()
	e.is("One", Written, "")
	e.has("One/2.flac", "GENRE", "Rock")
}

func TestHardlinksAllowedWhileAnAlbumIsSearchedCountForItToo(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil, nil)
	if err := os.Link(filepath.Join(e.root, "One/2.flac"), filepath.Join(t.TempDir(), "seed.flac")); err != nil {
		t.Skip("no hardlinks here:", err)
	}
	e.scan()
	answer, asked := says("r1", map[string][]string{"genre": {"Rock"}}), 0
	e.mb.match["One"] = func(r importing.MatchRequest) (*importing.Match, error) {
		if asked++; asked == 1 {
			if err := e.job.SetHardlinks(e.ctx, true); err != nil {
				t.Error(err)
			}
		}
		return answer(r)
	}
	e.search()
	e.work()
	if a := e.of("One"); asked != 2 || a.State != Found || a.Locked != 0 || a.Hardlinked != 1 || a.Missing.Songs != 2 {
		t.Errorf("asked %d times: %+v", asked, a)
	}
}

func TestAnUndoIsNotHeldUpByAFileDeletedByHand(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil, nil)
	e.scan()
	e.mb.match["One"] = says("r1", map[string][]string{"genre": {"Rock"}})
	e.search()
	e.write(Missing, "One")
	e.work()
	if err := os.Remove(filepath.Join(e.root, "One/2.flac")); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Undo(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.work()
	e.is("One", Undone, "")
}
