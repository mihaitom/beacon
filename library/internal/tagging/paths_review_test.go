package tagging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// tagged writes a song with further tags.
func (e *env) tagged(rel, title string, track int, more map[string]string) {
	e.t.Helper()
	tags := testmusic.Song(title, "X", "Al", track)
	for k, v := range more {
		tags[k] = []string{v}
	}
	testmusic.Write(e.t, e.root, rel, tags)
}

// cutOff is a renaming the service was stopped in after its first files.
func (e *env) cutOff(after int) store.TagChange {
	e.t.Helper()
	c := store.TagChange{ID: store.NewID(), Kind: store.TagSave, What: store.ChangePaths, CreatedAt: 1}
	files := []store.TagChangeFile{}
	for i, m := range e.plan().Moves {
		files = append(files, store.TagChangeFile{Position: i, SongID: m.SongID, LibraryID: m.LibraryID, Path: m.From, ToPath: m.To})
	}
	e.ok(e.store.BeginTagChange(e.ctx, c))
	e.ok(e.store.PlanTagChange(e.ctx, c.ID, files))
	for _, f := range files[:after] {
		e.ok(moveFile(e.root, f.Path, f.ToPath))
	}
	e.ok(e.job.Recover(e.ctx))
	e.scan()
	return c
}

func (e *env) ok(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) covers() []string {
	e.t.Helper()
	covers, err := e.store.AlbumCovers(e.ctx, e.library())
	e.ok(err)
	out := []string{}
	for _, c := range covers {
		out = append(out, c.Path)
	}
	slices.Sort(out)
	return out
}

func froms(p PathPlan) []string {
	out := []string{}
	for _, m := range p.Moves {
		out = append(out, m.From)
	}
	return out
}

func TestAnAlbumsFilesMoveRightAfterItsSongs(t *testing.T) {
	e := named(t, "{artist}/{album}/{title}")
	for _, a := range []string{"a", "b"} {
		e.song(a+"/1.mp3", "One", a, "Al", 1)
		e.song(a+"/2.mp3", "Two", a, "Al", 2)
		e.file(a + "/cover.jpg")
	}
	e.scan()
	got := froms(e.plan())
	for i := 0; i < 6; i += 3 {
		if a := got[i][:1]; !slices.Equal(got[i:i+3], []string{a + "/1.mp3", a + "/2.mp3", a + "/cover.jpg"}) {
			t.Fatalf("%v", got)
		}
	}
}

// B's songs leave before A's, but its cover only fits into A once A's has
// left.
func TestACoverWaitsForThePlaceItNeeds(t *testing.T) {
	e := named(t, "{artist}/{title}")
	e.tagged("B/one.mp3", "One", 1, map[string]string{"ARTIST": "A", "ALBUMARTIST": "V"})
	e.file("B/cover.jpg")
	e.tagged("A/two.mp3", "Two", 2, map[string]string{"ARTIST": "C", "ALBUMARTIST": "V"})
	e.file("A/cover.jpg")
	e.scan()
	if c := e.rename(); c.State != store.TagDone {
		t.Fatalf("%+v", c)
	}
	e.isDisk("A/One.mp3", "A/cover.jpg", "C/Two.mp3", "C/cover.jpg")
}

