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
	if len(plan.Moves) != 3 || plan.Numbered != 2 {
		t.Fatalf("%+v", plan)
	}
	c := e.rename()
	e.isDisk("X/Same.mp3", "X/Same_1.mp3", "X/There_1.mp3", "X/there.MP3")
	if again := e.plan(); len(again.Moves) != 0 || again.Right != 3 {
		t.Errorf("a second time: %+v", again)
	}
	e.undo(c.ID)
	e.isDisk("X/there.MP3", "a.mp3", "b.mp3", "c.mp3")
}

func TestANumberedNameIsKeptUntilThePlainOneIsFree(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("X/Same.mp3", "Same", "X", "One", 1)
	e.song("X/Same_3.mp3", "Same", "X", "Two", 1)
	e.song("X/Same_live.mp3", "Same", "X", "Three", 1)
	e.song("X/Same_old.mp3", "Same", "X", "Four", 1)
	e.file("X/Same_live.lrc")
	e.scan()
	e.rename()
	if disk := e.disk(); len(disk) != 5 || !slices.Contains(disk, "X/Same_1.mp3") || !slices.Contains(disk, "X/Same_2.mp3") || !slices.Contains(disk, "X/Same_3.mp3") {
		t.Errorf("%v", disk)
	}
	e.ok(os.Remove(e.path("X/Same.mp3")))
	if _, err := e.store.DB().Exec(`DELETE FROM song WHERE path = 'X/Same.mp3'`); err != nil {
		t.Fatal(err)
	}
	e.rename()
	if disk := e.disk(); len(disk) != 4 || !slices.Contains(disk, "X/Same.mp3") {
		t.Errorf("%v", disk)
	}
	if again := e.plan(); len(again.Moves) != 0 || again.Right != 3 {
		t.Errorf("%+v", again)
	}
}

// A file where the folder has to be: no number helps.
func TestNoNumberIsTriedForever(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("a.mp3", "T", "X", "One", 1)
	e.file("X")
	e.scan()
	if plan := e.plan(); len(plan.Moves) != 0 || len(plan.Stays) != 1 || plan.Stays[0].Reason != StaysTaken {
		t.Errorf("%+v", plan)
	}
}

