package importing

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.senan.xyz/taglib"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

func (e *env) there(closer bool) map[string]There {
	e.t.Helper()
	a := e.only()
	all, err := e.job.Present(e.ctx, []Album{a}, closer)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]There{}
	for _, s := range a.Songs() {
		if t, has := all[e.lib.ID][s.ID]; has {
			out[s.Path] = t
		}
	}
	return out
}

func (e *env) listen() {
	for e.job.listenNext(e.ctx) {
	}
}

// ── which songs are the same ────────────────────────────────────────────────

func TestAnotherVersionIsAnotherSong(t *testing.T) {
	for title, there := range map[string]bool{
		"Song":                  true,
		"Song (Radio Edit)":     true,
		"Song (2012 Remaster)":  true,
		"Song (Live)":           false,
		"Song (Acoustic)":       false,
		"Song (Somebody Remix)": false,
		"Song - Extended Mix":   false,
		"Other Song":            false,
	} {
		t.Run(title, func(t *testing.T) {
			e := newEnv(t)
			e.have("x.mp3", tagged("Song", "A", "Tide", 1, ""))
			testmusic.Write(t, e.in, "drop/a.flac", tagged(title, "A feat. B", "Tide", 1, ""))
			if got := len(e.there(false)) == 1; got != there {
				t.Errorf("there: %v", got)
			}
		})
	}
}

// Another length is another cut or another song: the sound says which, in
// the background first, and before anything is done for certain.
func TestAnotherLengthIsListenedTo(t *testing.T) {
	for _, alike := range []bool{true, false} {
		e := newEnv(t)
		e.alike = alike
		e.have("x.mp3", tagged("Song", "A", "Tide", 1, ""))
		if _, err := e.store.DB().Exec(`UPDATE song SET duration = 200`); err != nil {
			t.Fatal(err)
		}
		testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
		if got := e.there(false)["drop/a.flac"]; !got.Checking || e.heard != 0 {
			t.Errorf("not known yet: %+v, heard %d", got, e.heard)
		}
		e.listen()
		got, there := e.there(false)["drop/a.flac"]
		if there != alike || got.OtherCut != alike || got.Checking || e.heard != 1 {
			t.Errorf("alike %v: %v %+v, heard %d", alike, there, got, e.heard)
		}
	}
}

// ── replacing ───────────────────────────────────────────────────────────────

func (e *env) replace() {
	e.t.Helper()
	a := e.only()
	there := e.there(false)
	var ids []string
	replace := map[string]string{}
	for _, s := range a.Songs() {
		ids = append(ids, s.ID)
		if t, has := there[s.Path]; has {
			replace[s.ID] = t.SongID
		}
	}
	e.take(Take{ID: a.ID, Revision: a.Revision, Songs: ids, Replace: replace})
}

