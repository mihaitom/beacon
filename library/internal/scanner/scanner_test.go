package scanner

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

type fixture struct {
	t     *testing.T
	root  string
	store *store.Store
	scan  *Scanner
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	testmusic.Require(t)
	root := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.EnsureLibrary(context.Background(), "Music", root); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &fixture{t: t, root: root, store: st, scan: New(st, 2, log)}
}

func (f *fixture) write(rel string, tags map[string][]string) {
	testmusic.Write(f.t, f.root, rel, tags)
}

func (f *fixture) run() error {
	return f.scan.Run(context.Background())
}

func (f *fixture) mustRun() {
	f.t.Helper()
	if err := f.run(); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) idOf(path string) string {
	f.t.Helper()
	var id string
	if err := f.store.DB().QueryRow(`SELECT id FROM song WHERE path = ?`, path).Scan(&id); err != nil {
		f.t.Fatalf("song %s: %v", path, err)
	}
	return id
}

func (f *fixture) int(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.store.DB().QueryRow(query, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.store.DB().Exec(query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) str(query string, args ...any) string {
	f.t.Helper()
	var s string
	if err := f.store.DB().QueryRow(query, args...).Scan(&s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) move(from, to string) {
	f.t.Helper()
	dst := filepath.Join(f.root, to)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.root, from), dst); err != nil {
		f.t.Fatal(err)
	}
}

func TestGroupsSongsIntoAlbumsAndArtists(t *testing.T) {
	f := newFixture(t)
	f.write("A/One/01.mp3", testmusic.Song("First", "Alpha", "One", 1))
	f.write("A/One/02.flac", testmusic.Song("Second", "Alpha feat. Beta", "One", 2))
	f.write("B/Two/01.opus", testmusic.Song("Third", "Beta", "Two", 1))
	f.mustRun()

	if n := f.int(`SELECT count(*) FROM album`); n != 2 {
		t.Fatalf("albums: %d", n)
	}
	if n := f.int(`SELECT song_count FROM album WHERE name = 'One'`); n != 2 {
		t.Fatalf("songs on One: %d", n)
	}
	if n := f.int(`SELECT count(*) FROM artist`); n != 2 {
		t.Fatalf("artists: %d (Alpha and Beta, the feat. credit split)", n)
	}
	// The featured artist is credited on the song, not the album.
	if n := f.int(`SELECT count(*) FROM song_artist sa JOIN artist a ON a.id = sa.artist_id
		WHERE a.name = 'Beta'`); n != 2 {
		t.Fatalf("Beta credited on %d songs", n)
	}
	if n := f.int(`SELECT count(*) FROM album_artist aa JOIN artist a ON a.id = aa.artist_id
		WHERE a.name = 'Beta'`); n != 1 {
		t.Fatalf("Beta album artist of %d albums", n)
	}
}

func TestAnAlbumSpreadOverFoldersIsOneAlbum(t *testing.T) {
	f := newFixture(t)
	f.write("X/CD1/01.mp3", testmusic.Song("a", "Alpha", "Double", 1))
	f.write("X/CD2/01.mp3", testmusic.Song("b", "Alpha", "Double", 1))
	f.mustRun()
	if n := f.int(`SELECT count(*) FROM album`); n != 1 {
		t.Fatalf("albums: %d", n)
	}
}

func TestAMovedFileKeepsItsID(t *testing.T) {
	f := newFixture(t)
	f.write("old/01.mp3", testmusic.Song("Song", "Alpha", "One", 1))
	f.mustRun()
	id := f.idOf("old/01.mp3")

	f.move("old/01.mp3", "new place/renamed.mp3")
	f.mustRun()
	if got := f.idOf("new place/renamed.mp3"); got != id {
		t.Fatalf("id changed: %s -> %s", id, got)
	}
	if n := f.int(`SELECT count(*) FROM song`); n != 1 {
		t.Fatalf("songs: %d", n)
	}
}

// A deleted song's file went into the trash on purpose: a copy at another
// place is another song, not it moved. Its file back at its place is it.
func TestADeletedSongIsNotTakenForAFileMoved(t *testing.T) {
	f := newFixture(t)
	f.write("old/01.mp3", testmusic.Song("Song", "Alpha", "One", 1))
	f.write("old/02.mp3", testmusic.Song("Other", "Alpha", "One", 2))
	f.mustRun()
	id := f.idOf("old/01.mp3")
	f.move("old/01.mp3", ".beacon-deleted/old/01.mp3")
	f.exec(`UPDATE song SET missing = 1, deleted_at = 5 WHERE id = ?`, id)
	f.write("new/01.mp3", testmusic.Song("Song", "Alpha", "One", 1))
	f.mustRun()
	if got := f.idOf("new/01.mp3"); got == id {
		t.Fatal("the deleted song was taken for the new file")
	}
	if n := f.int(`SELECT count(*) FROM song WHERE id = ? AND deleted_at != 0`, id); n != 1 {
		t.Error("no longer deleted")
	}

	f.move(".beacon-deleted/old/01.mp3", "old/01.mp3")
	f.mustRun()
	if n := f.int(`SELECT count(*) FROM song WHERE id = ? AND deleted_at = 0 AND missing = 0`, id); n != 1 {
		t.Error("its file put back by hand did not bring it back")
	}
}

func TestAReEncodedFileKeepsItsID(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("Song", "Alpha", "One", 1))
	f.mustRun()
	id := f.idOf("A/01.mp3")

	os.Remove(filepath.Join(f.root, "A/01.mp3"))
	// Different tags, so only the path without the extension can match.
	f.write("A/01.flac", testmusic.Song("Song (remaster)", "Alpha", "One", 1))
	f.mustRun()
	if got := f.idOf("A/01.flac"); got != id {
		t.Fatalf("id changed: %s -> %s", id, got)
	}
}

