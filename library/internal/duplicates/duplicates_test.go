package duplicates

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

func song(id, path, suffix, artist, title string, duration float64) store.DuplicateCandidate {
	return store.DuplicateCandidate{ID: id, Path: path, Suffix: suffix, Artist: artist, Title: title,
		Duration: duration, Size: int64(len(id)) * 1000003}
}

func ids(g Group) []string {
	out := make([]string, len(g.Songs))
	for i, s := range g.Songs {
		out[i] = s.ID
	}
	return out
}

func found(t *testing.T, songs []store.DuplicateCandidate, fp Fingerprints) []Group {
	t.Helper()
	groups, err := search(context.Background(), songs, fp, func(string, int, int) {})
	if err != nil {
		t.Fatal(err)
	}
	return groups
}

type matchAll bool

func (m matchAll) Match(context.Context, store.DuplicateCandidate, store.DuplicateCandidate) bool {
	return bool(m)
}

func TestTheSameSongByItsTagsIsFoundAndTheBestCopySuggested(t *testing.T) {
	groups := found(t, []store.DuplicateCandidate{
		song("mp3", "a/Song.mp3", "mp3", "Artist feat. Someone", "Song", 200),
		song("flac", "b/Song.flac", "flac", "ARTIST", "Söng", 201),
		song("other", "c/Other.mp3", "mp3", "Artist", "Other", 200),
	}, nil)
	if len(groups) != 1 || groups[0].Kind != KindTags {
		t.Fatalf("groups %v", groups)
	}
	if got := ids(groups[0]); !slices.Equal(got, []string{"flac", "mp3"}) {
		t.Errorf("copies %v, want the FLAC first", got)
	}
}

// Versions by the same recording id, so only the version can keep them
// apart: the tags pass compares whole titles anyway.
func TestOtherVersionsAreNeverDuplicates(t *testing.T) {
	for name, other := range map[string]store.DuplicateCandidate{
		"live":                   song("b", "b.mp3", "mp3", "Artist", "Song (Live)", 200),
		"unplugged":              song("b", "b.mp3", "mp3", "Artist", "Song [Unplugged]", 200),
		"remix in the file name": song("b", "Song (Club Remix).mp3", "mp3", "Artist", "Song", 200),
		"a mix":                  song("b", "b.mp3", "mp3", "Artist", "Song (Club Mix)", 200),
		"extended":               song("b", "b.mp3", "mp3", "Artist", "Song - Extended", 200),
		"instrumental":           song("b", "b.mp3", "mp3", "Artist", "Song (Instrumental)", 200),
		"sped up":                song("b", "b.mp3", "mp3", "Artist", "Song (Sped Up)", 200),
	} {
		a := song("a", "a.mp3", "mp3", "Artist", "Song", 200)
		a.Recording, other.Recording = "rec", "rec"
		if groups := found(t, []store.DuplicateCandidate{a, other}, nil); len(groups) != 0 {
			t.Errorf("%s: %v", name, groups)
		}
	}
}

func TestPlaceholdersAndOtherLengthsAreNeverDuplicates(t *testing.T) {
	for name, songs := range map[string][]store.DuplicateCandidate{
		"unknown artist": {song("a", "a.mp3", "mp3", "Unknown", "Song", 200), song("b", "b.mp3", "mp3", "unknown", "Song", 200)},
		"track titles":   {song("a", "a.mp3", "mp3", "Artist", "Track 01", 200), song("b", "b.mp3", "mp3", "Artist", "Track 01", 200)},
		"lengths apart":  {song("a", "a.mp3", "mp3", "Artist", "Song", 200), song("b", "b.mp3", "mp3", "Artist", "Song", 205)},
	} {
		if groups := found(t, songs, nil); len(groups) != 0 {
			t.Errorf("%s: %v", name, groups)
		}
	}
}

// By its recording: the tags pass compares whole titles, so "Song (Part
// 2)" never joins "Song".
func TestARemasterOrARadioMixOfTheRecordingIsTheSameSong(t *testing.T) {
	songs := []store.DuplicateCandidate{
		song("old", "a.mp3", "mp3", "Artist", "Song", 200),
		song("new", "b.mp3", "mp3", "Artist", "Song (2012 Remaster)", 200),
		song("radio", "c.mp3", "mp3", "Artist", "Song (Radio Mix)", 200),
	}
	for i := range songs {
		songs[i].Recording = "rec"
	}
	groups := found(t, songs, nil)
	if len(groups) != 1 || groups[0].Songs[0].ID != "new" || len(groups[0].Songs) != 3 {
		t.Fatalf("groups %v", groups)
	}
	songs[1].Recording, songs[2].Recording = "", ""
	songs[0].Recording = ""
	if groups := found(t, songs, nil); len(groups) != 0 {
		t.Errorf("by tags alone: %v", groups)
	}
}

func TestFingerprintsDecideLengthsSecondsApart(t *testing.T) {
	songs := []store.DuplicateCandidate{
		song("a", "a.mp3", "mp3", "Artist", "Song", 200),
		song("b", "b.mp3", "mp3", "Artist", "Song", 208),
	}
	if groups := found(t, songs, matchAll(false)); len(groups) != 0 {
		t.Errorf("no match: %v", groups)
	}
	if groups := found(t, songs, matchAll(true)); len(groups) != 1 {
		t.Errorf("a match: %v", groups)
	}
	// An edit (the radio edit, half a minute shorter) is theirs to decide
	// too, at any length.
	songs[1].Duration = 230
	if groups := found(t, songs, matchAll(true)); len(groups) != 1 {
		t.Errorf("30 s apart, matching: %v", groups)
	}
	if groups := found(t, songs, matchAll(false)); len(groups) != 0 {
		t.Errorf("30 s apart, not matching: %v", groups)
	}
}

func TestTheSameRecordingIsFoundUnderOtherTags(t *testing.T) {
	a := song("a", "a.mp3", "mp3", "Artist", "Song", 200)
	b := song("b", "b.flac", "flac", "Someone Else", "Song", 200.5)
	a.Recording, b.Recording = "rec", "rec"
	groups := found(t, []store.DuplicateCandidate{a, b}, nil)
	if len(groups) != 1 || groups[0].Kind != KindAudio || groups[0].Songs[0].ID != "b" {
		t.Fatalf("groups %v", groups)
	}
	// A mistagged file with another song's id stays apart.
	b.Title = "Another Song"
	if groups := found(t, []store.DuplicateCandidate{a, b}, nil); len(groups) != 0 {
		t.Errorf("another title: %v", groups)
	}
}

