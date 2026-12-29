package importing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/takein"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

type fakeMatcher struct {
	match func(MatchRequest) (*Match, error)
	cover []byte
	asked []MatchRequest
	// covers are the releases a cover was wanted for.
	covers []string
}

func (m *fakeMatcher) Match(_ context.Context, r MatchRequest) (*Match, error) {
	m.asked = append(m.asked, r)
	if m.match == nil {
		return nil, nil
	}
	return m.match(r)
}

func (m *fakeMatcher) Cover(_ context.Context, id, _, _, _ string) ([]byte, error) {
	m.covers = append(m.covers, id)
	return m.cover, nil
}

type env struct {
	t       *testing.T
	ctx     context.Context
	store   *store.Store
	sc      *scanner.Scanner
	job     *Job
	matcher *fakeMatcher
	root    string // the library
	in      string // the import folder
	now     time.Time
	lib     store.Library
	alike   bool // what comparing by ear says
	heard   int
	deaf    error // why nothing can be listened to
}

func (e *env) Heard(ctx context.Context, a, b store.DuplicateCandidate) (bool, error) {
	return e.Match(ctx, a, b), e.deaf
}

func (e *env) Match(context.Context, store.DuplicateCandidate, store.DuplicateCandidate) bool {
	e.heard++
	return e.alike
}

