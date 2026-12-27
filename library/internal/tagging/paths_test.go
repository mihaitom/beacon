package tagging

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// named is an empty library with a pattern.
func named(t *testing.T, pattern string) *env {
	t.Helper()
	e := newEnv(t)
	for _, dir := range []string{"One", "Two"} {
		if err := os.RemoveAll(e.path(dir)); err != nil {
			t.Fatal(err)
		}
	}
	e.file("keep.txt") // an empty library counts as one not mounted
	if _, err := e.store.DB().Exec(`DELETE FROM song; DELETE FROM album; UPDATE library SET path_pattern = ?`, pattern); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) song(rel, title, artist, album string, track int) {
	e.t.Helper()
	testmusic.Write(e.t, e.root, rel, testmusic.Song(title, artist, album, track))
}

func (e *env) file(rel string) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(e.path(rel)), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.path(rel), []byte(rel), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// disk is every file and every empty folder of the library.
func (e *env) disk() []string {
	e.t.Helper()
	out := []string{}
	filepath.WalkDir(e.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			e.t.Fatal(err)
		}
		rel, _ := filepath.Rel(e.root, p)
		if d.IsDir() {
			if in, _ := os.ReadDir(p); len(in) == 0 {
				out = append(out, rel+"/")
			}
		} else if rel != "keep.txt" {
			out = append(out, rel)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

func (e *env) isDisk(want ...string) {
	e.t.Helper()
	slices.Sort(want)
	if got := e.disk(); !slices.Equal(got, want) {
		e.t.Errorf("on disk\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// ids are the present songs' by path.
func (e *env) ids() map[string]string {
	e.t.Helper()
	at, err := e.store.SongsAt(e.ctx, e.library())
	if err != nil {
		e.t.Fatal(err)
	}
	return at
}

func (e *env) library() int64 {
	libs, err := e.store.Libraries(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return libs[0].ID
}

func (e *env) plan() PathPlan {
	e.t.Helper()
	plan, err := e.job.PreviewPaths(e.ctx, Naming{LibraryID: e.library()})
	if err != nil {
		e.t.Fatal(err)
	}
	return plan
}

func (e *env) rename() store.TagChange {
	e.t.Helper()
	id, err := e.job.MovePaths(e.ctx, e.ctx, e.guarded, Naming{LibraryID: e.library(), Name: "all", Token: e.plan().Token})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.ended(id)
}

func TestAnAlbumMovesWithAllThatBelongsToIt(t *testing.T) {
	e := named(t, "{artist}/{album}/{track} - {title}")
	e.song("in/a.mp3", "First", "X", "Album", 1)
	e.song("in/b.flac", "Second", "X", "Album", 2)
	for _, f := range []string{"in/a.lrc", "in/a.de.lrc", "in/cover.jpg", "in/scans/1.png", "in/.hidden"} {
		e.file(f)
	}
	e.scan()
	before, disk := e.ids(), e.disk()

	c := e.rename()

	if c.State != store.TagDone || c.Written != 7 || c.What != store.ChangePaths {
		t.Fatalf("%+v", c)
	}
	e.isDisk("X/Album/01 - First.mp3", "X/Album/01 - First.lrc", "X/Album/01 - First.de.lrc", "X/Album/02 - Second.flac",
		"X/Album/cover.jpg", "X/Album/scans/1.png", "X/Album/.hidden")
	after := e.ids()
	if after["X/Album/01 - First.mp3"] != before["in/a.mp3"] || after["X/Album/02 - Second.flac"] != before["in/b.flac"] || len(after) != 2 {
		t.Errorf("ids %v, were %v", after, before)
	}
	covers, _ := e.store.AlbumCovers(e.ctx, e.library())
	if len(covers) != 1 || covers[0].Path != "X/Album/cover.jpg" {
		t.Errorf("covers %v", covers)
	}
	// A scan has nothing to recognise, and a second renaming nothing to do.
	e.scan()
	if again := e.ids(); again["X/Album/01 - First.mp3"] != before["in/a.mp3"] || len(again) != 2 {
		t.Errorf("after a scan %v", again)
	}
	if p := e.plan(); len(p.Moves)+len(p.Stays) != 0 || p.Right != 2 {
		t.Errorf("again %+v", p)
	}

	undo := e.undo(c.ID)
	if undo.State != store.TagDone || undo.Written != 7 {
		t.Fatalf("undo %+v", undo)
	}
	e.isDisk(disk...)
	if now := e.ids(); now["in/a.mp3"] != before["in/a.mp3"] || len(now) != 2 {
		t.Errorf("ids after the undo %v", now)
	}
	// And the undo undone.
	if redo := e.undo(undo.ID); redo.State != store.TagDone {
		t.Fatalf("redo %+v", redo)
	}
	if now := e.ids(); now["X/Album/01 - First.mp3"] != before["in/a.mp3"] {
		t.Errorf("ids after the redo %v", now)
	}
}

func TestAFolderSharedWithOtherMusicKeepsItsOtherFiles(t *testing.T) {
	for name, other := range map[string]func(*env){
		"another album":           func(e *env) { e.song("in/c.mp3", "Other", "Y", "Else", 1) },
		"music not played here":   func(e *env) { e.file("in/c.dff") },
		"music in a folder below": func(e *env) { e.file("in/live/c.mp3") },
	} {
		t.Run(name, func(t *testing.T) {
			e := named(t, "{artist}/{album}/{title}")
			e.song("in/a.mp3", "First", "X", "Album", 1)
			e.file("in/a.lrc")
			e.file("in/cover.jpg")
			other(e)
			e.scan()
			e.rename()
			disk := e.disk()
			for _, f := range []string{"in/cover.jpg", "X/Album/First.mp3", "X/Album/First.lrc"} {
				if !slices.Contains(disk, f) {
					t.Errorf("no %s in %v", f, disk)
				}
			}
		})
	}
}

func TestDiscFoldersBecomeOneAlbumFolder(t *testing.T) {
	e := named(t, "{artist}/{album}/{disc}-{track} {title}")
	for disc, rel := range map[string]string{"1": "Alb/CD1/01.mp3", "2": "Alb/CD 2/01.mp3"} {
		tags := testmusic.Song("T"+disc, "X", "Album", 1)
		tags["DISCNUMBER"] = []string{disc}
		testmusic.Write(t, e.root, rel, tags)
	}
	for _, f := range []string{"Alb/cover.jpg", "Alb/CD1/disc.jpg", "Alb/CD 2/disc.jpg"} {
		e.file(f)
	}
	e.scan()
	e.rename()
	// Both discs have one of this name: the second stays, and is told.
	e.isDisk("X/Album/1-01 T1.mp3", "X/Album/2-01 T2.mp3", "X/Album/cover.jpg", "X/Album/disc.jpg", "Alb/CD1/disc.jpg")
}

func TestAnArtistsFolderKeepsItsOwnFiles(t *testing.T) {
	e := named(t, "{artist}/{album}/{title}")
	e.song("X (band)/Album/a.mp3", "First", "X", "Album", 1)
	e.file("X (band)/artist.jpg")
	e.scan()
	e.rename()
	e.isDisk("X/Album/First.mp3", "X (band)/artist.jpg")
}

func TestNothingIsOverwritten(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("a.mp3", "Same", "X", "One", 1)
	e.song("b.mp3", "Same", "X", "Two", 1)
	e.song("c.mp3", "There", "X", "One", 2)
	e.file("X/there.MP3") // in another case: on many shares the same name
	e.scan()
	plan := e.plan()
	taken := slices.DeleteFunc(plan.Stays, func(s Stays) bool { return s.Reason != StaysTaken })
	if len(plan.Moves) != 1 || len(taken) != 2 {
		t.Fatalf("%+v", plan)
	}
	e.rename()
	if disk := e.disk(); len(disk) != 4 || !slices.Contains(disk, "c.mp3") {
		t.Errorf("%v", disk)
	}
}

func TestSongsSwapPlacesInTurnAndBack(t *testing.T) {
	e := named(t, "{artist}/{track}")
	// 1 goes where 2 is, 2 where 3 is.
	e.song("X/01.mp3", "a", "X", "One", 2)
	e.song("X/02.mp3", "b", "X", "One", 3)
	e.scan()
	before := e.ids()
	c := e.rename()
	after := e.ids()
	if after["X/02.mp3"] != before["X/01.mp3"] || after["X/03.mp3"] != before["X/02.mp3"] {
		t.Fatalf("%v, were %v", after, before)
	}
	if u := e.undo(c.ID); u.State != store.TagDone || u.Written != 2 {
		t.Fatalf("%+v", u)
	}
	if now := e.ids(); now["X/01.mp3"] != before["X/01.mp3"] || now["X/02.mp3"] != before["X/02.mp3"] {
		t.Errorf("%v, were %v", now, before)
	}
}

func TestACaseOnlyChangeIsMade(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("abc/song.mp3", "Song", "ABC", "One", 1)
	e.song("abc/other.mp3", "other", "ABC", "One", 2)
	e.scan()
	e.rename()
	e.isDisk("ABC/Song.mp3", "ABC/other.mp3")
}

func TestALettersCaseInTheNameIsChangedInPlace(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("X/song.mp3", "Song", "X", "One", 1)
	e.scan()
	c := e.rename()
	e.isDisk("X/Song.mp3")
	e.undo(c.ID)
	e.isDisk("X/song.mp3")
}

func TestLyricsGoWithTheSongTheyAreNamedAfter(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("in/a.mp3", "Short", "X", "One", 1)
	e.song("in/a.b.mp3", "Long", "Y", "Two", 1)
	e.file("in/a.b.lrc")
	e.scan()
	e.rename()
	e.isDisk("X/Short.mp3", "Y/Long.mp3", "Y/Long.lrc")
}

// Another song's file where the renamed one was put is not its own.
func TestAnUndoDoesNotTakeAnotherSongsFile(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("in/a.mp3", "A", "X", "One", 1)
	e.scan()
	c := e.rename()
	e.song("X/B.mp3", "B", "X", "Other", 1)
	os.Rename(e.path("X/A.mp3"), e.path("X/moved.mp3"))
	e.scan()
	os.Rename(e.path("X/B.mp3"), e.path("X/A.mp3"))
	e.scan()
	if _, err := e.job.Undo(e.ctx, e.ctx, e.guarded, c.ID, nil, "", false); !errors.Is(err, ErrNothingLeft) {
		t.Errorf("%v", err)
	}
	e.isDisk("X/A.mp3", "X/moved.mp3")
}

func TestWhatASongLacksOrIsKeepsItWhereItIs(t *testing.T) {
	e := named(t, "{artist}/{album}/{title}")
	e.song("a.mp3", "T", "X", "", 1)
	e.song("b.mp3", "Linked", "X", "One", 1)
	e.song("c.mp3", "Gone", "X", "One", 2)
	e.scan()
	os.Remove(e.path("c.mp3"))
	if err := errors.Join(os.Rename(e.path("b.mp3"), e.path("keep.txt")), os.Symlink("keep.txt", e.path("b.mp3"))); err != nil {
		t.Fatal(err)
	}
	plan := e.plan()
	got := map[string]string{}
	for _, s := range plan.Stays {
		got[s.Path] = s.Reason + s.Detail
	}
	if len(plan.Moves) != 0 || got["a.mp3"] != StaysMissing+"album" || got["b.mp3"] != StaysLink || got["c.mp3"] != StaysGone {
		t.Errorf("%+v", plan)
	}
}

// A missing song's path is its own, should its file come back.
func TestAMissingSongsPlaceIsNotTaken(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("X/T.mp3", "T", "X", "One", 1)
	e.scan()
	os.Remove(e.path("X/T.mp3"))
	e.song("in.mp3", "T", "X", "Two", 5)
	if _, err := e.store.DB().Exec(`UPDATE song SET deleted_at = 1`); err != nil { // never taken for one moved
		t.Fatal(err)
	}
	e.scan()
	if plan := e.plan(); len(plan.Moves) != 0 || len(plan.Stays) != 1 || plan.Stays[0].Reason != StaysTaken {
		t.Errorf("%+v", plan)
	}
}

func TestOnlyThePlanAgreedToIsCarriedOut(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("a.mp3", "T", "X", "One", 1)
	e.scan()
	token := e.plan().Token
	e.file("a.lrc") // goes along: another plan
	_, err := e.job.MovePaths(e.ctx, e.ctx, e.guarded, Naming{LibraryID: e.library(), Token: token})
	if !errors.Is(err, tagwrite.ErrChanged) {
		t.Errorf("%v", err)
	}
	e.isDisk("a.mp3", "a.lrc")
}

func TestOnlyTheAlbumsAskedForMove(t *testing.T) {
	e := named(t, "{artist}/{album}/{title}")
	e.song("in/a.mp3", "A", "X", "One", 1)
	e.song("in/b.mp3", "B", "X", "Two", 1)
	e.scan()
	album := ""
	e.store.DB().QueryRow(`SELECT album_id FROM song WHERE path = 'in/b.mp3'`).Scan(&album)
	plan, err := e.job.PreviewPaths(e.ctx, Naming{Albums: []string{album}})
	if err != nil || len(plan.Moves) != 1 || plan.Moves[0].To != "X/Two/B.mp3" {
		t.Errorf("%+v %v", plan, err)
	}
}

func TestAnUndoLeavesAloneWhatMovedOn(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("in/a.mp3", "A", "X", "One", 1)
	e.song("in/b.mp3", "B", "X", "One", 2)
	e.song("in/c.mp3", "C", "X", "One", 3)
	e.scan()
	c := e.rename()
	if err := os.Rename(e.path("X/A.mp3"), e.path("X/elsewhere.mp3")); err != nil {
		t.Fatal(err)
	}
	e.scan()
	e.file("in/b.mp3") // its old place is taken
	u := e.undo(c.ID)
	if u.State != store.TagDone || u.Written != 1 || u.Files != 3 {
		t.Errorf("%+v", u)
	}
	e.isDisk("X/elsewhere.mp3", "X/B.mp3", "in/b.mp3", "in/c.mp3")
	files, _ := e.store.TagChangeFiles(e.ctx, u.ID)
	left := 0
	for _, f := range files {
		if f.ToPath == "" && slices.Equal(f.Skipped, []string{SkippedSong}) {
			left++
		}
	}
	if left != 2 {
		t.Errorf("%+v", files)
	}
}

func TestAStopHalfwayIsSettledByWhereTheFilesAre(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("a.mp3", "A", "X", "One", 1)
	e.song("b.mp3", "B", "X", "One", 2)
	e.scan()
	before := e.ids()
	plan := e.plan()
	c := store.TagChange{ID: store.NewID(), Kind: store.TagSave, What: store.ChangePaths, Name: "x", CreatedAt: 1}
	files := []store.TagChangeFile{}
	for _, m := range plan.Moves {
		files = append(files, store.TagChangeFile{SongID: m.SongID, LibraryID: m.LibraryID, Path: m.From, ToPath: m.To})
	}
	if err := errors.Join(e.store.BeginTagChange(e.ctx, c), e.store.PlanTagChange(e.ctx, c.ID, files)); err != nil {
		t.Fatal(err)
	}
	// Moved, and cut off before that was recorded.
	if err := moveFile(e.root, "a.mp3", "X/A.mp3"); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := e.store.TagChangeByID(e.ctx, c.ID)
	if got.State != store.TagPartial || got.Written != 1 || got.Error != KeyInterrupted {
		t.Errorf("%+v", got)
	}
	if now := e.ids(); now["X/A.mp3"] != before["a.mp3"] || now["b.mp3"] != before["b.mp3"] {
		t.Errorf("%v, were %v", now, before)
	}
	e.undo(c.ID)
	e.isDisk("a.mp3", "b.mp3")
}

func TestAStopWhileMovingIsPartial(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("a.mp3", "A", "X", "One", 1)
	e.scan()
	ctx, cancel := context.WithCancel(e.ctx)
	moves := e.plan().Moves
	c := store.TagChange{ID: store.NewID(), Kind: store.TagSave, What: store.ChangePaths, CreatedAt: 1}
	if err := errors.Join(e.store.BeginTagChange(ctx, c)); err != nil {
		t.Fatal(err)
	}
	// One that is gone by the time it is its turn.
	os.Remove(e.path("a.mp3"))
	e.job.move(ctx, c.ID, moves, 1)
	got, _ := e.store.TagChangeByID(e.ctx, c.ID)
	if got.State != store.TagFailed || got.Error != KeyChanged {
		t.Errorf("%+v", got)
	}
	cancel()
	e.isDisk()
}

func TestAHistoryOfCoversFollowsTheirFile(t *testing.T) {
	e := named(t, "{artist}/{album}/{title}")
	e.song("in/a.mp3", "A", "X", "One", 1)
	old := jpegOf(t, 10)
	os.WriteFile(e.path("in/cover.jpg"), old, 0o644)
	e.scan()
	id, err := e.job.KeepCover(jpegOf(t, 200))
	if err != nil {
		t.Fatal(err)
	}
	saved := e.save(Request{Name: "c", Cover: id, Changes: []Change{change(e.files()["A"], nil)}})
	e.rename()
	if u := e.undo(saved.ID); u.Written != 2 {
		t.Errorf("%+v", u)
	}
	if now, _ := os.ReadFile(e.path("X/One/cover.jpg")); !slices.Equal(now, old) {
		t.Error("the folder's image is not the old one again")
	}
}

func TestALibraryThatIsNotThereIsRefused(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("a.mp3", "A", "X", "One", 1)
	e.scan()
	os.Remove(e.path("a.mp3"))
	os.Remove(e.path("keep.txt"))
	_, err := e.job.PreviewPaths(e.ctx, Naming{LibraryID: e.library()})
	if !errors.Is(err, ondisk.ErrOutOfReach) || ErrorKey(err) != KeyUnreachable {
		t.Errorf("%v", err)
	}
}

func TestNewFoldersAreAsOpenAsTheOldOne(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "in"), 0o755)
	os.Chmod(filepath.Join(root, "in"), 0o775)
	os.WriteFile(filepath.Join(root, "in/a"), nil, 0o644)
	if err := moveFile(root, "in/a", "x/y/a"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"x", "x/y"} {
		if fi, err := os.Stat(filepath.Join(root, d)); err != nil || fi.Mode().Perm() != 0o775 {
			t.Errorf("%s: %v %v", d, fi.Mode(), err)
		}
	}
}

// One song that lists its artists is enough for the whole album, and all go
// into the folder of the first.
func TestAnAlbumOfSeveralArtistsGoesToTheFirst(t *testing.T) {
	e := named(t, "")
	write := func(rel, title, artist, albumArtist string, track int, artists ...string) {
		tags := testmusic.Song(title, artist, "Duets", track)
		tags["ALBUMARTIST"] = []string{albumArtist}
		if len(artists) > 0 {
			tags["ARTISTS"] = artists
		}
		testmusic.Write(t, e.root, rel, tags)
	}
	write("x/1.flac", "One", "Dave & Sia", "Dave & Sia", 1, "Dave", "Sia")
	write("x/2.flac", "Two", "Dave", "Dave & Sia", 2)
	write("y/1.flac", "One", "Iron & Wine", "Iron & Wine", 1)
	// No song names the second one, only the ids say whose it is.
	tags := testmusic.Song("Three", "Dave", "Solo", 1)
	tags["ALBUMARTIST"], tags["MUSICBRAINZ_ARTISTID"], tags["MUSICBRAINZ_ALBUMARTISTID"] = []string{"Dave & Mia"}, []string{"d"}, []string{"d", "m"}
	testmusic.Write(t, e.root, "z/1.flac", tags)
	e.scan()
	e.rename()
	e.isDisk("Dave/Duets/01 One.flac", "Dave/Duets/02 Two.flac", "Dave/Solo/01 Three.flac", "Iron & Wine/Duets/01 One.flac")
}

// withoutCase stands in for a share that finds a file by its name in any
// case, each time as another inode.
func withoutCase(t *testing.T) {
	t.Helper()
	var find func(p string) (string, bool)
	find = func(p string) (string, bool) {
		if _, err := os.Lstat(p); err == nil {
			return p, true
		}
		dir, there := find(filepath.Dir(p))
		if !there {
			return "", false
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if strings.EqualFold(e.Name(), filepath.Base(p)) {
				return filepath.Join(dir, e.Name()), true
			}
		}
		return "", false
	}
	lstat = func(p string) (os.FileInfo, error) {
		at, there := find(p)
		if !there {
			return nil, os.ErrNotExist
		}
		fi, err := os.Lstat(at)
		return struct{ os.FileInfo }{fi}, err // no inode to compare
	}
	t.Cleanup(func() { lstat = os.Lstat })
}

// Another spelling of a folder is that folder there: its songs stay in it,
// and only their own names change.
func TestOnAShareWithoutCaseAFolderKeepsItsSpelling(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("abc/One.mp3", "One", "ABC", "Al", 1)
	e.song("abc/two.mp3", "Two", "ABC", "Al", 2)
	e.file("abc/two.lrc")
	e.scan()
	withoutCase(t)
	if plan := e.plan(); plan.Right != 1 || len(plan.Moves) != 2 || len(plan.Stays) != 0 {
		t.Fatalf("%+v", plan)
	}
	c := e.rename()
	e.isDisk("abc/One.mp3", "abc/Two.mp3", "abc/Two.lrc")
	e.undo(c.ID)
	e.isDisk("abc/One.mp3", "abc/two.mp3", "abc/two.lrc")
}

func TestAChangeOfCaseCutOffHalfwayIsFinishedAtTheNextStart(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("X/song.mp3", "Song", "X", "One", 1)
	e.scan()
	id := e.ids()["X/song.mp3"]
	c := store.TagChange{ID: store.NewID(), Kind: store.TagSave, What: store.ChangePaths, CreatedAt: 1}
	e.ok(e.store.BeginTagChange(e.ctx, c))
	e.ok(e.store.PlanTagChange(e.ctx, c.ID, []store.TagChangeFile{
		{SongID: id, LibraryID: e.library(), Path: "X/song.mp3", ToPath: "X/Song.mp3"}}))
	e.ok(os.Rename(e.path("X/song.mp3"), e.path("X/.beacon-case-Song.mp3")))
	e.ok(e.job.Recover(e.ctx))
	e.isDisk("X/Song.mp3")
	if got := e.ids()["X/Song.mp3"]; got != id {
		t.Errorf("the song is %q, not %q", got, id)
	}
}

// TestSongsWithEachOthersNumbersSwapAndBack: neither can go first.
func TestSongsWithEachOthersNumbersSwapAndBack(t *testing.T) {
	e := named(t, "{artist}/{track}")
	e.song("X/01.mp3", "a", "X", "One", 2)
	e.song("X/02.mp3", "b", "X", "One", 3)
	e.song("X/03.mp3", "c", "X", "One", 1)
	e.song("X/04.mp3", "d", "X", "One", 5)
	e.song("X/05.mp3", "e", "X", "One", 4)
	e.file("X/01.lrc")
	e.scan()
	before, disk := e.ids(), e.disk()
	plan := e.plan()
	if len(plan.Moves) != 6 || len(plan.Stays) != 0 {
		t.Fatalf("%+v", plan)
	}
	for _, m := range plan.Moves {
		if strings.Contains(m.From+m.To, "beacon-swap") {
			t.Errorf("shown a step in between: %+v", m)
		}
	}
	c := e.rename()
	if c.State != store.TagDone {
		t.Fatalf("%+v", c)
	}
	after := e.ids()
	for from, to := range map[string]string{"01": "02", "02": "03", "03": "01", "04": "05", "05": "04"} {
		if after["X/"+to+".mp3"] != before["X/"+from+".mp3"] {
			t.Errorf("%s is not where %s was: %v", from, to, after)
		}
	}
	e.isDisk("X/01.mp3", "X/02.mp3", "X/02.lrc", "X/03.mp3", "X/04.mp3", "X/05.mp3")
	if u := e.undo(c.ID); u.State != store.TagDone {
		t.Fatalf("%+v", u)
	}
	e.isDisk(disk...)
	if now := e.ids(); !maps.Equal(now, before) {
		t.Errorf("%v, were %v", now, before)
	}
}

// TestAPlaceSomethingElseHasEndsNoSwap: a song that stepped aside for it
// would have nowhere to go.
func TestAPlaceSomethingElseHasEndsNoSwap(t *testing.T) {
	e := named(t, "{artist}/{track}")
	e.song("X/01.mp3", "a", "X", "One", 2)
	e.song("X/02.mp3", "b", "X", "One", 1)
	e.file("X/02.MP3")
	e.scan()
	disk := e.disk()
	if len(disk) != 3 {
		t.Skip("one name to this disk")
	}
	if plan := e.plan(); len(plan.Moves) != 0 {
		t.Errorf("%+v", plan)
	}
}