func TestTheSameSoundIsFoundUnderOtherNames(t *testing.T) {
	mp3 := song("mp3", "a.mp3", "mp3", "Artist", "Wrong Name", 200)
	flac := song("flac", "b.flac", "flac", "Other", "Right Name", 200)
	bare := song("bare", "c.mp3", "mp3", "", "", 200)
	mp3.Sound, flac.Sound, bare.Sound = "x", "x", "x"
	mp3.Bitrate = 128
	all := []store.DuplicateCandidate{mp3, flac, bare}
	groups := found(t, all, matchAll(true))
	if len(groups) != 1 || groups[0].Kind != KindSound || len(groups[0].Songs) != 3 || groups[0].Songs[0].ID != "flac" {
		t.Fatalf("groups %v", groups)
	}
	// AcoustID alone does not say so, at the same length either.
	for name, fp := range map[string]Fingerprints{"unlike": matchAll(false), "not compared": nil} {
		if groups := found(t, all, fp); len(groups) != 0 {
			t.Errorf("%s: %v", name, groups)
		}
	}
	flac.Title = "Right Name (Live)"
	if groups := found(t, []store.DuplicateCandidate{mp3, flac}, matchAll(true)); len(groups) != 0 {
		t.Errorf("another version: %v", groups)
	}
	flac.Title, flac.Sound = "Right Name", "y"
	if groups := found(t, []store.DuplicateCandidate{mp3, flac}, matchAll(true)); len(groups) != 0 {
		t.Errorf("another sound: %v", groups)
	}
}

// The copies that share their tags are one group, and the one kept of them
// goes on to be compared.
func TestASongUnderAnotherNameIsFoundBesideCopiesByTheirTags(t *testing.T) {
	songs := []store.DuplicateCandidate{
		song("a", "a.mp3", "mp3", "Artist", "Song", 200),
		song("b", "b.flac", "flac", "Artist", "Song", 200),
		song("c", "c.mp3", "mp3", "Artist", "Wrong Name", 200),
	}
	for i := range songs {
		songs[i].Sound = "x"
	}
	groups := found(t, songs, matchAll(true))
	if len(groups) != 2 || groups[0].Kind != KindTags || groups[1].Kind != KindSound || !slices.Equal(ids(groups[1]), []string{"b", "c"}) {
		t.Fatalf("groups %v", groups)
	}
}

func TestWhatWasHeardInASongGoesIntoTheSearch(t *testing.T) {
	e := newResolveEnv(t)
	e.job.fp = matchAll(true)
	a, b := e.add("a.mp3", ""), e.add("b.mp3", "")
	e.exec(`UPDATE song SET title = 'One', artist = 'A', duration = 200 WHERE id = ?`, a)
	e.exec(`UPDATE song SET title = 'Two', artist = 'B', duration = 200 WHERE id = ?`, b)
	heard := func(sure bool, length float64) {
		t.Helper()
		var songs []store.HeardSong
		for _, id := range []string{a, b} {
			songs = append(songs, store.HeardSong{ID: id, Duration: length, Sound: store.Sound{ID: "x", Sure: sure}})
		}
		if err := e.st.SaveSounds(e.ctx, songs); err != nil {
			t.Fatal(err)
		}
	}
	heard(false, 200)
	if got := e.groupsFound(store.DuplicateScope{}); len(got) != 0 {
		t.Errorf("not sure: %v", got)
	}
	heard(true, 100) // another file by now
	if got := e.groupsFound(store.DuplicateScope{}); len(got) != 0 {
		t.Errorf("heard in another length: %v", got)
	}
	heard(true, 200)
	if got := e.groupsFound(store.DuplicateScope{}); len(got) != 1 {
		t.Fatalf("found %v", got)
	}
	e.exec(`INSERT INTO sound_check (song_id, verdict, title, artist, artists, recording, duration, mtime, size, checked_at)
		SELECT id, 'other', title, artist, artists, mbz_recording_id, duration, mtime, size, 0 FROM song WHERE id = ?`, a)
	misnamed := func() (out []string) {
		list, err := e.st.Duplicates(e.ctx, store.DuplicateFilter{Kind: KindSound, Limit: 10})
		if err != nil || len(list.Groups) != 1 {
			t.Fatal(list, err)
		}
		for _, s := range list.Groups[0].Songs {
			if s.Misnamed {
				out = append(out, s.ID)
			}
		}
		return out
	}
	if got := misnamed(); !slices.Equal(got, []string{a}) {
		t.Errorf("misnamed %v", got)
	}
	// Those with the tags of another file as well, but not while in doubt.
	e.exec(`UPDATE song SET mbz_recording_id = 'rec'`)
	e.exec(`UPDATE sound_check SET verdict = 'same', recording = 'rec', rival_for = 'rec'`)
	e.exec(`INSERT INTO sound_rival (song_id, other_id, acoustid, other_acoustid, likeness)
		SELECT ?1, id, '', '', 0.1 FROM song WHERE id <> ?1`, a)
	if got := misnamed(); len(got) != 0 {
		t.Errorf("misnamed for a doubt: %v", got)
	}
	e.exec(`UPDATE sound_check SET rival_sure = 1`)
	if got := misnamed(); !slices.Equal(got, []string{a}) {
		t.Errorf("with the tags of another one: %v", got)
	}
	e.exec(`UPDATE song SET title = 'Two' WHERE id = ?`, a)
	if got := misnamed(); len(got) != 0 {
		t.Errorf("still misnamed under its new name: %v", got)
	}
}

// Real files: the same bytes are one group, a hardlink is no copy at all.
func TestTheSameFileIsFoundAndAHardlinkIsNot(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.mp3", "same bytes")
	write("b.mp3", "same bytes")
	write("c.mp3", "diff bytes") // same size, other content
	if err := os.Link(filepath.Join(dir, "a.mp3"), filepath.Join(dir, "link.mp3")); err != nil {
		t.Fatal(err)
	}
	var songs []store.DuplicateCandidate
	for _, name := range []string{"a.mp3", "b.mp3", "c.mp3", "link.mp3"} {
		// Tags that never match, so only the content can group them.
		songs = append(songs, store.DuplicateCandidate{ID: name, LibraryPath: dir, Path: name,
			Suffix: "mp3", Size: 10, Artist: name, Title: name})
	}
	groups := found(t, songs, nil)
	if len(groups) != 1 || groups[0].Kind != KindExact {
		t.Fatalf("groups %v", groups)
	}
	got := ids(groups[0])
	slices.Sort(got)
	if !slices.Equal(got, []string{"a.mp3", "b.mp3"}) {
		t.Errorf("copies %v", got)
	}
}