func newEnv(t *testing.T) *env {
	t.Helper()
	testmusic.Require(t)
	e := &env{t: t, ctx: context.Background(), root: t.TempDir(), in: t.TempDir(), now: time.Now(), matcher: &fakeMatcher{}}
	var err error
	if e.store, err = store.Open(e.ctx, filepath.Join(t.TempDir(), "library.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.store.Close() })
	if _, err := e.store.EnsureLibrary(e.ctx, "Music", e.root); err != nil {
		t.Fatal(err)
	}
	libs, _ := e.store.Libraries(e.ctx)
	e.lib = libs[0]
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.sc = scanner.New(e.store, 2, log)
	tagJob := tagging.New(e.store, e.sc, filepath.Join(t.TempDir(), "covers"), log)
	e.job = New(e.in, e.store, tagJob, e.matcher, func() {}, func() time.Time { return e.sc.Status().LastScan }, log)
	e.job.now = func() time.Time { return e.now }
	e.job.pause = 0
	e.job.WithCopies(duplicates.New(e.store, e, log), func(f func() error) error { return e.sc.WhileIdle(e.ctx, f) })
	e.job.free = func(string) (uint64, error) { return 1 << 50, nil }
	return e
}

// arrive has everything there arrive in full, and matched.
func (e *env) arrive() []Album {
	e.t.Helper()
	e.job.look(e.ctx)
	e.now = e.now.Add(2 * time.Minute)
	e.job.look(e.ctx)
	for e.job.matchNext(e.ctx) {
	}
	return e.job.Status().Albums
}

func (e *env) only() Album {
	e.t.Helper()
	all := e.arrive()
	if len(all) != 1 {
		e.t.Fatalf("%d albums, want one: %+v", len(all), all)
	}
	return all[0]
}

func (e *env) ask(t Take) error {
	if t.Library.ID == 0 {
		t.Library = e.lib
	}
	return e.job.Take(e.ctx, t)
}

func (e *env) take(t Take) {
	e.t.Helper()
	if err := e.ask(t); err != nil {
		e.t.Fatal(err)
	}
	p, waits := e.job.nextTake()
	if !waits {
		e.t.Fatal("nothing queued")
	}
	e.job.take(e.ctx, p)
}

// files are those below a folder, Beacon's own included.
func files(t *testing.T, root string) []string {
	t.Helper()
	out := []string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			out = append(out, rel)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

func (e *env) holds(root string, want ...string) {
	e.t.Helper()
	slices.Sort(want)
	if got := files(e.t, root); !slices.Equal(got, append([]string{}, want...)) {
		e.t.Errorf("files are %q, want %q", got, want)
	}
}

func (e *env) rows() []store.ImportFile {
	e.t.Helper()
	rows, err := e.store.ImportFiles(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return rows
}

func write(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tagged(title, artist, album string, track int, year string) map[string][]string {
	tags := testmusic.Song(title, artist, album, track)
	if year != "" {
		tags["DATE"] = []string{year}
	}
	return tags
}

func (e *env) album() {
	testmusic.Write(e.t, e.in, "drop/one.flac", tagged("One", "A", "Low Tide", 1, "1999"))
	testmusic.Write(e.t, e.in, "drop/two.mp3", tagged("Two", "A", "Low Tide", 2, "1999"))
}

func pngOf(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// ── arriving ────────────────────────────────────────────────────────────────

func TestAnAlbumIsOfferedOnceNothingOfItChangesAnyMore(t *testing.T) {
	e := newEnv(t)
	e.album()
	state := func() string {
		t.Helper()
		e.job.look(e.ctx)
		all := e.job.Status().Albums
		if len(all) != 1 {
			t.Fatalf("%+v", all)
		}
		return all[0].State
	}
	if s := state(); s != Arriving {
		t.Fatalf("just seen: %s", s)
	}
	e.now = e.now.Add(50 * time.Second)
	testmusic.Write(t, e.in, "drop/three.flac", tagged("Three", "A", "Low Tide", 3, ""))
	if s := state(); s != Arriving {
		t.Errorf("another song came: %s", s)
	}
	e.now = e.now.Add(50 * time.Second)
	if s := state(); s != Arriving {
		t.Errorf("the last one is not there for a minute: %s", s)
	}
	e.now = e.now.Add(20 * time.Second)
	if s := state(); s != Ready {
		t.Errorf("all there: %s", s)
	}
	write(t, e.in, "drop/cover.jpg", "being written")
	if s := state(); s != Arriving {
		t.Errorf("its cover is coming: %s", s)
	}
}

func TestADownloadUnderWayKeepsItsAlbumWaiting(t *testing.T) {
	for _, name := range []string{"three.flac.part", "three.flac.!qB", "three.flac.aria2", ".three.flac.Xa3f9Z"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.album()
			write(t, e.in, "drop/"+name, "half")
			if a := e.only(); a.State != Arriving {
				t.Errorf("%s", a.State)
			}
		})
	}
}

// ── albums ──────────────────────────────────────────────────────────────────

func TestAFolderAndItsDiscsAreOneAlbum(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.in, "X/Tide/CD1/a.flac", tagged("a", "A", "Tide (Disc 1)", 1, ""))
	testmusic.Write(t, e.in, "X/Tide/CD2/b.flac", tagged("b", "A", "Tide (Disc 2)", 1, ""))
	testmusic.Write(t, e.in, "X/Other/c.flac", tagged("c", "A", "Other", 1, ""))
	all := e.arrive()
	if len(all) != 2 || all[1].Name != "Tide" || len(all[1].Songs()) != 2 || all[1].Folder != "X/Tide" {
		t.Fatalf("%+v", all)
	}
}

func TestLooseFilesAreTheAlbumsTheyName(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.in, "a.flac", tagged("a", "A", "One", 1, ""))
	testmusic.Write(t, e.in, "b.flac", tagged("b", "A", "One", 2, ""))
	testmusic.Write(t, e.in, "c.flac", tagged("c", "B", "Two", 1, ""))
	write(t, e.in, "c.lrc", "words")
	write(t, e.in, "notes.pdf", "mine")
	all := e.arrive()
	if len(all) != 2 || all[0].Name != "One" || all[1].Name != "Two" {
		t.Fatalf("%+v", all)
	}
	e.take(Take{ID: all[1].ID, Revision: all[1].Revision})
	e.holds(e.root, "B/Two/01 c.flac", "B/Two/01 c.lrc")
	e.holds(e.in, "a.flac", "b.flac", "notes.pdf")
}

func TestAnAlbumWithoutTagsIsNamedByItsFolder(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.in, "Artist - Album (1999) [FLAC]/01 Song.flac", nil)
	a := e.only()
	if a.Name != "Album" || a.Artist != "Artist" {
		t.Errorf("%q by %q", a.Name, a.Artist)
	}
	if asked := e.matcher.asked; len(asked) != 1 || asked[0].Album != "Album" || asked[0].Artist != "Artist" {
		t.Errorf("asked %+v", asked)
	}
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "Unknown Artist/Unknown Album/Song.flac")
}

// ── matches ─────────────────────────────────────────────────────────────────

func matchOf(r MatchRequest, fields map[string][]string) *Match {
	m := &Match{Release: json.RawMessage(`{"id": "r1", "title": "T", "artist": "A"}`), Clear: true, Fields: map[string]map[string][]string{}}
	for _, f := range r.Files {
		m.Fields[f.ID] = fields
	}
	return m
}

func TestAMatchIsWrittenAsItWasShown(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		return matchOf(r, map[string][]string{"album": {"High Tide"}, "date": {"2001-02-03"}}), nil
	}
	e.matcher.cover = pngOf(t, 4)
	a := e.only()
	if a.Matching != MatchFound || !a.Match.Clear {
		t.Fatalf("%+v", a)
	}
	if err := e.ask(Take{ID: a.ID, Revision: a.files, Matched: true}); !errors.Is(err, tagwrite.ErrChanged) {
		t.Errorf("a match nobody has seen: %v", err)
	}
	e.take(Take{ID: a.ID, Revision: a.Revision, Matched: true})
	e.holds(e.root, "A/High Tide (2001)/01 One.flac", "A/High Tide (2001)/02 Two.mp3")
	e.holds(e.in)
	if c, err := tagedit.FrontCover(filepath.Join(e.root, "A/High Tide (2001)/01 One.flac")); err != nil || !bytes.Equal(c, e.matcher.cover) {
		t.Errorf("no cover: %v", err)
	}
}

