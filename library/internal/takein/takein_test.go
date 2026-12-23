package takein

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// fakeServer is connect with a linked server behind it: files by ref.
type fakeServer struct {
	mu    sync.Mutex
	files map[string][]byte
	// What a ref answers instead of its file.
	errs map[string]error
	// Lengths announced other than the file's own.
	lengths map[string]int64
	covers  map[string][]byte
	// coverType is what a cover is sent as, image/png when empty.
	coverType string
	// block holds a song's answer until the request ends; hang never
	// answers at all.
	block map[string]chan struct{}
	hang  map[string]bool
	// hangCover holds a cover's answer until the request ends; onSong runs
	// when a song is asked for.
	hangCover bool
	onSong    func(ref string)
	asked     []string
}

func (f *fakeServer) Song(ctx context.Context, username, server, ref string) (File, error) {
	f.mu.Lock()
	f.asked = append(f.asked, username+"@"+server+":"+ref)
	err, body, block, hang := f.errs[ref], f.files[ref], f.block[ref], f.hang[ref]
	length, ok := f.lengths[ref]
	onSong := f.onSong
	f.mu.Unlock()
	if onSong != nil {
		onSong(ref)
	}
	if hang {
		<-ctx.Done()
		return File{}, ctx.Err()
	}
	if err != nil {
		return File{}, err
	}
	if body == nil {
		return File{}, &Refusal{Why: WhyNotFound}
	}
	if !ok {
		length = int64(len(body))
	}
	if block != nil {
		// Said once; every try blocks.
		select {
		case <-block:
		default:
			close(block)
		}
		return File{Body: io.NopCloser(&waitingReader{ctx: ctx, data: body[:len(body)/2]}), Length: length}, nil
	}
	return File{Body: io.NopCloser(bytes.NewReader(body)), Length: length}, nil
}

func (f *fakeServer) Cover(ctx context.Context, username, server, coverArt string) (File, error) {
	if f.hangCover {
		<-ctx.Done()
		return File{}, ctx.Err()
	}
	body := f.covers[coverArt]
	if body == nil {
		return File{}, &Refusal{Why: WhyNotFound}
	}
	kind := f.coverType
	if kind == "" {
		kind = "image/png"
	}
	return File{Body: io.NopCloser(bytes.NewReader(body)), Length: int64(len(body)), Type: kind}, nil
}