func TestWhatAStopLeftBehindFollowsLater(t *testing.T) {
	setup := func(t *testing.T) *env {
		e := named(t, "{artist}/{album}/{title}")
		e.song("a/1.mp3", "One", "X", "Al", 1)
		e.file("a/1.lrc")
		e.file("a/cover.jpg")
		e.file("a/scans/1.png")
		e.scan()
		return e
	}
	want := []string{"X/Al/One.mp3", "X/Al/One.lrc", "X/Al/cover.jpg", "X/Al/scans/1.png"}

	t.Run("by the same pattern", func(t *testing.T) {
		e := setup(t)
		e.cutOff(1)
		if p := e.plan(); len(p.Moves) != 3 || p.Right != 1 {
			t.Fatalf("%+v", p)
		}
		e.rename()
		e.isDisk(want...)
		if got := e.covers(); !slices.Equal(got, []string{"X/Al/cover.jpg"}) {
			t.Errorf("covers %v", got)
		}
	})
	t.Run("by another one", func(t *testing.T) {
		e := setup(t)
		e.cutOff(1)
		_, err := e.store.DB().Exec(`UPDATE library SET path_pattern = '{album}/{track} {title}'`)
		e.ok(err)
		e.rename()
		e.isDisk("Al/01 One.mp3", "Al/01 One.lrc", "Al/cover.jpg", "Al/scans/1.png")
	})
	t.Run("not once undone", func(t *testing.T) {
		e := setup(t)
		c := e.cutOff(1)
		e.undo(c.ID)
		e.isDisk("a/1.mp3", "a/1.lrc", "a/cover.jpg", "a/scans/1.png")
		e.rename()
		e.isDisk(want...)
	})
	t.Run("only once", func(t *testing.T) {
		e := setup(t)
		e.cutOff(1)
		e.rename()
		e.file("a/cover.jpg")
		if p := e.plan(); len(p.Moves)+len(p.Stays) != 0 {
			t.Errorf("%+v", p)
		}
	})
	t.Run("not when that was undone and its song is gone", func(t *testing.T) {
		e := setup(t)
		e.song("X/Al/Two.mp3", "Two", "X", "Al", 2)
		e.scan()
		e.undo(e.cutOff(1).ID)
		e.ok(os.Remove(e.path("a/1.mp3")))
		e.scan()
		if p := e.plan(); len(p.Moves) != 0 {
			t.Errorf("%+v", p)
		}
	})
	t.Run("not what lies with other music", func(t *testing.T) {
		e := setup(t)
		e.cutOff(1)
		e.tagged("a/new.mp3", "New", 0, map[string]string{"ARTIST": ""})
		e.scan()
		e.rename()
		e.isDisk("X/Al/One.mp3", "X/Al/One.lrc", "a/new.mp3", "a/cover.jpg", "a/scans/1.png")
	})
}

func TestAFileThatCannotMoveDoesNotHoldUpTheOthers(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write anywhere")
	}
	e := named(t, "{artist}/{album}/{title}")
	for _, a := range []string{"a", "b", "c"} {
		e.song(a+"/1.mp3", "One", a+a, "Al", 1)
		e.file(a + "/cover.jpg")
	}
	e.scan()
	blocked := e.path(e.plan().Moves[0].From[:1])
	name := blocked[len(blocked)-1:]
	e.ok(os.Chmod(blocked, 0o555))
	defer os.Chmod(blocked, 0o755)

	c := e.rename()

	if c.State != store.TagPartial || c.Written != 4 || c.Error != KeyDenied {
		t.Fatalf("%+v", c)
	}
	files, err := e.store.TagChangeFiles(e.ctx, c.ID)
	e.ok(err)
	if !slices.Equal(files[0].Skipped, []string{KeyDenied}) || !slices.Equal(files[1].Skipped, []string{SkippedBeside}) {
		t.Errorf("%+v", files[:2])
	}
	want := []string{name + "/1.mp3", name + "/cover.jpg"}
	for _, a := range []string{"a", "b", "c"} {
		if a != name {
			want = append(want, a+a+"/Al/One.mp3", a+a+"/Al/cover.jpg")
		}
	}
	e.isDisk(want...)

	e.ok(os.Chmod(blocked, 0o755))
	if c := e.rename(); c.State != store.TagDone || c.Written != 2 {
		t.Errorf("%+v", c)
	}
}

func TestOneFolderSplitIntoDiscsKeepsItsCover(t *testing.T) {
	e := named(t, "{artist}/{album}/[Disc {disc}/]{title}")
	e.tagged("in/1.mp3", "A", 1, map[string]string{"DISCNUMBER": "1"})
	e.tagged("in/2.mp3", "B", 1, map[string]string{"DISCNUMBER": "2"})
	e.file("in/cover.jpg")
	e.scan()
	e.rename()
	e.isDisk("X/Al/Disc 1/A.mp3", "X/Al/Disc 2/B.mp3", "X/Al/cover.jpg")
	if got := e.covers(); !slices.Equal(got, []string{"X/Al/cover.jpg"}) {
		t.Errorf("covers %v", got)
	}
}