func TestNoAnswerIsAskedForAgainAndNoMatchIsNot(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.matcher.match = func(MatchRequest) (*Match, error) { return nil, errors.New("away") }
	if a := e.only(); a.Matching != MatchUnavailable {
		t.Fatalf("%s", a.Matching)
	}
	e.matcher.match = nil
	e.now = e.now.Add(askAgain + time.Minute)
	if a := e.only(); a.Matching != MatchNone {
		t.Fatalf("%s", a.Matching)
	}
	e.now = e.now.Add(askAgain + time.Minute)
	e.only()
	if n := len(e.matcher.asked); n != 2 {
		t.Errorf("asked %d times", n)
	}
}

// ── taking in ───────────────────────────────────────────────────────────────

func TestAnAlbumMovesWithWhatBelongsToIt(t *testing.T) {
	e := newEnv(t)
	e.album()
	write(t, e.in, "drop/one.lrc", "words")
	write(t, e.in, "drop/one.en.lrc", "more words")
	write(t, e.in, "drop/cover.jpg", "picture")
	write(t, e.in, "drop/Scans/back.jpg", "back")
	write(t, e.in, "drop/Thumbs.db", "junk")
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	at := "A/Low Tide (1999)/"
	e.holds(e.root, at+"01 One.flac", at+"02 Two.mp3", at+"01 One.lrc", at+"01 One.en.lrc", at+"cover.jpg", at+"Scans/back.jpg")
	if entries, _ := os.ReadDir(e.in); len(entries) != 0 {
		t.Errorf("left: %v", entries)
	}
	st := e.job.Status()
	if len(st.Albums) != 0 || len(st.Taken) != 1 || st.Taken[0].Songs != 2 || len(e.rows()) != 0 {
		t.Errorf("%+v, %v", st, e.rows())
	}
}

func TestDiscsKeepTheirCoverAbove(t *testing.T) {
	e := newEnv(t)
	e.pattern("{album}/CD{disc}/{track} {title}")
	for i, disc := range []string{"1", "2"} {
		tags := tagged("s"+disc, "A", "Tide", 1, "")
		tags["DISCNUMBER"] = []string{disc}
		testmusic.Write(t, e.in, "Tide/Disc "+disc+"/x.flac", tags)
		write(t, e.in, "Tide/Disc "+disc+"/disc.jpg", strings.Repeat("x", i+1))
	}
	write(t, e.in, "Tide/cover.jpg", "picture")
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "Tide/CD1/01 s1.flac", "Tide/CD1/disc.jpg", "Tide/CD2/01 s2.flac", "Tide/CD2/disc.jpg", "Tide/cover.jpg")
}

func TestTypedTagsAndANewCoverAreWritten(t *testing.T) {
	e := newEnv(t)
	e.album()
	write(t, e.in, "drop/cover.jpg", "old picture")
	a := e.only()
	one := a.Songs()[0]
	picture := pngOf(t, 8)
	id, err := e.job.tagging.KeepCover(picture)
	if err != nil {
		t.Fatal(err)
	}
	e.take(Take{ID: a.ID, Revision: a.Revision, Cover: id,
		Changes: []tagging.Change{{ID: one.ID, Revision: one.Revision, Fields: map[string][]string{"title": {"Uno"}}}}})
	at := "A/Low Tide (1999)/"
	e.holds(e.root, at+"01 Uno.flac", at+"02 Two.mp3", at+"cover.png")
	if got, _ := os.ReadFile(filepath.Join(e.root, at, "cover.png")); !bytes.Equal(got, picture) {
		t.Error("the old picture would win over the new one")
	}
}

func TestATypedValueTheFormatCannotHoldIsRefused(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	one := a.Songs()[0]
	err := e.ask(Take{ID: a.ID, Revision: a.Revision,
		Changes: []tagging.Change{{ID: one.ID, Revision: one.Revision, Fields: map[string][]string{"track": {"1", "2"}}}}})
	if ErrorKey(err) != tagging.KeyField || !strings.Contains(ErrorDetail(err), "one.flac") {
		t.Errorf("%v", err)
	}
}

// ── already there ───────────────────────────────────────────────────────────

