package trash

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

type env struct {
	t    *testing.T
	ctx  context.Context
	st   *store.Store
	root string
	lib  int64
	job  *Job
	now  time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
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
	e := &env{t: t, ctx: ctx, st: st, root: root, lib: lib.ID, now: time.Unix(1_800_000_000, 0)}
	e.job = New(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.job.now = func() time.Time { return e.now }
	return e
}

// file writes a file below the library.
func (e *env) file(rel string) string {
	e.t.Helper()
	p := filepath.Join(e.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(rel), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// song writes a file and its song row; answers the song's id.
func (e *env) song(rel string) string {
	e.t.Helper()
	p := e.file(rel)
	fi, _ := os.Stat(p)
	id := store.NewID()
	e.exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, created_at, updated_at, suffix)
		VALUES (?, ?, ?, ?, ?, 'Song', 'song', 0, 0, 'mp3')`, id, e.lib, rel, fi.ModTime().Unix(), fi.Size())
	return id
}

func (e *env) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.st.DB().Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) delete(ids ...string) (Deleted, error) {
	e.t.Helper()
	songs, err := e.st.DeleteCandidates(e.ctx, ids, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.job.Delete(e.ctx, songs)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func (e *env) at(rel string) string { return filepath.Join(e.root, rel) }

func TestASongDeletedGoesIntoTheTrashWithWhatIsBesideIt(t *testing.T) {
	e := newEnv(t)
	one := e.song("A/Album/01 One.mp3")
	two := e.song("A/Album/02 Two.flac")
	e.file("A/Album/01 One.lrc")
	e.file("A/Album/01 One.mp3.bak") // another name: stays
	e.file("A/Album/cover.jpg")

	done, err := e.delete(one)
	if err != nil || done.Songs != 1 || done.Files != 2 {
		t.Fatalf("%+v %v", done, err)
	}
	for rel, want := range map[string]bool{
		"A/Album/01 One.mp3":                     false,
		"A/Album/01 One.lrc":                     false,
		".beacon-deleted/A/Album/01 One.mp3":     true,
		".beacon-deleted/A/Album/01 One.lrc":     true,
		"A/Album/02 Two.flac":                    true,
		"A/Album/cover.jpg":                      true, // the folder still has music
		"A/Album/01 One.mp3.bak":                 true,
		".beacon-deleted/A/Album/cover.jpg":      false,
		".beacon-deleted/A/Album/02 Two.flac":    false,
		".beacon-deleted/A/Album/01 One.mp3.bak": false,
	} {
		if exists(e.at(rel)) != want {
			t.Errorf("%s there: %v", rel, !want)
		}
	}
	var missing, deleted int64
	e.st.DB().QueryRow(`SELECT missing, deleted_at FROM song WHERE id = ?`, one).Scan(&missing, &deleted)
	if missing != 1 || deleted != e.now.Unix() {
		t.Errorf("missing %d, deleted at %d", missing, deleted)
	}
	// Deleted songs are listed apart from the missing ones.
	if page, _ := e.st.MissingSongs(e.ctx, 0, 0, 10); page.Total != 0 {
		t.Errorf("listed as missing: %+v", page)
	}
	if page, _ := e.st.DeletedSongs(e.ctx, 0, 10); page.Total != 1 || page.Songs[0].ID != one {
		t.Errorf("deleted: %+v", page)
	}
	_ = two
}

func TestLyricsStayWithTheOtherSongOfThatName(t *testing.T) {
	e := newEnv(t)
	mp3, flac := e.song("A/Album/01 One.mp3"), e.song("A/Album/01 One.flac")
	e.song("A/Album/02 Two.flac")
	e.file("A/Album/01 One.lrc")
	if done, err := e.delete(mp3); err != nil || done.Files != 1 || !exists(e.at("A/Album/01 One.lrc")) {
		t.Errorf("%+v %v", done, err)
	}
	if done, err := e.delete(flac); err != nil || done.Files != 2 || exists(e.at("A/Album/01 One.lrc")) {
		t.Errorf("the last of that name: %+v %v", done, err)
	}
	other := e.song("A/Album/04 four.mp3")
	e.song("A/Album/04 Four.flac")
	e.file("A/Album/04 four.lrc")
	if done, err := e.delete(other); err != nil || done.Files != 1 {
		t.Errorf("in another case: %+v %v", done, err)
	}
	both := []string{e.song("A/Album/03 Three.mp3"), e.song("A/Album/03 Three.flac")}
	e.file("A/Album/03 Three.lrc")
	if done, err := e.delete(both...); err != nil || done.Files != 3 {
		t.Errorf("both at once: %+v %v", done, err)
	}
}

func TestASongCutOffInAWriteIsNotDeleted(t *testing.T) {
	e := newEnv(t)
	one := e.song("A/Album/01 One.mp3")
	entry := tagwrite.JournalEntry{Path: e.at("A/Album/01 One.mp3"), Runs: []tagwrite.Run{{Old: []byte("x"), New: []byte("y")}}}
	id, err := e.st.Journal().Begin(e.ctx, entry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.delete(one); !errors.Is(err, ErrMove) || !errors.Is(err, tagwrite.ErrUnfinished) || !exists(entry.Path) {
		t.Errorf("%v", err)
	}
	// Only leftovers beside it: the file itself is whole.
	if err := e.st.Journal().Settled(e.ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.delete(one); err != nil {
		t.Error(err)
	}
}

func TestTheLastSongTakesItsFolderAlong(t *testing.T) {
	e := newEnv(t)
	one := e.song("A/Album/01 One.mp3")
	two := e.song("A/Album/02 Two.mp3")
	e.file("A/Album/cover.jpg")
	e.file("A/Album/.DS_Store")
	e.song("A/Other/01.mp3")

	if _, err := e.delete(one, two); err != nil {
		t.Fatal(err)
	}
	if exists(e.at("A/Album")) {
		t.Error("the emptied folder is still there")
	}
	for _, rel := range []string{"cover.jpg", ".DS_Store", "01 One.mp3", "02 Two.mp3"} {
		if !exists(e.at(".beacon-deleted/A/Album/" + rel)) {
			t.Errorf("%s not in the trash", rel)
		}
	}
	if !exists(e.at("A/Other/01.mp3")) || !exists(e.at("A")) {
		t.Error("more went than the album")
	}

	// Back with the first song: the cover comes back too.
	if err := e.job.Restore(e.ctx, one); err != nil {
		t.Fatal(err)
	}
	if !exists(e.at("A/Album/01 One.mp3")) || !exists(e.at("A/Album/cover.jpg")) || exists(e.at("A/Album/02 Two.mp3")) {
		t.Error("not restored as asked")
	}
	var deleted int64
	e.st.DB().QueryRow(`SELECT deleted_at FROM song WHERE id = ?`, one).Scan(&deleted)
	if deleted != 0 {
		t.Error("still marked deleted")
	}
}

func TestASongInTheLibrarysOwnFolderNeverTakesItAlong(t *testing.T) {
	e := newEnv(t)
	id := e.song("Loose.mp3")
	e.file("cover.jpg")
	if _, err := e.delete(id); err != nil {
		t.Fatal(err)
	}
	if !exists(e.at("cover.jpg")) || !exists(e.root) {
		t.Error("the library's own folder went")
	}
}

func TestATakenNameInTheTrashGetsANumber(t *testing.T) {
	e := newEnv(t)
	e.file(".beacon-deleted/A/Song.mp3")
	id := e.song("A/Song.mp3")
	e.song("A/Keep.mp3")
	if _, err := e.delete(id); err != nil {
		t.Fatal(err)
	}
	if !exists(e.at(".beacon-deleted/A/Song_1.mp3")) {
		t.Error("not under a new name")
	}
}

func TestARestoreIsRefusedWhereANewFileIsOrTheOldOneWent(t *testing.T) {
	e := newEnv(t)
	id := e.song("A/Song.mp3")
	e.song("A/Keep.mp3")
	if _, err := e.delete(id); err != nil {
		t.Fatal(err)
	}
	e.file("A/Song.mp3")
	if err := e.job.Restore(e.ctx, id); !errors.Is(err, ErrOccupied) {
		t.Errorf("a new file there: %v", err)
	}
	os.Remove(e.at("A/Song.mp3"))
	os.Remove(e.at(".beacon-deleted/A/Song.mp3"))
	if err := e.job.Restore(e.ctx, id); !errors.Is(err, ErrTrashGone) {
		t.Errorf("gone from the trash: %v", err)
	}
	if err := e.job.Restore(e.ctx, "nothing"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no such deleted song: %v", err)
	}
}

func TestEmptyingDeletesOnlyWhatIsDueAndRecorded(t *testing.T) {
	e := newEnv(t)
	old := e.song("A/Old.mp3")
	fresh := e.song("A/Fresh.mp3")
	e.song("A/Keep.mp3")
	if _, err := e.delete(old); err != nil {
		t.Fatal(err)
	}
	stranger := e.file(".beacon-deleted/A/Stranger.mp3")
	dupe := e.file(duplicates.Folder + "/B/Dupe.mp3")
	e.exec(`INSERT INTO trash_file (path, from_path, library_id, kind, batch, song_id, main, moved_at)
		VALUES (?, ?, ?, 'duplicate', 'b', 'x', 1, ?)`, dupe, e.at("B/Dupe.mp3"), e.lib, e.now.Unix())
	e.now = e.now.Add(10 * 24 * time.Hour)
	if _, err := e.delete(fresh); err != nil {
		t.Fatal(err)
	}

	e.now = e.now.Add(25 * 24 * time.Hour) // old and the duplicate 35 days, fresh 25
	done, err := e.job.Empty(e.ctx, e.now.Add(-Kept))
	if err != nil || done.Files != 2 || done.Songs != 1 {
		t.Fatalf("%+v %v", done, err)
	}
	if exists(e.at(".beacon-deleted/A/Old.mp3")) || exists(dupe) || exists(e.at(duplicates.Folder+"/B")) {
		t.Error("what was due is still there")
	}
	if !exists(e.at(".beacon-deleted/A/Fresh.mp3")) || !exists(stranger) {
		t.Error("more went than was due")
	}
	var n int
	e.st.DB().QueryRow(`SELECT count(*) FROM song WHERE id = ?`, old).Scan(&n)
	if n != 0 {
		t.Error("the song emptied is still known")
	}

	done, err = e.job.Empty(e.ctx, everything)
	if err != nil || done.Files != 1 || done.Songs != 1 || !exists(stranger) {
		t.Errorf("all now: %+v %v", done, err)
	}
}

func TestASongWithPlaysToSendWaitsAfterItsFileWent(t *testing.T) {
	e := newEnv(t)
	id := e.song("A/Song.mp3")
	e.song("A/Keep.mp3")
	u, err := e.st.CreateUser(e.ctx, "ann", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO play (id, user_id, song_id, played_at, for_connect) VALUES ('p', ?, ?, 1, 1)`, u.ID, id)
	if _, err := e.delete(id); err != nil {
		t.Fatal(err)
	}
	done, err := e.job.Empty(e.ctx, everything)
	if err != nil || done.Files != 1 || done.Songs != 0 || done.Waiting != 1 {
		t.Fatalf("%+v %v", done, err)
	}
	e.exec(`UPDATE play SET for_connect = 0`)
	if done, _ = e.job.Empty(e.ctx, everything); done.Songs != 1 {
		t.Errorf("once sent: %+v", done)
	}
}

func TestAMoveThatFailsPutsEverythingBack(t *testing.T) {
	e := newEnv(t)
	a := e.song("A/a.mp3")
	b := e.song("A/b.mp3")
	e.song("A/keep.mp3")
	moved := 0
	e.job.afterMove = func() {
		moved++
		if moved == 1 {
			// The second song's file vanishes before its turn.
			os.Remove(e.at("A/b.mp3"))
		}
	}
	if _, err := e.delete(a, b); !errors.Is(err, ErrMove) {
		t.Fatalf("%v", err)
	}
	if !exists(e.at("A/a.mp3")) || exists(e.at(".beacon-deleted/A/a.mp3")) {
		t.Error("the first file did not come back")
	}
	var deleted int
	e.st.DB().QueryRow(`SELECT count(*) FROM song WHERE deleted_at != 0`).Scan(&deleted)
	moves, _ := e.st.PendingTrashMoves(e.ctx)
	if deleted != 0 || len(moves) != 0 {
		t.Errorf("deleted %d, journal %v", deleted, moves)
	}
}

func TestAMoveCutShortByACrashIsUndoneAtTheStart(t *testing.T) {
	e := newEnv(t)
	from := e.file("A/Song.mp3")
	to := e.at(".beacon-deleted/A/Song.mp3")
	if err := e.st.PlanTrashMoves(e.ctx, []store.TrashMove{{From: from, To: to}}); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(to), 0o755)
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if !exists(from) || exists(to) {
		t.Error("not put back")
	}
	if moves, _ := e.st.PendingTrashMoves(e.ctx); len(moves) != 0 {
		t.Errorf("journal %v", moves)
	}
}