func (e *env) scan() {
	e.t.Helper()
	if err := e.sc.Run(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) songs() map[string]string {
	e.t.Helper()
	all, err := e.store.DuplicateCandidates(e.ctx, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range all {
		out[s.Path] = s.ID
	}
	return out
}

func TestABetterFileTakesTheOldOnesPlace(t *testing.T) {
	e := newEnv(t)
	e.have("Old/place.mp3", tagged("Song", "A", "Tide", 1, ""))
	write(t, e.root, "Old/place.lrc", "words")
	user, err := e.store.CreateUser(e.ctx, "u", "h", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.DB().Exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating, play_count)
		VALUES (?, 'song', ?, 5, 4, 7)`, user.ID, e.songs()["Old/place.mp3"]); err != nil {
		t.Fatal(err)
	}
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	if got := e.there(false)["drop/a.flac"]; got.Quality != 1 || got.Format != "MP3" {
		t.Errorf("%+v", got)
	}
	e.replace()
	if st := e.job.Status(); len(st.Taken) != 1 || st.Taken[0].Replaced != 1 {
		t.Fatalf("%+v", st)
	}
	// Until a scan has read the new one, the old one stays.
	e.job.settleOpen(e.ctx)
	e.holds(e.root, "Old/place.flac", "Old/place.lrc", "Old/place.mp3")
	if e.job.nextLook() != lookForScan {
		t.Error("nothing looks for it")
	}
	e.scan()
	e.job.settleOpen(e.ctx)
	e.holds(e.root, ".beacon-duplicates/Old/place.mp3", "Old/place.flac", "Old/place.lrc")
	var plays, rating int
	if err := e.store.DB().QueryRow(`SELECT play_count, rating FROM annotation WHERE item_id = ?`,
		e.songs()["Old/place.flac"]).Scan(&plays, &rating); err != nil || plays != 7 || rating != 4 {
		t.Errorf("the history did not go along: %d %d %v", plays, rating, err)
	}
	if open, _ := e.store.ImportReplacements(e.ctx); len(open) != 0 {
		t.Errorf("%v", open)
	}
}

func TestTheNewFileGetsTheOldOnesName(t *testing.T) {
	e := newEnv(t)
	e.have("Old/place.flac", tagged("Song", "A", "Tide", 1, ""))
	id := e.songs()["Old/place.flac"]
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song (Radio Edit)", "A", "Tide", 1, ""))
	e.replace()
	e.scan()
	e.job.settleOpen(e.ctx)
	e.holds(e.root, ".beacon-duplicates/Old/place.flac", "Old/place.flac")
	now := e.songs()
	if len(now) != 1 || now["Old/place.flac"] == "" || now["Old/place.flac"] == id {
		t.Errorf("%v", now)
	}
	e.scan()
	if again := e.songs(); again["Old/place.flac"] != now["Old/place.flac"] {
		t.Errorf("another song after the next scan: %v, %v", now, again)
	}
	if at := e.job.Status().Taken[0].Path; at != "Old/place.flac" {
		t.Errorf("the list links to %s", at)
	}
}

func TestOnlyWhatIsAskedForIsReplaced(t *testing.T) {
	e := newEnv(t)
	e.have("x.mp3", tagged("Song", "A", "Tide", 1, ""))
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision, Songs: []string{a.Songs()[0].ID}})
	e.scan()
	e.job.settleOpen(e.ctx)
	e.holds(e.root, "A/Tide/01 Song.flac", "x.mp3")
}

func TestAnOldFileThatChangedIsNotReplaced(t *testing.T) {
	e := newEnv(t)
	old := e.root + "/x.mp3"
	e.have("x.mp3", tagged("Song", "A", "Tide", 1, ""))
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	e.only()
	later := time.Now().Add(time.Hour)
	os.Chtimes(old, later, later)
	e.replace()
	if a := e.job.Status().Albums[0]; a.Error != tagging.KeyChanged {
		t.Errorf("%+v", a)
	}
	e.holds(e.root, "x.mp3")
	e.holds(e.in, "drop/a.flac")
}

// ── damaged files ───────────────────────────────────────────────────────────

// broken cuts a file off after its first part, as a copy that broke off.
func broken(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, fi.Size()*6/10); err != nil {
		t.Fatal(err)
	}
}

func tune(t *testing.T, root, rel string, tags map[string][]string) string {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	testmusic.Tune(t, p, 1, 20, 0)
	if err := taglib.WriteTags(p, tags, 0); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestADamagedSongIsFoundAndReplacedByAWorseOne(t *testing.T) {
	for _, suffix := range []string{"flac", "mp3"} {
		t.Run(suffix, func(t *testing.T) {
			e := newEnv(t)
			broken(t, tune(t, e.root, "x."+suffix, tagged("Song", "A", "Tide", 1, "")))
			e.have("whole.flac", tagged("Whole", "A", "Tide", 2, ""))
			tune(t, e.in, "drop/a.mp3", tagged("Song", "A", "Tide", 1, ""))
			testmusic.Write(t, e.in, "drop/b.mp3", tagged("Whole", "A", "Tide", 2, ""))
			e.alike = true
			if first := e.there(true)["drop/a.mp3"]; !first.Checking {
				t.Errorf("known at once: %+v", first)
			}
			e.listen()
			e.there(true)
			e.listen()
			got := e.there(true)
			if a, b := got["drop/a.mp3"], got["drop/b.mp3"]; !a.Damaged || a.Checking || b.Damaged || b.Checking {
				t.Errorf("%+v\n%+v", a, b)
			}
		})
	}
}

func TestADamagedFileReplacesNothing(t *testing.T) {
	e := newEnv(t)
	tune(t, e.root, "x.mp3", tagged("Song", "A", "Tide", 1, ""))
	e.scan()
	broken(t, tune(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, "")))
	e.replace()
	if a := e.job.Status().Albums[0]; a.Error != "damaged" || !strings.Contains(a.Detail, "a.flac") {
		t.Errorf("%+v", a)
	}
	e.holds(e.root, "x.mp3")
	e.holds(e.in, "drop/a.flac")
}

// ── a power cut ─────────────────────────────────────────────────────────────

// After one, the names in the library and the journal's last lines can be
// lost although the originals are gone: the copy is all there is.
func TestAPowerCutNeverCostsTheLastCopy(t *testing.T) {
	e := newEnv(t)
	from := testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	fi, _ := os.Lstat(from)
	f := &file{rel: "drop/a.flac", abs: from, size: fi.Size(), mod: fi.ModTime()}
	copied := filepath.Join(e.root, Folder, copyName(f, ".flac"))
	os.MkdirAll(filepath.Dir(copied), 0o755)
	if err := copyChecked(e.ctx, f, copied); err != nil {
		t.Fatal(err)
	}
	write(t, e.root, Folder+"/"+copyName(f, ".flac")+".part", "half")
	os.RemoveAll(filepath.Dir(from))

	// The import folder empty, or its share away: nobody knows.
	e.job.settleOpen(e.ctx)
	if got := files(t, e.root); len(got) == 0 {
		t.Fatal("the last copy is gone")
	}
	testmusic.Write(t, e.in, "other/b.flac", tagged("B", "B", "B", 1, ""))
	e.job.settleOpen(e.ctx)
	e.holds(e.root)
	e.holds(e.in, "other/b.flac", RescueFolder+"/A - Song.flac")
}

func TestWhatGoesAlongIsRescuedAsWhatItIs(t *testing.T) {
	e := newEnv(t)
	write(t, e.in, "other/b.txt", "something")
	write(t, e.root, Folder+"/"+copyName(&file{rel: "drop/a.lrc"}, besideSuffix+plainSuffix("drop/a.lrc")), "words")
	write(t, e.root, Folder+"/"+copyName(&file{rel: "drop/notes"}, besideSuffix+plainSuffix("drop/notes")), "notes")
	write(t, e.root, Folder+"/"+copyName(&file{rel: "drop/c"}, besideSuffix+plainSuffix("drop/c"))+".part", "half")
	e.job.settleOpen(e.ctx)
	e.holds(e.root)
	var suffixes []string
	for _, f := range files(t, filepath.Join(e.in, RescueFolder)) {
		suffixes = append(suffixes, filepath.Ext(f))
	}
	slices.Sort(suffixes)
	if !slices.Equal(suffixes, []string{"", ".lrc"}) {
		t.Errorf("%q", suffixes)
	}
}

func TestACopyWhoseOriginalIsThereIsClearedAway(t *testing.T) {
	e := newEnv(t)
	from := testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	fi, _ := os.Lstat(from)
	write(t, e.root, Folder+"/"+copyName(&file{rel: "drop/a.flac", size: fi.Size(), mod: fi.ModTime()}, ".flac"), "a copy")
	e.job.settleOpen(e.ctx)
	e.holds(e.root)
	e.holds(e.in, "drop/a.flac")
}

func TestWithoutTheDisksWordTheOriginalsStay(t *testing.T) {
	e := newEnv(t)
	e.album()
	was := syncFolder
	t.Cleanup(func() { syncFolder = was })
	var asked []string
	syncFolder = func(dir string) error {
		asked = append(asked, dir)
		if strings.HasSuffix(dir, "/A") {
			return errors.New("no")
		}
		return nil
	}
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	e.holds(e.in, "drop/one.flac", "drop/two.mp3")
	if len(files(t, e.root)) != 2 || len(asked) < 2 {
		t.Errorf("%v, synced %v", files(t, e.root), asked)
	}
	for _, r := range e.rows() {
		if r.State != store.ImportKept {
			t.Errorf("%+v", r)
		}
	}
}

func TestEveryNewFolderIsSyncedBeforeAnOriginalGoes(t *testing.T) {
	e := newEnv(t)
	e.album()
	was := syncFolder
	t.Cleanup(func() { syncFolder = was })
	seen := map[string]bool{}
	syncFolder = func(dir string) error {
		seen[dir] = true
		if len(files(t, e.in)) != 2 {
			t.Errorf("an original is gone before %s was synced", dir)
		}
		return nil
	}
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	for _, dir := range []string{"", "A", "A/Low Tide (1999)"} {
		if !seen[filepath.Join(e.root, dir)] {
			t.Errorf("%q was not synced", dir)
		}
	}
}

// ── waiting in line ─────────────────────────────────────────────────────────

func TestAnAlbumInLineGoesByThePathOfItsTurn(t *testing.T) {
	e := newEnv(t)
	e.album()
	a := e.only()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
		t.Fatal(err)
	}
	e.pattern("{title}")
	p, _ := e.job.nextTake()
	e.job.take(e.ctx, p)
	e.holds(e.root, "One.flac", "Two.mp3")
}

func TestACoverThatIsThereIsNotKeptTwice(t *testing.T) {
	e := newEnv(t)
	write(t, e.root, "A/Low Tide (1999)/cover.jpg", "picture")
	e.album()
	write(t, e.in, "drop/cover.jpg", "picture")
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision})
	at := "A/Low Tide (1999)/"
	e.holds(e.root, at+"01 One.flac", at+"02 Two.mp3", at+"cover.jpg")
	e.holds(e.in)
}

func TestAnOldFileWrittenBeforeItsTurnStays(t *testing.T) {
	e := newEnv(t)
	e.have("x.mp3", tagged("Song", "A", "Tide", 1, ""))
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	e.replace()
	e.scan()
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(e.root, "x.mp3"), later, later)
	e.job.settleOpen(e.ctx)
	e.holds(e.root, "x.flac", "x.mp3")
}

// It plays to its end, but the end is a picture's bytes.
func TestAWAVWithItsEndOverwrittenIsDamaged(t *testing.T) {
	e := newEnv(t)
	e.have("x.mp3", tagged("Song", "A", "Tide", 1, ""))
	p := testmusic.Write(t, e.in, "drop/a.wav", tagged("Song", "A", "Tide", 1, ""))
	b, _ := os.ReadFile(p)
	b = append(b, strings.Repeat("\xc4\x93\xcd\x75", 60)...)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := e.there(false)["drop/a.wav"]; got.Quality != -1 {
		t.Errorf("%+v", got)
	}
	e.replace()
	if a := e.job.Status().Albums[0]; a.Error != "damaged" {
		t.Errorf("%+v", a)
	}
	e.holds(e.root, "x.mp3")
}

// ── the review of 2026-12-23 ────────────────────────────────────────────────

// The old file is deleted by hand before the scan, which then takes the new
// one for it and gives it its id.
func TestTheNewSongStaysWhenTheOldFileWentFirst(t *testing.T) {
	e := newEnv(t)
	e.have("x.mp3", tagged("Song", "A", "Tide", 1, ""))
	id := e.songs()["x.mp3"]
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	e.replace()
	os.Remove(filepath.Join(e.root, "x.mp3"))
	e.scan()
	if e.songs()["x.flac"] != id {
		t.Fatalf("not the case meant: %v", e.songs())
	}
	e.job.settleOpen(e.ctx)
	e.holds(e.root, "x.flac")
	if open, _ := e.store.ImportReplacements(e.ctx); len(open) != 0 {
		t.Errorf("%v", open)
	}
}

func TestTheSongShownIsReplacedWhateverTheTagsBecome(t *testing.T) {
	e := newEnv(t)
	e.have("song.mp3", tagged("Song", "A", "Tide", 1, ""))
	e.have("other.mp3", tagged("Other", "A", "Tide", 2, ""))
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	// By the new tags alone the other one would be nearer.
	if _, err := e.store.DB().Exec(`UPDATE song SET duration = duration + 1 WHERE path = 'song.mp3'`); err != nil {
		t.Fatal(err)
	}
	a := e.only()
	s := a.Songs()[0]
	shown := e.there(false)["drop/a.flac"]
	take := Take{ID: a.ID, Revision: a.Revision, Songs: []string{s.ID}, Replace: map[string]string{s.ID: shown.SongID},
		Changes: []tagging.Change{{ID: s.ID, Revision: s.Revision, Fields: map[string][]string{"title": {"Other"}, "track": {"2"}}}}}
	e.take(take)
	e.scan()
	e.job.settleOpen(e.ctx)
	e.holds(e.root, ".beacon-duplicates/song.mp3", "other.mp3", "song.flac")
}

func TestAnotherSongThanTheOneShownIsNotReplaced(t *testing.T) {
	e := newEnv(t)
	e.have("song.mp3", tagged("Song", "A", "Tide", 1, ""))
	e.have("other.mp3", tagged("Other", "A", "Tide", 2, ""))
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	a := e.only()
	id := a.Songs()[0].ID
	e.take(Take{ID: a.ID, Revision: a.Revision, Songs: []string{id}, Replace: map[string]string{id: e.songs()["other.mp3"]}})
	if a := e.job.Status().Albums[0]; a.Error != tagging.KeyChanged {
		t.Errorf("%+v", a)
	}
	e.holds(e.root, "other.mp3", "song.mp3")
	e.holds(e.in, "drop/a.flac")
}

// A share that drops out says nothing about the file, and is asked again.
func TestAFileThatCannotBeReadIsNotDamaged(t *testing.T) {
	e := newEnv(t)
	e.have("x.flac", tagged("Song", "A", "Tide", 1, ""))
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	a := e.only()
	clock := e.job.now()
	e.job.now = func() time.Time { return clock }
	look := func() There {
		all, err := e.job.Present(e.ctx, []Album{a}, true)
		if err != nil {
			t.Fatal(err)
		}
		return all[e.lib.ID][a.Songs()[0].ID]
	}
	at, away := filepath.Join(e.root, "x.flac"), filepath.Join(e.root, "away")
	look()
	os.Rename(at, away)
	e.listen()
	if got := look(); got.Damaged || !got.Unheard || got.Checking {
		t.Errorf("%+v", got)
	}
	os.Rename(away, at)
	clock = clock.Add(2 * listenAgain)
	if got := look(); !got.Checking {
		t.Errorf("not asked again: %+v", got)
	}
	e.listen()
	if got := look(); got.Damaged || got.Unheard || got.Checking {
		t.Errorf("%+v", got)
	}
}

func TestASongThatCannotBeComparedNowIsNotTakenForAnother(t *testing.T) {
	e := newEnv(t)
	e.deaf = errors.New("the share is away")
	e.have("x.mp3", tagged("Song", "A", "Tide", 1, ""))
	if _, err := e.store.DB().Exec(`UPDATE song SET duration = 200`); err != nil {
		t.Fatal(err)
	}
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	testmusic.Write(t, e.in, "drop/b.flac", tagged("New", "A", "Tide", 2, ""))
	a := e.only()
	e.there(false)
	e.listen()
	if got := e.there(false)["drop/a.flac"]; !got.Checking {
		t.Errorf("%+v", got)
	}
	e.take(Take{ID: a.ID, Revision: a.Revision})
	if a := e.job.Status().Albums[0]; a.Error != "unheard" {
		t.Errorf("%+v", a)
	}
	e.holds(e.root, "x.mp3")
	e.holds(e.in, "drop/a.flac", "drop/b.flac")
}

func TestNewLyricsComeWithTheNewSong(t *testing.T) {
	for _, suffix := range []string{"mp3", "flac"} {
		t.Run(suffix, func(t *testing.T) {
			e := newEnv(t)
			e.have("Old/x."+suffix, tagged("Song", "A", "Tide", 1, ""))
			write(t, e.root, "Old/x.lrc", "old words")
			testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
			write(t, e.in, "drop/a.lrc", "new words")
			e.replace()
			// Until the old song goes, each has its own.
			e.holds(e.root, "Old/x."+suffix, "Old/x.lrc", "Old/x_1.flac", "Old/x_1.lrc")
			e.scan()
			e.job.settleOpen(e.ctx)
			e.holds(e.root, ".beacon-duplicates/Old/x.lrc", ".beacon-duplicates/Old/x."+suffix, "Old/x.flac", "Old/x.lrc")
			if b, _ := os.ReadFile(filepath.Join(e.root, "Old/x.lrc")); string(b) != "new words" {
				t.Errorf("%s", b)
			}
			due, err := e.store.DueTrash(e.ctx, 1<<40)
			if err != nil || len(due) != 2 {
				t.Errorf("not both go for good later: %v %v", due, err)
			}
		})
	}
}

// An ffmpeg that fails at everything says nothing about a song; one that
// works, and finds no sound, does.
func TestWithoutAWorkingFFmpegNothingIsDamaged(t *testing.T) {
	testmusic.Require(t)
	dir := t.TempDir()
	noise := filepath.Join(dir, "a.mp3")
	write(t, dir, "a.mp3", strings.Repeat("no sound at all ", 500))
	if damaged, err := damagedFile(t.Context(), noise, "mp3", 100, 100); !damaged || err != nil {
		t.Errorf("no sound: %v %v", damaged, err)
	}
	broken := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\necho no such format >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FFMPEG_PATH", broken)
	if damaged, err := damagedFile(t.Context(), noise, "mp3", 100, 100); damaged || !errors.Is(err, ErrUnheard) {
		t.Errorf("no ffmpeg to speak of: %v %v", damaged, err)
	}
}

// ── many at once ────────────────────────────────────────────────────────────

// An album merged with one the library has: the better song replaces, the new
// one comes in, the same and the worse stay, and nobody was asked about each.
func TestBetterSongsReplaceWithoutBeingNamed(t *testing.T) {
	e := newEnv(t)
	e.have("Old/1.mp3", tagged("One", "A", "Tide", 1, ""))
	e.have("Old/2.flac", tagged("Two", "A", "Tide", 2, ""))
	testmusic.Write(t, e.in, "drop/1.flac", tagged("One", "A", "Tide", 1, ""))
	testmusic.Write(t, e.in, "drop/2.mp3", tagged("Two", "A", "Tide", 2, ""))
	testmusic.Write(t, e.in, "drop/3.mp3", tagged("Three", "A", "Tide", 3, ""))
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision, Better: true})
	if got := e.job.Status().Taken; len(got) != 1 || got[0].Songs != 2 || got[0].Left != 1 || got[0].Replaced != 1 {
		t.Fatalf("%+v", got)
	}
	e.scan()
	e.job.settleOpen(e.ctx)
	e.holds(e.root, ".beacon-duplicates/Old/1.mp3", "Old/1.flac", "Old/2.flac", "A/Tide/03 Three.mp3")
	e.holds(e.in, "drop/2.mp3")
}

func TestWithoutBeingToldNothingIsReplaced(t *testing.T) {
	e := newEnv(t)
	e.have("Old/1.mp3", tagged("One", "A", "Tide", 1, ""))
	testmusic.Write(t, e.in, "drop/1.flac", tagged("One", "A", "Tide", 1, ""))
	a := e.only()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); !errors.Is(err, ErrNothing) {
		t.Errorf("%v", err)
	}
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision, Better: true}); err != nil {
		t.Errorf("%v", err)
	}
}

// Damaged itself, the better one stays out, and the rest of its album comes
// in all the same.
func TestADamagedBetterSongDoesNotKeepItsAlbumOut(t *testing.T) {
	e := newEnv(t)
	tune(t, e.root, "x.mp3", tagged("Song", "A", "Tide", 1, ""))
	e.scan()
	broken(t, tune(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, "")))
	testmusic.Write(t, e.in, "drop/b.mp3", tagged("New", "A", "Tide", 2, ""))
	a := e.only()
	e.take(Take{ID: a.ID, Revision: a.Revision, Better: true})
	e.holds(e.root, "x.mp3", "A/Tide/02 New.mp3")
	e.holds(e.in, "drop/a.flac")
}

func TestALineIsCountedUntilItIsEmpty(t *testing.T) {
	e := newEnv(t)
	albums := e.threeAlbums()
	is := func(through, inLine int) {
		t.Helper()
		if st := e.job.Status(); st.Through != through || st.InLine != inLine {
			t.Errorf("%d of %d, want %d of %d", st.Through, st.InLine, through, inLine)
		}
	}
	next := func() {
		p, _ := e.job.nextTake()
		e.job.take(e.ctx, p)
	}
	ask := func(a Album) {
		t.Helper()
		if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
			t.Fatal(err)
		}
	}
	ask(albums[0])
	ask(albums[1])
	next()
	ask(albums[2]) // one more joins those
	is(1, 3)
	if err := os.Remove(filepath.Join(e.in, "Y/1.mp3")); err != nil {
		t.Fatal(err)
	}
	next() // one that fails is done with as well
	is(2, 3)
	e.job.Stop()
	is(2, 2)
	ask(e.job.Status().Albums[1])
	is(0, 1)
}

func (e *env) threeAlbums() []Album {
	for _, n := range []string{"X", "Y", "Z"} {
		testmusic.Write(e.t, e.in, n+"/1.mp3", tagged("One", "A", n, 1, ""))
	}
	return e.arrive()
}

func TestStoppedAlbumsWaitAsBefore(t *testing.T) {
	e := newEnv(t)
	for _, a := range e.threeAlbums() {
		if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := e.job.nextTake()
	e.job.Stop()
	e.job.take(e.ctx, p)
	if _, waits := e.job.nextTake(); waits {
		t.Error("still in line")
	}
	all := e.job.Status().Albums
	if len(all) != 2 || all[0].State != Ready || all[1].State != Ready {
		t.Fatalf("%+v", all)
	}
	if err := e.ask(Take{ID: all[0].ID, Revision: all[0].Revision}); err != nil {
		t.Errorf("not to be added any more: %v", err)
	}
}

// A scan reads the whole library, so a long line of albums is not one each.
func TestALongLineIsScannedAtItsEnd(t *testing.T) {
	e := newEnv(t)
	scans := 0
	e.job.written = func() { scans++ }
	e.job.scanAsked = e.now
	albums := e.threeAlbums()
	e.job.scanAsked = e.now
	for _, a := range albums {
		if err := e.ask(Take{ID: a.ID, Revision: a.Revision}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range albums {
		p, _ := e.job.nextTake()
		e.job.take(e.ctx, p)
		if want := i / 2; scans != want {
			t.Errorf("after %d: %d scans, want %d", i+1, scans, want)
		}
	}
}

// A radio edit in better quality is not worth the long version it would cost.
func TestAnotherCutIsNotReplacedInBulk(t *testing.T) {
	e := newEnv(t)
	e.alike = true
	e.have("x.mp3", tagged("Song", "A", "Tide", 1, ""))
	if _, err := e.store.DB().Exec(`UPDATE song SET duration = 200`); err != nil {
		t.Fatal(err)
	}
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	a := e.only()
	e.there(false)
	e.listen()
	if err := e.ask(Take{ID: a.ID, Revision: a.Revision, Better: true}); !errors.Is(err, ErrNothing) {
		t.Errorf("%v", err)
	}
}

// A measuring makes way for a moment only after it refused somebody, and
// goes on when nobody comes.
func TestAReplacementGetsInBesideAMeasuring(t *testing.T) {
	e := newEnv(t)
	e.have("Old/place.mp3", tagged("Song", "A", "Tide", 1, ""))
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Song", "A", "Tide", 1, ""))
	e.there(false)
	e.replace()
	e.scan()
	var mu sync.Mutex
	var refused time.Time
	through := make(chan struct{})
	e.job.whileIdle = func(f func() error) error {
		mu.Lock()
		defer mu.Unlock()
		if since := time.Since(refused); since < 200*time.Millisecond || since > 2*time.Second {
			refused = time.Now()
			return scanner.ErrBusy
		}
		close(through)
		return f()
	}
	ctx, stop := context.WithCancel(e.ctx)
	over := make(chan struct{})
	go func() { defer close(over); e.job.Run(ctx) }()
	defer func() { stop(); <-over }()
	select {
	case <-through:
	case <-time.After(15 * time.Second):
		t.Fatal("never got in")
	}
}