// One file, two gone songs it fits: neither id is handed on.
func TestOneFileFittingTwoGoneSongsTakesNeitherID(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("Same", "Alpha", "One", 1))
	f.write("B/01.mp3", testmusic.Song("Same", "Alpha", "One", 1))
	f.mustRun()
	a, b := f.idOf("A/01.mp3"), f.idOf("B/01.mp3")

	f.move("A/01.mp3", "C/x.mp3")
	os.Remove(filepath.Join(f.root, "B/01.mp3"))
	f.mustRun()
	if id := f.idOf("C/x.mp3"); id == a || id == b {
		t.Fatal("took an old id though two songs fit")
	}
}

// Two files, one gone song both fit: neither gets its id.
func TestTwoFilesFittingOneGoneSongTakeNeitherID(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("Same", "Alpha", "One", 1))
	f.mustRun()
	a := f.idOf("A/01.mp3")

	f.move("A/01.mp3", "C/x.mp3")
	f.write("D/y.mp3", testmusic.Song("Same", "Alpha", "One", 1))
	f.mustRun()
	for _, p := range []string{"C/x.mp3", "D/y.mp3"} {
		if f.idOf(p) == a {
			t.Fatalf("%s took the old id though two files fit", p)
		}
	}
}

func TestAGoneFileIsKeptAsMissingAndComesBack(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("Stays", "Alpha", "One", 1))
	f.write("B/01.mp3", testmusic.Song("Goes", "Beta", "Two", 1))
	f.mustRun()
	id := f.idOf("B/01.mp3")

	moved := filepath.Join(t.TempDir(), "away.mp3")
	if err := os.Rename(filepath.Join(f.root, "B/01.mp3"), moved); err != nil {
		t.Fatal(err)
	}
	f.mustRun()
	if n := f.int(`SELECT missing FROM song WHERE id = ?`, id); n != 1 {
		t.Fatal("not marked missing")
	}
	if n := f.int(`SELECT missing FROM album WHERE name = 'Two'`); n != 1 {
		t.Fatal("its album is not marked missing")
	}

	if err := os.Rename(moved, filepath.Join(f.root, "B/01.mp3")); err != nil {
		t.Fatal(err)
	}
	f.mustRun()
	if got := f.idOf("B/01.mp3"); got != id {
		t.Fatalf("came back with a new id")
	}
	if n := f.int(`SELECT missing FROM album WHERE name = 'Two'`); n != 0 {
		t.Fatal("album still missing")
	}
}

func TestAnUnmountedRootChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("Song", "Alpha", "One", 1))
	f.mustRun()

	entries, _ := os.ReadDir(f.root)
	for _, e := range entries {
		os.RemoveAll(filepath.Join(f.root, e.Name()))
	}
	if err := f.run(); !errors.Is(err, ErrRootUnavailable) {
		t.Fatalf("empty root: %v", err)
	}
	os.RemoveAll(f.root)
	if err := f.run(); !errors.Is(err, ErrRootUnavailable) {
		t.Fatalf("missing root: %v", err)
	}
	if n := f.int(`SELECT count(*) FROM song WHERE missing = 0`); n != 1 {
		t.Fatalf("songs marked missing: %d present", n)
	}
	lib := int64(f.int(`SELECT id FROM library`))
	if !f.scan.Unavailable(lib) {
		t.Error("not reported unavailable")
	}
	f.write("A/01.mp3", testmusic.Song("Song", "Alpha", "One", 1))
	f.mustRun()
	if f.scan.Unavailable(lib) {
		t.Error("still unavailable once it is back")
	}
}

func TestACorrectedAlbumNameKeepsTheAlbumID(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("a", "Alpha", "Teh Album", 1))
	f.write("A/02.mp3", testmusic.Song("b", "Alpha", "Teh Album", 2))
	f.mustRun()
	id := f.str(`SELECT id FROM album`)

	for _, p := range []string{"A/01.mp3", "A/02.mp3"} {
		f.write(p, map[string][]string{"ALBUM": {"The Album"}})
	}
	bumpMtimes(t, f.root)
	f.mustRun()
	if got := f.str(`SELECT id FROM album WHERE name = 'The Album'`); got != id {
		t.Fatalf("album id changed: %s -> %s", id, got)
	}
	if n := f.int(`SELECT count(*) FROM album`); n != 1 {
		t.Fatalf("albums: %d", n)
	}
}

func TestACorrectedArtistNameKeepsTheArtistID(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("a", "Alhpa", "One", 1))
	f.mustRun()
	id := f.str(`SELECT id FROM artist`)

	f.write("A/01.mp3", map[string][]string{"ARTIST": {"Alpha"}})
	bumpMtimes(t, f.root)
	f.mustRun()
	if got := f.str(`SELECT id FROM artist WHERE name = 'Alpha'`); got != id {
		t.Fatalf("artist id changed")
	}
}

func TestAnUnchangedRescanRewritesNothing(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("a", "Alpha", "One", 1))
	f.mustRun()
	before := f.str(`SELECT group_concat(updated_at) FROM (SELECT updated_at FROM song UNION ALL SELECT updated_at FROM album UNION ALL SELECT updated_at FROM artist)`)
	time.Sleep(1100 * time.Millisecond)
	f.mustRun()
	after := f.str(`SELECT group_concat(updated_at) FROM (SELECT updated_at FROM song UNION ALL SELECT updated_at FROM album UNION ALL SELECT updated_at FROM artist)`)
	if before != after {
		t.Fatalf("rows rewritten: %s -> %s", before, after)
	}
}