func TestASongThatWentMissingMeanwhileIsNotDeleted(t *testing.T) {
	e := newEnv(t)
	id := e.song("A/Song.mp3")
	e.song("A/Keep.mp3")
	songs, _ := e.st.DeleteCandidates(e.ctx, []string{id}, nil)
	e.exec(`UPDATE song SET missing = 1 WHERE id = ?`, id)
	if _, err := e.job.Delete(e.ctx, songs); !errors.Is(err, store.ErrNotDeletable) {
		t.Fatalf("%v", err)
	}
	if !exists(e.at("A/Song.mp3")) {
		t.Error("the file stayed in the trash")
	}
}

func TestAnAlbumIsDeletedWithAllItsSongs(t *testing.T) {
	e := newEnv(t)
	a := e.song("A/1.mp3")
	b := e.song("A/2.mp3")
	c := e.song("B/1.mp3")
	e.exec(`UPDATE song SET album_id = 'al' WHERE id IN (?, ?)`, a, b)
	songs, err := e.st.DeleteCandidates(e.ctx, nil, []string{"al"})
	var ids []string
	for _, s := range songs {
		ids = append(ids, s.ID)
	}
	slices.Sort(ids)
	want := []string{a, b}
	slices.Sort(want)
	if err != nil || !slices.Equal(ids, want) {
		t.Errorf("%v %v (not %s)", ids, err, c)
	}
}

