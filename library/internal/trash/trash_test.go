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
	"github.com/mihaitom/beacon/library/internal/store"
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

func TestTheLastSongTakesItsFolderAlong(t *testing.T) {
	e := newEnv(t)
	one := e.song("A/Album/01 One.mp3")
	two := e.song("A/Album/02 Two.mp3")
	e.file("A/Album/cover.jpg")
	e.file("A/Album/.hidden")
	e.song("A/Other/01.mp3")

	if _, err := e.delete(one, two); err != nil {
		t.Fatal(err)
	}
	if exists(e.at("A/Album")) {
		t.Error("the emptied folder is still there")
	}
	for _, rel := range []string{"cover.jpg", ".hidden", "01 One.mp3", "02 Two.mp3"} {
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
	done, err := e.job.Empty(e.ctx, false)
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

	done, err = e.job.Empty(e.ctx, true)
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
	done, err := e.job.Empty(e.ctx, true)
	if err != nil || done.Files != 1 || done.Songs != 0 || done.Waiting != 1 {
		t.Fatalf("%+v %v", done, err)
	}
	e.exec(`UPDATE play SET for_connect = 0`)
	if done, _ = e.job.Empty(e.ctx, true); done.Songs != 1 {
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