func TestAStoppedSearchKeepsTheLastGroups(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := search(ctx, []store.DuplicateCandidate{
		song("a", "a.mp3", "mp3", "Artist", "Song", 200), song("b", "b.mp3", "mp3", "Artist", "Song", 200),
	}, nil, func(string, int, int) {})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err %v", err)
	}
}

// --- resolving, against a store and files ---

type resolveEnv struct {
	t     *testing.T
	ctx   context.Context
	st    *store.Store
	job   *Job
	root  string
	lib   int64
	users []string
}

func newResolveEnv(t *testing.T) *resolveEnv {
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
	e := &resolveEnv{t: t, ctx: ctx, st: st, root: root, lib: lib.ID,
		job: New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))}
	for _, name := range []string{"ann", "bob"} {
		u, err := st.CreateUser(ctx, name, "pw", false)
		if err != nil {
			t.Fatal(err)
		}
		e.users = append(e.users, u.ID)
	}
	return e
}

// add writes a file and its song row; answers the song's id.
func (e *resolveEnv) add(rel, album string) string {
	e.t.Helper()
	p := filepath.Join(e.root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(rel), 0o644); err != nil {
		e.t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	id := store.NewID()
	_, err := e.st.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title,
		created_at, updated_at, suffix, album_id) VALUES (?, ?, ?, ?, ?, 'Song', 'song', 0, 0, 'mp3', ?)`,
		id, e.lib, rel, fi.ModTime().Unix(), fi.Size(), album)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *resolveEnv) group(songIDs ...string) string {
	e.t.Helper()
	if err := e.st.ReplaceDuplicates(e.ctx, []store.DuplicateGroup{
		{ID: "g", Kind: KindTags, Suggested: songIDs[0], SongIDs: songIDs}}, store.DuplicateScope{}, time.Now()); err != nil {
		e.t.Fatal(err)
	}
	return "g"
}

func (e *resolveEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.st.DB().Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *resolveEnv) one(q string, args ...any) any {
	e.t.Helper()
	var v any
	if err := e.st.DB().QueryRow(q, args...).Scan(&v); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func direct(f func() error) error { return f() }

func TestOneOfTwoSongsPickedByHandTakesTheOthersHistory(t *testing.T) {
	e := newResolveEnv(t)
	keep, drop := e.add("A/Wrong name.flac", "a"), e.add("B/Song.mp3", "b")
	e.exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at) VALUES (?, 'song', ?, 1000)`, e.users[0], drop)
	res, err := e.job.KeepOneOf(e.ctx, keep, drop, direct)
	if err != nil || res.Kept.ID != keep || !slices.Equal(res.Moved, []string{drop}) {
		t.Fatalf("%+v %v", res, err)
	}
	if v := e.one(`SELECT starred_at FROM annotation WHERE item_id = ?`, keep); v != int64(1000) {
		t.Errorf("the favourite did not go along: %v", v)
	}
	if _, err := os.Stat(filepath.Join(e.root, "A/Wrong name.flac")); err != nil {
		t.Error("the one kept is not where it was:", err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "B/Song.mp3")); err == nil {
		t.Error("the other one is still there")
	}
}