// One deletion of two albums: putting one back brings its own cover only.
func TestAFolderLeftOverGoesBackOnlyWithASongOfItsFolder(t *testing.T) {
	e := newEnv(t)
	a := e.song("A/Album/01.mp3")
	b := e.song("B/Album/01.mp3")
	e.file("A/Album/cover.jpg")
	e.file("B/Album/cover.jpg")
	if _, err := e.delete(a, b); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Restore(e.ctx, a); err != nil {
		t.Fatal(err)
	}
	if !exists(e.at("A/Album/cover.jpg")) {
		t.Error("its own cover did not come back")
	}
	if exists(e.at("B/Album")) || !exists(e.at(".beacon-deleted/B/Album/cover.jpg")) {
		t.Error("the other album's cover came back with it")
	}
	if err := e.job.Restore(e.ctx, b); err != nil || !exists(e.at("B/Album/cover.jpg")) {
		t.Errorf("the other album: %v", err)
	}
}

func TestAFileBesideItWhosePlaceIsTakenStaysInTheTrash(t *testing.T) {
	e := newEnv(t)
	id := e.song("A/Song.mp3")
	e.song("A/Keep.mp3")
	e.file("A/Song.lrc")
	if _, err := e.delete(id); err != nil {
		t.Fatal(err)
	}
	e.file("A/Song.lrc")
	if err := e.job.Restore(e.ctx, id); err != nil {
		t.Fatal(err)
	}
	if !exists(e.at("A/Song.mp3")) || !exists(e.at(".beacon-deleted/A/Song.lrc")) {
		t.Error("the song is not back, or the lyrics moved over the new ones")
	}
	if got, _ := os.ReadFile(e.at("A/Song.lrc")); string(got) != "A/Song.lrc" {
		t.Errorf("new lyrics changed: %q", got)
	}
}