// Two files of one track that name the album's artist differently.
func TestAnAlbumDoesNotGoBackAndForthBetweenTwoArtists(t *testing.T) {
	e := named(t, "{mainartist|artist}/{title}")
	for rel, artist := range map[string]string{"The Band/Song.mp3": "The Band", "Band/Song_1.mp3": "Band"} {
		e.tagged(rel, "Song", 6, map[string]string{"MUSICBRAINZ_ALBUMID": "ea00c620-aadb-46be-90f6-40bc3c5bafdd", "ALBUM": "One", "ALBUMARTIST": artist, "ARTIST": artist})
	}
	e.scan()
	e.rename()
	for range 2 {
		if plan := e.plan(); len(plan.Moves) != 0 {
			t.Fatalf("%+v", plan.Moves)
		}
		e.scan()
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
	if plan := e.plan(); len(plan.Moves) != 1 || plan.Moves[0].To != "X/T_1.mp3" {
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

// The share goes away between the two steps: the change is over by the time it
// is back, and the file hidden from the scanner.
func TestAChangeOfCaseTheShareWentAwayInIsFinishedLater(t *testing.T) {
	for name, c := range map[string]struct {
		others int
		state  string
	}{"alone": {0, store.TagDone}, "one of several": {1, store.TagPartial}} {
		t.Run(name, func(t *testing.T) {
			e := named(t, "{artist}/{title}")
			e.song("X/song.mp3", "Song", "X", "One", 1)
			e.scan()
			id := e.ids()["X/song.mp3"]
			change := store.TagChange{ID: store.NewID(), Kind: store.TagSave, What: store.ChangePaths, CreatedAt: 1}
			files := []store.TagChangeFile{{SongID: id, LibraryID: e.library(), Path: "X/song.mp3", ToPath: "X/Song.mp3"}}
			for range c.others {
				// Its place is taken: that it is not there either proves nothing.
				files = append(files, store.TagChangeFile{LibraryID: e.library(), Path: "X/gone.mp3", ToPath: "X/Song.mp3"})
			}
			e.ok(e.store.BeginTagChange(e.ctx, change))
			e.ok(e.store.PlanTagChange(e.ctx, change.ID, files))
			e.ok(e.store.EndTagChange(e.ctx, change.ID, store.TagFailed, KeyUnreachable, ""))
			if left, err := e.job.Unsettled(e.ctx); err != nil || left {
				t.Errorf("with the file where it was: %v %v", left, err)
			}
			e.ok(os.Rename(e.path("X/song.mp3"), e.path("X/.beacon-case-Song.mp3")))
			if left, err := e.job.Unsettled(e.ctx); err != nil || !left {
				t.Errorf("halfway: %v %v", left, err)
			}
			e.ok(e.job.Recover(e.ctx))
			e.isDisk("X/Song.mp3")
			if got := e.ids()["X/Song.mp3"]; got != id {
				t.Errorf("the song is %q, not %q", got, id)
			}
			after, err := e.store.TagChangeByID(e.ctx, change.ID)
			e.ok(err)
			if after.State != c.state || after.Written != 1 {
				t.Errorf("%+v", after)
			}
			e.undo(change.ID)
			e.isDisk("X/song.mp3")
		})
	}
}

// Two renamings wanted the same name, and the last one was cut off.
func TestAFileCutOffInARenamingIsThatOnesSong(t *testing.T) {
	for name, gone := range map[string]bool{"the last one's": false, "of no song any more": true} {
		t.Run(name, func(t *testing.T) {
			e := named(t, "{artist}/{title}")
			e.song("X/song.mp3", "Song", "X", "One", 1)
			e.song("X/SONG.mp3", "Other", "X", "One", 2)
			e.scan()
			first, second := e.ids()["X/song.mp3"], e.ids()["X/SONG.mp3"]
			for i, f := range []store.TagChangeFile{{SongID: first, Path: "X/song.mp3"}, {SongID: second, Path: "X/SONG.mp3"}} {
				f.LibraryID, f.ToPath = e.library(), "X/Song.mp3"
				c := store.TagChange{ID: store.NewID(), Kind: store.TagSave, What: store.ChangePaths, CreatedAt: int64(i + 1)}
				e.ok(e.store.BeginTagChange(e.ctx, c))
				e.ok(e.store.PlanTagChange(e.ctx, c.ID, []store.TagChangeFile{f}))
				e.ok(e.store.EndTagChange(e.ctx, c.ID, store.TagFailed, KeyTaken, ""))
			}
			e.ok(os.Remove(e.path("X/song.mp3")))
			e.ok(os.Rename(e.path("X/SONG.mp3"), e.path("X/.beacon-case-Song.mp3")))
			if gone {
				_, err := e.store.DB().Exec(`UPDATE song SET path = 'X/elsewhere.mp3' WHERE id = ?`, second)
				e.ok(err)
			}
			e.ok(e.job.Recover(e.ctx))
			e.isDisk("X/Song.mp3")
			ids := e.ids()
			if ids["X/song.mp3"] != first || !gone && ids["X/Song.mp3"] != second {
				t.Errorf("%v, not %q and %q", ids, first, second)
			}
			if left, err := e.job.Unsettled(e.ctx); err != nil || left {
				t.Errorf("left: %v %v", left, err)
			}
			var written int
			e.ok(e.store.DB().QueryRow(`SELECT sum(written) FROM tag_change_file`).Scan(&written))
			if want := map[bool]int{false: 1, true: 0}[gone]; written != want {
				t.Errorf("%d in the history, not %d", written, want)
			}
		})
	}
}

// The service stopped, and the missing song was put there anew meanwhile.
func TestAFileCutOffInARenamingIsNotTheOneInItsPlace(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("X/song.mp3", "Song", "X", "One", 1)
	e.scan()
	id := e.ids()["X/song.mp3"]
	c := store.TagChange{ID: store.NewID(), Kind: store.TagSave, What: store.ChangePaths, CreatedAt: 1}
	e.ok(e.store.BeginTagChange(e.ctx, c))
	e.ok(e.store.PlanTagChange(e.ctx, c.ID, []store.TagChangeFile{
		{SongID: id, LibraryID: e.library(), Path: "X/song.mp3", ToPath: "X/Song.mp3"}}))
	e.ok(os.Rename(e.path("X/song.mp3"), e.path("X/.beacon-case-Song.mp3")))
	e.song("X/Song.mp3", "Song", "X", "One", 1)
	e.song("X/song.mp3", "Song", "X", "One", 1)
	e.ok(e.job.Recover(e.ctx))
	e.isDisk("X/Song.mp3", "X/Song_1.mp3", "X/song.mp3")
	if after, _ := e.store.TagChangeByID(e.ctx, c.ID); after.State != store.TagFailed || after.Written != 0 {
		t.Errorf("%+v", after)
	}
}

func TestAFileCutOffInAWriteKeepsItsName(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.song("X/a.mp3", "One", "X", "One", 1)
	e.song("X/b.mp3", "Two", "X", "One", 2)
	e.scan()
	_, err := e.store.Journal().Begin(e.ctx, tagwrite.JournalEntry{Path: e.path("X/a.mp3"),
		Runs: []tagwrite.Run{{Offset: 0, Old: []byte("x"), New: []byte("y")}}})
	e.ok(err)
	if c := e.rename(); c.Error != KeyUnfinished || c.Written != 1 {
		t.Errorf("%+v", c)
	}
	e.isDisk("X/Two.mp3", "X/a.mp3")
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
// would have nowhere to go. It gets a number, and leaves its name to the other.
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
	e.rename()
	e.isDisk("X/01.mp3", "X/02.MP3", "X/02_1.mp3")
}

// ring3 are three songs that have each other's numbers, two with lyrics.
func ring3(t *testing.T) *env {
	e := named(t, "{artist}/{track}")
	e.song("X/01.mp3", "a", "X", "One", 2)
	e.song("X/02.mp3", "b", "X", "One", 3)
	e.song("X/03.mp3", "c", "X", "One", 1)
	e.file("X/01.lrc")
	e.file("X/02.en.lrc")
	e.scan()
	return e
}

// after has f run once so many files of the next change are through.
func (e *env) after(files int, f func()) {
	n := 0
	e.job.afterProgress = func() {
		if n++; n == files+1 { // the first is its beginning
			f()
		}
	}
}

// inUse has files refuse to be renamed, by their path, as on a share.
func (e *env) inUse(rels ...string) (free func()) {
	real := renameFile
	renameFile = func(from, to string) error {
		for _, rel := range rels {
			if from == e.path(rel) {
				return &os.PathError{Op: "rename", Path: from, Err: os.ErrPermission}
			}
		}
		return real(from, to)
	}
	free = func() { renameFile = real }
	e.t.Cleanup(free)
	return free
}

// TestASwapThatFailsIsTakenBackAsAWhole, wherever it does: a song would be left
// under the name it stepped aside to, or beside another one's lyrics.
func TestASwapThatFailsIsTakenBackAsAWhole(t *testing.T) {
	for _, busy := range []string{"X/01.mp3", "X/02.mp3", "X/03.mp3", "X/01.lrc", "X/02.en.lrc"} {
		t.Run(busy, func(t *testing.T) {
			e := ring3(t)
			before, disk := e.ids(), e.disk()
			free := e.inUse(busy)
			c := e.rename()
			free()
			if c.State != store.TagFailed || c.Written != 0 || c.Error != KeyDenied {
				t.Errorf("%+v", c)
			}
			e.isDisk(disk...)
			if now := e.ids(); !maps.Equal(now, before) {
				t.Errorf("%v, were %v", now, before)
			}
			// What stayed is no leftover that follows a song later.
			if left, err := e.store.LeftBehind(e.ctx, e.library()); err != nil || len(left) != 0 {
				t.Errorf("%v, %v", left, err)
			}
			if c := e.rename(); c.State != store.TagDone {
				t.Fatalf("%+v", c)
			}
			e.isDisk("X/01.mp3", "X/02.mp3", "X/02.lrc", "X/03.mp3", "X/03.en.lrc")
		})
	}
}

func TestAnUndoOfASwapThatFailsLeavesItSwapped(t *testing.T) {
	for _, busy := range []string{"X/01.mp3", "X/02.mp3", "X/03.mp3", "X/02.lrc"} {
		t.Run(busy, func(t *testing.T) {
			e := ring3(t)
			c := e.rename()
			disk, ids := e.disk(), e.ids()
			free := e.inUse(busy)
			u := e.undo(c.ID)
			free()
			if u.State != store.TagFailed || u.Written != 0 {
				t.Errorf("%+v", u)
			}
			e.isDisk(disk...)
			if now := e.ids(); !maps.Equal(now, ids) {
				t.Errorf("%v, were %v", now, ids)
			}
			if u := e.undo(c.ID); u.State != store.TagDone {
				t.Errorf("tried again: %+v", u)
			}
		})
	}
}

func TestASwapStoppedHalfwayGoesBack(t *testing.T) {
	e := ring3(t)
	disk := e.disk()
	ctx, stop := context.WithCancel(e.ctx)
	e.after(2, stop)
	id, err := e.job.MovePaths(ctx, e.ctx, e.guarded, Naming{LibraryID: e.library(), Name: "all", Token: e.plan().Token})
	if err != nil {
		t.Fatal(err)
	}
	if c := e.ended(id); c.Written != 0 || c.Error != KeyInterrupted {
		t.Errorf("%+v", c)
	}
	e.isDisk(disk...)
}

// TestAnUndoWithASongOfTheSwapGoneElsewhere: the first one's place stays taken,
// and it would be left where it only stepped aside to.
func TestAnUndoWithASongOfTheSwapGoneElsewhere(t *testing.T) {
	e := ring3(t)
	e.song("X/09.mp3", "i", "X", "One", 9)
	e.scan()
	c := e.rename()
	ids := e.ids()
	// Another song by now, for all the history knows.
	if _, err := e.store.DB().Exec(`UPDATE tag_change_file SET song_id = (SELECT id FROM song WHERE path = 'X/09.mp3')
		WHERE change_id = ? AND path = 'X/01.mp3'`, c.ID); err != nil {
		t.Fatal(err)
	}
	disk := e.disk()
	if u := e.undo(c.ID); u.State == store.TagDone || u.Written != 0 {
		t.Errorf("%+v", u)
	}
	e.isDisk(disk...)
	if now := e.ids(); !maps.Equal(now, ids) {
		t.Errorf("%v, were %v", now, ids)
	}
}

func TestRingsOneAfterTheOtherAreTold(t *testing.T) {
	song := func(id, from, to string) FileMove { return FileMove{SongID: id, From: from, To: to} }
	beside := func(from, to string) FileMove { return FileMove{From: from, To: to} }
	moves := []FileMove{
		song("z", "9.mp3", "8.mp3"),
		song("a", "1.mp3", "s.mp3"), beside("1.lrc", "s.lrc"), song("b", "2.mp3", "1.mp3"), song("a", "s.mp3", "2.mp3"), beside("s.lrc", "2.lrc"),
		song("c", "3.mp3", "s.mp3"), song("d", "4.mp3", "3.mp3"), song("c", "s.mp3", "4.mp3"),
	}
	is := func(moves []FileMove) (ids []int) {
		for _, r := range ringsOf(moves) {
			ids = append(ids, r.id)
		}
		return ids
	}
	if got := is(moves); !slices.Equal(got, []int{0, 1, 1, 1, 1, 1, 2, 2, 2}) {
		t.Errorf("%v", got)
	}
	back := slices.Clone(moves)
	slices.Reverse(back)
	for i := range back {
		back[i].From, back[i].To = back[i].To, back[i].From
	}
	if got := is(back); !slices.Equal(got, []int{1, 1, 1, 2, 2, 2, 2, 2, 0}) {
		t.Errorf("taken back: %v", got)
	}
}