func TestAFileChangedSinceTheScanIsNotPutAsideByHand(t *testing.T) {
	for _, changed := range []string{"A/Song.flac", "B/Song.mp3"} {
		e := newResolveEnv(t)
		keep, drop := e.add("A/Song.flac", "a"), e.add("B/Song.mp3", "b")
		if err := os.WriteFile(filepath.Join(e.root, changed), []byte("another song altogether"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := e.job.KeepOneOf(e.ctx, keep, drop, direct); !errors.Is(err, ErrChanged) {
			t.Errorf("%s: %v", changed, err)
		}
		if _, err := os.Stat(filepath.Join(e.root, "B/Song.mp3")); err != nil {
			t.Errorf("%s: the other file went: %v", changed, err)
		}
	}
}

func TestResolvingCarriesEveryAccountsHistoryAndMovesTheFile(t *testing.T) {
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "album-keep")
	other := e.add("B/Song.mp3", "album-other")
	ann, bob := e.users[0], e.users[1]
	// Ann starred both, the other copy earlier, and rated only the other.
	e.exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating) VALUES
		(?, 'song', ?, 2000, 0), (?, 'song', ?, 1000, 4), (?, 'song', ?, NULL, 2),
		(?, 'album', 'album-other', 500, 5)`, ann, keep, ann, other, bob, other, bob)
	e.exec(`INSERT INTO playlist (id, owner_id, name, created_at, updated_at) VALUES ('p', ?, 'p', 0, 0)`, bob)
	e.exec(`INSERT INTO playlist_song (playlist_id, position, song_id) VALUES ('p', 0, ?), ('p', 1, 'x')`, other)
	e.exec(`INSERT INTO play_queue (user_id, current, position, changed_at) VALUES (?, 0, 0, 0)`, ann)
	e.exec(`INSERT INTO play_queue_song (user_id, position, song_id) VALUES (?, 0, ?)`, ann, other)
	// Bookmarks: ann has one in each copy and keeps the kept one's, bob's
	// goes over.
	e.exec(`INSERT INTO bookmark (user_id, song_id, position, created_at, updated_at) VALUES
		(?, ?, 1000, 0, 0), (?, ?, 2000, 0, 0), (?, ?, 3000, 0, 0)`, ann, keep, ann, other, bob, other)

	res, err := e.job.Resolve(e.ctx, e.group(keep, other), keep, direct)
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept.ID != keep || !slices.Equal(res.Moved, []string{other}) {
		t.Errorf("answer %+v", res)
	}
	if v := e.one(`SELECT starred_at FROM annotation WHERE user_id = ? AND item_id = ?`, ann, keep); v != int64(1000) {
		t.Errorf("ann's favourite since %v, want the earlier", v)
	}
	if v := e.one(`SELECT rating FROM annotation WHERE user_id = ? AND item_id = ?`, ann, keep); v != int64(4) {
		t.Errorf("ann's rating %v", v)
	}
	if v := e.one(`SELECT rating FROM annotation WHERE user_id = ? AND item_id = ?`, bob, keep); v != int64(2) {
		t.Errorf("bob's rating %v", v)
	}
	if v := e.one(`SELECT starred_at FROM annotation WHERE user_id = ? AND item_type = 'album' AND item_id = 'album-keep'`, bob); v != int64(500) {
		t.Errorf("bob's album favourite %v", v)
	}
	if v := e.one(`SELECT count(*) FROM annotation WHERE item_id IN (?, 'album-other')`, other); v != int64(0) {
		t.Errorf("%v marks left on the moved copy", v)
	}
	if v := e.one(`SELECT song_id FROM playlist_song WHERE playlist_id = 'p' AND position = 0`); v != keep {
		t.Errorf("playlist entry %v", v)
	}
	if v := e.one(`SELECT position FROM bookmark WHERE user_id = ? AND song_id = ?`, ann, keep); v != int64(1000) {
		t.Errorf("ann's bookmark at %v", v)
	}
	if v := e.one(`SELECT position FROM bookmark WHERE user_id = ? AND song_id = ?`, bob, keep); v != int64(3000) {
		t.Errorf("bob's bookmark at %v", v)
	}
	if v := e.one(`SELECT count(*) FROM bookmark WHERE song_id = ?`, other); v != int64(0) {
		t.Errorf("%v bookmarks left on the moved copy", v)
	}
	if v := e.one(`SELECT song_id FROM play_queue_song WHERE user_id = ?`, ann); v != keep {
		t.Errorf("queue entry %v", v)
	}
	if v := e.one(`SELECT missing FROM song WHERE id = ?`, other); v != int64(1) {
		t.Errorf("moved song missing %v", v)
	}
	if _, err := os.Stat(filepath.Join(e.root, Folder, "B/Song.mp3")); err != nil {
		t.Errorf("not in the duplicates folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "B/Song.mp3")); !os.IsNotExist(err) {
		t.Errorf("still in place: %v", err)
	}
	if v := e.one(`SELECT count(*) FROM duplicate_group`); v != int64(0) {
		t.Errorf("group left: %v", v)
	}
}

func TestResolvingAddsUpThePlays(t *testing.T) {
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "album-keep")
	other := e.add("B/Song.mp3", "album-other")
	ann, bob := e.users[0], e.users[1]
	// Ann played both, the other copy last; Bob only the other; Bob's
	// album goes with its last song.
	e.exec(`INSERT INTO annotation (user_id, item_type, item_id, play_count, played_at) VALUES
		(?, 'song', ?, 3, 1000), (?, 'song', ?, 2, 5000), (?, 'song', ?, 4, NULL),
		(?, 'album', 'album-other', 4, 7000), (?, 'album', 'album-keep', 1, 9000)`,
		ann, keep, ann, other, bob, other, bob, bob)
	e.exec(`INSERT INTO play (id, user_id, song_id, played_at, for_connect) VALUES ('p1', ?, ?, 5000, 1)`, ann, other)

	if _, err := e.job.Resolve(e.ctx, e.group(keep, other), keep, direct); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		user, item  string
		count, last any
	}{
		{ann, keep, int64(5), int64(5000)},
		{bob, keep, int64(4), nil},
		{bob, "album-keep", int64(5), int64(9000)},
	} {
		var count, last any
		e.st.DB().QueryRow(`SELECT play_count, played_at FROM annotation WHERE user_id = ? AND item_id = ?`,
			c.user, c.item).Scan(&count, &last)
		if count != c.count || last != c.last {
			t.Errorf("%s: %v plays, latest %v; want %v, %v", c.item, count, last, c.count, c.last)
		}
	}
	// The log, which the counts are rebuilt from and connect is sent from.
	if v := e.one(`SELECT song_id FROM play WHERE id = 'p1'`); v != keep {
		t.Errorf("logged play of %v", v)
	}
}

func TestAnAlbumWithOtherSongsKeepsItsMarks(t *testing.T) {
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "album-keep")
	other := e.add("B/Song.mp3", "album-other")
	e.add("B/Another.mp3", "album-other")
	e.exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at) VALUES (?, 'album', 'album-other', 1)`, e.users[0])
	if _, err := e.job.Resolve(e.ctx, e.group(keep, other), keep, direct); err != nil {
		t.Fatal(err)
	}
	if v := e.one(`SELECT item_id FROM annotation WHERE item_type = 'album'`); v != "album-other" {
		t.Errorf("album mark went to %v", v)
	}
}

func TestATakenNameInTheDuplicatesFolderIsKept(t *testing.T) {
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "a")
	other := e.add("B/Song.mp3", "b")
	earlier := filepath.Join(e.root, Folder, "B/Song.mp3")
	os.MkdirAll(filepath.Dir(earlier), 0o755)
	os.WriteFile(earlier, []byte("earlier"), 0o644)
	if _, err := e.job.Resolve(e.ctx, e.group(keep, other), keep, direct); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(earlier); string(b) != "earlier" {
		t.Errorf("overwritten: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, Folder, "B/Song_1.mp3")); string(b) != "B/Song.mp3" {
		t.Errorf("moved copy: %q", b)
	}
}

func TestAFailedMoveCarriesNothingAndMovesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "a")
	first := e.add("B/Song.mp3", "b")
	second := e.add("C/Song.mp3", "c")
	e.exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at) VALUES (?, 'song', ?, 1)`, e.users[0], first)
	// The second copy cannot go into its folder: planned, but refused at
	// the move, after the first one moved.
	blockMoveInto(t, filepath.Join(e.root, Folder, "C"))

	_, err := e.job.Resolve(e.ctx, e.group(keep, first, second), keep, direct)
	if !errors.Is(err, ErrMove) {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "B/Song.mp3")); err != nil {
		t.Errorf("the first copy did not come back: %v", err)
	}
	if v := e.one(`SELECT item_id FROM annotation`); v != first {
		t.Errorf("favourite carried to %v", v)
	}
	if v := e.one(`SELECT count(*) FROM song WHERE missing = 1`); v != int64(0) {
		t.Errorf("%v songs marked missing", v)
	}
	if v := e.one(`SELECT count(*) FROM duplicate_group`); v != int64(1) {
		t.Errorf("group gone: %v", v)
	}
}

func TestAChangedCopyIsNotDecidedOn(t *testing.T) {
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "a")
	other := e.add("B/Song.mp3", "b")
	os.WriteFile(filepath.Join(e.root, "B/Song.mp3"), []byte("re-tagged, longer"), 0o644)
	if _, err := e.job.Resolve(e.ctx, e.group(keep, other), keep, direct); !errors.Is(err, ErrChanged) {
		t.Errorf("err %v", err)
	}
	if _, err := e.job.Resolve(e.ctx, "g", "not-in-it", direct); !errors.Is(err, ErrNotInGroup) {
		t.Errorf("a stranger: %v", err)
	}
	if _, err := e.job.Resolve(e.ctx, "nothing", keep, direct); !errors.Is(err, ErrGone) {
		t.Errorf("no group: %v", err)
	}
}

func TestACopyCutOffInAWriteIsNotDecidedOn(t *testing.T) {
	for _, cut := range []string{"A/Song.flac", "B/Song.mp3"} {
		e := newResolveEnv(t)
		keep, other := e.add("A/Song.flac", "a"), e.add("B/Song.mp3", "b")
		entry := tagwrite.JournalEntry{Path: filepath.Join(e.root, cut), Runs: []tagwrite.Run{{Old: []byte("x"), New: []byte("y")}}}
		if _, err := e.st.Journal().Begin(e.ctx, entry); err != nil {
			t.Fatal(err)
		}
		if _, err := e.job.Resolve(e.ctx, e.group(keep, other), keep, direct); !errors.Is(err, ErrMove) || !errors.Is(err, tagwrite.ErrUnfinished) {
			t.Errorf("%s: %v", cut, err)
		}
	}
}

func TestAKeptCopyWithoutAnAlbumLeavesAlbumMarksWhereTheyAre(t *testing.T) {
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "")
	other := e.add("B/Song.mp3", "album-other")
	e.exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating) VALUES (?, 'album', 'album-other', 1, 3)`, e.users[0])
	if _, err := e.job.Resolve(e.ctx, e.group(keep, other), keep, direct); err != nil {
		t.Fatal(err)
	}
	if v := e.one(`SELECT item_id FROM annotation WHERE item_type = 'album'`); v != "album-other" {
		t.Errorf("album mark on %q", v)
	}
}

