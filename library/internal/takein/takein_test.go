package takein

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	// block holds a song's answer until the request ends.
	block map[string]chan struct{}
	asked []string
}

func (f *fakeServer) Song(ctx context.Context, username, server, ref string) (File, error) {
	f.mu.Lock()
	f.asked = append(f.asked, username+"@"+server+":"+ref)
	err, body, block := f.errs[ref], f.files[ref], f.block[ref]
	length, ok := f.lengths[ref]
	f.mu.Unlock()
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
		close(block)
		return File{Body: io.NopCloser(&waitingReader{ctx: ctx, data: body[:len(body)/2]}), Length: length}, nil
	}
	return File{Body: io.NopCloser(bytes.NewReader(body)), Length: length}, nil
}

func (f *fakeServer) Cover(ctx context.Context, username, server, coverArt string) (File, error) {
	body := f.covers[coverArt]
	if body == nil {
		return File{}, &Refusal{Why: WhyNotFound}
	}
	return File{Body: io.NopCloser(bytes.NewReader(body)), Length: int64(len(body)), Type: "image/png"}, nil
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
	lib    int64
	user   string
	server *fakeServer
	job    *Job
	scans  int
	free   uint64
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
	u, err := st.EnsureUser(ctx, "admin", "pw", true)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, ctx: ctx, st: st, root: root, lib: lib.ID, user: u.ID, src: t.TempDir(), free: 1 << 40,
		server: &fakeServer{files: map[string][]byte{}, errs: map[string]error{}, lengths: map[string]int64{},
			covers: map[string][]byte{}, block: map[string]chan struct{}{}}}
	e.job = New(st, e.server, func() { e.scans++ }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.job.free = func(string) (uint64, error) { return e.free, nil }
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

func (e *env) queue(songs ...store.TakeInSong) {
	e.t.Helper()
	if _, err := e.st.QueueTakeIn(e.ctx, e.lib, e.user, "friend", "Friend's", songs, nil, time.Now()); err != nil {
		e.t.Fatal(err)
	}
}

// work takes in every song waiting, one at a time as Run does.
func (e *env) work() {
	e.t.Helper()
	for {
		it, err := e.st.NextTakeIn(e.ctx)
		if errors.Is(err, store.ErrNotFound) {
			return
		}
		if err != nil {
			e.t.Fatal(err)
		}
		if _, err := e.job.one(e.ctx, it); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *env) items(states ...string) []store.TakeInItem {
	e.t.Helper()
	if len(states) == 0 {
		states = []string{store.TakeInWaiting, store.TakeInWriting, store.TakeInDone, store.TakeInThere,
			store.TakeInFailed, store.TakeInStopped}
	}
	out, err := e.st.TakeInInState(e.ctx, 100, states...)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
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
	e.server.covers["al-First"] = []byte("\x89PNG picture")
	e.queue(song)
	e.work()

	done := e.items(store.TakeInDone)
	if len(done) != 1 || done[0].Path != "The Band/First (1999)/1-01 Opener.flac" {
		t.Fatalf("%+v", done)
	}
	if _, err := os.Stat(filepath.Join(e.root, "The Band", "First (1999)", "1-01 Opener.flac")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, "The Band", "First (1999)", "cover.png")); string(b) != "\x89PNG picture" {
		t.Errorf("cover: %q", b)
	}
	if got := e.server.asked; len(got) != 1 || got[0] != "admin@friend:s1" {
		t.Errorf("asked %v", got)
	}
	if left := e.leftovers(); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	e.scan()
	there, err := e.st.TakeInMatch(e.ctx, e.lib, []store.MoveInSong{song.MoveInSong})
	if err != nil || there[0] != done[0].Path {
		t.Errorf("not found by the scan: %v %v", there, err)
	}
}

// The library's songs are not taken twice: one it had when the request
// came is not fetched at all, one that turns out the same by the file's
// own tags is not kept.
func TestWhatTheLibraryHasIsNotTakenTwice(t *testing.T) {
	e := newEnv(t)
	testmusic.Write(t, e.root, "Mine/Have/01.flac", tagsOf("Have", "Mine", "Have", 1))
	e.scan()

	had := e.offer("had", tagsOf("Have", "Mine", "Have", 1))
	// The server names it otherwise (a bridge's display name), the file
	// says what it is.
	same := e.offer("same", tagsOf("Have", "Mine", "Have", 1))
	same.Artist, same.Title = "Somebody", "Else"
	e.queue(had, same)
	e.work()

	there := e.items(store.TakeInThere)
	if len(there) != 2 || there[0].Path != "Mine/Have/01.flac" || there[1].Path != "Mine/Have/01.flac" {
		t.Fatalf("%+v", there)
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
	e.queue(e.offer("s", tagsOf("Song", "Artist", "Album", 1)))
	e.work()

	if done := e.items(store.TakeInDone); len(done) != 1 || done[0].Path != "Artist/Album/01 Song_1.flac" {
		t.Fatalf("%+v", done)
	}
	if b, _ := os.ReadFile(occupied); string(b) != "not music" {
		t.Error("written over")
	}
}

// A file that is not what was announced is fetched again once, then
// listed with why; nothing of it stays.
func TestAWrongFileIsTriedTwiceThenListed(t *testing.T) {
	e := newEnv(t)
	short := e.offer("short", tagsOf("Short", "A", "B", 1))
	e.server.lengths["short"] = int64(len(e.server.files["short"]) + 10)
	long := e.offer("long", tagsOf("Long", "A", "B", 2))
	long.Duration = 200 // a full song announced, a second came
	e.queue(short, long)
	e.work()

	failed := e.items(store.TakeInFailed)
	why := map[string]string{}
	for _, it := range failed {
		why[it.Song.Ref] = it.Detail
		if it.Tries != 1 {
			t.Errorf("%s: %d tries before", it.Song.Ref, it.Tries)
		}
	}
	if why["short"] != WhyIncomplete || why["long"] != WhyLength {
		t.Errorf("%v", why)
	}
	if n := len(e.server.asked); n != 4 {
		t.Errorf("asked %d times", n)
	}
	if left := e.leftovers(); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if _, err := os.Stat(filepath.Join(e.root, "A")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("written anyway: %v", err)
	}
}

// A server that does not hand a file out is not asked again; connect away
// costs nobody a try; a full disk is said before anything is fetched.
func TestRefusalsUnreachableAndAFullDisk(t *testing.T) {
	e := newEnv(t)
	refused := e.offer("refused", tagsOf("No", "A", "B", 1))
	e.server.errs["refused"] = &Refusal{Why: WhyRefused}
	e.queue(refused)
	e.work()
	if failed := e.items(store.TakeInFailed); len(failed) != 1 || failed[0].Detail != WhyRefused || len(e.server.asked) != 1 {
		t.Fatalf("%+v asked %v", failed, e.server.asked)
	}

	away := e.offer("away", tagsOf("Away", "A", "B", 2))
	e.server.errs["away"] = ErrUnreachable
	e.queue(away)
	it, _ := e.st.NextTakeIn(e.ctx)
	if _, err := e.job.one(e.ctx, it); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("%v", err)
	}
	if waiting := e.items(store.TakeInWaiting); len(waiting) != 1 || waiting[0].Tries != 0 {
		t.Fatalf("%+v", waiting)
	}
	delete(e.server.errs, "away")

	e.free = 1 << 20
	e.work()
	if failed := e.items(store.TakeInFailed); len(failed) != 2 || failed[0].Detail != WhyNoSpace {
		t.Fatalf("%+v", failed)
	}
}

// Stopping ends the song being written and the ones waiting; a library
// stopped halfway cleans up on its next start and carries on.
func TestStoppingAndARestartLeaveNothingHalf(t *testing.T) {
	e := newEnv(t)
	first := e.offer("first", tagsOf("One", "A", "B", 1))
	e.server.block["first"] = make(chan struct{})
	started := e.server.block["first"]
	e.queue(first, e.offer("second", tagsOf("Two", "A", "B", 2)))

	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	ran := make(chan struct{})
	go func() {
		e.job.Run(ctx)
		close(ran)
	}()
	<-started
	waitFor(t, func() bool { return e.job.Current() != nil })
	if n, err := e.job.Stop(e.ctx); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	waitFor(t, func() bool { return len(e.items(store.TakeInStopped)) == 2 })
	cancel()
	<-ran
	if left := e.leftovers(); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	// A library that stopped while writing.
	e.queue(e.offer("third", tagsOf("Three", "A", "B", 3)))
	it, _ := e.st.NextTakeIn(e.ctx)
	half := filepath.Join(e.root, Folder, it.ID+".flac")
	if err := os.MkdirAll(filepath.Dir(half), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(half, []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.st.TakeInWritingAt(e.ctx, it.ID, Folder+"/"+it.ID+".flac"); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(half); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("half a file kept: %v", err)
	}
	e.work()
	if done := e.items(store.TakeInDone); len(done) != 1 || done[0].Song.Ref != "third" || done[0].Tries != 0 {
		t.Errorf("%+v", done)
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
		{tags.Track{DisplayAlbumArtist: "\t", Title: "\x00"}, store.TakeInSong{}, "Unknown Artist/Unknown Album/Untitled.mp3"},
	}
	for _, c := range cases {
		if got := Target(c.track, c.song, "mp3"); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	long := Target(tags.Track{Title: strings.Repeat("ü", 300)}, store.TakeInSong{}, "flac")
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
	e.queue(e.offer("back", tagsOf("Gone", "Gone", "Album", 1)))
	e.work()
	if done := e.items(store.TakeInDone); len(done) != 1 || done[0].Path != "Gone/Album/01 Gone.flac" {
		t.Fatalf("%+v %+v", done, e.items())
	}
}