func TestTheCoverFilePicksTheCoverAndItsVersionFollowsTheFile(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("a", "Alpha", "One", 1))
	cover := filepath.Join(f.root, "A", "Cover.JPG")
	os.WriteFile(cover, []byte("not really a jpeg"), 0o644)
	os.WriteFile(filepath.Join(f.root, "A", "back.jpg"), []byte("x"), 0o644)
	f.mustRun()
	if p := f.str(`SELECT cover_path FROM album`); p != "A/Cover.JPG" {
		t.Fatalf("cover %q", p)
	}
	v := f.str(`SELECT cover_version FROM album`)

	later := time.Now().Add(time.Hour)
	os.Chtimes(cover, later, later)
	f.mustRun()
	if f.str(`SELECT cover_version FROM album`) == v {
		t.Fatal("a changed cover kept its version")
	}
}

// bumpMtimes moves every file's time forward, as an edit by a tagger
// would; the test edits within the same second as the first scan.
func bumpMtimes(t *testing.T, root string) {
	later := time.Now().Add(time.Minute)
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			os.Chtimes(p, later, later)
		}
		return nil
	})
}

func TestFilesAreReadAgainWhenTagsAreReadDifferently(t *testing.T) {
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("a", "Alpha", "One", 1))
	f.mustRun()
	// What an older reader might have made of the file.
	f.exec(`UPDATE song SET album = 'Misread'`)
	f.mustRun()
	if f.str(`SELECT album FROM song`) != "Misread" {
		t.Fatal("an unchanged file was read again without a reason")
	}

	f.exec(`UPDATE library SET read_version = read_version - 1`)
	f.mustRun()
	if got := f.str(`SELECT album FROM song`); got != "One" {
		t.Fatalf("not read again: %q", got)
	}
	if f.int(`SELECT read_version FROM library`) != tags.ReadVersion {
		t.Fatal("read version not recorded")
	}
}

func TestAFolderThatCannotBeReadKeepsItsSongs(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	f := newFixture(t)
	f.write("A/01.mp3", testmusic.Song("a", "Alpha", "One", 1))
	f.write("B/01.mp3", testmusic.Song("b", "Beta", "Two", 1))
	f.mustRun()
	locked := filepath.Join(f.root, "B")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })

	f.exec(`UPDATE library SET read_version = read_version - 1`)
	f.mustRun()
	if f.int(`SELECT missing FROM song WHERE path = 'B/01.mp3'`) != 0 {
		t.Fatal("a song in an unreadable folder was marked missing")
	}
	if f.int(`SELECT read_version FROM library`) == tags.ReadVersion {
		t.Fatal("recorded as read in full though a folder was not read")
	}
}

func TestAnArtistIsNamedAsMostOfItsCreditsSpellIt(t *testing.T) {
	f := newFixture(t)
	for i, name := range []string{"Beyonce", "Beyoncé", "Beyoncé"} {
		s := testmusic.Song("s"+strconv.Itoa(i), name, "One", i+1)
		s["MUSICBRAINZ_ARTISTID"] = []string{"859d0860-d480-4efd-970c-c05d5f1776b8"}
		s["MUSICBRAINZ_ALBUMARTISTID"] = s["MUSICBRAINZ_ARTISTID"]
		f.write("A/0"+strconv.Itoa(i)+".mp3", s)
	}
	f.mustRun()
	if got := f.str(`SELECT group_concat(name) FROM artist`); got != "Beyoncé" {
		t.Fatalf("artists %q", got)
	}
}