// The title shown is the file's name then, which would grow every time.
func TestASongWithoutATitleStays(t *testing.T) {
	e := named(t, "")
	testmusic.Write(t, e.root, "in/song.mp3", map[string][]string{"ARTIST": {"X"}, "ALBUM": {"Al"}, "TRACKNUMBER": {"1"}})
	e.scan()
	p := e.plan()
	if len(p.Moves) != 0 || !slices.Equal(p.Stays, []Stays{{"in/song.mp3", StaysMissing, "title"}}) {
		t.Errorf("%+v", p)
	}
}

func twoEditions(e *env) {
	for dir, id := range map[string]string{"de": "11111111-1111-4111-8111-111111111111", "us": "22222222-2222-4222-8222-222222222222"} {
		e.tagged(dir+"/1.mp3", "One", 1, map[string]string{"MUSICBRAINZ_ALBUMID": id})
		e.tagged(dir+"/2.mp3", "Two "+dir, 2, map[string]string{"MUSICBRAINZ_ALBUMID": id})
		e.file(dir + "/cover.jpg")
	}
	e.tagged("us/3.mp3", "Three", 3, map[string]string{"MUSICBRAINZ_ALBUMID": "22222222-2222-4222-8222-222222222222"})
	e.scan()
}

func TestTwoEditionsAreNotMixed(t *testing.T) {
	e := named(t, "{artist}/{album}/{track} {title}")
	twoEditions(e)
	stay := []Stays{{"de/1.mp3", StaysAlbum, "X/Al"}, {"de/2.mp3", StaysAlbum, "X/Al"}}
	if p := e.plan(); !slices.Equal(p.Stays, stay) {
		t.Fatalf("%+v", p.Stays)
	}
	e.rename()
	e.isDisk("de/1.mp3", "de/2.mp3", "de/cover.jpg",
		"X/Al/01 One.mp3", "X/Al/02 Two us.mp3", "X/Al/03 Three.mp3", "X/Al/cover.jpg")
	if p := e.plan(); len(p.Moves) != 0 || !slices.Equal(p.Stays, stay) {
		t.Errorf("then %+v", p)
	}
	// Not when only the other one is asked for either.
	var album string
	e.ok(e.store.DB().QueryRow(`SELECT album_id FROM song WHERE path = 'de/1.mp3'`).Scan(&album))
	p, err := e.job.PreviewPaths(e.ctx, Naming{Albums: []string{album}})
	e.ok(err)
	if len(p.Moves) != 0 || len(p.Stays) != 2 {
		t.Errorf("%+v", p)
	}
}

// release writes an album called "Al" of so many songs into dir.
func (e *env) release(dir, id, group, kind string, songs int) {
	for i := 1; i <= songs; i++ {
		e.tagged(fmt.Sprintf("%s/%d.mp3", dir, i), fmt.Sprintf("%s %d", dir, i), i, map[string]string{
			"MUSICBRAINZ_ALBUMID":        strings.Repeat(id, 8) + "-1111-4111-8111-111111111111",
			"MUSICBRAINZ_RELEASEGROUPID": group, "RELEASETYPE": kind,
		})
	}
}

func TestASingleGetsAFolderBesideItsAlbum(t *testing.T) {
	e := named(t, "{artist}/{album}/[CD {disc}/]{track}")
	e.release("lp", "1", "g1", "Album", 3)
	e.release("cd", "2", "g2", "Single", 1)
	e.file("cd/cover.jpg")
	e.scan()
	if p := e.plan(); len(p.Stays) != 0 {
		t.Fatalf("%+v", p.Stays)
	}
	e.rename()
	want := []string{"X/Al/01.mp3", "X/Al/02.mp3", "X/Al/03.mp3", "X/Al [Single]/01.mp3", "X/Al [Single]/cover.jpg"}
	e.isDisk(want...)
	// It stays so, also when only one of them is asked for.
	for path, id := range e.ids() {
		var album string
		e.ok(e.store.DB().QueryRow(`SELECT album_id FROM song WHERE id = ?`, id).Scan(&album))
		p, err := e.job.PreviewPaths(e.ctx, Naming{Albums: []string{album}})
		e.ok(err)
		if len(p.Moves)+len(p.Stays) != 0 {
			t.Errorf("%s: %+v", path, p)
		}
	}
}