func (e *env) have(rel string, tags map[string][]string) {
	e.t.Helper()
	testmusic.Write(e.t, e.root, rel, tags)
	if err := e.sc.Run(e.ctx); err != nil {
		e.t.Fatal(err)
	}
	e.job.shelved = time.Time{}
}

func TestASongThatIsThereStaysAndIsNotOverwritten(t *testing.T) {
	e := newEnv(t)
	e.have("A/Low Tide (1999)/01 One.flac", tagged("One", "A", "Low Tide", 1, "1999"))
	before, _ := os.ReadFile(filepath.Join(e.root, "A/Low Tide (1999)/01 One.flac"))
	e.album()
	a := e.only()
	there, err := e.job.Present(e.ctx, []Album{a}, false)
	if err != nil || len(there[e.lib.ID]) != 1 {
		t.Fatalf("%v %v", there, err)
	}
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "A/Low Tide (1999)/01 One.flac", "A/Low Tide (1999)/02 Two.mp3")
	e.holds(e.in, "drop/one.flac")

	// All that is left is there; by hand it goes in all the same.
	a = e.only()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); !errors.Is(err, ErrNothing) {
		t.Errorf("%v", err)
	}
	e.take(Take{ID: a.ID, Revision: a.Revision, Songs: []string{a.Songs()[0].ID}})
	e.holds(e.root, "A/Low Tide (1999)/01 One.flac", "A/Low Tide (1999)/01 One_1.flac", "A/Low Tide (1999)/02 Two.mp3")
	if after, _ := os.ReadFile(filepath.Join(e.root, "A/Low Tide (1999)/01 One.flac")); !bytes.Equal(before, after) {
		t.Error("the song that was there changed")
	}
}

// Whether an album joins one of the library's depends on the tags it gets, and
// has to be what the scan then makes of it.
func TestTheAlbumThatWouldBeJoinedIsNamed(t *testing.T) {
	e := newEnv(t)
	e.have("x/01.flac", tagged("Zero", "A", "High Tide", 9, "2001"))
	e.have("y/01.flac", tagged("Other", "Somebody else", "Low Tide", 9, "1999"))
	e.album()
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		return matchOf(r, map[string][]string{"album": {"High Tide"}}), nil
	}
	into := func(a Album) Into {
		t.Helper()
		there, err := e.job.Present(e.ctx, []Album{a}, false)
		if err != nil {
			t.Fatal(err)
		}
		out, err := e.job.Into(e.ctx, []Album{a}, there)
		if err != nil {
			t.Fatal(err)
		}
		return out[e.lib.ID][a.ID]
	}
	a := e.only()
	// The other "Low Tide" is by somebody else.
	if got := into(a); got.Matched.Name != "High Tide" || got.Matched.ID == "" || got.Own.Name != "" {
		t.Errorf("%+v", got)
	}
	before := len(e.albums())
	e.take(Take{ID: a.ID, Revision: a.Revision, Matched: true})
	if err := e.sc.Run(e.ctx); err != nil {
		t.Fatal(err)
	}
	if after := len(e.albums()); after != before {
		t.Errorf("%d albums, were %d", after, before)
	}
}

func TestAnAlbumAddedJustNowCanBeJoinedBeforeAnyScan(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.in, "drop/one.flac", tagged("One", "A", "Low Tide", 1, "1999"))
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	testmusic.Write(t, e.in, "later/two.flac", tagged("Two", "A", "Low Tide", 2, "1999"))
	a = e.only()
	out, err := e.job.Into(e.ctx, []Album{a}, nil)
	if err != nil || out[e.lib.ID][a.ID].Own != (AlbumIn{Name: "Low Tide"}) {
		t.Errorf("%v %v", out, err)
	}
}

func TestTheSameSongOnAnotherAlbumIsNotThere(t *testing.T) {
	e := newEnv(t)
	same := tagged("One", "A", "Best Of", 1, "")
	same["MUSICBRAINZ_TRACKID"] = []string{"11111111-1111-4111-8111-111111111111"}
	e.have("x.flac", same)
	other := tagged("One", "A", "Low Tide", 1, "")
	other["MUSICBRAINZ_TRACKID"] = same["MUSICBRAINZ_TRACKID"]
	testmusic.Write(t, e.in, "drop/one.flac", other)
	a := e.only()
	if there, _ := e.job.Present(e.ctx, []Album{a}, false); len(there[e.lib.ID]) != 0 {
		t.Errorf("%v", there)
	}
}

func TestASecondCopyIsRecognisedBeforeAnyScan(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.album()
	a = e.only()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); !errors.Is(err, ErrNothing) {
		t.Errorf("%v", err)
	}
}

// ── what stays ──────────────────────────────────────────────────────────────