func TestACreditWithoutAnMBIDJoinsTheArtistOfItsNameThatHasOne(t *testing.T) {
	f := newFixture(t)
	song := func(rel, artist, album, mbid string) {
		s := testmusic.Song(rel, artist, album, 1)
		s["ALBUMARTIST"] = []string{artist}
		if mbid != "" {
			s["MUSICBRAINZ_ARTISTID"] = []string{mbid}
			s["MUSICBRAINZ_ALBUMARTISTID"] = s["MUSICBRAINZ_ARTISTID"]
		}
		f.write(rel, s)
	}
	// One album through MusicBrainz, one not: one artist.
	song("A/01.mp3", "The Beatles", "Abbey Road", "b10bbbfc-cf9e-42e0-be17-e2c3e1d2600d")
	song("B/01.mp3", "THE BEATLES", "Help!", "")
	// Two artists of one name: which one the third is stays open.
	song("C/01.mp3", "Nirvana", "Nevermind", "5b11f4ce-a62d-471e-81fc-a69a8278c7da")
	song("D/01.mp3", "Nirvana", "Local Anaesthetic", "9282c8b4-ca0b-4c6b-b7e3-4f7762dfc4d6")
	song("E/01.mp3", "Nirvana", "Untagged", "")
	f.mustRun()
	if got := f.int(`SELECT count(*) FROM artist WHERE lower(name) = 'the beatles'`); got != 1 {
		t.Errorf("%d Beatles", got)
	}
	if got := f.int(`SELECT count(*) FROM artist WHERE name = 'Nirvana'`); got != 3 {
		t.Errorf("%d Nirvanas", got)
	}
}

func TestTheAlbumArtistShownIsTheOneLinked(t *testing.T) {
	f := newFixture(t)
	// One release, its first track credited differently from the rest.
	for i, albumArtist := range []string{"Stray", "Main", "Main"} {
		s := testmusic.Song("s"+strconv.Itoa(i), albumArtist, "One", i+1)
		s["ALBUMARTIST"] = []string{albumArtist}
		s["MUSICBRAINZ_ALBUMID"] = []string{"1c2d0a4e-0000-4000-8000-000000000001"}
		f.write("A/0"+strconv.Itoa(i)+".mp3", s)
	}
	f.mustRun()
	shown := f.str(`SELECT album_artist FROM album`)
	linked := f.str(`SELECT group_concat(ar.name) FROM album_artist aa JOIN artist ar ON ar.id = aa.artist_id`)
	if shown != "Main" || linked != "Main" {
		t.Fatalf("shown %q, linked %q", shown, linked)
	}
}

// A share that hands names out decomposed (macOS writes "o" + combining
// diaeresis), and later composed, still has the same songs.
func TestAPathIsTheSameSongHoweverItsUnicodeIsComposed(t *testing.T) {
	f := newFixture(t)
	decomposed := "Björk"
	f.write(decomposed+"/01.mp3", testmusic.Song("Joga", "Björk", "Homogenic", 1))
	f.mustRun()
	id := f.idOf("Björk/01.mp3")
	if id == "" {
		t.Fatal("not stored under the composed path")
	}
	if err := os.Rename(filepath.Join(f.root, decomposed), filepath.Join(f.root, "Björk")); err != nil {
		t.Fatal(err)
	}
	f.mustRun()
	if f.idOf("Björk/01.mp3") != id || f.int(`SELECT count(*) FROM song WHERE missing = 1`) != 0 {
		t.Fatal("recomposing the name made it another song")
	}
}

func TestTheFirstScanDatesSongsByTheirFilesLaterScansByWhenSeen(t *testing.T) {
	f := newFixture(t)
	f.write("Old/01.mp3", map[string][]string{"TITLE": {"One"}, "ALBUM": {"Old"}, "ARTIST": {"A"}})
	f.write("Older/01.mp3", map[string][]string{"TITLE": {"Two"}, "ALBUM": {"Older"}, "ARTIST": {"A"}})
	older := time.Date(2019, 3, 1, 12, 0, 0, 0, time.UTC)
	old := time.Date(2021, 6, 1, 12, 0, 0, 0, time.UTC)
	os.Chtimes(filepath.Join(f.root, "Older/01.mp3"), older, older)
	os.Chtimes(filepath.Join(f.root, "Old/01.mp3"), old, old)
	f.mustRun()

	if got := f.int(`SELECT created_at FROM album WHERE name = 'Older'`); got != int(older.Unix()) {
		t.Errorf("album of the first scan added at %d, want its file's time %d", got, older.Unix())
	}
	if got := f.int(`SELECT created_at FROM song WHERE title = 'One'`); got != int(old.Unix()) {
		t.Errorf("song of the first scan added at %d, want its file's time %d", got, old.Unix())
	}

	// Copied in later with its old time kept (rsync -a, a restored backup):
	// still new to this library.
	f.write("Late/01.mp3", map[string][]string{"TITLE": {"Three"}, "ALBUM": {"Late"}, "ARTIST": {"A"}})
	os.Chtimes(filepath.Join(f.root, "Late/01.mp3"), older, older)
	before := time.Now().Unix()
	f.mustRun()
	if got := f.int(`SELECT created_at FROM album WHERE name = 'Late'`); int64(got) < before {
		t.Errorf("album of a later scan added at %d, want the scan's time (>= %d)", got, before)
	}
}