func TestAPlaylistWithBothCopiesKeepsOneAndCountsAsChanged(t *testing.T) {
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "a")
	other := e.add("B/Song.mp3", "b")
	third := e.add("C/Song.mp3", "c")
	bob := e.users[1]
	e.exec(`INSERT INTO playlist (id, owner_id, name, created_at, updated_at) VALUES
		('both', ?, 'both', 0, 0), ('one', ?, 'one', 0, 0), ('neither', ?, 'neither', 0, 0), ('others', ?, 'others', 0, 0)`,
		bob, bob, bob, bob)
	e.exec(`INSERT INTO playlist_song (playlist_id, position, song_id) VALUES
		('both', 0, ?), ('both', 1, 'x'), ('both', 2, ?),
		('one', 0, ?),
		('neither', 0, 'x'),
		('others', 0, ?), ('others', 1, ?)`, keep, other, other, other, third)
	e.exec(`INSERT INTO play_queue (user_id, current, position, changed_at) VALUES (?, 1, 0, 0)`, bob)
	e.exec(`INSERT INTO play_queue_song (user_id, position, song_id) VALUES (?, 0, ?), (?, 1, ?)`, bob, keep, bob, other)

	if _, err := e.job.Resolve(e.ctx, e.group(keep, other, third), keep, direct); err != nil {
		t.Fatal(err)
	}
	songs := func(playlist string) []string {
		rows, err := e.st.DB().Query(`SELECT song_id FROM playlist_song WHERE playlist_id = ? ORDER BY position`, playlist)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id string
			rows.Scan(&id)
			out = append(out, id)
		}
		return out
	}
	for playlist, want := range map[string][]string{
		"both": {keep, "x"}, "one": {keep}, "neither": {"x"}, "others": {keep},
	} {
		if got := songs(playlist); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", playlist, got, want)
		}
	}
	for playlist, changed := range map[string]bool{"both": true, "one": true, "neither": false, "others": true} {
		if v := e.one(`SELECT updated_at FROM playlist WHERE id = ?`, playlist); (v != int64(0)) != changed {
			t.Errorf("%s: updated_at %v", playlist, v)
		}
	}
	// The queue is an order of play: the song twice, as it was queued.
	if v := e.one(`SELECT count(*) FROM play_queue_song WHERE song_id = ?`, keep); v != int64(2) {
		t.Errorf("queue holds the kept copy %v times", v)
	}
	if v := e.one(`SELECT changed_at FROM play_queue WHERE user_id = ?`, bob); v == int64(0) {
		t.Error("queue not marked changed")
	}
}