func TestAHardlinkedFileStaysAndIsNotOfferedAgain(t *testing.T) {
	e := newEnv(t)
	e.album()
	seeded := filepath.Join(t.TempDir(), "seeded.flac")
	if err := os.Link(filepath.Join(e.in, "drop/one.flac"), seeded); err != nil {
		t.Skip(err)
	}
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.in, "drop/one.flac")
	if all := e.arrive(); len(all) != 0 || e.job.Status().Kept != 1 {
		t.Fatalf("offered again: %+v", all)
	}
	// Another file under that name is another song.
	os.Remove(filepath.Join(e.in, "drop/one.flac"))
	testmusic.Write(t, e.in, "drop/one.flac", tagged("New", "A", "Newer", 1, ""))
	if a := e.only(); a.Name != "Newer" {
		t.Errorf("%+v", a)
	}
}

// ── going wrong ─────────────────────────────────────────────────────────────

func TestAnAlbumThatChangedSinceIsNotTakenIn(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); !errors.Is(err, ErrBusy) {
		t.Errorf("twice: %v", err)
	}
	// The second song is another one by the time it is copied.
	testmusic.Write(t, e.in, "drop/two.mp3", tagged("Changed", "A", "Low Tide", 2, "1999"))
	os.Chtimes(filepath.Join(e.in, "drop/two.mp3"), time.Now(), time.Now().Add(time.Hour))
	p, _ := e.job.nextTake()
	e.job.take(e.ctx, p)
	e.holds(e.root)
	e.holds(e.in, "drop/one.flac", "drop/two.mp3")
	st := e.job.Status().Albums[0]
	if st.State != Failed || st.Error != tagging.KeyChanged || len(e.rows()) != 0 {
		t.Errorf("%+v %v", st, e.rows())
	}
	e.arrive()
	a = e.only()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
		t.Errorf("cannot be tried again: %v", err)
	}
}

func TestIfOneFileFindsNoPlaceAllGoBack(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	// The second song's folder cannot be made: a file has its name.
	e.pattern("{title}/{track}")
	write(t, e.root, "Two", "in the way")
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "Two")
	e.holds(e.in, "drop/one.flac", "drop/two.mp3")
	if st := e.job.Status().Albums[0]; st.State != Failed || len(e.rows()) != 0 {
		t.Errorf("%+v %v", st, e.rows())
	}
}

func TestADiskThatIsFullIsSaidBefore(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	e.job.free = func(string) (uint64, error) { return 1 << 20, nil }
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); ErrorKey(err) != KeyNoSpace || !errors.Is(err, takein.ErrNoSpace) {
		t.Errorf("%v", err)
	}
}

// stopped is a file as a stop leaves it: its copy in the library, the row
// in this state, the original still there.
func (e *env) stopped(state string) (from, to string) {
	e.t.Helper()
	from = testmusic.Write(e.t, e.in, "drop/one.flac", tagged("One", "A", "Low Tide", 1, ""))
	to = testmusic.Write(e.t, e.root, "A/Low Tide/01 One.flac", tagged("One", "A", "Low Tide", 1, ""))
	write(e.t, e.root, "other.txt", "x")
	fi, _ := os.Lstat(from)
	sum, size, _ := sumOf(to)
	if err := e.store.SaveImportFile(e.ctx, store.ImportFile{Path: "drop/one.flac", Size: fi.Size(), MtimeNS: fi.ModTime().UnixNano(),
		LibraryID: e.lib.ID, State: state, ToPath: "A/Low Tide/01 One.flac", ToSize: size, ToSHA256: sum}); err != nil {
		e.t.Fatal(err)
	}
	return from, to
}

func TestAStopBeforeAllWereInPlaceIsTakenBack(t *testing.T) {
	e := newEnv(t)
	e.stopped(store.ImportPlacing)
	write(t, e.root, Folder+"/half.flac", "half")
	e.job.settleOpen(e.ctx)
	e.holds(e.root, "other.txt")
	e.holds(e.in, "drop/one.flac")
	if len(e.rows()) != 0 {
		t.Errorf("%v", e.rows())
	}
}

func TestAStopAfterAllWereInPlaceIsFinished(t *testing.T) {
	e := newEnv(t)
	e.stopped(store.ImportPlaced)
	e.job.settleOpen(e.ctx)
	e.holds(e.root, "A/Low Tide/01 One.flac", "other.txt")
	e.holds(e.in)
	if len(e.rows()) != 0 {
		t.Errorf("%v", e.rows())
	}
}

