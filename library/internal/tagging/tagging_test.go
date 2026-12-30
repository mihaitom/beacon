package tagging

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/testmusic"
	"go.senan.xyz/taglib"
)

type env struct {
	t     *testing.T
	ctx   context.Context
	store *store.Store
	sc    *scanner.Scanner
	job   *Job
	root  string
}

// newEnv is a library of two albums: "One" with a, b and c in several
// formats, "Two" with d.
func newEnv(t *testing.T) *env {
	t.Helper()
	testmusic.Require(t)
	e := &env{t: t, ctx: context.Background(), root: t.TempDir()}
	var err error
	if e.store, err = store.Open(e.ctx, filepath.Join(t.TempDir(), "library.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.store.Close() })
	if _, err := e.store.EnsureLibrary(e.ctx, "Music", e.root); err != nil {
		t.Fatal(err)
	}
	testmusic.Write(t, e.root, "One/a.flac", testmusic.Song("a", "X", "One", 1))
	testmusic.Write(t, e.root, "One/b.mp3", testmusic.Song("b", "X", "One", 2))
	testmusic.Write(t, e.root, "One/c.m4a", testmusic.Song("c", "X", "One", 3))
	testmusic.Write(t, e.root, "Two/d.opus", testmusic.Song("d", "X", "Two", 1))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.sc = scanner.New(e.store, 2, log)
	e.job = New(e.store, e.sc, filepath.Join(t.TempDir(), "covers"), log)
	e.scan()
	return e
}

func (e *env) scan() {
	e.t.Helper()
	if err := e.sc.Run(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) path(rel string) string { return filepath.Join(e.root, rel) }

// files are the songs by title.
func (e *env) files() map[string]File {
	e.t.Helper()
	songs := []string{}
	rows, err := e.store.DB().Query(`SELECT id FROM song WHERE missing = 0`)
	if err != nil {
		e.t.Fatal(err)
	}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		songs = append(songs, id)
	}
	rows.Close()
	list, err := e.job.Read(e.ctx, songs, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]File{}
	for _, f := range list {
		out[f.Fields["title"][0]] = f
	}
	return out
}

func change(f File, fields map[string][]string) Change {
	return Change{ID: f.ID, Revision: f.Revision, Fields: fields}
}

// guarded is the API's guard: refused while another one holds it, so a
// change is over once it can be had.
func (e *env) guarded(f func() error) error { return e.sc.WhileIdle(e.ctx, f) }

func (e *env) settled() {
	e.t.Helper()
	for range 1000 {
		if e.guarded(func() error { return nil }) == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatal("a change did not end")
}

func (e *env) save(req Request) store.TagChange {
	e.t.Helper()
	id, err := e.job.Save(e.ctx, e.ctx, e.guarded, req)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.ended(id)
}

func (e *env) undo(id string) store.TagChange {
	e.t.Helper()
	undo, err := e.job.Undo(e.ctx, e.ctx, e.guarded, id, []string{WarnMerge, WarnSplit}, "", false)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.ended(undo)
}

func (e *env) ended(id string) store.TagChange {
	e.t.Helper()
	e.settled()
	c, err := e.store.TagChangeByID(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *env) value(rel, key string) []string {
	e.t.Helper()
	raw, err := taglib.ReadTags(e.path(rel))
	if err != nil {
		e.t.Fatal(err)
	}
	return raw[key]
}

func (e *env) noLeftovers() {
	e.t.Helper()
	filepath.WalkDir(e.root, func(p string, _ os.DirEntry, _ error) error {
		if filepath.Base(p)[0] == '.' {
			e.t.Errorf("left behind: %s", p)
		}
		return nil
	})
	if pending, _ := e.store.Journal().Pending(e.ctx); len(pending) > 0 {
		e.t.Errorf("journal: %+v", pending)
	}
}

func jpegOf(t *testing.T, shade uint8) []byte {
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = color.Gray{Y: shade}.Y
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var both = map[string][]string{"album": {"Renamed"}, "genre": {"Rock", "Pop"}}

func TestAnAlbumIsWrittenStoredAndKeepsItsID(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	album := f["a"].AlbumID
	c := e.save(Request{Name: "One", Changes: []Change{change(f["a"], both), change(f["b"], both), change(f["c"], both)}})
	if c.State != store.TagDone || c.Files != 3 || c.Written != 3 {
		t.Fatalf("the change: %+v", c)
	}
	for _, rel := range []string{"One/a.flac", "One/b.mp3", "One/c.m4a"} {
		if got := e.value(rel, "GENRE"); !slices.Equal(got, both["genre"]) {
			t.Errorf("%s: %v", rel, got)
		}
	}
	// Without a scan: the library has it, under the album's old id.
	var name string
	if err := e.store.DB().QueryRow(`SELECT name FROM album WHERE id = ?`, album).Scan(&name); err != nil || name != "Renamed" {
		t.Errorf("album %s: %q, %v", album, name, err)
	}
	e.noLeftovers()
	// Its own writes are no change to the next scan.
	var before, after int64
	e.store.DB().QueryRow(`SELECT max(updated_at) FROM song`).Scan(&before)
	e.store.DB().Exec(`UPDATE song SET updated_at = 1`)
	e.scan()
	e.store.DB().QueryRow(`SELECT max(updated_at) FROM song`).Scan(&after)
	if after != 1 {
		t.Error("the scan read the written files again")
	}
}

// One file that cannot take the change leaves every other as it was.
func TestOneRefusedFileLeavesTheWholeAlbum(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	if err := os.Link(e.path("One/c.m4a"), filepath.Join(t.TempDir(), "seeded.m4a")); err != nil {
		t.Skip("no hardlinks here:", err)
	}
	locked := e.files()["c"]
	if locked.Locked != LockedHardlinked {
		t.Errorf("locked: %q", locked.Locked)
	}
	req := Request{Name: "One", Changes: []Change{change(f["a"], both), change(f["b"], both), change(locked, both)}}
	c := e.save(req)
	if c.State != store.TagFailed || c.Error != KeyHardlinked || c.Written != 0 {
		t.Errorf("the change: %+v", c)
	}
	if got := e.value("One/a.flac", "ALBUM"); got[0] != "One" {
		t.Errorf("a was written: %v", got)
	}
	e.noLeftovers()
	// Asked for by the administrator, it goes through.
	req.Hardlinks = true
	if c := e.save(req); c.State != store.TagDone {
		t.Errorf("with hardlinks allowed: %+v", c)
	}
}

func TestAFileSomebodyElseWroteIsNotTouched(t *testing.T) {
	e := newEnv(t)
	f := e.files()["a"]
	if err := taglib.WriteTags(e.path("One/a.flac"), map[string][]string{"COMMENT": {"theirs"}}, 0); err != nil {
		t.Fatal(err)
	}
	_, err := e.job.Save(e.ctx, e.ctx, e.guarded, Request{Changes: []Change{change(f, both)}})
	if !errors.Is(err, tagwrite.ErrChanged) {
		t.Errorf("saved over it: %v", err)
	}
	if _, total, _ := e.store.TagChanges(e.ctx, store.TagChangeFilter{Limit: 10}); total != 0 {
		t.Error("a refused change is in the history")
	}
}

func TestTearingAnAlbumApartOrJoiningTwoAsksFirst(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	asks := func(kind string, req Request) {
		t.Helper()
		var confirm *ConfirmError
		_, err := e.job.Save(e.ctx, e.ctx, e.guarded, req)
		if !errors.As(err, &confirm) || confirm.Warnings[0].Kind != kind {
			t.Fatalf("%s: %v", kind, err)
		}
		if p, err := e.job.Preview(e.ctx, req); err != nil || len(p.Warnings) == 0 {
			t.Errorf("the preview does not say: %v %v", p, err)
		}
		req.Confirm = []string{WarnSplit, WarnMerge}
		if c := e.save(req); c.State != store.TagDone {
			t.Errorf("%s agreed to: %+v", kind, c)
		}
	}
	asks(WarnMerge, Request{Changes: []Change{change(f["d"], map[string][]string{"album": {"One"}})}})
	asks(WarnSplit, Request{Changes: []Change{change(f["a"], both)}})
}

func TestUndoPutsBackOnlyWhatIsStillOurs(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	set := map[string][]string{"title": {"A!"}, "comment": {"ours"},
		"mb_release": {"11111111-1111-1111-1111-111111111111"}, "mb_recording": {"22222222-2222-2222-2222-222222222222"}}
	saved := e.save(Request{Confirm: []string{WarnSplit}, Changes: []Change{change(f["a"], set)}})
	other := "33333333-3333-3333-3333-333333333333"
	if err := taglib.WriteTags(e.path("One/a.flac"), map[string][]string{"COMMENT": {"theirs"}, "MUSICBRAINZ_ALBUMID": {other}}, 0); err != nil {
		t.Fatal(err)
	}
	undone := e.undo(saved.ID)
	if undone.State != store.TagDone || undone.Kind != store.TagUndo {
		t.Fatalf("the undo: %+v", undone)
	}
	if got := e.value("One/a.flac", "TITLE"); got[0] != "a" {
		t.Errorf("title: %v", got)
	}
	if got := e.value("One/a.flac", "COMMENT"); got[0] != "theirs" {
		t.Errorf("comment: %v", got)
	}
	// Ids of two releases never end up in one file.
	if got := e.value("One/a.flac", "MUSICBRAINZ_TRACKID"); len(got) != 1 {
		t.Errorf("the recording's id went back alone: %v", got)
	}
	files, _ := e.store.TagChangeFiles(e.ctx, undone.ID)
	if !slices.Contains(files[0].Skipped, "COMMENT") || !slices.Contains(files[0].Skipped, "MUSICBRAINZ_TRACKID") {
		t.Errorf("skipped: %v", files[0].Skipped)
	}
	if _, err := e.job.Undo(e.ctx, e.ctx, e.guarded, saved.ID, nil, "", false); !errors.Is(err, ErrNothingLeft) {
		t.Errorf("undone twice: %v", err)
	}
	if _, err := e.job.Undo(e.ctx, e.ctx, e.guarded, saved.ID, nil, "run", false); !errors.Is(err, ErrUndone) {
		t.Errorf("undone twice by a run: %v", err)
	}
	// Taking the undo back makes the save count again.
	e.undo(undone.ID)
	if got := e.value("One/a.flac", "TITLE"); got[0] != "A!" {
		t.Errorf("redone title: %v", got)
	}
	if c, _ := e.store.TagChangeByID(e.ctx, saved.ID); c.Undone {
		t.Error("the save still counts as undone")
	}
}

func TestWhatAnUndoLeftAloneCanBeUndoneLater(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	first := e.save(Request{Changes: []Change{change(f["a"], map[string][]string{"title": {"B"}, "comment": {"ours"}})}})
	second := e.save(Request{Changes: []Change{change(e.files()["B"], map[string][]string{"title": {"C"}})}})
	e.undo(first.ID)
	e.undo(second.ID)
	if got := e.value("One/a.flac", "TITLE"); got[0] != "B" {
		t.Fatalf("title: %v", got)
	}
	e.undo(first.ID)
	if got := e.value("One/a.flac", "TITLE"); got[0] != "a" {
		t.Errorf("title: %v", got)
	}
	// Now all of it is.
	if _, err := e.job.Undo(e.ctx, e.ctx, e.guarded, first.ID, nil, "", false); !errors.Is(err, ErrUndone) {
		t.Errorf("once more: %v", err)
	}
}

func TestAnUndoMadeAgainLeavesWhatWasSetAnew(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	ours := map[string][]string{"comment": {"ours"}}
	first := e.save(Request{Changes: []Change{
		change(f["a"], map[string][]string{"title": {"B"}, "comment": {"ours"}}), change(f["b"], ours)}})
	second := e.save(Request{Changes: []Change{change(e.files()["B"], map[string][]string{"title": {"C"}})}})
	e.undo(first.ID)
	e.save(Request{Changes: []Change{change(e.files()["C"], ours), change(e.files()["b"], ours)}})
	if _, err := e.job.Undo(e.ctx, e.ctx, e.guarded, first.ID, nil, "", false); !errors.Is(err, ErrNothingLeft) {
		t.Errorf("with the title still another one: %v", err)
	}
	e.undo(second.ID)
	e.undo(first.ID)
	if got := e.value("One/a.flac", "TITLE"); got[0] != "a" {
		t.Errorf("title: %v", got)
	}
	for _, rel := range []string{"One/a.flac", "One/b.mp3"} {
		if got := e.value(rel, "COMMENT"); len(got) != 1 || got[0] != "ours" {
			t.Errorf("%s: %v", rel, got)
		}
	}
}

func TestAFileCutOffInAWriteIsNotTouchedUntilItIsPutRight(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	id, err := e.store.Journal().Begin(e.ctx, tagwrite.JournalEntry{Path: e.path("One/a.flac"),
		Runs: []tagwrite.Run{{Offset: 0, Old: []byte("x"), New: []byte("y")}}})
	if err != nil {
		t.Fatal(err)
	}
	title := map[string][]string{"title": {"New"}}
	change := e.save(Request{Partly: true, Changes: []Change{change(f["a"], title), change(f["b"], title)}})
	if change.Error != KeyUnfinished || change.Written != 1 || e.value("One/a.flac", "TITLE")[0] != "a" {
		t.Errorf("%+v", change)
	}
	if err := e.store.Journal().Done(e.ctx, id); err != nil {
		t.Fatal(err)
	}
}

func TestACoverReplacesTheFoldersImageAndComesBack(t *testing.T) {
	e := newEnv(t)
	old, fresh := jpegOf(t, 10), jpegOf(t, 200)
	os.WriteFile(e.path("One/folder.jpg"), old, 0o644)
	if err := taglib.WriteImage(e.path("One/b.mp3"), old); err != nil {
		t.Fatal(err)
	}
	e.scan()
	id, err := e.job.KeepCover(fresh)
	if err != nil {
		t.Fatal(err)
	}
	f := e.files()
	req := Request{Cover: id, CoverMissing: true, Changes: []Change{change(f["a"], nil), change(f["b"], nil), change(f["c"], nil)}}
	if c := e.save(req); c.Written != 2 {
		t.Errorf("only where missing: %+v", c)
	}
	if now, _ := os.ReadFile(e.path("One/folder.jpg")); !bytes.Equal(now, old) {
		t.Error("the folder's image was replaced although only missing ones were asked for")
	}

	f = e.files()
	c := e.save(Request{Cover: id, Changes: []Change{change(f["a"], nil), change(f["b"], nil), change(f["c"], nil)}})
	if now, _ := os.ReadFile(e.path("One/folder.jpg")); !bytes.Equal(now, fresh) {
		t.Error("the folder's image still hides the new cover")
	}
	if now, _ := tagedit.FrontCover(e.path("One/b.mp3")); !bytes.Equal(now, fresh) {
		t.Error("b kept its picture")
	}
	e.undo(c.ID)
	if now, _ := os.ReadFile(e.path("One/folder.jpg")); !bytes.Equal(now, old) {
		t.Error("the folder's image did not come back")
	}
	if now, _ := tagedit.FrontCover(e.path("One/b.mp3")); !bytes.Equal(now, old) {
		t.Error("b's picture did not come back")
	}
	e.noLeftovers()
}

func TestAnUndoMadeAgainLeavesACoverSetAnew(t *testing.T) {
	e := newEnv(t)
	old, fresh := jpegOf(t, 10), jpegOf(t, 200)
	os.WriteFile(e.path("One/folder.jpg"), old, 0o644)
	if err := taglib.WriteImage(e.path("One/a.flac"), old); err != nil {
		t.Fatal(err)
	}
	e.scan()
	id, err := e.job.KeepCover(fresh)
	if err != nil {
		t.Fatal(err)
	}
	withCover := func(title string) store.TagChange {
		f := e.files()
		var changes []Change
		for name, file := range f {
			if !strings.HasPrefix(file.Path, "One/") {
				continue
			}
			var fields map[string][]string
			if title != "" && strings.HasSuffix(file.Path, "a.flac") {
				fields = map[string][]string{"title": {title}}
			}
			changes = append(changes, change(f[name], fields))
		}
		return e.save(Request{Cover: id, Changes: changes})
	}
	first := withCover("B")
	second := e.save(Request{Changes: []Change{change(e.files()["B"], map[string][]string{"title": {"C"}})}})
	e.undo(first.ID)
	withCover("")
	e.undo(second.ID)
	e.undo(first.ID)
	if got := e.value("One/a.flac", "TITLE"); got[0] != "a" {
		t.Errorf("title: %v", got)
	}
	if now, _ := tagedit.FrontCover(e.path("One/a.flac")); !bytes.Equal(now, fresh) {
		t.Error("the song's new cover is gone")
	}
	if now, _ := os.ReadFile(e.path("One/folder.jpg")); !bytes.Equal(now, fresh) {
		t.Error("the folder's new image is gone")
	}
}

// The picture of another album, in a song whose own nobody knows.
func TestAWrongCoverIsTakenOutAndComesBack(t *testing.T) {
	e := newEnv(t)
	old := jpegOf(t, 10)
	os.WriteFile(e.path("One/folder.jpg"), old, 0o644)
	if err := taglib.WriteImage(e.path("One/b.mp3"), old); err != nil {
		t.Fatal(err)
	}
	e.scan()
	f := e.files()
	c := e.save(Request{CoverRemove: true, Confirm: []string{WarnSplit, WarnMerge}, Changes: []Change{
		change(f["a"], map[string][]string{"album": {}}), change(f["b"], map[string][]string{"album": {}, "title": {}})}})
	if c.Written != 2 {
		t.Errorf("written: %+v", c)
	}
	if now, _ := tagedit.FrontCover(e.path("One/b.mp3")); len(now) != 0 {
		t.Error("b kept the picture")
	}
	if now, _ := os.ReadFile(e.path("One/folder.jpg")); !bytes.Equal(now, old) {
		t.Error("the folder's image is the other songs' too")
	}
	e.undo(c.ID)
	if now, _ := tagedit.FrontCover(e.path("One/b.mp3")); !bytes.Equal(now, old) {
		t.Error("b's picture did not come back")
	}
	e.noLeftovers()
}

// Two pictures that both count as the cover, and an undo taken back.
func TestAllOfAWrongSongGoesAndComesBack(t *testing.T) {
	e := newEnv(t)
	first, second := jpegOf(t, 10), jpegOf(t, 20)
	b := e.path("One/b.mp3")
	taglib.WriteImageOptions(b, first, 0, "Front Cover", "", "")
	taglib.WriteImageOptions(b, second, 1, "Other", "", "")
	own := map[string][]string{"LYRICS": {"Wrong words"}, "COMPOSER": {"Somebody"}, "REPLAYGAIN_TRACK_GAIN": {"-3.00 dB"}}
	if err := taglib.WriteTags(b, own, 0); err != nil {
		t.Fatal(err)
	}
	e.scan()
	whole := change(e.files()["b"], map[string][]string{"title": {}})
	whole.Whole = true
	c := e.save(Request{CoverRemove: true, Changes: []Change{whole}})
	gone := func(when string) {
		t.Helper()
		read, _ := tagedit.Read(b)
		if len(read.Images) > 0 || read.Tags["LYRICS"] != nil || read.Tags["COMPOSER"] != nil || read.Tags["REPLAYGAIN_TRACK_GAIN"] == nil {
			t.Errorf("%s: %v %v", when, read.Images, read.Tags)
		}
	}
	there := func(when string) {
		t.Helper()
		read, _ := tagedit.Read(b)
		cover, _ := tagedit.FrontCover(b)
		if len(read.Images) != 2 || !bytes.Equal(cover, first) || !slices.Equal(read.Tags["LYRICS"], own["LYRICS"]) {
			t.Errorf("%s: %v %v", when, read.Images, read.Tags)
		}
	}
	gone("removed")
	// Kept pictures outlive the clearing up as long as the change does.
	if err := e.job.forget(t.Context(), time.Now().Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	undo := e.undo(c.ID)
	there("undone")
	redo := e.undo(undo.ID)
	gone("undone again")
	e.undo(redo.ID)
	there("and back")
	e.noLeftovers()
}

// A folder of singles: its image is the other albums' too.
func TestAnImageOtherAlbumsShareStays(t *testing.T) {
	e := newEnv(t)
	old := jpegOf(t, 10)
	testmusic.Write(t, e.root, "One/stray.mp3", testmusic.Song("stray", "Y", "Other", 1))
	os.WriteFile(e.path("One/cover.jpg"), old, 0o644)
	e.scan()
	id, _ := e.job.KeepCover(jpegOf(t, 200))
	f := e.files()
	e.save(Request{Cover: id, Changes: []Change{change(f["a"], nil), change(f["b"], nil), change(f["c"], nil)}})
	if now, _ := os.ReadFile(e.path("One/cover.jpg")); !bytes.Equal(now, old) {
		t.Error("the other album's image was replaced")
	}
}

// Stopped between two files: the next start knows which was written, and
// that one can be taken back.
func TestAChangeCutOffIsSettledByWhatTheFilesHold(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	c := store.TagChange{ID: "cut", Kind: store.TagSave, Name: "One", CreatedAt: time.Now().Unix()}
	if err := e.store.BeginTagChange(e.ctx, c); err != nil {
		t.Fatal(err)
	}
	plan := func(f File, before, after string) store.TagChangeFile {
		return store.TagChangeFile{SongID: f.ID, LibraryID: f.LibraryID, Path: f.Path,
			Before: map[string][]string{"TITLE": {before}}, After: map[string][]string{"TITLE": {after}}}
	}
	if err := e.store.PlanTagChange(e.ctx, "cut", []store.TagChangeFile{plan(f["a"], "a", "a2"), plan(f["b"], "b", "b2")}); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(e.path("One/a.flac"), map[string][]string{"TITLE": {"a2"}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := e.store.TagChangeByID(e.ctx, "cut")
	if got.State != store.TagPartial || got.Written != 1 || got.Error != KeyInterrupted {
		t.Fatalf("settled as %+v", got)
	}
	// Written by somebody else later on: not the change's to take back.
	if err := taglib.WriteTags(e.path("One/b.mp3"), map[string][]string{"TITLE": {"b2"}}, 0); err != nil {
		t.Fatal(err)
	}
	e.scan()
	e.undo("cut")
	if got := e.value("One/b.mp3", "TITLE"); got[0] != "b2" {
		t.Errorf("a file the change never wrote was taken back: %v", got)
	}
	if got := e.value("One/a.flac", "TITLE"); got[0] != "a" {
		t.Errorf("title: %v", got)
	}
}

func TestMeasuredSongsStayMeasured(t *testing.T) {
	e := newEnv(t)
	f := e.files()["a"]
	if err := e.store.MarkMeasured(e.ctx, f.ID, f.Mtime, true, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // modification times are kept in seconds
	e.save(Request{Changes: []Change{change(f, map[string][]string{"title": {"a2"}})}})
	songs, _ := e.store.TagSongs(e.ctx, []string{f.ID}, nil)
	if songs[0].Mtime == f.Mtime || !songs[0].LoudnessChecked || !songs[0].TempoChecked {
		t.Errorf("%+v", songs[0])
	}
}

func TestOldChangesAndTheirPicturesGo(t *testing.T) {
	e := newEnv(t)
	id, _ := e.job.KeepCover(jpegOf(t, 200))
	f := e.files()["a"]
	c := e.save(Request{Cover: id, Changes: []Change{change(f, nil)}})
	unused, _ := e.job.KeepCover(jpegOf(t, 90))
	has := func(id string) bool { data, err := e.job.covers.load(id); return err == nil && len(data) > 0 }

	if err := e.job.forget(e.ctx, time.Now()); err != nil || !has(unused) {
		t.Errorf("a picture just chosen is gone (%v)", err)
	}
	now := time.Now().Add(48 * time.Hour)
	if err := e.job.forget(e.ctx, now); err != nil {
		t.Fatal(err)
	}
	if !has(id) || has(unused) {
		t.Errorf("after two days: used %v, unused %v", has(id), has(unused))
	}
	if err := e.job.forget(e.ctx, now.Add(Kept)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.TagChangeByID(e.ctx, c.ID); !errors.Is(err, store.ErrNotFound) || has(id) {
		t.Errorf("after its time: %v, picture %v", err, has(id))
	}
}

// The disk took the file, the database not its mark: the change must stay
// one that can be taken back.
func TestAWrittenFileTheHistoryMissedIsFoundAgain(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	// Until the library has read the file, which comes after.
	for _, q := range []string{`CREATE TRIGGER refuse BEFORE UPDATE OF written ON tag_change_file
		 WHEN NEW.written = 1 AND NOT EXISTS (SELECT 1 FROM song WHERE title = 'a2')
		 BEGIN SELECT RAISE(ABORT, 'disk full'); END`} {
		if _, err := e.store.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	c := e.save(Request{Changes: []Change{change(f["a"], map[string][]string{"title": {"a2"}})}})
	if c.State != store.TagDone || c.Written != 1 {
		t.Errorf("%+v", c)
	}
}

func TestAFileChangedDuringTheWritingEndsTheChangeThere(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	steps, err := e.job.plan(e.ctx, Request{Changes: []Change{change(f["a"], both), change(f["b"], both)}})
	if err != nil {
		t.Fatal(err)
	}
	prepared := make([]*tagedit.Prepared, len(steps))
	for i, s := range steps {
		if prepared[i], err = tagedit.Prepare(e.ctx, e.store.Journal(), s.abs, s.expect, s.edit, tagedit.Options{}); err != nil {
			t.Fatal(err)
		}
		defer prepared[i].Discard(e.ctx)
	}
	e.store.BeginTagChange(e.ctx, store.TagChange{ID: "x", Kind: store.TagSave})
	e.store.PlanTagChange(e.ctx, "x", []store.TagChangeFile{{SongID: f["a"].ID}, {SongID: f["b"].ID}})
	last := steps[1].abs
	if err := taglib.WriteTags(last, map[string][]string{"COMMENT": {"theirs"}}, 0); err != nil {
		t.Fatal(err)
	}
	written, failure := e.job.commit(e.ctx, "x", steps, prepared, nil, manner{})
	if written != 1 || !errors.Is(failure, tagwrite.ErrChanged) {
		t.Errorf("%d written, %v", written, failure)
	}
	if raw, _ := taglib.ReadTags(last); raw["COMMENT"][0] != "theirs" || raw["ALBUM"][0] != "One" {
		t.Errorf("their file was overwritten: %v", raw)
	}
}

// Stopped after the last file: nothing is missing.
func TestAChangeCutOffAfterItsLastFileIsDone(t *testing.T) {
	e := newEnv(t)
	f := e.files()["a"]
	e.store.BeginTagChange(e.ctx, store.TagChange{ID: "late", Kind: store.TagSave})
	e.store.PlanTagChange(e.ctx, "late", []store.TagChangeFile{{SongID: f.ID, LibraryID: f.LibraryID, Path: f.Path,
		Before: map[string][]string{"TITLE": {"older"}}, After: map[string][]string{"TITLE": {"a"}}}})
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.store.TagChangeByID(e.ctx, "late"); c.State != store.TagDone {
		t.Errorf("%+v", c)
	}
}

func TestASongGoneSinceTheEditorOpenedStopsTheSave(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	if err := os.Remove(e.path("One/b.mp3")); err != nil {
		t.Fatal(err)
	}
	e.scan()
	_, err := e.job.Save(e.ctx, e.ctx, e.guarded, Request{Changes: []Change{change(f["a"], both), change(f["b"], both)}})
	if !errors.Is(err, tagwrite.ErrChanged) {
		t.Errorf("saved without it: %v", err)
	}
}

func TestUndoLeavesAFoldersImageReplacedSince(t *testing.T) {
	e := newEnv(t)
	theirs := jpegOf(t, 90)
	os.WriteFile(e.path("One/folder.jpg"), jpegOf(t, 10), 0o644)
	e.scan()
	id, _ := e.job.KeepCover(jpegOf(t, 200))
	f := e.files()
	c := e.save(Request{Cover: id, Changes: []Change{change(f["a"], nil), change(f["b"], nil), change(f["c"], nil)}})
	os.WriteFile(e.path("One/folder.jpg"), theirs, 0o644)
	e.undo(c.ID)
	if now, _ := os.ReadFile(e.path("One/folder.jpg")); !bytes.Equal(now, theirs) {
		t.Error("somebody else's image was replaced")
	}
}

// Not a picture Beacon would write, but one it replaced.
func TestUndoPutsAnOldGIFBack(t *testing.T) {
	e := newEnv(t)
	gif := []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")
	if err := taglib.WriteImage(e.path("One/b.mp3"), gif); err != nil {
		t.Fatal(err)
	}
	e.scan()
	id, _ := e.job.KeepCover(jpegOf(t, 200))
	c := e.save(Request{Cover: id, Changes: []Change{change(e.files()["b"], nil)}})
	if undone := e.undo(c.ID); undone.State != store.TagDone {
		t.Fatalf("%+v", undone)
	}
	if now, _ := tagedit.FrontCover(e.path("One/b.mp3")); !bytes.Equal(now, gif) {
		t.Error("the old picture did not come back")
	}
}

func TestAFoldersImageIsCheckedBeforeAnySongIsWritten(t *testing.T) {
	e := newEnv(t)
	old := jpegOf(t, 10)
	os.WriteFile(e.path("One/cover.jpg"), old, 0o644)
	e.scan()
	seed := filepath.Join(t.TempDir(), "seed.jpg")
	if err := os.Link(e.path("One/cover.jpg"), seed); err != nil {
		t.Skip("no hardlinks here:", err)
	}
	id, _ := e.job.KeepCover(jpegOf(t, 200))
	f := e.files()
	req := Request{Cover: id, Changes: []Change{change(f["a"], both), change(f["b"], both), change(f["c"], both)}}
	var file *FileError
	if _, err := e.job.Save(e.ctx, e.ctx, e.guarded, req); !errors.Is(err, tagwrite.ErrHardlinked) || !errors.As(err, &file) || file.Path != "One/cover.jpg" {
		t.Fatalf("not refused: %v", err)
	}

	// Becoming one only while the copies are made: still before the songs.
	req.Hardlinks = true
	steps, images, err := e.job.planSave(e.ctx, req)
	if err != nil || len(images) != 1 {
		t.Fatal(images, err)
	}
	e.store.BeginTagChange(e.ctx, store.TagChange{ID: "x", Kind: store.TagSave})
	e.job.write(e.ctx, "x", steps, images, manner{})
	if c, _ := e.store.TagChangeByID(e.ctx, "x"); c.State != store.TagFailed || c.Error != KeyHardlinked {
		t.Errorf("%+v", c)
	}
	if got := e.value("One/a.flac", "ALBUM"); got[0] != "One" {
		t.Errorf("a song was written: %v", got)
	}
	e.noLeftovers()

	if p, err := e.job.Preview(e.ctx, req); err != nil || p.Files != 4 {
		t.Errorf("the preview counts %d (%v)", p.Files, err)
	}
	if c := e.save(req); c.State != store.TagDone || c.Written != 4 {
		t.Errorf("allowed: %+v", c)
	}
	// The second name keeps what it had, as the dialog says.
	if now, _ := os.ReadFile(seed); !bytes.Equal(now, old) {
		t.Error("the second name changed too")
	}
}

func TestAnUndoThatGotHalfwayCanBeTriedAgain(t *testing.T) {
	e := newEnv(t)
	f := e.files()
	saved := e.save(Request{Changes: []Change{change(f["a"], both), change(f["b"], both), change(f["c"], both)}})
	steps, images, err := e.job.planUndo(e.ctx, saved)
	if err != nil {
		t.Fatal(err)
	}
	// Only one of the three gets written before it stops.
	half := store.TagChange{ID: "half", Kind: store.TagUndo, TargetID: saved.ID}
	e.store.BeginTagChange(e.ctx, half)
	e.job.write(e.ctx, half.ID, steps[:1], images, manner{hardlinks: true})
	e.store.EndTagChange(e.ctx, half.ID, store.TagPartial, KeyInterrupted, "")
	if c, _ := e.store.TagChangeByID(e.ctx, saved.ID); c.Undone {
		// write() ended it as done; set back as a stop would have left it.
		e.store.DB().Exec(`UPDATE tag_change SET undone = 0 WHERE id = ?`, saved.ID)
	}
	if again := e.undo(saved.ID); again.State != store.TagDone || again.Written != 2 {
		t.Errorf("%+v", again)
	}
	for _, rel := range []string{"One/a.flac", "One/b.mp3", "One/c.m4a"} {
		if got := e.value(rel, "ALBUM"); got[0] != "One" {
			t.Errorf("%s: %v", rel, got)
		}
	}
	if c, _ := e.store.TagChangeByID(e.ctx, saved.ID); !c.Undone {
		t.Error("not marked as taken back")
	}
}

func TestOnlyADoneUndoTakesItsTargetBack(t *testing.T) {
	e := newEnv(t)
	saved := e.save(Request{Changes: []Change{change(e.files()["d"], map[string][]string{"title": {"d2"}})}})
	e.store.BeginTagChange(e.ctx, store.TagChange{ID: "u", Kind: store.TagUndo, TargetID: saved.ID})
	e.store.EndTagChange(e.ctx, "u", store.TagPartial, "", "")
	if c, _ := e.store.TagChangeByID(e.ctx, saved.ID); c.Undone {
		t.Error("undone although only half of it was")
	}
	e.store.EndTagChange(e.ctx, "u", store.TagDone, "", "")
	if c, _ := e.store.TagChangeByID(e.ctx, saved.ID); !c.Undone {
		t.Error("after done: not undone")
	}
}

// The dialog's question before an undo says what happens to the marks.
func TestUndoingAMergeAsksFirst(t *testing.T) {
	e := newEnv(t)
	merged := e.save(Request{Confirm: []string{WarnMerge}, Changes: []Change{change(e.files()["d"], map[string][]string{"album": {"One"}})}})
	var confirm *ConfirmError
	if _, err := e.job.Undo(e.ctx, e.ctx, e.guarded, merged.ID, nil, "", false); !errors.As(err, &confirm) {
		t.Errorf("not asked: %v", err)
	}
}

func TestMatchedValuesAreWrittenAsFarAsTheFormatGoes(t *testing.T) {
	e := newEnv(t)
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=1", "-metadata", "title=w",
		"-metadata", "artist=X", "-metadata", "album=One", "-metadata", "track=4", e.path("One/w.wma")).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	e.scan()
	f := e.files()
	c := change(f["w"], both)
	if _, err := e.job.Preview(e.ctx, Request{Changes: []Change{c}}); !errors.Is(err, tagedit.ErrField) {
		t.Fatalf("typed values are not refused: %v", err)
	}
	c.Loose = []string{"album", "genre"}
	req := Request{Changes: []Change{c, change(f["a"], both), change(f["b"], both), change(f["c"], both)}}
	p, err := e.job.Preview(e.ctx, req)
	if err != nil || len(p.Fitted[f["w"].ID]) != 1 || p.Fitted[f["w"].ID][0].Field != "genre" {
		t.Fatalf("%+v %v", p, err)
	}
	if c := e.save(req); c.State != store.TagDone || c.Written != 4 {
		t.Errorf("%+v", c)
	}
	if got := e.value("One/w.wma", "GENRE"); !slices.Equal(got, []string{"Rock"}) {
		t.Errorf("genre: %v", got)
	}
}

func TestWhatTheAppIsToldAboutAnError(t *testing.T) {
	for want, err := range map[string]error{
		"a: b/c.wma\ngenre\nmore than one value": &FileError{"a: b/c.wma", &tagedit.FieldError{Field: "genre", Reason: "more than one value"}},
		"c.m4a\n\na fragmented MP4 file":         &FileError{"c.m4a", fmt.Errorf("%w: a fragmented MP4 file", tagwrite.ErrUnsupported)},
		"c.m4a\n\n":                              &FileError{"c.m4a", tagwrite.ErrChanged},
		"c.m4a: disk full":                       &FileError{"c.m4a", errors.New("disk full")},
	} {
		if got := Detail(err); got != want {
			t.Errorf("%q instead of %q", got, want)
		}
	}
}

func TestABackCoverAloneIsNoCover(t *testing.T) {
	e := newEnv(t)
	if err := taglib.WriteImageOptions(e.path("One/b.mp3"), jpegOf(t, 10), 0, "Back Cover", "", "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	e.scan()
	f := e.files()["b"]
	if f.HasCover {
		t.Error("counted as a cover")
	}
	id, _ := e.job.KeepCover(jpegOf(t, 200))
	if c := e.save(Request{Cover: id, CoverMissing: true, Changes: []Change{change(f, nil)}}); c.Written != 1 {
		t.Errorf("not filled in: %+v", c)
	}
}

// A WAV another tagger damaged is told before anything is saved, and by that
// name.
func TestADamagedFileIsLocked(t *testing.T) {
	e := newEnv(t)
	p := testmusic.Write(t, e.root, "One/w.wav", testmusic.Song("w", "X", "One", 4))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, bytes.Repeat([]byte{0xC4, 0x93, 0xCD, 0x75}, 60)...)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	e.scan()
	w := e.files()["w"]
	if w.Locked != LockedBroken {
		t.Fatalf("locked: %q", w.Locked)
	}
	c := e.save(Request{Name: "One", Changes: []Change{change(w, both)}, Confirm: []string{WarnSplit, WarnMerge}})
	if c.State != store.TagFailed || c.Error != KeyBroken {
		t.Errorf("%+v", c)
	}
	if now, _ := os.ReadFile(p); !bytes.Equal(now, b) {
		t.Error("it was written to")
	}
}

// heard has the sound check find a song to be what its tags say, or not.
func (e *env) heard(f File, verdict, acoustid string) {
	e.t.Helper()
	songs, err := e.store.SongsToHear(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, s := range songs {
		if s.ID != f.ID {
			continue
		}
		check := store.SoundCheck{Song: s, Verdict: verdict, Sound: store.Sound{ID: acoustid, Sure: true}}
		if err := e.store.SaveSoundChecks(e.ctx, []store.SoundCheck{check}); err != nil {
			e.t.Fatal(err)
		}
		return
	}
	e.t.Fatal("not to be heard")
}

func TestTheAcoustIDHeardIsWrittenWithOtherTags(t *testing.T) {
	const own, heard = "191a993d-fa2b-4bab-b6ac-008e7272f4f3", "5246588e-2a56-4e3b-b407-2c8553eb83a3"
	id := map[string][]string{"acoustid": {own}}
	e := newEnv(t)
	e.save(Request{Changes: []Change{change(e.files()["b"], id)}})
	f := e.files()
	e.heard(f["a"], store.SoundSame, heard)
	e.heard(f["b"], store.SoundSame, heard)
	e.heard(f["c"], store.SoundOther, heard)
	e.heard(f["d"], store.SoundSame, heard)
	f = e.files()
	if f["a"].Sound.ID != heard {
		t.Errorf("not told to the editor: %+v", f["a"].Sound)
	}

	// Alone it is no reason to write.
	same := Request{Changes: []Change{change(f["a"], map[string][]string{"title": {"a"}})}}
	if _, err := e.job.Save(e.ctx, e.ctx, e.guarded, same); !errors.Is(err, ErrNothing) {
		t.Errorf("written for the id alone: %v", err)
	}

	whole := change(f["d"], both)
	whole.Whole = true
	c := e.save(Request{Confirm: []string{WarnSplit, WarnMerge}, Changes: []Change{
		change(f["a"], both), change(f["b"], both), change(f["c"], both), whole}})
	for rel, want := range map[string][]string{"One/a.flac": {heard}, "One/b.mp3": {own}, "One/c.m4a": nil, "Two/d.opus": nil} {
		if got := e.value(rel, "ACOUSTID_ID"); !slices.Equal(got, want) {
			t.Errorf("%s: %v, not %v", rel, got, want)
		}
	}
	e.undo(c.ID)
	if got := e.value("One/a.flac", "ACOUSTID_ID"); len(got) > 0 {
		t.Errorf("still there after the undo: %v", got)
	}
}