func TestASongWaitingAfterItsFileWentCannotBePutBack(t *testing.T) {
	e := newEnv(t)
	id := e.song("A/Song.mp3")
	e.song("A/Keep.mp3")
	u, err := e.st.CreateUser(e.ctx, "ann", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO play (id, user_id, song_id, played_at, for_connect) VALUES ('p', ?, ?, 1, 1)`, u.ID, id)
	if _, err := e.delete(id); err != nil {
		t.Fatal(err)
	}
	if page, _ := e.st.DeletedSongs(e.ctx, 0, 10); page.Songs[0].FileGone {
		t.Error("gone before emptying")
	}
	if _, err := e.job.Empty(e.ctx, everything); err != nil {
		t.Fatal(err)
	}
	if page, _ := e.st.DeletedSongs(e.ctx, 0, 10); page.Total != 1 || !page.Songs[0].FileGone {
		t.Errorf("listed %+v", page)
	}
	if err := e.job.Restore(e.ctx, id); !errors.Is(err, ErrTrashGone) {
		t.Errorf("%v", err)
	}
	var deleted int64
	e.st.DB().QueryRow(`SELECT deleted_at FROM song WHERE id = ?`, id).Scan(&deleted)
	if deleted == 0 {
		t.Error("marked put back")
	}
}

func TestAFolderWhereAFileWasRecordedIsLeftAndKeptOnRecord(t *testing.T) {
	e := newEnv(t)
	dir := e.at(".beacon-deleted/A/Song.mp3")
	if err := os.MkdirAll(filepath.Join(dir, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO trash_file (path, from_path, library_id, kind, batch, song_id, main, moved_at)
		VALUES (?, ?, ?, 'deleted', 'b', '', 0, 1)`, dir, e.at("A/Song.mp3"), e.lib)
	if _, err := e.job.Empty(e.ctx, everything); err != nil {
		t.Fatal(err)
	}
	var n int
	e.st.DB().QueryRow(`SELECT count(*) FROM trash_file WHERE path = ?`, dir).Scan(&n)
	if !exists(filepath.Join(dir, "inside")) || n != 1 {
		t.Errorf("folder there %v, on record %d", exists(dir), n)
	}
}