func TestTheOneInTheFolderKeepsItsName(t *testing.T) {
	e := named(t, "{artist}/{album}/{track}")
	e.release("lp", "1", "g1", "Album", 3)
	e.release("X/Al", "2", "g2", "Single", 1)
	e.scan()
	e.rename()
	e.isDisk("X/Al/01.mp3", "X/Al [Album]/01.mp3", "X/Al [Album]/02.mp3", "X/Al [Album]/03.mp3")
}

func TestATypeIsOnlyAddedWhereItTellsThemApart(t *testing.T) {
	for name, other := range map[string][2]string{
		"another edition":     {"g1", "Single"},
		"of the same type":    {"g2", "Album"},
		"of no known type":    {"g2", ""},
		"of no known release": {"", "Single"},
	} {
		t.Run(name, func(t *testing.T) {
			e := named(t, "{artist}/{album}/{track}")
			e.release("lp", "1", "g1", "Album", 3)
			e.release("cd", "2", other[0], other[1], 1)
			e.scan()
			if p := e.plan(); !slices.Equal(p.Stays, []Stays{{"cd/1.mp3", StaysAlbum, "X/Al"}}) || len(p.Moves) != 3 {
				t.Errorf("%+v", p)
			}
		})
	}
}

// What sorting can join, and not whatever the pattern has one folder for.
func TestOnlyEditionsOfOneAlbumAreThereTwice(t *testing.T) {
	for name, one := range map[string]struct {
		group, kind string
		twice       int
	}{
		"another edition":       {"g1", "Album", 1},
		"nobody knows":          {"", "Album", 1},
		"another album":         {"g2", "Album", 0},
		"a single":              {"g2", "Single", 0},
		"a single of the album": {"g1", "Single", 1},
	} {
		t.Run(name, func(t *testing.T) {
			e := named(t, "{artist}/{album}/{track}")
			e.release("lp", "1", "g1", "Album", 3)
			e.release("cd", "2", one.group, one.kind, 1)
			e.scan()
			doubles, err := e.job.Doubles(e.ctx)
			e.ok(err)
			n := 0
			for _, albums := range doubles {
				n += len(albums)
			}
			if p := e.plan(); p.Editions != (one.twice > 0) {
				t.Errorf("the plan says %v", p.Editions)
			}
			if n != one.twice {
				t.Errorf("%d there twice, want %d", n, one.twice)
			}
		})
	}
}

// Two editions of the single: the one in the folder keeps that too.
func TestOnlyOneEditionGetsTheFolderWithTheType(t *testing.T) {
	e := named(t, "{artist}/{album}/{track}")
	e.release("lp", "1", "g1", "Album", 4)
	e.release("X/Al [Single]", "2", "g2", "Single", 1)
	e.release("cd", "3", "g2", "Single", 2)
	e.scan()
	p := e.plan()
	if len(p.Stays) != 2 || p.Stays[0].Path != "cd/1.mp3" || p.Stays[0].Reason != StaysAlbum {
		t.Errorf("%+v", p.Stays)
	}
	if !slices.ContainsFunc(p.Moves, func(m FileMove) bool { return m.To == "X/Al [Single]/01.mp3" }) {
		t.Errorf("%+v", p.Moves)
	}
}

func TestTheEditionAskedForGetsAFreeFolder(t *testing.T) {
	e := named(t, "{artist}/{album}/{track} {title}")
	twoEditions(e)
	var album string
	e.ok(e.store.DB().QueryRow(`SELECT album_id FROM song WHERE path = 'de/1.mp3'`).Scan(&album))
	p, err := e.job.PreviewPaths(e.ctx, Naming{Albums: []string{album}})
	e.ok(err)
	if len(p.Moves) != 3 || len(p.Stays) != 0 {
		t.Errorf("%+v", p)
	}
}