// pngPicture is a small picture, as a server sends one.
func pngPicture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A cover is kept as the picture it is, whatever the server calls it: a
// page sent as "image/jpeg" would be served on Beacon's own address.
func TestACoverIsTakenInAsThePictureItIs(t *testing.T) {
	e := newEnv(t)
	e.server.coverType = "image/jpeg"
	e.server.covers["al-Page"] = []byte("<html><script>alert(1)</script>")
	e.server.covers["al-Named"] = pngPicture(t)
	e.ask(e.offer("page", tagsOf("Page", "A", "Page", 1)), e.offer("named", tagsOf("Named", "A", "Named", 1)))
	if d := e.work(); d.Done != 2 {
		t.Fatalf("%+v", d)
	}
	if pictures, _ := filepath.Glob(filepath.Join(e.root, "A", "Page", "cover*")); len(pictures) != 0 {
		t.Errorf("a page taken in as a cover: %v", pictures)
	}
	if b, err := os.ReadFile(filepath.Join(e.root, "A", "Named", "cover.png")); err != nil || !bytes.Equal(b, pngPicture(t)) {
		t.Errorf("a picture named otherwise: %v", err)
	}
	if left := e.leftovers(); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// waitingReader hands out half a file, then waits for the request to end.
type waitingReader struct {
	ctx  context.Context
	data []byte
}

func (r *waitingReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

type env struct {
	t      *testing.T
	ctx    context.Context
	st     *store.Store
	root   string
	lib    store.Library
	server *fakeServer
	job    *Job
	// scans counts the scans asked for; Run asks from its own goroutine.
	scans atomic.Int32
	free  uint64
	// src is where the other server's files are made.
	src string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	testmusic.Require(t)
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	root := t.TempDir()
	lib, err := st.EnsureLibrary(ctx, "Music", root)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, ctx: ctx, st: st, root: root, lib: lib, src: t.TempDir(), free: 1 << 40,
		server: &fakeServer{files: map[string][]byte{}, errs: map[string]error{}, lengths: map[string]int64{},
			covers: map[string][]byte{}, block: map[string]chan struct{}{}, hang: map[string]bool{}}}
	e.job = New(st, e.server, func() { e.scans.Add(1) }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.job.free = func(string) (uint64, error) { return e.free, nil }
	e.job.retry = 0
	return e
}

// offer puts a song with these tags on the other server and answers how
// that server describes it.
func (e *env) offer(ref string, tg map[string][]string) store.TakeInSong {
	e.t.Helper()
	p := testmusic.Write(e.t, e.src, ref+".flac", tg)
	body, err := os.ReadFile(p)
	if err != nil {
		e.t.Fatal(err)
	}
	e.server.files[ref] = body
	first := func(k string) string {
		if v := tg[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	return store.TakeInSong{
		MoveInSong: store.MoveInSong{Ref: ref, Title: first("TITLE"), Artist: first("ARTIST"),
			Album: first("ALBUM"), Duration: 1},
		Suffix: "flac", Size: int64(len(body)), CoverArt: "al-" + first("ALBUM"),
	}
}

// askFrom asks for a download of these songs of server.
func (e *env) askFrom(server string, songs ...store.TakeInSong) (Asked, error) {
	return e.job.Queue(e.ctx, Request{Library: e.lib, Username: "admin", Server: server,
		ServerName: server + "'s", Songs: songs})
}

// ask asks for a download of songs of "friend".
func (e *env) ask(songs ...store.TakeInSong) Asked {
	e.t.Helper()
	asked, err := e.askFrom("friend", songs...)
	if err != nil {
		e.t.Fatal(err)
	}
	return asked
}

// work runs every download waiting, one after the other as Run does, and
// answers how the last went.
func (e *env) work() Download {
	e.t.Helper()
	last := ""
	for d := e.job.nextDownload(); d != nil; d = e.job.nextDownload() {
		e.job.run(e.ctx, d)
		last = d.ID
	}
	d, ok := e.job.Download(last)
	if !ok {
		e.t.Fatal("no download ran")
	}
	return d
}

func (e *env) scan() {
	e.t.Helper()
	sc := scanner.New(e.st, 1, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := sc.Run(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

// leftovers are the files in the folder being written to.
func (e *env) leftovers() []string {
	entries, _ := os.ReadDir(filepath.Join(e.root, Folder))
	var out []string
	for _, x := range entries {
		out = append(out, x.Name())
	}
	return out
}

// why is each failed song's reason, by title.
func why(d Download) map[string]string {
	out := map[string]string{}
	for _, f := range d.Failed {
		out[f.Title] = f.Why
	}
	return out
}

func tagsOf(title, artist, album string, track int, extra ...string) map[string][]string {
	tg := testmusic.Song(title, artist, album, track)
	for i := 0; i+1 < len(extra); i += 2 {
		tg[extra[i]] = []string{extra[i+1]}
	}
	return tg
}

// A song arrives under its own tags' names, the album's cover beside it,
// fetched as the admin who asked; the scan that follows finds it.
func TestASongIsPutWhereItsTagsSay(t *testing.T) {
	e := newEnv(t)
	song := e.offer("s1", tagsOf("Opener", "The Band", "First", 1,
		"ALBUMARTIST", "The Band", "DATE", "1999", "DISCNUMBER", "1"))
	e.server.covers["al-First"] = pngPicture(t)
	if asked := e.ask(song); asked.Fetched != 1 || asked.Bytes != song.Size || asked.Download == "" {
		t.Fatalf("%+v", asked)
	}
	d := e.work()
	if d.State != Finished || d.Done != 1 || d.Songs != 1 || len(d.Failed) != 0 {
		t.Fatalf("%+v", d)
	}
	placed := filepath.Join(e.root, "The Band", "First (1999)", "1-01 Opener.flac")
	if _, err := os.Stat(placed); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, "The Band", "First (1999)", "cover.png")); !bytes.Equal(b, pngPicture(t)) {
		t.Errorf("cover: %q", b)
	}
	if got := e.server.asked; len(got) != 1 || got[0] != "admin@friend:s1" {
		t.Errorf("asked %v", got)
	}
	if left := e.leftovers(); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if n := e.scans.Load(); n != 1 {
		t.Errorf("%d scans", n)
	}
	e.scan()
	index, err := e.st.TakeInIndex(e.ctx, e.lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	if there := index.Match("", song.MoveInSong); there != "The Band/First (1999)/1-01 Opener.flac" {
		t.Errorf("not found by the scan: %q", there)
	}
}

// The library's songs are not taken twice: one it had when the request
// came is not fetched at all, one that turns out the same by the file's
// own tags is not kept. Nothing written, nothing to scan.
func TestWhatTheLibraryHasIsNotTakenTwice(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.root, "Mine/Have/01.flac", tagsOf("Have", "Mine", "Have", 1))
	e.scan()

	had := e.offer("had", tagsOf("Have", "Mine", "Have", 1))
	// The server names it otherwise (a bridge's display name), the file
	// says what it is.
	same := e.offer("same", tagsOf("Have", "Mine", "Have", 1))
	same.Artist, same.Title = "Somebody", "Else"
	if asked := e.ask(had, same); asked.There != 1 || asked.Fetched != 1 || asked.Bytes != same.Size {
		t.Fatalf("%+v", asked)
	}
	if d := e.work(); d.There != 1 || d.Done != 0 {
		t.Fatalf("%+v", d)
	}
	if got := e.server.asked; len(got) != 1 || !strings.HasSuffix(got[0], ":same") {
		t.Errorf("asked %v", got)
	}
	if left := e.leftovers(); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.root, "Mine", "Have")); len(entries) != 1 {
		t.Errorf("written anyway: %v", entries)
	}
	if n := e.scans.Load(); n != 0 {
		t.Errorf("%d scans", n)
	}
	// All there: no download at all.
	if asked := e.ask(had); asked.Download != "" || asked.There != 1 {
		t.Errorf("%+v", asked)
	}
}

// A file at the song's place is never written over: the new one gets a
// name of its own.
func TestNothingIsWrittenOver(t *testing.T) {
	e := newEnv(t)
	occupied := filepath.Join(e.root, "Artist", "Album", "01 Song.flac")
	if err := os.MkdirAll(filepath.Dir(occupied), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(occupied, []byte("not music"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.ask(e.offer("s", tagsOf("Song", "Artist", "Album", 1)))
	if d := e.work(); d.Done != 1 {
		t.Fatalf("%+v", d)
	}
	if _, err := os.Stat(filepath.Join(e.root, "Artist", "Album", "01 Song_1.flac")); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(occupied); string(b) != "not music" {
		t.Error("written over")
	}
}

// A file that is not what was announced, or connect away, is fetched once
// more, then listed with why; nothing of it stays.
func TestAWrongFileIsTriedTwiceThenListed(t *testing.T) {
	e := newEnv(t)
	short := e.offer("short", tagsOf("Short", "A", "B", 1))
	e.server.lengths["short"] = int64(len(e.server.files["short"]) + 10)
	long := e.offer("long", tagsOf("Long", "A", "B", 2))
	long.Duration = 200 // a full song announced, a second came
	away := e.offer("away", tagsOf("Away", "A", "B", 3))
	e.server.errs["away"] = ErrUnreachable
	e.ask(short, long, away)
	d := e.work()

	if got := why(d); got["Short"] != WhyIncomplete || got["Long"] != WhyLength || got["Away"] != WhyServer {
		t.Errorf("%v", got)
	}
	if n := len(e.server.asked); n != 6 {
		t.Errorf("asked %d times", n)
	}
	if left := e.leftovers(); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if _, err := os.Stat(filepath.Join(e.root, "A")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("written anyway: %v", err)
	}
}

// A song that failed gets a moment before its next try.
func TestASongTriedAgainWaits(t *testing.T) {
	e := newEnv(t)
	e.job.retry = 200 * time.Millisecond
	flaky := e.offer("flaky", tagsOf("Flaky", "A", "B", 1))
	e.server.errs["flaky"] = errors.New("502")
	e.ask(flaky)
	start := time.Now()
	e.work()
	if took := time.Since(start); took < e.job.retry {
		t.Errorf("tried again after %v", took)
	}
}

// A server that does not hand a file out is not asked again; a disk that
// filled up meanwhile is said, not fetched for.
func TestRefusalsAndAFullDisk(t *testing.T) {
	e := newEnv(t)
	refused := e.offer("refused", tagsOf("No", "A", "B", 1))
	e.server.errs["refused"] = &Refusal{Why: WhyRefused}
	gone := e.offer("gone", tagsOf("Gone", "A", "B", 2))
	e.server.errs["gone"] = &Refusal{Why: WhyNotFound}
	e.ask(refused, gone)
	if d := e.work(); why(d)["No"] != WhyRefused || why(d)["Gone"] != WhyNotFound || len(e.server.asked) != 2 {
		t.Fatalf("%+v asked %v", d, e.server.asked)
	}

	e.ask(e.offer("full", tagsOf("Full", "A", "B", 3)))
	e.free = 1 << 20
	if d := e.work(); why(d)["Full"] != WhyNoSpace || len(e.server.asked) != 2 {
		t.Fatalf("%+v", d)
	}
}

// What does not fit is not asked for: songs on their way to the same disk
// count too.
func TestADownloadThatDoesNotFitIsRefused(t *testing.T) {
	e := newEnv(t)
	one := e.offer("one", tagsOf("One", "A", "B", 1))
	two := e.offer("two", tagsOf("Two", "A", "B", 2))
	e.free = spareBytes + uint64(one.Size+two.Size) - 1
	e.ask(one)
	if _, err := e.askFrom("friend", two); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("%v", err)
	}
	e.work()
	// One is on the disk now, no longer on its way.
	e.free = spareBytes + uint64(two.Size)
	if _, err := e.askFrom("friend", two); err != nil {
		t.Fatal(err)
	}
}

// A song on its way already is not asked for twice; the same id on
// another server is another song.
func TestASongComingIsNotAskedForTwice(t *testing.T) {
	e := newEnv(t)
	one := e.offer("one", tagsOf("One", "A", "B", 1))
	two := e.offer("two", tagsOf("Two", "A", "B", 2))
	e.ask(one, two)
	if asked := e.ask(two, e.offer("three", tagsOf("Three", "A", "B", 3))); asked.Coming != 1 || asked.Fetched != 1 {
		t.Fatalf("%+v", asked)
	}
	// Named otherwise there: fetched, then found by its file's tags.
	elsewhere := two
	elsewhere.Artist, elsewhere.Title = "Somebody", "Else"
	if asked, err := e.askFrom("other", elsewhere); err != nil || asked.Coming != 0 || asked.Fetched != 1 {
		t.Fatalf("%+v %v", asked, err)
	}
	e.work()
	asked := map[string]int{}
	for _, a := range e.server.asked {
		asked[a]++
	}
	if asked["admin@friend:two"] != 1 || asked["admin@other:two"] != 1 {
		t.Errorf("%v", e.server.asked)
	}
	// Through: asked for again, it is there.
	if again := e.ask(two); again.There != 1 || again.Download != "" {
		t.Errorf("%+v", again)
	}
}

// The same song twice in one request, and the same song from a second
// server asked for while the first is still waiting: fetched once.
func TestASongAskedForTwiceBeforeItCameIsFetchedOnce(t *testing.T) {
	e := newEnv(t)
	song := e.offer("s", tagsOf("Once", "A", "B", 1))
	if asked := e.ask(song, song); asked.Fetched != 1 || asked.Coming != 1 {
		t.Fatalf("%+v", asked)
	}
	other := song
	other.Ref = "o"
	e.server.files["o"] = e.server.files["s"]
	if asked, err := e.askFrom("other", other); err != nil || asked.Fetched != 1 {
		t.Fatalf("%+v %v", asked, err)
	}
	if d := e.work(); d.There != 1 || d.Done != 0 {
		t.Errorf("%+v", d)
	}
	if len(e.server.asked) != 1 {
		t.Errorf("asked %v", e.server.asked)
	}
}

// A song a running download has already brought is there, not coming.
func TestASongAlreadyBroughtIsThereWhileTheRestComes(t *testing.T) {
	e := newEnv(t)
	first := e.offer("first", tagsOf("One", "A", "B", 1))
	e.server.block["second"] = make(chan struct{})
	started := e.server.block["second"]
	e.ask(first, e.offer("second", tagsOf("Two", "A", "B", 2)))
	ctx, cancel := context.WithCancel(e.ctx)
	ran := make(chan struct{})
	go func() {
		e.job.Run(ctx)
		close(ran)
	}()
	defer func() {
		cancel()
		<-ran
	}()
	<-started
	if asked := e.ask(first); asked.There != 1 || asked.Coming != 0 {
		t.Errorf("%+v", asked)
	}
}

// A song downloaded twice, or the same recording from two servers, before
// any scan has read the first file: fetched once, the other found there by
// its file's tags. A file deleted by hand meanwhile is fetched again.
func TestASongDownloadedIsThereBeforeTheScan(t *testing.T) {
	e := newEnv(t)
	song := e.offer("s", tagsOf("Twice", "A", "B", 1))
	e.ask(song)
	e.work()
	// Another server's copy, under its own id and names there.
	other := e.offer("o", tagsOf("Twice", "A", "B", 1))
	other.Artist, other.Title = "Somebody", "Else"
	if _, err := e.askFrom("other", other); err != nil {
		t.Fatal(err)
	}
	if d := e.work(); d.There != 1 || d.Done != 0 {
		t.Fatalf("%+v", d)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.root, "A", "B")); len(entries) != 1 {
		t.Errorf("%d files", len(entries))
	}
	if asked := e.ask(song); asked.There != 1 {
		t.Fatalf("%+v", asked)
	}

	if err := os.Remove(filepath.Join(e.root, "A", "B", "01 Twice.flac")); err != nil {
		t.Fatal(err)
	}
	if asked := e.ask(song); asked.Fetched != 1 {
		t.Fatalf("%+v", asked)
	}
}

// A share that holds names decomposed: a file put in place is found there
// by its stored, composed name.
func TestAFileIsFoundUnderADecomposedName(t *testing.T) {
	e := newEnv(t)
	song := e.offer("mowe", tagsOf("Möwe", "A", "B", 1))
	e.ask(song)
	e.work()
	composed := filepath.Join(e.root, "A", "B", tags.NFC("01 Möwe.flac"))
	if err := os.Rename(composed, filepath.Join(e.root, "A", "B", "01 Möwe.flac")); err != nil {
		t.Fatal(err)
	}
	if asked := e.ask(song); asked.There != 1 {
		t.Errorf("%+v", asked)
	}
}

// A song the library knows but whose file is gone is no copy: it is
// fetched again.
func TestAMissingSongIsNoCopy(t *testing.T) {
	e := newEnv(t)
	p := testmusic.Write(t, e.root, "Gone/Album/01.flac", tagsOf("Gone", "Gone", "Album", 1))
	// Not the only song: a library emptied at once is taken for one not
	// mounted, and left as it was.
	testmusic.Write(t, e.root, "Stays/01.flac", tagsOf("Stays", "Stays", "Stays", 1))
	e.scan()
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	e.scan()
	if asked := e.ask(e.offer("back", tagsOf("Gone", "Gone", "Album", 1))); asked.Fetched != 1 {
		t.Fatalf("%+v", asked)
	}
	if d := e.work(); d.Done != 1 {
		t.Fatalf("%+v", d)
	}
}

// No download runs for ever: no larger than announced, than fits or than
// any song; not when nothing comes for a while. A cover that never comes
// holds nothing up.
func TestADownloadIsBounded(t *testing.T) {
	e := newEnv(t)
	e.job.stall = 50 * time.Millisecond
	more := e.offer("more", tagsOf("More", "A", "B", 1))
	e.server.lengths["more"] = -1 // nor while it comes
	big := e.offer("big", tagsOf("Big", "A", "B", 2))
	stalls := e.offer("stalls", tagsOf("Stalls", "A", "B", 3))
	e.server.block["stalls"] = make(chan struct{})
	silent := e.offer("silent", tagsOf("Silent", "A", "B", 4))
	e.server.hang["silent"] = true
	e.server.lengths["stalls"] = -1
	// Their size not known beforehand; room for less than one file.
	more.Size, big.Size, stalls.Size, silent.Size = 0, 0, 0, 0
	e.ask(more, big, stalls, silent)
	e.free = spareBytes + uint64(min(len(e.server.files["more"]), len(e.server.files["big"]))) - 1
	got := why(e.work())
	if got["More"] != WhyTooLarge || got["Big"] != WhyTooLarge || got["Stalls"] != WhyStalled ||
		got["Silent"] != WhyStalled {
		t.Errorf("%v", got)
	}
	if left := e.leftovers(); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	e.free = 1 << 40
	e.server.hangCover = true
	e.ask(e.offer("pictured", tagsOf("Pictured", "C", "D", 1)))
	if d := e.work(); d.Done != 1 {
		t.Errorf("%+v", d)
	}
}

// Run fetches one download after the other, and has each scanned once its
// songs are in place, before it says it is through.
func TestDownloadsRunOneAfterTheOther(t *testing.T) {
	e := newEnv(t)
	var seen []string
	var mu sync.Mutex
	var ids []string
	e.job.written = func() {
		mu.Lock()
		defer mu.Unlock()
		for _, id := range ids {
			d, _ := e.job.Download(id)
			seen = append(seen, d.State)
		}
	}
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	ran := make(chan struct{})
	go func() {
		e.job.Run(ctx)
		close(ran)
	}()
	// Held while asking: it can be through before its id is known here.
	mu.Lock()
	first := e.ask(e.offer("a", tagsOf("A", "X", "Y", 1)))
	ids = []string{first.Download}
	mu.Unlock()
	waitFor(t, func() bool { d, _ := e.job.Download(first.Download); return d.State == Finished })
	mu.Lock()
	second := e.ask(e.offer("b", tagsOf("B", "X", "Y", 2)))
	ids = []string{second.Download}
	mu.Unlock()
	waitFor(t, func() bool { d, _ := e.job.Download(second.Download); return d.State == Finished })
	cancel()
	<-ran
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != Running || seen[1] != Running {
		t.Errorf("scanned when %v", seen)
	}
	if _, ok := e.job.Download("unknown"); ok {
		t.Error("an unknown download answered")
	}
}

// A library stopped halfway leaves no half file behind: the download ends
// with it, and the next start empties the folder anyway.
func TestARestartLeavesNothingHalf(t *testing.T) {
	e := newEnv(t)
	e.server.block["first"] = make(chan struct{})
	started := e.server.block["first"]
	e.ask(e.offer("first", tagsOf("One", "A", "B", 1)), e.offer("second", tagsOf("Two", "A", "B", 2)))
	ctx, cancel := context.WithCancel(e.ctx)
	ran := make(chan struct{})
	go func() {
		e.job.Run(ctx)
		close(ran)
	}()
	<-started
	cancel()
	<-ran
	if left := e.leftovers(); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if n := len(e.server.asked); n != 1 {
		t.Errorf("asked %v after the stop", e.server.asked)
	}

	half := filepath.Join(e.root, Folder, "x.flac")
	if err := os.WriteFile(half, []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Clean(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(half); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("half a file kept: %v", err)
	}
}

// Finished downloads are answered for a while, the oldest forgotten first.
func TestOldDownloadsAreForgotten(t *testing.T) {
	e := newEnv(t)
	var ids []string
	for i := range kept + 2 {
		ref := fmt.Sprint("r", i)
		e.server.errs[ref] = &Refusal{Why: WhyRefused}
		ids = append(ids, e.ask(store.TakeInSong{MoveInSong: store.MoveInSong{Ref: ref, Title: ref}, Suffix: "flac"}).Download)
	}
	e.work()
	for i, id := range ids {
		if _, ok := e.job.Download(id); ok != (i >= 2) {
			t.Errorf("%d: %v", i, ok)
		}
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Names any file system takes, and the scanner sees: nothing hidden behind
// a leading dot, no slash making a folder of its own.
func TestTargetNames(t *testing.T) {
	cases := []struct {
		track tags.Track
		song  store.TakeInSong
		want  string
	}{
		{tags.Track{Title: "T", DisplayArtist: "AC/DC", Album: "Back: In Black?", Track: 3},
			store.TakeInSong{}, "AC_DC/Back_ In Black_/03 T.mp3"},
		{tags.Track{Title: ".hidden", DisplayArtist: "...And You Will Know Us", Album: "Dots..."},
			store.TakeInSong{}, "And You Will Know Us/Dots/hidden.mp3"},
		// Missing tags from the server; nothing at all, placeholders.
		{tags.Track{}, store.TakeInSong{MoveInSong: store.MoveInSong{Title: "From server", Artist: "S"},
			AlbumArtist: "SA", Year: 2001}, "SA/Unknown Album (2001)/From server.mp3"},
		{tags.Track{Compilation: true, DisplayArtist: "One", Title: "x", Album: "Hits"},
			store.TakeInSong{}, "Various Artists/Hits/x.mp3"},
		// Under the first of several.
		{tags.Parse(map[string][]string{"ALBUMARTIST": {"A & B"}, "ARTIST": {"A & B feat. C"}, "ARTISTS": {"A", "B", "C"}, "ALBUM": {"Hits"}, "TITLE": {"x"}}),
			store.TakeInSong{}, "A/Hits/x.mp3"},
		{tags.Track{DisplayAlbumArtist: "\t", Title: "\x00"}, store.TakeInSong{}, "Unknown Artist/Unknown Album/Untitled.mp3"},
	}
	for _, c := range cases {
		if got, err := Target("", c.track, c.song, "mp3"); got != c.want {
			t.Errorf("%q, want %q (%v)", got, c.want, err)
		}
	}
	long, _ := Target("", tags.Track{Title: strings.Repeat("ü", 300)}, store.TakeInSong{}, "flac")
	name := filepath.Base(long)
	if len(name) > 255 || !strings.HasSuffix(name, "ü.flac") {
		t.Errorf("%d bytes: %q", len(name), name)
	}
	for _, s := range []string{"", "../x", "fl ac", "averyverylongone"} {
		if cleanSuffix(s) != "" {
			t.Errorf("suffix %q taken", s)
		}
	}
	if cleanSuffix(" .FLAC") != "flac" {
		t.Error("FLAC")
	}
}

func TestADownloadGoesWhereTheLibrarysPatternPutsIt(t *testing.T) {
	e := newEnv(t)
	e.lib.Pattern = "{artist}/{title}"
	e.ask(e.offer("first", tagsOf("First", "A", "B", 1)))
	if d := e.work(); d.Done != 1 {
		t.Fatalf("%+v", d)
	}
	if _, err := os.Stat(filepath.Join(e.root, "A", "First.flac")); err != nil {
		t.Error(err)
	}
}

// A library whose share is not mounted has an empty folder: nothing is
// written there, neither when asked nor when a download waiting comes up.
// A new library, empty with no songs yet, takes downloads.
func TestNothingIsWrittenIntoAMusicFolderOutOfReach(t *testing.T) {
	e := newEnv(t)
	first := e.offer("first", tagsOf("First", "A", "B", 1))
	if asked := e.ask(first); asked.Fetched != 1 {
		t.Fatalf("an empty new library: %+v", asked)
	}
	if d := e.work(); d.Done != 1 {
		t.Fatalf("%+v", d)
	}
	e.scan()

	waiting := e.ask(e.offer("waiting", tagsOf("Waiting", "A", "B", 2)))
	away := t.TempDir()
	entries, _ := os.ReadDir(e.root)
	for _, x := range entries {
		if err := os.Rename(filepath.Join(e.root, x.Name()), filepath.Join(away, x.Name())); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.askFrom("friend", e.offer("later", tagsOf("Later", "A", "B", 3))); !errors.Is(err, ErrOutOfReach) {
		t.Errorf("asked: %v", err)
	}
	if d := e.work(); d.ID != waiting.Download || why(d)["Waiting"] != WhyUnreachable {
		t.Errorf("%+v", d)
	}
	if entries, _ := os.ReadDir(e.root); len(entries) != 0 {
		t.Errorf("written into the mount point: %v", entries)
	}
}

// A library whose songs are all missing or deleted is no new one: its
// empty folder is a share not mounted all the same.
func TestALibraryOfMissingSongsIsNoNewOne(t *testing.T) {
	e := newEnv(t)
	p := testmusic.Write(t, e.root, "A/01.flac", tagsOf("One", "A", "B", 1))
	e.scan()
	os.Remove(p)
	os.Remove(filepath.Dir(p))
	if _, err := e.st.DB().Exec(`UPDATE song SET missing = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.askFrom("friend", e.offer("x", tagsOf("X", "A", "B", 2))); !errors.Is(err, ErrOutOfReach) {
		t.Errorf("asked: %v", err)
	}
}

// A share gone for a moment during a download is tried again, as a
// download cut short is.
func TestAShareBackAMomentLaterIsDownloadedInto(t *testing.T) {
	e := newEnv(t)
	e.ask(e.offer("first", tagsOf("First", "A", "B", 1)))
	e.work()
	e.scan()
	e.ask(e.offer("second", tagsOf("Second", "A", "B", 2)))

	away := t.TempDir()
	entries, _ := os.ReadDir(e.root)
	for _, x := range entries {
		os.Rename(filepath.Join(e.root, x.Name()), filepath.Join(away, x.Name()))
	}
	e.job.retry = 300 * time.Millisecond
	go func() {
		time.Sleep(100 * time.Millisecond)
		for _, x := range entries {
			os.Rename(filepath.Join(away, x.Name()), filepath.Join(e.root, x.Name()))
		}
	}()
	if d := e.work(); d.Done != 1 {
		t.Errorf("%+v", d)
	}
}

// A share that stays gone holds a download up once, not once per song.
func TestAShareThatStaysGoneIsWaitedForOnce(t *testing.T) {
	e := newEnv(t)
	e.ask(e.offer("first", tagsOf("First", "A", "B", 1)))
	e.work()
	e.scan()
	e.ask(e.offer("a", tagsOf("A1", "A", "B", 2)), e.offer("b", tagsOf("B1", "A", "B", 3)),
		e.offer("c", tagsOf("C1", "A", "B", 4)))
	away := t.TempDir()
	entries, _ := os.ReadDir(e.root)
	for _, x := range entries {
		os.Rename(filepath.Join(e.root, x.Name()), filepath.Join(away, x.Name()))
	}
	e.job.retry = 300 * time.Millisecond
	started := time.Now()
	d := e.work()
	if took := time.Since(started); took > 600*time.Millisecond {
		t.Errorf("took %v", took)
	}
	if len(d.Failed) != 3 || why(d)["C1"] != WhyUnreachable {
		t.Errorf("%+v", d)
	}
}