func TestADecisionWaitsForConnectToCarryItsPlays(t *testing.T) {
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "album-keep")
	other := e.add("B/Song.mp3", "b")
	e.exec(`INSERT INTO artist (id, key, name, order_name, created_at, updated_at) VALUES ('ar1', 'k', 'A', 'a', 0, 0)`)
	e.exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES (?, 'ar1', 0)`, keep)
	e.exec(`UPDATE song SET genres = '["Rock","Pop"]' WHERE id = ?`, keep)
	if _, err := e.job.Resolve(e.ctx, e.group(keep, other), keep, direct); err != nil {
		t.Fatal(err)
	}
	rs, err := e.st.DuplicateResolutions(e.ctx)
	if err != nil || len(rs) != 1 {
		t.Fatalf("%v %v", rs, err)
	}
	if r := rs[0]; r.KeptID != keep || r.KeptAlbumID != "album-keep" || r.Title != "Song" || !slices.Equal(r.Moved, []string{other}) ||
		!strings.HasPrefix(r.CoverArtID, "al-album-keep") || r.ArtistID != "ar1" || r.Genre != "Rock" {
		t.Errorf("resolution %+v", r)
	}
	if err := e.st.AcknowledgeDuplicateResolution(e.ctx, rs[0].ID); err != nil {
		t.Fatal(err)
	}
	if rs, _ := e.st.DuplicateResolutions(e.ctx); len(rs) != 0 {
		t.Errorf("still there: %v", rs)
	}
	if v := e.one(`SELECT count(*) FROM duplicate_move`); v != int64(0) {
		t.Errorf("%v journal rows left", v)
	}
}

// A crash after the move, before the commit: the history never moved, so
// the next start puts the file back.
func TestAnUnfinishedDecisionIsUndoneAtTheStart(t *testing.T) {
	e := newResolveEnv(t)
	other := e.add("B/Song.mp3", "b")
	from := filepath.Join(e.root, "B/Song.mp3")
	to := filepath.Join(e.root, Folder, "B/Song.mp3")
	if err := e.st.PlanDuplicateMoves(e.ctx, []store.DuplicateMove{{SongID: other, From: from, To: to}}); err != nil {
		t.Fatal(err)
	}
	if err := fsmove.NoReplace(from, to); err != nil {
		t.Fatal(err)
	}
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(from); err != nil {
		t.Errorf("not back: %v", err)
	}
	if v := e.one(`SELECT count(*) FROM duplicate_move`); v != int64(0) {
		t.Errorf("%v journal rows left", v)
	}
	// Planned and never moved: nothing to do, and forgotten.
	e.st.PlanDuplicateMoves(e.ctx, []store.DuplicateMove{{SongID: other, From: from, To: to}})
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if v := e.one(`SELECT count(*) FROM duplicate_move`); v != int64(0) {
		t.Errorf("%v journal rows left", v)
	}
}

// A file that cannot go back keeps its journal row for the next start.
func TestAFileThatCannotGoBackIsTriedAgainAtTheStart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root renames into a read-only folder")
	}
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "a")
	first := e.add("B/Song.mp3", "b")
	second := e.add("C/Song.mp3", "c")
	blockMoveInto(t, filepath.Join(e.root, Folder, "C"))
	// B cannot take its file back.
	e.job.afterMove = func() { os.Chmod(filepath.Join(e.root, "B"), 0o555) }
	defer os.Chmod(filepath.Join(e.root, "B"), 0o755)

	if _, err := e.job.Resolve(e.ctx, e.group(keep, first, second), keep, direct); !errors.Is(err, ErrMove) {
		t.Fatalf("err %v", err)
	}
	if v := e.one(`SELECT song_id FROM duplicate_move`); v != first {
		t.Errorf("journal %v", v)
	}
	os.Chmod(filepath.Join(e.root, "B"), 0o755)
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "B/Song.mp3")); err != nil {
		t.Errorf("not back: %v", err)
	}
}

func TestAMovedFileDoesNotGoBackOntoANewOne(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root renames into a read-only folder")
	}
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "a")
	first := e.add("B/Song.mp3", "b")
	second := e.add("C/Song.mp3", "c")
	blockMoveInto(t, filepath.Join(e.root, Folder, "C"))
	newcomer := filepath.Join(e.root, "B/Song.mp3")
	e.job.afterMove = func() { os.WriteFile(newcomer, []byte("new"), 0o644) }

	if _, err := e.job.Resolve(e.ctx, e.group(keep, first, second), keep, direct); !errors.Is(err, ErrMove) {
		t.Fatalf("err %v", err)
	}
	if data, _ := os.ReadFile(newcomer); string(data) != "new" {
		t.Errorf("the new file was replaced: %q", data)
	}
	if v := e.one(`SELECT song_id FROM duplicate_move`); v != first {
		t.Errorf("journal %v", v)
	}
}

func TestNoSearchStartsWhileADecisionIsMade(t *testing.T) {
	e := newResolveEnv(t)
	keep := e.add("A/Song.flac", "a")
	other := e.add("B/Song.mp3", "b")
	group := e.group(keep, other)
	_, err := e.job.Resolve(e.ctx, group, keep, func(f func() error) error {
		if err := e.job.Start(e.ctx, store.DuplicateScope{}); !errors.Is(err, ErrRunning) {
			t.Errorf("a search started: %v", err)
		}
		if _, err := e.job.Resolve(e.ctx, group, keep, direct); !errors.Is(err, ErrRunning) {
			t.Errorf("a second decision went through: %v", err)
		}
		return f()
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.job.Start(e.ctx, store.DuplicateScope{}); err != nil {
		t.Errorf("after it: %v", err)
	}
	for e.job.Status().Running {
		time.Sleep(10 * time.Millisecond)
	}
}

// blockMoveInto makes dir a folder nothing can be renamed into.
func blockMoveInto(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o555)
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

// A song can be in two groups; once one is resolved, the other suggests
// the best copy still there.
func TestAGroupWhoseSuggestionWentElsewhereSuggestsTheNextBest(t *testing.T) {
	e := newResolveEnv(t)
	a := e.add("A/Song.flac", "a")
	b := e.add("B/Song.mp3", "b")
	c := e.add("C/Song.ogg", "c")
	if err := e.st.ReplaceDuplicates(e.ctx, []store.DuplicateGroup{
		{ID: "one", Kind: KindTags, Suggested: a, SongIDs: []string{a, b}},
		{ID: "two", Kind: KindAudio, Suggested: b, SongIDs: []string{b, c, a}},
	}, store.DuplicateScope{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.job.Resolve(e.ctx, "one", a, direct); err != nil {
		t.Fatal(err)
	}
	g, err := e.st.DuplicateGroupByID(e.ctx, "two")
	if err != nil || g.Suggested != c {
		t.Errorf("suggests %q (%v), want the next best present", g.Suggested, err)
	}
	list, _ := e.st.Duplicates(e.ctx, store.DuplicateFilter{Limit: 10})
	if len(list.Groups) != 1 || list.Groups[0].Suggested != c {
		t.Errorf("listed %+v", list.Groups)
	}
}

type keepingFingerprints struct{ kept []string }

func (k *keepingFingerprints) Match(context.Context, store.DuplicateCandidate, store.DuplicateCandidate) bool {
	return false
}

func (k *keepingFingerprints) Keep(songs []store.DuplicateCandidate) {
	for _, s := range songs {
		k.kept = append(k.kept, s.ID)
	}
}

func TestEachSearchTellsTheFingerprintsWhichSongsAreLeft(t *testing.T) {
	e := newResolveEnv(t)
	id := e.add("A/one.mp3", "")
	fp := &keepingFingerprints{}
	e.job.fp = fp
	if _, err := e.job.find(e.ctx, store.DuplicateScope{}); err != nil {
		t.Fatal(err)
	}
	if len(fp.kept) != 1 || fp.kept[0] != id {
		t.Fatalf("kept %v, want %s", fp.kept, id)
	}
}

// A second library beside the env's: its id, and a song added to it.
func (e *resolveEnv) otherLibrary() (int64, func(rel string) string) {
	e.t.Helper()
	root := e.t.TempDir()
	lib, err := e.st.EnsureLibrary(e.ctx, "Other", root)
	if err != nil {
		e.t.Fatal(err)
	}
	return lib.ID, func(rel string) string {
		e.t.Helper()
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		// The same bytes as the env's own copy of rel: the same file.
		if err := os.WriteFile(p, []byte(rel), 0o644); err != nil {
			e.t.Fatal(err)
		}
		fi, _ := os.Stat(p)
		id := store.NewID()
		e.exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title,
			created_at, updated_at, suffix) VALUES (?, ?, ?, ?, ?, 'Song', 'song', 0, 0, 'mp3')`,
			id, lib.ID, rel, fi.ModTime().Unix(), fi.Size())
		return id
	}
}