// A share not mounted yet when the library first starts: its music, found
// later, is still dated by its files.
func TestAFirstScanThatFoundNothingDoesNotCount(t *testing.T) {
	f := newFixture(t)
	f.mustRun()
	f.write("Old/01.mp3", map[string][]string{"TITLE": {"One"}, "ALBUM": {"Old"}, "ARTIST": {"A"}})
	old := time.Date(2021, 6, 1, 12, 0, 0, 0, time.UTC)
	os.Chtimes(filepath.Join(f.root, "Old/01.mp3"), old, old)
	f.mustRun()
	if got := f.int(`SELECT created_at FROM album WHERE name = 'Old'`); got != int(old.Unix()) {
		t.Errorf("added at %d, want its file's time %d", got, old.Unix())
	}
}

// TagLib reads no ReplayGain in WMA; the scanner reads it itself, as the
// measuring writes it and foobar2000 does.
func TestAWMAFilesReplayGainIsRead(t *testing.T) {
	testmusic.Require(t)
	root := t.TempDir()
	out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "wmav2",
		"-metadata", "title=Tone", "-metadata", "replaygain_track_gain=-6.52 dB", "-metadata", "REPLAYGAIN_ALBUM_PEAK=0.5",
		filepath.Join(root, "a.wma")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	song, err := ReadFile(root, "a.wma")
	if err != nil {
		t.Fatal(err)
	}
	rg := song.Track.ReplayGain
	if rg.TrackGain == nil || *rg.TrackGain != -6.52 || rg.AlbumPeak == nil || *rg.AlbumPeak != 0.5 {
		t.Errorf("%+v", rg)
	}
	if song.Track.Title != "Tone" {
		t.Errorf("title %q", song.Track.Title)
	}
}