// Neither copy is ever the last one to go.
func TestAStopNeverCostsTheOnlyCopy(t *testing.T) {
	for _, state := range []string{store.ImportPlacing, store.ImportPlaced} {
		t.Run(state+", original gone", func(t *testing.T) {
			e := newEnv(t)
			from, _ := e.stopped(state)
			os.Remove(from)
			write(t, e.in, "another.txt", "x")
			e.job.settleOpen(e.ctx)
			e.holds(e.root, "A/Low Tide/01 One.flac", "other.txt")
		})
		t.Run(state+", copy gone", func(t *testing.T) {
			e := newEnv(t)
			_, to := e.stopped(state)
			os.Remove(to)
			e.job.settleOpen(e.ctx)
			e.holds(e.in, "drop/one.flac")
		})
		t.Run(state+", copy written since", func(t *testing.T) {
			e := newEnv(t)
			_, to := e.stopped(state)
			os.WriteFile(to, []byte("somebody else's"), 0o644)
			e.job.settleOpen(e.ctx)
			e.holds(e.in, "drop/one.flac")
			e.holds(e.root, "A/Low Tide/01 One.flac", "other.txt")
		})
	}
}

// A share that is away shows an empty folder: that says nothing.
func TestWhileAShareIsAwayAStopIsNotSettled(t *testing.T) {
	e := newEnv(t)
	from, _ := e.stopped(store.ImportPlaced)
	os.RemoveAll(filepath.Dir(from))
	e.job.settleOpen(e.ctx)
	if len(e.rows()) != 1 {
		t.Errorf("%v", e.rows())
	}
}

// ── the folder ──────────────────────────────────────────────────────────────

func TestWithoutTheFolderThereIsNoImport(t *testing.T) {
	e := newEnv(t)
	e.job.root = filepath.Join(e.in, "nothing")
	e.job.look(e.ctx)
	if st := e.job.Status(); st.State != Off {
		t.Errorf("%+v", st)
	}
}

func TestAFolderOfTheMusicIsRefused(t *testing.T) {
	table := `1 0 0:30 / / rw - overlay o rw
2 1 8:1 /srv/music /music rw - ext4 /dev/sda1 rw
3 1 8:1 /srv/music/new\040ones /import rw - ext4 /dev/sda1 rw
4 1 8:1 /srv/inbox /inbox rw - ext4 /dev/sda1 rw
5 1 8:2 /srv/music /usb rw - ext4 /dev/sdb1 rw`
	info := filepath.Join(t.TempDir(), "mountinfo")
	os.WriteFile(info, []byte(table), 0o644)
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"/import", "/music", true},
		{"/import", "/music/new ones/deep", true},
		{"/import", "/music/old", false},
		{"/inbox", "/music", false},
		{"/usb", "/music", false},
		{"/music/x", "/music", true},
		{"/elsewhere", "/music", false},
	} {
		if got := overlap(info, c.a, c.b); got != c.want {
			t.Errorf("%s and %s: %v", c.a, c.b, got)
		}
	}
}

// ── the edges ───────────────────────────────────────────────────────────────

func TestAPartOfAnAlbumLeavesTheRestAsItIs(t *testing.T) {
	e := newEnv(t)
	e.album()
	write(t, e.in, "drop/one.lrc", "words")
	write(t, e.in, "drop/cover.jpg", "picture")
	write(t, e.in, "drop/Scans/back.jpg", "back")
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision, Songs: []string{a.Songs()[0].ID}})
	at := "A/Low Tide (1999)/"
	e.holds(e.root, at+"01 One.flac", at+"01 One.lrc", at+"cover.jpg")
	e.holds(e.in, "drop/two.mp3", "drop/cover.jpg", "drop/Scans/back.jpg")
}

func TestASongWrittenAgainInTheSameLengthIsAnotherOne(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(e.in, "drop/two.mp3"), later, later)
	p, _ := e.job.nextTake()
	e.job.take(e.ctx, p)
	e.holds(e.root)
	e.holds(e.in, "drop/one.flac", "drop/two.mp3")
}

func TestAnAlbumWithGuestsAndNoAlbumArtistGoesIntoOneFolder(t *testing.T) {
	e := newEnv(t)
	for i, artist := range []string{"A", "A feat. B"} {
		tags := tagged("s", artist, "Tide", i+1, "")
		delete(tags, "ALBUMARTIST")
		testmusic.Write(t, e.in, "drop/"+string(rune('a'+i))+".flac", tags)
	}
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "A/Tide/01 s.flac", "A/Tide/02 s.flac")
}

func TestWhyAnAlbumFailedStaysUntilItIsTriedAgain(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	e.pattern("{title}/{track}")
	write(t, e.root, "Two", "in the way")
	e.take(Take{ID: a.ID, Revision: a.Revision})
	if a := e.only(); a.State != Failed || a.Error == "" {
		t.Errorf("%s %q", a.State, a.Error)
	}
	e.pattern("{title}")
	os.Remove(filepath.Join(e.root, "Two"))
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "One.flac", "Two.mp3")
}