func (e *resolveEnv) groupsFound(scope store.DuplicateScope) [][]string {
	e.t.Helper()
	if _, err := e.job.find(e.ctx, scope); err != nil {
		e.t.Fatal(err)
	}
	list, err := e.st.Duplicates(e.ctx, store.DuplicateFilter{Limit: 100})
	if err != nil {
		e.t.Fatal(err)
	}
	var out [][]string
	for _, g := range list.Groups {
		var ids []string
		for _, s := range g.Songs {
			ids = append(ids, s.ID)
		}
		slices.Sort(ids)
		out = append(out, ids)
	}
	return out
}

func TestASearchWithinEachLibraryLeavesCopiesAcrossThemAlone(t *testing.T) {
	e := newResolveEnv(t)
	other, addOther := e.otherLibrary()
	here := e.add("A/Song.mp3", "")
	there := addOther("A/Song.mp3")

	across := e.groupsFound(store.DuplicateScope{})
	if len(across) != 0 {
		t.Errorf("listed though they are kept apart: %v", across)
	}
	e.apart("off")
	across = e.groupsFound(store.DuplicateScope{})
	if len(across) != 1 || !slices.Contains(across[0], here) || !slices.Contains(across[0], there) {
		t.Errorf("across: %v", across)
	}
	if within := e.groupsFound(store.DuplicateScope{Within: true}); len(within) != 0 {
		t.Errorf("within: %v", within)
	}
	if only := e.groupsFound(store.DuplicateScope{Libraries: []int64{other}}); len(only) != 0 {
		t.Errorf("only the other library: %v", only)
	}
	_, scope, err := e.st.DuplicateSearchedAt(e.ctx)
	if err != nil || !slices.Equal(scope.Libraries, []int64{other}) || scope.Within {
		t.Errorf("remembered %+v %v", scope, err)
	}
	e.exec(`DELETE FROM library WHERE id = ?`, other)
	// Not "every library": the one picked is gone.
	if _, scope, _ = e.st.DuplicateSearchedAt(e.ctx); len(scope.Libraries) != 0 || scope.All {
		t.Errorf("a deleted library still remembered, or taken for all: %+v", scope)
	}
}

func (e *resolveEnv) apart(v string) {
	e.t.Helper()
	if err := e.st.SetSetting(e.ctx, store.SettingLibrariesApart, v); err != nil {
		e.t.Fatal(err)
	}
}

func TestNoFileGoesForOneOfALibraryKeptApart(t *testing.T) {
	e := newResolveEnv(t)
	_, addOther := e.otherLibrary()
	here, there := e.add("A/Song.mp3", ""), addOther("A/Song.mp3")
	e.apart("off")
	if got := e.groupsFound(store.DuplicateScope{}); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	list, _ := e.st.Duplicates(e.ctx, store.DuplicateFilter{Limit: 1})
	direct := func(f func() error) error { return f() }
	e.apart("on")
	if _, err := e.job.Resolve(e.ctx, list.Groups[0].ID, here, direct); !errors.Is(err, ErrApart) {
		t.Errorf("a group from before: %v", err)
	}
	if _, err := e.job.KeepOneOf(e.ctx, here, there, direct); !errors.Is(err, ErrApart) {
		t.Errorf("one of two: %v", err)
	}
	e.apart("off")
	if _, err := e.job.KeepOneOf(e.ctx, here, there, direct); err != nil {
		t.Errorf("no longer apart: %v", err)
	}
}