func TestAnAlbumLeftWithoutSongsIsGoneAtOnce(t *testing.T) {
	e := newEnv(t)
	a := e.song("A/1.mp3")
	b := e.song("A/2.mp3")
	e.exec(`INSERT INTO album (id, library_id, key, name, order_name, created_at, updated_at) VALUES ('al', ?, 'al', 'Al', 'al', 0, 0)`, e.lib)
	e.exec(`UPDATE song SET album_id = 'al'`)
	missing := func() (m int) {
		e.st.DB().QueryRow(`SELECT missing FROM album WHERE id = 'al'`).Scan(&m)
		return m
	}
	if _, err := e.delete(a); err != nil || missing() != 0 {
		t.Fatalf("one song of two: %v, missing %d", err, missing())
	}
	if _, err := e.delete(b); err != nil || missing() != 1 {
		t.Fatalf("the last: %v, missing %d", err, missing())
	}
}

// A copy a duplicate decision moved aside is recorded with where it came
// from, and goes 30 days later like a deleted song's file.
func TestADuplicateMovedAsideGoesAfter30Days(t *testing.T) {
	e := newEnv(t)
	keep := e.song("A/Song.mp3")
	other := e.song("B/Song.mp3")
	e.song("B/Other.mp3")
	if err := e.st.ReplaceDuplicates(e.ctx, []store.DuplicateGroup{
		{ID: "g", Kind: duplicates.KindTags, Suggested: keep, SongIDs: []string{keep, other}}}, store.DuplicateScope{}, e.now); err != nil {
		t.Fatal(err)
	}
	dupes := duplicates.New(e.st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := dupes.Resolve(e.ctx, "g", keep, func(f func() error) error { return f() }); err != nil {
		t.Fatal(err)
	}
	var path, from, kind string
	var lib int64
	if err := e.st.DB().QueryRow(`SELECT path, from_path, kind, library_id FROM trash_file`).Scan(&path, &from, &kind, &lib); err != nil {
		t.Fatal(err)
	}
	if path != e.at(duplicates.Folder+"/B/Song.mp3") || from != e.at("B/Song.mp3") || kind != store.TrashDuplicate || lib != e.lib {
		t.Errorf("recorded %s from %s, %s, library %d", path, from, kind, lib)
	}

	if page, err := e.st.MissingSongs(e.ctx, 0, 0, 10); err != nil || page.Total != 0 || len(page.Songs) != 0 {
		t.Errorf("a duplicate put aside is listed as missing: %+v %v", page, err)
	}
	// Nor does removing all that is missing touch it: its file is on record.
	if n, _, err := e.st.RemoveMissing(e.ctx, nil, true, 0); err != nil || n != 0 {
		t.Errorf("removed %d as missing: %v", n, err)
	}
	if _, _, err := e.st.MissingCandidate(e.ctx, other); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a new file is looked for: %v", err)
	}

	// The decision is dated by the real clock.
	e.now = time.Now()
	if done, err := e.job.Empty(e.ctx, e.now.Add(-Kept)); err != nil || done.Files != 0 {
		t.Fatalf("before 30 days: %+v %v", done, err)
	}
	var moved int64
	e.st.DB().QueryRow(`SELECT moved_at FROM trash_file`).Scan(&moved)
	e.now = time.Unix(moved, 0).Add(Kept + time.Hour)
	known := func(id string) (n int) {
		e.st.DB().QueryRow(`SELECT count(*) FROM song WHERE id = ?`, id).Scan(&n)
		return n
	}
	if known(other) != 1 {
		t.Error("forgotten while its file is there")
	}
	if done, err := e.job.Empty(e.ctx, e.now.Add(-Kept)); err != nil || done.Files != 1 || exists(path) {
		t.Errorf("after: %+v %v", done, err)
	}
	if known(other) != 0 || known(keep) != 1 {
		t.Errorf("known after: the duplicate %d, the one kept %d", known(other), known(keep))
	}
}