func TestAFolderMeantForSeveralAlbumsIsShared(t *testing.T) {
	e := named(t, "{artist}/{album} - {title}")
	twoEditions(e)
	p := e.plan()
	songs := 0
	for _, m := range p.Moves {
		if m.SongID != "" {
			songs++
		}
	}
	// "One" is on both.
	if songs != 5 || p.Numbered != 1 || len(p.Stays) != 1 || p.Stays[0].Path != "us/cover.jpg" {
		t.Errorf("%+v", p)
	}
}

func TestTheBetterCopyGetsTheName(t *testing.T) {
	e := named(t, "{artist}/{album}/{title}")
	e.song("a/1.mp3", "One", "X", "Al", 1)
	e.song("b/1.mp3", "One", "X", "Al", 1)
	e.scan()
	for _, better := range []string{"a/1.mp3", "b/1.mp3"} {
		_, err := e.store.DB().Exec(`UPDATE song SET bitrate = CASE path WHEN ? THEN 320 ELSE 128 END`, better)
		e.ok(err)
		if p := e.plan(); len(p.Moves) != 2 || p.Moves[0].From != better || p.Moves[1].To != "X/Al/One_1.mp3" {
			t.Errorf("%s: %+v", better, p)
		}
	}
}

func TestAResolvedDuplicateFreesItsName(t *testing.T) {
	e := named(t, "{artist}/{album}/{track} {title}")
	e.song("X/Al/01 One.mp3", "One", "X", "Al", 1)
	e.song("X/Al/01 One (1).mp3", "One", "X", "Al", 1)
	e.scan()
	before := e.ids()
	kept, other := before["X/Al/01 One (1).mp3"], before["X/Al/01 One.mp3"]
	d := duplicates.New(e.store, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.ok(d.Start(e.ctx, store.DuplicateScope{}))
	for range 200 {
		if !d.Status().Running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var group string
	e.ok(e.store.DB().QueryRow(`SELECT id FROM duplicate_group`).Scan(&group))
	_, err := d.Resolve(e.ctx, group, kept, func(f func() error) error { return f() })
	e.ok(err)
	e.scan()

	c := e.rename()

	const aside = ".beacon-duplicates/X/Al/01 One.mp3"
	if c.State != store.TagDone || c.Written != 1 {
		t.Fatalf("%+v", c)
	}
	if at := e.ids(); at["X/Al/01 One.mp3"] != kept || at[aside] != other {
		t.Fatalf("%v", at)
	}
	e.isDisk("X/Al/01 One.mp3", aside)

	// Put back by hand, it is the song it was.
	e.undo(c.ID)
	e.ok(os.Rename(e.path(aside), e.path("X/Al/01 One.mp3")))
	e.scan()
	if at := e.ids(); at["X/Al/01 One.mp3"] != other || at["X/Al/01 One (1).mp3"] != kept {
		t.Errorf("%v, was %v", at, before)
	}
}

func TestNewPlacesUseTheFoldersThereAsTheyAreSpelled(t *testing.T) {
	root := t.TempDir()
	decomposed := "Beyonce\u0301"
	if err := os.Mkdir(root+"/"+decomposed, 0o755); err != nil {
		t.Fatal(err)
	}
	n := newFolders(root)
	is := func(rel, want string) {
		t.Helper()
		if got, err := n.dir(rel); err != nil || got != root+"/"+want {
			t.Errorf("%q, %v", got, err)
		}
	}
	is("Beyonc\u00e9/New", decomposed+"/New")
	is("Else/New", "Else/New")
	// Both there: the one the library's own path names.
	if err := os.Mkdir(root+"/Beyonc\u00e9", 0o755); err != nil {
		t.Fatal(err)
	}
	n = newFolders(root)
	is("Beyonc\u00e9/New", "Beyonc\u00e9/New")
}

func TestAFileInAnotherUnicodeFormIsInTheWay(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"in.mp3", "Cafe\u0301.mp3"} {
		if err := os.WriteFile(root+"/"+name, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := moveFile(root, "in.mp3", "Caf\u00e9.mp3"); !errors.Is(err, os.ErrExist) {
		t.Errorf("%v", err)
	}
}

// A folder that cannot be read once is not taken for an empty one, which
// would make a second folder beside a decomposed one.
func TestAFolderNotReadIsNotTakenForEmpty(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	root := t.TempDir()
	if err := os.Mkdir(root+"/Beyonce\u0301", 0o755); err != nil {
		t.Fatal(err)
	}
	n := newFolders(root)
	if err := os.Chmod(root, 0o300); err != nil {
		t.Fatal(err)
	}
	_, err := n.dir("Beyonc\u00e9")
	if chmod := os.Chmod(root, 0o755); chmod != nil {
		t.Fatal(chmod)
	}
	if err == nil {
		t.Error("taken for empty")
	}
	if got, err := n.dir("Beyonc\u00e9"); err != nil || got != root+"/Beyonce\u0301" {
		t.Errorf("%q, %v", got, err)
	}
}

func TestALinkToAnotherDiskIsAnotherDisk(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("/proc", root+"/Link"); err != nil {
		t.Fatal(err)
	}
	tr := newTree(root)
	if tr.device("Link/New") != deviceAt("/proc") || tr.device("New") != deviceAt(root) {
		t.Errorf("%d and %d", tr.device("Link/New"), tr.device("New"))
	}
}

func TestReadingAheadKeepsNothingHalf(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(root+"/A/B", 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	tr := newTree(root)
	tr.read(ctx, map[string]bool{"A/B": true})
	if names := tr.list("A"); len(names) != 1 {
		t.Errorf("%v", names)
	}
}

func TestARenamingCancelledWhilePlannedMovesNothing(t *testing.T) {
	e := newEnv(t)
	e.song("in/a.mp3", "A", "X", "Al", 1)
	e.scan()
	before := e.disk()
	asked, cancel := context.WithCancel(e.ctx)
	cancel()
	n := Naming{LibraryID: e.library(), Token: e.plan().Token}
	if _, err := e.job.MovePaths(e.ctx, asked, e.guarded, n); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	if !slices.Equal(e.disk(), before) {
		t.Errorf("%v", e.disk())
	}
	c := e.rename()
	moved := e.disk()
	if _, err := e.job.Undo(e.ctx, asked, e.guarded, c.ID, nil, "", false); !errors.Is(err, context.Canceled) {
		t.Errorf("undo: %v", err)
	}
	if !slices.Equal(e.disk(), moved) || slices.Equal(moved, before) {
		t.Errorf("%v", e.disk())
	}
}

// Folders read ahead, several at once, hold what reading them one by one
// gives, and one that is not there counts for its parent's disk.
func TestReadingAheadChangesNothing(t *testing.T) {
	root := t.TempDir()
	dirs := map[string]bool{"New/Album": true, "Beyonc\u00e9/One": true}
	for i := range 60 {
		d := "A" + strconv.Itoa(i%7) + "/" + strconv.Itoa(i)
		dirs[d] = true
		if err := os.MkdirAll(root+"/"+d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+"/"+d+"/"+strconv.Itoa(i)+".mp3", nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(root+"/Beyonce\u0301/One/Two", 0o755); err != nil {
		t.Fatal(err)
	}
	ahead, plain := newTree(root), newTree(root)
	ahead.read(context.Background(), dirs)
	if len(ahead.dirs) < 60 {
		t.Errorf("read %d ahead", len(ahead.dirs))
	}
	for d := range dirs {
		if got, want := ahead.list(d), plain.list(d); !maps.Equal(got, want) || (got == nil) != (want == nil) {
			t.Errorf("%s: %v, not %v", d, got, want)
		}
		if got := ahead.device(d); got == 0 || got != plain.device(".") {
			t.Errorf("%s on disk %d", d, got)
		}
	}
}