func TestTwoSongsOfOneNameOnAnAlbumAreTwo(t *testing.T) {
	e := newEnv(t)
	e.have("x.flac", tagged("Interlude", "A", "Tide", 3, ""))
	testmusic.Write(t, e.in, "drop/i.flac", tagged("Interlude", "A", "Tide", 7, ""))
	a := e.only()
	if there, _ := e.job.Present(e.ctx, []Album{a}, false); len(there[e.lib.ID]) != 0 {
		t.Errorf("%v", there)
	}
}

func (e *env) pattern(p string) {
	e.t.Helper()
	if _, err := e.store.DB().Exec(`UPDATE library SET path_pattern = ? WHERE id = ?`, p, e.lib.ID); err != nil {
		e.t.Fatal(err)
	}
	e.lib.Pattern = p
}

func TestAnAlbumOfSeveralArtistsIsFiledUnderTheFirst(t *testing.T) {
	e := newEnv(t)
	for i, artists := range [][]string{{"Dave", "Sia"}, {"Dave"}} {
		tags := tagged("S"+strconv.Itoa(i+1), "X", "Duets", i+1, "")
		tags["ALBUMARTIST"], tags["ARTISTS"] = []string{"Dave & Sia"}, artists
		testmusic.Write(t, e.in, "drop/"+strconv.Itoa(i+1)+".flac", tags)
	}
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "Dave/Duets/01 S1.flac", "Dave/Duets/02 S2.flac")
}

// A whole library takes long to be read: what is read is there meanwhile.
func TestAlbumsAreShownWhileOthersAreRead(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{"a", "b", "c"} {
		testmusic.Write(t, e.in, name+"/1.flac", tagged("One", "A", "Album "+name, 1, ""))
	}
	e.job.look(e.ctx)
	e.now = e.now.Add(2 * time.Minute)
	walk := func() []*folder {
		w := &walker{job: e.job, files: map[string]*file{}, unfinished: map[string]bool{}}
		if err := w.walk(e.ctx, "."); err != nil {
			t.Fatal(err)
		}
		return e.job.group(w)
	}
	e.job.shown = 0
	folders, shown := walk(), 0
	more := e.job.readAll(e.ctx, folders, func(read, toRead int) bool {
		shown++
		if read != 1 || toRead != 3 {
			t.Errorf("read %d of %d, want 1 of 3", read, toRead)
		}
		e.job.show(folders, true, 0, 0, read, toRead)
		st := e.job.Status()
		states := map[string]int{}
		for _, a := range st.Albums {
			states[a.State]++
			if a.State == Reading {
				if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); !errors.Is(err, tagwrite.ErrChanged) {
					t.Errorf("an album being read is taken in: %v", err)
				}
			}
		}
		if states[Ready] != 1 || states[Reading] != 2 || st.Read != 1 || st.ToRead != 3 {
			t.Errorf("shown are %v, %d of %d", states, st.Read, st.ToRead)
		}
		return false
	})
	if more || shown != 1 {
		t.Errorf("read on after being told to stop: %v, shown %d times", more, shown)
	}
	// What was read then is not read again.
	left := 0
	e.job.shown = time.Hour
	for _, f := range walk() {
		if f.songs[0].song == nil {
			left++
		}
	}
	if left == 3 {
		t.Error("nothing that was read was kept")
	}
	e.job.look(e.ctx)
	st := e.job.Status()
	for _, a := range st.Albums {
		if a.State != Ready {
			t.Errorf("%s is %s", a.Name, a.State)
		}
	}
	if len(st.Albums) != 3 || st.ToRead != 0 || st.Looking {
		t.Errorf("not through: %+v", st)
	}
}

func TestTheFirstLookSaysThatItLooks(t *testing.T) {
	e := newEnv(t)
	e.album()
	seen := false
	e.job.now = func() time.Time {
		seen = seen || (e.job.looking && e.job.state == OK)
		return e.now
	}
	e.job.look(e.ctx)
	if !seen || e.job.Status().Looking {
		t.Error("the first look does not say when it looks")
	}
}

// The song's name is taken by another one: its lyrics go where it goes.
func TestLyricsFollowASongThatGetsAnotherName(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.in, "drop/a.flac", tagged("One", "A", "Low Tide", 1, "1999"))
	write(t, e.in, "drop/a.lrc", "mine")
	a := e.only()
	write(t, e.root, "A/Low Tide (1999)/01 One.flac", "another one")
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "A/Low Tide (1999)/01 One.flac", "A/Low Tide (1999)/01 One_1.flac", "A/Low Tide (1999)/01 One_1.lrc")
}