func TestADuplicatePutAsideComesBackToItsPlace(t *testing.T) {
	e := newEnv(t)
	keep, other := e.song("A/Song.mp3"), e.song("B/Song.mp3")
	dupes := duplicates.New(e.st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := dupes.KeepOneOf(e.ctx, keep, other, func(f func() error) error { return f() }); err != nil {
		t.Fatal(err)
	}
	page, err := e.st.DeletedSongs(e.ctx, 0, 10)
	if err != nil || page.Total != 1 || len(page.Songs) != 1 {
		t.Fatalf("listed %+v %v", page, err)
	}
	if s := page.Songs[0]; s.ID != other || !s.Duplicate || s.Path != "B/Song.mp3" || s.DeletedAt == 0 || s.FileGone {
		t.Errorf("listed as %+v", s)
	}
	// A new song had its place for a while.
	gone := e.song("B/Song.mp3")
	if err := e.job.Restore(e.ctx, other); !errors.Is(err, ErrOccupied) {
		t.Errorf("over a new file: %v", err)
	}
	os.Remove(e.at("B/Song.mp3"))
	e.exec(`UPDATE song SET missing = 1 WHERE id = ?`, gone)
	ann, err := e.st.CreateUser(e.ctx, "ann", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO annotation (user_id, item_type, item_id, rating) VALUES (?, 'song', ?, 5)`, ann.ID, gone)

	if err := e.job.Restore(e.ctx, other); err != nil {
		t.Fatal(err)
	}
	var path string
	e.st.DB().QueryRow(`SELECT path FROM song WHERE id = ?`, other).Scan(&path)
	if path != "B/Song.mp3" || !exists(e.at("B/Song.mp3")) {
		t.Errorf("back at %s, there %v", path, exists(e.at("B/Song.mp3")))
	}
	if page, _ := e.st.DeletedSongs(e.ctx, 0, 10); page.Total != 0 {
		t.Errorf("still listed: %+v", page)
	}
	if err := e.job.Restore(e.ctx, keep); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("one never put aside: %v", err)
	}
	e.exec(`UPDATE song SET missing = 0 WHERE id = ?`, other) // as the next scan does
	// The song that had its place is missing like any other, and no trash.
	if _, err := e.job.Empty(e.ctx, everything); err != nil {
		t.Fatal(err)
	}
	missing, err := e.st.MissingSongs(e.ctx, 0, 0, 10)
	if err != nil || len(missing.Songs) != 1 || missing.Songs[0].ID != gone || missing.Songs[0].Held.Ratings != 1 {
		t.Errorf("missing: %+v %v", missing, err)
	}
}

func TestTheTrashListsDuplicatesAmongTheDeletedByWhenTheyWent(t *testing.T) {
	e := newEnv(t)
	keep, first, last, aside := e.song("A/Keep.mp3"), e.song("A/First.mp3"), e.song("A/Last.mp3"), e.song("B/Song.mp3")
	back := e.song("C/Back.mp3")
	dupes := duplicates.New(e.st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, id := range []string{aside, back} {
		if _, err := dupes.KeepOneOf(e.ctx, keep, id, func(f func() error) error { return f() }); err != nil {
			t.Fatal(err)
		}
	}
	for id, at := range map[string]int64{first: 1000, last: 3000} {
		e.now = time.Unix(at, 0)
		if _, err := e.delete(id); err != nil {
			t.Fatal(err)
		}
	}
	e.exec(`UPDATE trash_file SET moved_at = 2000 WHERE song_id = ?`, aside)
	// Somebody put this one back by hand, and a scan found it.
	e.exec(`UPDATE song SET missing = 0 WHERE id = ?`, back)
	page, err := e.st.DeletedSongs(e.ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range page.Songs {
		ids = append(ids, s.ID)
	}
	if want := []string{last, aside, first}; !slices.Equal(ids, want) || page.Total != 3 {
		t.Errorf("listed %v (%d), not %v", ids, page.Total, want)
	}
}

func TestARestoreCutShortWaitsWhileItsMusicIsOutOfReach(t *testing.T) {
	for _, folder := range []string{Folder, duplicates.Folder} {
		e := newEnv(t)
		in, at := e.at(folder+"/B/Song.mp3"), e.file("B/Song.mp3")
		e.st.PlanTrashMoves(e.ctx, []store.TrashMove{{From: in, To: at}}) // moved, never recorded
		away := e.root + "-away"
		os.Rename(e.root, away)
		os.Mkdir(e.root, 0o755)
		if err := e.job.Recover(e.ctx); !errors.Is(err, ondisk.ErrOutOfReach) {
			t.Errorf("%s: %v", folder, err)
		}
		os.Remove(e.root)
		os.Rename(away, e.root)
		if err := e.job.Recover(e.ctx); err != nil || !exists(in) || exists(at) {
			t.Errorf("%s: not undone, %v", folder, err)
		}
	}
}

// Each state a crash can leave a move in, settled at the start without
// overwriting anything; only a move that could not be undone stays in the
// journal for the next start.
func TestEveryStateACrashLeavesIsSettledAtTheStart(t *testing.T) {
	cases := map[string]struct {
		setup     func(e *env, from, to string)
		fromHolds string // "" for no file
		toHolds   string
		kept      bool
	}{
		"never moved": {
			setup:     func(*env, string, string) {},
			fromHolds: "A/Song.mp3",
		},
		"a new file where it was": {
			setup: func(e *env, from, to string) {
				os.MkdirAll(filepath.Dir(to), 0o755)
				os.Rename(from, to)
				os.WriteFile(from, []byte("new"), 0o644)
			},
			fromHolds: "new", toHolds: "A/Song.mp3",
		},
		"in neither place": {
			setup: func(_ *env, from, _ string) { os.Remove(from) },
		},
		"cannot go back": {
			setup: func(e *env, from, to string) {
				os.MkdirAll(filepath.Dir(to), 0o755)
				os.Rename(from, to)
				os.Chmod(filepath.Dir(from), 0o555)
				e.t.Cleanup(func() { os.Chmod(filepath.Dir(from), 0o755) })
			},
			toHolds: "A/Song.mp3", kept: true,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if c.kept && os.Geteuid() == 0 {
				t.Skip("root renames out of a read-only folder")
			}
			e := newEnv(t)
			from := e.file("A/Song.mp3")
			to := e.at(".beacon-deleted/A/Song.mp3")
			if err := e.st.PlanTrashMoves(e.ctx, []store.TrashMove{{From: from, To: to}}); err != nil {
				t.Fatal(err)
			}
			c.setup(e, from, to)

			err := e.job.Recover(e.ctx)
			if (err != nil) != c.kept {
				t.Errorf("err = %v", err)
			}
			for path, want := range map[string]string{from: c.fromHolds, to: c.toHolds} {
				got, _ := os.ReadFile(path)
				if string(got) != want {
					t.Errorf("%s holds %q, want %q", path, got, want)
				}
			}
			if moves, _ := e.st.PendingTrashMoves(e.ctx); (len(moves) == 1) != c.kept {
				t.Errorf("journal %v", moves)
			}
		})
	}
}

// Only side files go along: music the scanner does not read keeps its
// folder, and its own name, where they are, or it would be emptied with
// the trash 30 days later.
func TestOnlySideFilesGoAlong(t *testing.T) {
	e := newEnv(t)
	one := e.song("A/Album/01 One.flac")
	e.file("A/Album/01 One.lrc")
	e.file("A/Album/01 One.dff")
	e.file("A/Album/02 Two.tak")
	e.file("A/Album/cover.jpg")
	e.file("A/Album/.beacon-write-1.old")
	other := e.song("B/Album/01 One.flac")
	for _, rel := range []string{"cover.jpg", "back.PNG", "album.cue", "rip.log", "booklet.pdf", "._01 One.flac", "Thumbs.db"} {
		e.file("B/Album/" + rel)
	}

	if _, err := e.delete(one, other); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]bool{
		"A/Album/01 One.dff":                 true,
		"A/Album/02 Two.tak":                 true,
		"A/Album/cover.jpg":                  true,
		"A/Album/.beacon-write-1.old":        true,
		"A/Album/01 One.lrc":                 false,
		".beacon-deleted/A/Album/01 One.lrc": true,
		"B/Album":                            false,
		".beacon-deleted/B/Album/rip.log":    true,
		".beacon-deleted/B/Album/Thumbs.db":  true,
	} {
		if exists(e.at(rel)) != want {
			t.Errorf("%s there: %v", rel, !want)
		}
	}
}

// A start, or a day's emptying, while the share is not mounted finds
// nothing where the moves and the trash say: kept for when it is back,
// instead of forgotten with the files left in the trash unrecorded.
func TestTheTrashWaitsWhileItsMusicIsOutOfReach(t *testing.T) {
	e := newEnv(t)
	gone := e.song("A/Gone.mp3")
	e.song("A/Stays.mp3")
	if _, err := e.delete(gone); err != nil {
		t.Fatal(err)
	}
	from := e.file("B/Song.mp3")
	to := e.at(".beacon-deleted/B/Song.mp3")
	e.st.PlanTrashMoves(e.ctx, []store.TrashMove{{From: from, To: to}})
	os.MkdirAll(filepath.Dir(to), 0o755)
	os.Rename(from, to) // moved, the deletion never recorded
	e.now = e.now.Add(31 * 24 * time.Hour)

	away := e.root + "-away"
	if err := os.Rename(e.root, away); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(e.root, 0o755)
	if err := e.job.Recover(e.ctx); !errors.Is(err, ondisk.ErrOutOfReach) {
		t.Errorf("recover: %v", err)
	}
	if done, err := e.job.Empty(e.ctx, e.now.Add(-Kept)); err != nil || done.OutOfReach != 1 || done.Songs != 0 {
		t.Errorf("emptied %+v %v", done, err)
	}

	os.Remove(e.root)
	os.Rename(away, e.root)
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if !exists(from) || exists(to) {
		t.Error("the move cut short is not undone")
	}
	if done, err := e.job.Empty(e.ctx, e.now.Add(-Kept)); err != nil || done.Files != 1 || done.Songs != 1 {
		t.Errorf("emptied %+v %v", done, err)
	}
	if exists(e.at(".beacon-deleted/A/Gone.mp3")) {
		t.Error("the deleted song's file is left in the trash")
	}
}

// A file recorded outside the trash is not deleted, and its song is not
// forgotten for good while the file is still there.
func TestAFileRecordedOutsideTheTrashIsLeftAndKeptOnRecord(t *testing.T) {
	e := newEnv(t)
	id := e.song("A/Song.mp3")
	if _, err := e.delete(id); err != nil {
		t.Fatal(err)
	}
	outside := e.file("Elsewhere/Song.mp3")
	e.exec(`UPDATE trash_file SET path = ?`, outside)
	e.now = e.now.Add(31 * 24 * time.Hour)
	if _, err := e.job.Empty(e.ctx, everything); err != nil {
		t.Fatal(err)
	}
	var files, songs int
	e.st.DB().QueryRow(`SELECT count(*) FROM trash_file`).Scan(&files)
	e.st.DB().QueryRow(`SELECT count(*) FROM song WHERE id = ?`, id).Scan(&songs)
	if !exists(outside) || files != 1 || songs != 1 {
		t.Errorf("file there %v, on record %d, song known %d", exists(outside), files, songs)
	}
}

// A loose song chosen together with an album does not keep the album's
// folder from going.
func TestALooseSongDeletedWithAnAlbumLetsTheAlbumsFolderGo(t *testing.T) {
	e := newEnv(t)
	loose := e.song("Loose.mp3")
	album := e.song("Z/Album/01.mp3")
	e.file("Z/Album/cover.jpg")
	e.song("Z/Other/01.mp3")
	if _, err := e.delete(loose, album); err != nil {
		t.Fatal(err)
	}
	if exists(e.at("Z/Album")) {
		t.Error("the emptied folder is still there")
	}
	if !exists(e.at(".beacon-deleted/Z/Album/cover.jpg")) {
		t.Error("the cover is not in the trash")
	}
}

// everything: a time after whatever was put aside.
var everything = time.Unix(1<<40, 0)