// A library added while a scan runs is read by one more scan right after,
// not left for the next one, which may be a day away.
func TestStartAgainFollowsARunningScan(t *testing.T) {
	f := newFixture(t)
	f.scan.mu.Lock()
	f.scan.running = true // as if a scan were halfway
	f.scan.mu.Unlock()
	f.scan.StartAgain(context.Background())
	f.scan.StartAgain(context.Background())
	if f.scan.runs.Load() != 0 {
		t.Fatal("started a second scan beside the running one")
	}

	f.scan.loop(context.Background())

	if n := f.scan.runs.Load(); n != 2 {
		t.Errorf("%d scans, want the running one and one after it", n)
	}
	if f.scan.Status().Scanning {
		t.Error("still scanning")
	}
	f.scan.StartAgain(context.Background())
	deadline := time.Now().Add(10 * time.Second)
	for f.scan.Status().Scanning || f.scan.runs.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatal("an idle scanner did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A library is deleted with no scan running and none starting under it:
// one would write rows for the library as it goes.
func TestWhileIdleHoldsScansOff(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	err := f.scan.WhileIdle(ctx, func() error {
		if !f.scan.Status().Scanning {
			t.Error("a measuring run waiting for scans would not wait")
		}
		if f.scan.Start(ctx) {
			t.Error("a scan started under it")
		}
		f.scan.StartAgain(ctx)
		if f.scan.runs.Load() != 0 {
			t.Error("the scan asked for again did not wait")
		}
		return errors.New("from f")
	})
	if err == nil || err.Error() != "from f" {
		t.Errorf("f's error came back as %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for f.scan.Status().Scanning || f.scan.runs.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("the scan asked for again never ran")
		}
		time.Sleep(10 * time.Millisecond)
	}

	f.scan.mu.Lock()
	f.scan.running = true
	f.scan.mu.Unlock()
	if err := f.scan.WhileIdle(ctx, func() error { t.Error("ran beside a scan"); return nil }); !errors.Is(err, ErrBusy) {
		t.Errorf("%v", err)
	}
}

// A panic in what WhileIdle runs, which net/http recovers from, leaves the
// scanner free for the next scan.
func TestWhileIdleIsFreeAgainAfterAPanic(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	func() {
		defer func() { _ = recover() }()
		_ = f.scan.WhileIdle(ctx, func() error { panic("in f") })
	}()
	if f.scan.Status().Scanning {
		t.Fatal("still marked running")
	}
	if !f.scan.Start(ctx) {
		t.Error("no scan could start")
	}
}

// An album is found by the artists its songs credit, and follows them
// when a tag changes.
func TestAnAlbumIsFoundByItsSongsArtists(t *testing.T) {
	f := newFixture(t)
	song := func(artist string) map[string][]string {
		s := testmusic.Song("Duet", artist, "Together", 1)
		s["ALBUMARTIST"] = []string{"Host"}
		return s
	}
	found := func(word string) int {
		return f.int(`SELECT count(*) FROM album_fts WHERE album_fts MATCH ?`, `"`+word+`"*`)
	}
	f.write("A/01.mp3", song("Host feat. Guest"))
	f.mustRun()
	if found("guest") != 1 || found("host") != 1 {
		t.Fatalf("guest %d, host %d", found("guest"), found("host"))
	}

	f.write("A/01.mp3", song("Host feat. Visitor"))
	bumpMtimes(t, f.root)
	f.mustRun()
	if found("guest") != 0 || found("visitor") != 1 {
		t.Errorf("after the retag: guest %d, visitor %d", found("guest"), found("visitor"))
	}
}

// Each scan is reported, the failed ones too; a stopped one is not.
func TestOnScannedReportsEachScan(t *testing.T) {
	f := newFixture(t)
	var got []bool
	f.scan.OnScanned(func(success bool) { got = append(got, success) })
	f.write("A/01.mp3", testmusic.Song("Song", "Alpha", "One", 1))
	f.mustRun()

	entries, _ := os.ReadDir(f.root)
	for _, e := range entries {
		os.RemoveAll(filepath.Join(f.root, e.Name()))
	}
	if err := f.run(); !errors.Is(err, ErrRootUnavailable) {
		t.Fatalf("empty root: %v", err)
	}

	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	f.scan.Run(stopped)

	if len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("reported %v, want [true false]", got)
	}
}

func TestOneExplicitSongMakesTheAlbumExplicit(t *testing.T) {
	f := newFixture(t)
	for album, advisories := range map[string][]string{"Explicit": {"2", "1", ""}, "Clean": {"2", ""}, "Unmarked": {"", ""}} {
		for i, advisory := range advisories {
			song := testmusic.Song("Song", "Alpha", album, i+1)
			if advisory != "" {
				song["ITUNESADVISORY"] = []string{advisory}
			}
			f.write(album+"/"+strconv.Itoa(i)+".mp3", song)
		}
	}
	f.mustRun()
	for album, want := range map[string]string{"Explicit": "explicit", "Clean": "clean", "Unmarked": ""} {
		var got string
		if err := f.store.DB().QueryRow(`SELECT explicit_status FROM album WHERE name = ?`, album).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q, want %q (%v)", album, got, want, err)
		}
	}
}