func TestASearchOfOneLibraryKeepsEveryFingerprint(t *testing.T) {
	e := newResolveEnv(t)
	other, addOther := e.otherLibrary()
	here := e.add("A/one.mp3", "")
	there := addOther("B/two.mp3")
	fp := &keepingFingerprints{}
	e.job.fp = fp
	if _, err := e.job.find(e.ctx, store.DuplicateScope{Libraries: []int64{other}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(fp.kept, here) || !slices.Contains(fp.kept, there) {
		t.Errorf("kept %v", fp.kept)
	}
}

func TestGroupsAreFilteredByLibrary(t *testing.T) {
	e := newResolveEnv(t)
	other, addOther := e.otherLibrary()
	a, b := e.add("A/x.mp3", ""), e.add("A/y.mp3", "")
	c, d := addOther("A/x.mp3"), addOther("A/z.mp3")
	if err := e.st.ReplaceDuplicates(e.ctx, []store.DuplicateGroup{
		{ID: "mine", Kind: KindTags, Suggested: a, SongIDs: []string{a, b}},
		{ID: "theirs", Kind: KindTags, Suggested: c, SongIDs: []string{c, d}},
	}, store.DuplicateScope{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	list, err := e.st.Duplicates(e.ctx, store.DuplicateFilter{Library: other, Limit: 10})
	if err != nil || list.Total != 1 || list.Groups[0].ID != "theirs" {
		t.Errorf("%+v %v", list, err)
	}
}

func TestASearchWithinEachLibraryStillFindsCopiesInOne(t *testing.T) {
	e := newResolveEnv(t)
	other, addOther := e.otherLibrary()
	first := e.add("A/x.mp3", "")
	second := e.add("C/x.mp3", "")
	// The same bytes as the first: the same file twice in one library.
	if err := os.WriteFile(filepath.Join(e.root, "C/x.mp3"), []byte("A/x.mp3"), 0o644); err != nil {
		t.Fatal(err)
	}
	there := addOther("A/x.mp3")
	theirs := addOther("B/y.mp3")

	within := e.groupsFound(store.DuplicateScope{Within: true})
	want := []string{first, second}
	slices.Sort(want)
	if len(within) != 1 || !slices.Equal(within[0], want) {
		t.Errorf("within: %v, want %v (not %s, %s)", within, want, there, theirs)
	}
	if st := e.job.Status(); st.Part != 2 || st.Parts != 2 {
		t.Errorf("parts %d of %d", st.Part, st.Parts)
	}
	if only := e.groupsFound(store.DuplicateScope{Libraries: []int64{e.lib}}); len(only) != 1 || !slices.Equal(only[0], want) {
		t.Errorf("only this library: %v", only)
	}
	if e.groupsFound(store.DuplicateScope{}); e.job.Status().Parts != 1 {
		t.Errorf("across: %d parts", e.job.Status().Parts)
	}
	_ = other
}

func TestWithinASingleLibraryIsNoChoice(t *testing.T) {
	e := newResolveEnv(t)
	other, _ := e.otherLibrary()
	if err := e.st.ReplaceDuplicates(e.ctx, nil, store.DuplicateScope{Libraries: []int64{other}, Within: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, scope, _ := e.st.DuplicateSearchedAt(e.ctx); scope.Within || scope.All {
		t.Errorf("%+v", scope)
	}
	if err := e.st.ReplaceDuplicates(e.ctx, nil, store.DuplicateScope{Within: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, scope, _ := e.st.DuplicateSearchedAt(e.ctx); !scope.Within || !scope.All {
		t.Errorf("all, within: %+v", scope)
	}
}

// Each state a crash can leave a decision's move in, settled at the start
// without overwriting anything; only a move that could not be undone stays
// in the journal for the next start.
func TestEveryStateACrashLeavesADuplicateInIsSettledAtTheStart(t *testing.T) {
	cases := map[string]struct {
		setup     func(t *testing.T, from, to string)
		fromHolds string // "" for no file
		toHolds   string
		kept      bool
	}{
		"never moved": {
			setup:     func(*testing.T, string, string) {},
			fromHolds: "B/Song.mp3",
		},
		"a new file where it was": {
			setup: func(t *testing.T, from, to string) {
				fsmove.NoReplace(from, to)
				os.WriteFile(from, []byte("new"), 0o644)
			},
			fromHolds: "new", toHolds: "B/Song.mp3",
		},
		"in neither place": {
			setup: func(_ *testing.T, from, _ string) { os.Remove(from) },
		},
		"cannot go back": {
			setup: func(t *testing.T, from, to string) {
				fsmove.NoReplace(from, to)
				os.Chmod(filepath.Dir(from), 0o555)
				t.Cleanup(func() { os.Chmod(filepath.Dir(from), 0o755) })
			},
			toHolds: "B/Song.mp3", kept: true,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if c.kept && os.Geteuid() == 0 {
				t.Skip("root renames out of a read-only folder")
			}
			e := newResolveEnv(t)
			id := e.add("B/Song.mp3", "b")
			from := filepath.Join(e.root, "B/Song.mp3")
			to := filepath.Join(e.root, Folder, "B/Song.mp3")
			if err := e.st.PlanDuplicateMoves(e.ctx, []store.DuplicateMove{{SongID: id, From: from, To: to}}); err != nil {
				t.Fatal(err)
			}
			c.setup(t, from, to)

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
			if v := e.one(`SELECT count(*) FROM duplicate_move`); (v == int64(1)) != c.kept {
				t.Errorf("%v journal rows", v)
			}
		})
	}
}

// A start while the share is not mounted finds a moved duplicate in
// neither place: its move waits for the music, instead of being forgotten
// with the file in the duplicates folder and its history not carried.
func TestAnUnfinishedDecisionWaitsWhileItsMusicIsOutOfReach(t *testing.T) {
	e := newResolveEnv(t)
	e.add("A/Song.flac", "a")
	id := e.add("B/Song.mp3", "b")
	from := filepath.Join(e.root, "B/Song.mp3")
	to := filepath.Join(e.root, Folder, "B/Song.mp3")
	e.st.PlanDuplicateMoves(e.ctx, []store.DuplicateMove{{SongID: id, From: from, To: to}})
	if err := fsmove.NoReplace(from, to); err != nil {
		t.Fatal(err)
	}

	away := e.root + "-away"
	if err := os.Rename(e.root, away); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(e.root, 0o755)
	if err := e.job.Recover(e.ctx); !errors.Is(err, ondisk.ErrOutOfReach) {
		t.Errorf("err = %v", err)
	}
	if v := e.one(`SELECT count(*) FROM duplicate_move`); v != int64(1) {
		t.Fatalf("%v journal rows", v)
	}

	os.Remove(e.root)
	os.Rename(away, e.root)
	if err := e.job.Recover(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(from); err != nil {
		t.Errorf("not back: %v", err)
	}
}

// A WAV another tagger damaged is lossless by its name only.
func TestADamagedCopyIsNotSuggested(t *testing.T) {
	root := t.TempDir()
	write := func(name string, after []byte) store.DuplicateCandidate {
		body := append([]byte("WAVEdata\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"), after...)
		file := append(append([]byte("RIFF"), byte(len(body)), 0, 0, 0), body...)
		if err := os.WriteFile(filepath.Join(root, name), file, 0o644); err != nil {
			t.Fatal(err)
		}
		s := song(name, name, "wav", "A", "Song", 200)
		s.LibraryPath = root
		return s
	}
	mp3 := song("mp3", "a.mp3", "mp3", "A", "Song", 200)
	mp3.LibraryPath = root
	broken, whole := write("broken.wav", bytes.Repeat([]byte{0xC4}, 40)), write("whole.wav", nil)

	if got := ids(found(t, []store.DuplicateCandidate{broken, mp3, whole}, nil)[0]); got[0] != "whole.wav" {
		t.Errorf("%v", got)
	}
	if got := ids(found(t, []store.DuplicateCandidate{broken, mp3}, nil)[0]); got[0] != "mp3" {
		t.Errorf("%v", got)
	}
	if Quality(mp3, broken) != 1 || Quality(broken, mp3) != -1 || Quality(whole, mp3) != 1 {
		t.Error("the quality of a damaged file")
	}
}

func TestBeforeTheFirstSearchEveryLibraryIsTaken(t *testing.T) {
	e := newResolveEnv(t)
	if at, scope, err := e.st.DuplicateSearchedAt(e.ctx); err != nil || !at.IsZero() || !scope.All {
		t.Errorf("%v %+v %v", at, scope, err)
	}
}

// Two copies in one library are listed only by a new search where the last one
// has them together with one of another library.
func TestDuplicatesHiddenWithThoseOfAnotherLibraryAreKnown(t *testing.T) {
	e := newResolveEnv(t)
	_, addOther := e.otherLibrary()
	a, b, there := e.add("A/x.mp3", ""), e.add("B/x.mp3", ""), addOther("A/x.mp3")
	hidden := func(want bool, songs ...string) {
		t.Helper()
		if err := e.st.ReplaceDuplicates(e.ctx, []store.DuplicateGroup{{ID: "g", Kind: KindTags, Suggested: songs[0], SongIDs: songs}},
			store.DuplicateScope{}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if got, err := e.st.HiddenDuplicates(e.ctx); err != nil || got != want {
			t.Errorf("%v: %v %v", songs, got, err)
		}
	}
	hidden(true, a, b, there)
	hidden(false, a, there)
	hidden(false, a, b)
	e.apart("off")
	hidden(false, a, b, there)
}