func TestAFileThatCouldNotBeReadForAMomentIsReadAgain(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	e := newEnv(t)
	e.album()
	at := filepath.Join(e.in, "drop/one.flac")
	os.Chmod(at, 0)
	before := e.only()
	if s := before.Songs()[0]; s.Locked != tagging.LockedUnreadable {
		t.Fatalf("%+v", s)
	}
	os.Chmod(at, 0o644)
	e.now = e.now.Add(askAgain)
	after := e.only()
	if s := after.Songs()[0]; s.Locked != "" || after.Revision == before.Revision {
		t.Errorf("%+v", s)
	}
}

func TestAnAlbumOfTooManySongsIsNotSaidToBeUnknown(t *testing.T) {
	e := newEnv(t)
	e.album()
	e.arrive()
	for id, a := range e.job.albums {
		many := *a
		many.Matching = MatchWaiting
		for len(many.songs) <= MaxMatched {
			many.songs = append(many.songs, a.songs[0])
		}
		e.job.albums[id] = &many
	}
	e.matcher.asked = nil
	e.job.matchNext(e.ctx)
	if a := e.job.Status().Albums[0]; a.Matching != MatchTooMany || len(e.matcher.asked) != 0 {
		t.Errorf("%s, asked %d times", a.Matching, len(e.matcher.asked))
	}
}

func TestTwoSongsOfOneNameKeepTheirLyrics(t *testing.T) {
	e := newEnv(t)
	first, second := tagged("One", "A", "Low Tide", 1, "1999"), tagged("One", "A", "Low Tide", 1, "1999")
	second["COMMENT"] = []string{"another take"}
	testmusic.Write(t, e.in, "drop/a.flac", first)
	testmusic.Write(t, e.in, "drop/b.flac", second)
	write(t, e.in, "drop/a.lrc", "words")
	write(t, e.in, "drop/b.lrc", "words")
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.root, "A/Low Tide (1999)/01 One.flac", "A/Low Tide (1999)/01 One.lrc",
		"A/Low Tide (1999)/01 One_1.flac", "A/Low Tide (1999)/01 One_1.lrc")
}

func TestAlbumsInLineCountTowardsTheSpace(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	size := int64(0)
	for _, s := range a.songs {
		size += s.size
	}
	e.job.free = func(string) (uint64, error) { return uint64(size) + 256<<20, nil }
	e.job.mu.Lock()
	e.job.queue = append(e.job.queue, plan{lib: e.lib, songs: a.songs[:1]})
	e.job.mu.Unlock()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); ErrorKey(err) != KeyNoSpace {
		t.Errorf("%v", err)
	}
}

func TestWhatIsLeftOfTheAlbumBeingCopiedCountsTowardsTheSpace(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	size := int64(0)
	for _, s := range a.songs {
		size += s.size
	}
	e.job.free = func(string) (uint64, error) { return uint64(size) + 256<<20, nil }
	at := &Album{ID: "at"}
	set := func(done int) {
		e.job.mu.Lock()
		defer e.job.mu.Unlock()
		at.Done = done
		e.job.albums["at"], e.job.at = at, &plan{lib: e.lib, album: at, songs: a.songs[:1]}
	}
	set(0)
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); ErrorKey(err) != KeyNoSpace {
		t.Errorf("nothing copied yet: %v", err)
	}
	set(1)
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
		t.Errorf("copied already: %v", err)
	}
}

func TestADiskThatFilledUpWhileWaitingIsSaid(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	asked := 0
	e.job.free = func(string) (uint64, error) {
		if asked++; asked == 1 {
			return 1 << 40, nil
		}
		return 1 << 20, nil
	}
	e.take(Take{ID: a.ID, Revision: a.Revision})
	if st := e.job.Status().Albums[0]; st.State != Failed || st.Error != KeyNoSpace {
		t.Errorf("%+v", st)
	}
	e.holds(e.in, "drop/one.flac", "drop/two.mp3")
}

func TestWhatIsTakenInCanBeWrittenByWhoMayWriteThere(t *testing.T) {
	e := newEnv(t)
	e.album()
	if err := os.Chmod(e.root, 0o775); err != nil {
		t.Fatal(err)
	}
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	files := 0
	err := filepath.WalkDir(e.root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		want := os.FileMode(0o775)
		if !d.IsDir() {
			want = 0o664
			files++
		}
		if err == nil && fi.Mode().Perm() != want {
			t.Errorf("%s has %v", p, fi.Mode())
		}
		return err
	})
	if err != nil || files == 0 {
		t.Errorf("%v, %d files", err, files)
	}
}
