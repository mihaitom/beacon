package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/scanner"

	"github.com/mihaitom/beacon/library/internal/store"
)

// onePixel is a PNG by its first bytes, which is what is looked at.
const onePixel = "\x89PNG\r\n\x1a\n0000"

// tagBody sets the env's first song's title, waiting for a change still
// being written.
func (e *env) tagBody(title string) string {
	e.t.Helper()
	e.tagsSettled()
	_, out := e.do("POST", "/tagging/read", credentials(admin, adminPw), `{"songs": ["`+e.presentSong()+`"]}`)
	file := out["files"].([]any)[0].(map[string]any)
	body, _ := json.Marshal(map[string]any{"name": "A", "changes": []any{map[string]any{
		"id": file["id"], "revision": file["revision"], "fields": map[string]any{"title": []string{title}}}}})
	return string(body)
}

func (e *env) savedTags(title string) string {
	e.t.Helper()
	code, out := e.do("POST", "/tagging/save", credentials(admin, adminPw), e.tagBody(title))
	if code != http.StatusOK {
		e.t.Fatalf("saving tags: %d %v", code, out)
	}
	e.tagsSettled()
	return out["id"].(string)
}

func (e *env) tagsSettled() {
	e.t.Helper()
	for range 500 {
		running, err := e.store.UnfinishedTagChanges(e.t.Context())
		// The guard is let go a moment after the change has ended.
		if err == nil && len(running) == 0 && e.own.decide(func() error { return nil }) == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("a tag change did not end")
}

func TestASavedTagIsListedAndTakenBack(t *testing.T) {
	e := newEnv(t)
	login := credentials(admin, adminPw)
	id := e.savedTags("New title")
	_, change := e.do("GET", "/tagging/changes/"+id, login, "")
	if change["state"] != "done" || change["undoable"] != true {
		t.Fatalf("the change: %v", change)
	}
	_, listed := e.do("GET", "/tagging/changes/"+id+"/files", login, "")
	field := listed["files"].([]any)[0].(map[string]any)["fields"].([]any)[0].(map[string]any)
	if field["name"] != "title" || field["before"].([]any)[0] != "A/1.mp3" || field["after"].([]any)[0] != "New title" {
		t.Errorf("the field: %v", field)
	}

	code, out := e.do("POST", "/tagging/changes/"+id+"/undo", login, `{}`)
	if code != http.StatusOK {
		t.Fatalf("undo: %d %v", code, out)
	}
	e.tagsSettled()
	_, read := e.do("POST", "/tagging/read", login, `{"songs": ["`+e.presentSong()+`"]}`)
	fields := read["files"].([]any)[0].(map[string]any)["fields"].(map[string]any)
	if fields["title"].([]any)[0] != "A/1.mp3" {
		t.Errorf("after the undo: %v", fields)
	}
	if code, out := e.do("POST", "/tagging/changes/"+id+"/undo", login, `{}`); code != http.StatusConflict || out["error"] != KeyUndone {
		t.Errorf("a second undo: %d %v", code, out)
	}
	if _, list := e.do("GET", "/tagging/changes", login, ""); list["total"] != float64(2) || list["keptDays"] != float64(30) {
		t.Errorf("the list: %v", list)
	}
}

func TestSavingTagsIsRefusedWithAKey(t *testing.T) {
	e := newEnv(t)
	login := credentials(admin, adminPw)
	refused := func(what, body, key string, status int) {
		t.Helper()
		if code, out := e.do("POST", "/tagging/save", login, body); code != status || out["error"] != key {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	refused("the same title", e.tagBody("A/1.mp3"), KeyNothing, http.StatusConflict)
	refused("no songs", `{"changes": []}`, KeyBadBody, http.StatusBadRequest)

	stale := e.tagBody("x")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(e.root+"/A/1.mp3", later, later); err != nil {
		t.Fatal(err)
	}
	refused("a file written since", stale, "changed", http.StatusConflict)

	body := e.tagBody("y")
	e.busy.Store(true)
	refused("while a scan runs", body, KeyBusy, http.StatusConflict)
	e.busy.Store(false)
	refused("a cover nobody sent", strings.Replace(body, `{"changes"`, `{"cover":"`+strings.Repeat("a", 64)+`","changes"`, 1),
		KeyNoCover, http.StatusConflict)
	refused("no list of values as a control character", strings.Replace(body, `"y"`, `"a\u0000b"`, 1), "field", http.StatusConflict)
}

func TestOnlyPicturesAreTakenAsCovers(t *testing.T) {
	e := newEnv(t)
	login := credentials(admin, adminPw)
	if code, out := e.do("POST", "/tagging/covers", login, onePixel); code != http.StatusOK || len(out["id"].(string)) != 64 {
		t.Errorf("a picture: %d %v", code, out)
	}
	if code, out := e.do("POST", "/tagging/covers", login, "<svg/>"); code != http.StatusBadRequest || out["error"] != KeyCover {
		t.Errorf("something else: %d %v", code, out)
	}
}

// Both write into the files, and measuring clears unfinished copies away.
func TestMeasuringAndTaggingKeepOutOfEachOthersWay(t *testing.T) {
	e := newEnv(t)
	if err := e.own.tagGuard(func() error {
		if code, out := e.do("POST", "/measure", credentials(admin, adminPw), `{"loudness": true, "overwrite": true}`); code != http.StatusOK {
			t.Errorf("measuring asked for while tags are written: %d %v", code, out)
		}
		time.Sleep(200 * time.Millisecond)
		if st := e.own.measure.Status(); !st.Running || st.AtFiles {
			t.Errorf("it does not wait: %+v", st)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for e.own.measure.Status().Running {
		time.Sleep(5 * time.Millisecond)
	}
	e.whileMeasuring(func() {
		if err := e.own.tagGuard(func() error { return nil }); !errors.Is(err, scanner.ErrBusy) {
			t.Errorf("tagging while a song is measured: %v", err)
		}
	})
}

func TestAChangeCountsWhatItLeftAlone(t *testing.T) {
	e := newEnv(t)
	c := store.TagChange{ID: store.NewID(), Kind: store.TagUndo, What: store.ChangePaths, CreatedAt: 1}
	lib, _ := strconv.ParseInt(e.musicLibrary(), 10, 64)
	skipped := []string{"song"}
	files := []store.TagChangeFile{{LibraryID: lib, Path: "a"}, {LibraryID: lib, Path: "b", Skipped: skipped}, {LibraryID: lib, Path: "c", Skipped: skipped}}
	if err := errors.Join(e.store.BeginTagChange(t.Context(), c), e.store.PlanTagChange(t.Context(), c.ID, files)); err != nil {
		t.Fatal(err)
	}
	_, out := e.do("GET", "/tagging/changes/"+c.ID, credentials(admin, adminPw), "")
	if out["skipped"] != float64(2) || out["listed"] != float64(3) {
		t.Errorf("%v", out)
	}
}

func TestARunIsListedAsOneAndItsChangesWhenAsked(t *testing.T) {
	e := newEnv(t)
	login := credentials(admin, adminPw)
	for _, id := range []string{"a", "b"} {
		c := store.TagChange{ID: id, Kind: store.TagSave, Name: id, Batch: "run", CreatedAt: 5}
		if err := errors.Join(e.store.BeginTagChange(t.Context(), c), e.store.EndTagChange(t.Context(), id, store.TagDone, "", "")); err != nil {
			t.Fatal(err)
		}
	}
	_, out := e.do("GET", "/tagging/changes", login, "")
	batch, _ := out["changes"].([]any)[0].(map[string]any)["batch"].(map[string]any)
	if out["total"] != 1.0 || batch["run"] != "run" || batch["albums"] != 2.0 {
		t.Errorf("%v", out)
	}
	_, out = e.do("GET", "/tagging/changes?batch=run&kind=save", login, "")
	if changes := out["changes"].([]any); out["total"] != 2.0 || len(changes) != 2 || changes[0].(map[string]any)["batch"] != nil {
		t.Errorf("%v", out)
	}
}

func TestSoundsAreKeptAndToldWithTheTags(t *testing.T) {
	e := newEnv(t)
	login := credentials(admin, adminPw)
	id := e.presentSong()
	read := func() map[string]any {
		_, out := e.do("POST", "/tagging/read", login, `{"songs": ["`+id+`"]}`)
		return out["files"].([]any)[0].(map[string]any)
	}
	file := read()
	if _, there := file["sound"]; there {
		t.Errorf("heard already: %v", file)
	}
	keep := func(sound string) {
		t.Helper()
		body := fmt.Sprintf(`{"songs": [{"id": "gone", "duration": 1, "sound": %s}, {"id": "%s", "duration": %v, "sound": %s}]}`,
			sound, id, file["duration"], sound)
		if code, out := e.do("POST", "/tagging/sounds", login, body); code != http.StatusOK {
			t.Fatalf("%d %v", code, out)
		}
	}
	keep(`{"id": "x", "sure": true, "songs": [{"id": "rec", "title": "Song", "artists": []}]}`)
	sound, _ := read()["sound"].(map[string]any)
	if sound["id"] != "x" || sound["sure"] != true || sound["songs"].([]any)[0].(map[string]any)["title"] != "Song" {
		t.Errorf("%v", sound)
	}
	keep(`{"id": "", "sure": false, "songs": []}`)
	if _, there := read()["sound"]; there {
		t.Error("kept though it is not known any more")
	}
}

func TestWhichEditionsTheLibraryHasBesideTheSongsTagged(t *testing.T) {
	e := newEnv(t)
	login := credentials(admin, adminPw)
	// Two files of one track, another track, one of another edition, and one
	// that is gone.
	for i, tags := range [][]any{{"REL-1", "grp", 1, 0}, {"rel-1", "grp", 1, 0}, {"rel-1", "grp", 2, 0}, {"rel-2", "GRP", 1, 0}, {"rel-2", "grp", 2, 1}} {
		id := fmt.Sprint("song", i)
		if _, err := e.store.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title,
			created_at, updated_at, suffix, album_id, mbz_album_id, mbz_release_group_id, track, missing)
			SELECT ?, library_id, ?, 0, 0, 'Song', 'song', 0, 0, 'mp3', album_id, ?, ?, ?, ? FROM song WHERE id = ?`,
			id, id+".mp3", tags[0], tags[1], tags[2], tags[3], e.presentSong()); err != nil {
			t.Fatal(err)
		}
	}
	there := func(body string) string {
		t.Helper()
		code, out := e.do("POST", "/tagging/editions", login, body)
		if code != http.StatusOK {
			t.Fatalf("%d %v", code, out)
		}
		var got []string
		for _, one := range out["editions"].([]any) {
			edition := one.(map[string]any)
			got = append(got, fmt.Sprintf("%v:%v", edition["release"], edition["songs"]))
		}
		return strings.Join(got, " ")
	}
	for body, want := range map[string]string{
		`{"releases": ["rel-2"]}`:                            "rel-2:1",
		`{"releases": ["Rel-1"]}`:                            "rel-1:2",
		`{"groups": ["grp"]}`:                                "rel-1:2 rel-2:1",
		`{"groups": ["grp"], "without": ["song2", "song3"]}`: "rel-1:1",
		`{"groups": [""], "releases": [""]}`:                 "",
	} {
		if got := there(body); got != want {
			t.Errorf("%s: %q, not %q", body, got, want)
		}
	}
	_, out := e.do("POST", "/tagging/editions/songs", login, `{"release": "Rel-1", "without": ["song0"]}`)
	var got []string
	for _, one := range out["songs"].([]any) {
		song := one.(map[string]any)
		got = append(got, fmt.Sprintf("%v:%v", song["id"], song["track"]))
	}
	if want := "song1:1 song2:2"; strings.Join(got, " ") != want {
		t.Errorf("songs %v, not %s", got, want)
	}

	// An album is never of two libraries: only that of the songs being tagged
	// counts, or the one they are to go to.
	other := e.throwawayLibrary()
	if _, err := e.store.DB().Exec(`UPDATE song SET library_id = ` + other + ` WHERE id = 'song3'`); err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]string{
		`{"groups": ["grp"], "songs": ["song0"]}`:                           "rel-1:2",
		`{"groups": ["grp"], "songs": ["song3"]}`:                           "rel-2:1",
		`{"groups": ["grp"], "songs": ["waits"]}`:                           "rel-1:2 rel-2:1",
		`{"groups": ["grp"], "songs": ["waits"], "library": ` + other + `}`: "rel-2:1",
	} {
		if got := there(body); got != want {
			t.Errorf("%s: %q, not %q", body, got, want)
		}
	}
	for songs, want := range map[string]int{"song0": 3, "song3": 0} {
		if _, out := e.do("POST", "/tagging/editions/songs", login, `{"release": "rel-1", "songs": ["`+songs+`"]}`); len(out["songs"].([]any)) != want {
			t.Errorf("for %s: %v", songs, out)
		}
	}
	_, out = e.do("POST", "/tagging/libraries", login, `{"songs": ["song0", "song3", "waits"]}`)
	if got := out["libraries"].(map[string]any); len(got) != 2 || got["song0"] == got["song3"] {
		t.Errorf("libraries %v", got)
	}
}

func TestWhichOtherFilesOfASongThereAre(t *testing.T) {
	e := newEnv(t)
	for _, one := range []struct {
		id, title, recording string
		duration             float64
		sound, verdict       string
	}{
		{"wrong", "Wrong", "", 200, "snd", "other"},
		{"named", "Harbour", "REC", 206, "", ""},
		{"longer", "Harbour", "rec-2", 210, "", ""},
		{"liar", "Harbour", "rec-3", 200, "else", "other"},
		{"sounding", "Lanterns", "", 199, "snd-4", "same"},
		{"doubtful", "Lanterns", "", 199, "snd-5", "unsure"},
		{"wrong too", "Wrong", "rec-6", 200, "", ""},
		{"replaced", "Lanterns", "", 200, "snd-10", "unsure"},
		// Heard as mostly rec-7, and as rec-8 once by mistake.
		{"twin", "Wrong as well", "rec-9", 200, "snd-7", "other"},
	} {
		filed := `[]`
		heardLong := one.duration
		if one.id == "replaced" {
			heardLong += 60
		}
		if one.id == "twin" {
			filed = `[{"id": "REC-7"}, {"id": "rec-7b"}, {"id": "rec-7"}, {"id": "rec-8"}]`
		}
		_, err := e.store.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title,
			created_at, updated_at, suffix, album_id, mbz_recording_id, duration)
			SELECT ?1, library_id, ?1 || '.mp3', 0, 0, ?2, 'song', 0, 0, 'mp3', album_id, ?3, ?4 FROM song WHERE id = ?5`,
			one.id, one.title, one.recording, one.duration, e.presentSong())
		if err == nil && one.sound != "" {
			_, err = e.store.DB().Exec(`INSERT INTO song_sound (song_id, duration, acoustid, sure, songs, heard_at) VALUES (?, ?, ?, 1, ?, 0)`,
				one.id, heardLong, one.sound, filed)
			if err == nil {
				_, err = e.store.DB().Exec(`INSERT INTO sound_check (song_id, title, artist, artists, recording, duration, verdict, checked_at)
					SELECT id, title, artist, artists, mbz_recording_id, duration, ?, 0 FROM song WHERE id = ?`, one.verdict, one.id)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for song, want := range map[string]string{
		`"acoustid": "", "recordings": ["rec"]`:             "named unsure",
		`"acoustid": "", "recordings": ["rec-2"]`:           "", // another cut
		`"acoustid": "", "recordings": ["rec-3"]`:           "", // it is another song itself
		`"acoustid": "snd-4", "recordings": []`:             "sounding right",
		`"acoustid": "snd-7", "recordings": []`:             "twin wrong",
		`"acoustid": "", "recordings": ["rec-7", "rec-7b"]`: "twin wrong",
		`"acoustid": "", "recordings": ["rec-8"]`:           "",
		`"acoustid": "", "recordings": ["rec-9"]`:           "", // its tags name that, and are wrong
		`"acoustid": "snd", "recordings": ["nothing"]`:      "", // only itself
		`"acoustid": "", "recordings": [""]`:                "",
		`"acoustid": "snd-5", "recordings": []`:             "doubtful unsure",
		`"acoustid": "snd-10", "recordings": []`:            "", // heard before the file was another one
		// Asked about as well, and no better than this one.
		`"acoustid": "", "recordings": ["rec-6"]}, {"id": "wrong too", "duration": 200, "acoustid": "", "recordings": []`: "",
	} {
		code, out := e.do("POST", "/tagging/heard", credentials(admin, adminPw), `{"songs": [{"id": "wrong", "duration": 200, `+song+`}]}`)
		if code != http.StatusOK {
			t.Fatalf("%d %v", code, out)
		}
		got := ""
		if there, ok := out["there"].(map[string]any)["wrong"].(map[string]any); ok {
			files := there["files"].([]any)
			if files[0].(map[string]any)["id"] != "wrong" {
				t.Errorf("%s: the one asked about is not first: %v", song, files)
			}
			for _, f := range files[1:] {
				if f.(map[string]any)["duration"] == 0.0 {
					t.Errorf("%s: no length: %v", song, f)
				}
				got += fmt.Sprint(f.(map[string]any)["id"], " ", f.(map[string]any)["tags"])
			}
		}
		if got != want {
			t.Errorf("%s: %q, not %q", song, got, want)
		}
	}
}

func TestTheBestOfASongsFilesIsNamed(t *testing.T) {
	e := newEnv(t)
	for _, one := range []struct {
		id, recording, suffix, verdict string
		bitrate                        int
	}{{"wrong", "", "mp3", "other", 256}, {"low", "one", "mp3", "same", 128}, {"high", "one", "mp3", "", 320},
		{"near", "two", "mp3", "same", 250}, {"worse", "three", "ogg", "same", 500}, {"best", "four", "flac", "same", 0}} {
		_, err := e.store.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title,
			created_at, updated_at, suffix, bitrate, album_id, mbz_recording_id, duration)
			SELECT ?1, library_id, ?1 || '.' || ?3, 0, 0, 'Song', 'song', 0, 0, ?3, ?4, album_id, ?2, 200 FROM song WHERE id = ?5`,
			one.id, one.recording, one.suffix, one.bitrate, e.presentSong())
		if err == nil && one.verdict != "" {
			_, err = e.store.DB().Exec(`INSERT INTO sound_check (song_id, title, artist, artists, recording, duration, verdict, checked_at)
				SELECT id, title, artist, artists, mbz_recording_id, duration, ?, 0 FROM song WHERE id = ?`, one.verdict, one.id)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for recording, want := range map[string]string{
		"one":   "high of wrong worse, high, low worse",
		"two":   "near of wrong, near", // about as good, and nothing to write
		"three": "wrong of wrong, worse worse",
		"four":  "best of wrong worse, best",
	} {
		_, out := e.do("POST", "/tagging/heard", credentials(admin, adminPw),
			`{"songs": [{"id": "wrong", "duration": 200, "acoustid": "", "recordings": ["`+recording+`"]}]}`)
		there := out["there"].(map[string]any)["wrong"].(map[string]any)
		var files []string
		for _, f := range there["files"].([]any) {
			one := f.(map[string]any)
			files = append(files, one["id"].(string)+map[bool]string{true: " worse"}[one["worse"].(bool)])
		}
		if got := fmt.Sprint(there["best"], " of ", strings.Join(files, ", ")); got != want {
			t.Errorf("%s: %s, not %s", recording, got, want)
		}
	}
	// Near has the tags of another file, which is much longer.
	for _, q := range []string{
		`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, created_at, updated_at, mbz_recording_id, duration)
			SELECT 'long', library_id, 'long.mp3', 0, 0, 'Song', 'song', 0, 0, 'two', 300 FROM song WHERE id = 'near'`,
		`INSERT INTO sound_rival (song_id, other_id, acoustid, other_acoustid, likeness) VALUES ('near', 'long', '', '', 0.1)`,
		`UPDATE sound_check SET rival_for = 'two' WHERE song_id = 'near'`,
	} {
		if _, err := e.store.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_, out := e.do("POST", "/tagging/heard", credentials(admin, adminPw),
		`{"songs": [{"id": "near", "duration": 200, "acoustid": "", "recordings": ["one"]}]}`)
	var rivals []string
	for _, f := range out["there"].(map[string]any)["near"].(map[string]any)["files"].([]any) {
		if one := f.(map[string]any); one["rival"].(bool) {
			rivals = append(rivals, one["id"].(string))
		}
	}
	if len(rivals) != 1 || rivals[0] != "near" {
		t.Errorf("with the tags of another file: %v", rivals)
	}
}

func TestWhoWouldLoseASongWithItsFileIsSaid(t *testing.T) {
	e := newEnv(t)
	if err := e.store.SetSetting(t.Context(), store.SettingLibrariesApart, "off"); err != nil {
		t.Fatal(err)
	}
	here := e.presentSong()
	first, err := e.store.PresentSongs(t.Context(), []string{here})
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.store.EnsureLibrary(t.Context(), "Second", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ann, err := e.store.CreateUser(t.Context(), "ann", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	for q, args := range map[string][]any{
		`INSERT OR IGNORE INTO user_library (user_id, library_id) VALUES (?, ?)`: {ann.ID, second.ID},
		`DELETE FROM user_library WHERE user_id = ? AND library_id = ?`:          {ann.ID, first[0].LibraryID},
		`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, created_at, updated_at, suffix, mbz_recording_id, duration)
			VALUES ('there', ?, 'there.mp3', 0, 0, 'S', 's', 0, 0, 'mp3', 'rec', 200)`: {second.ID},
	} {
		if _, err := e.store.DB().Exec(q, args...); err != nil {
			t.Fatal(q, err)
		}
	}
	_, out := e.do("POST", "/tagging/heard", credentials(admin, adminPw),
		`{"songs": [{"id": "`+here+`", "duration": 200, "acoustid": "", "recordings": ["rec"]}]}`)
	files := out["there"].(map[string]any)[here].(map[string]any)["files"].([]any)
	losing := func(at int) string { return fmt.Sprint(files[at].(map[string]any)["losing"]) }
	if !strings.Contains(losing(0), "ann") || strings.Contains(losing(1), "ann") {
		t.Errorf("keeping this one %s, the other one %s", losing(0), losing(1))
	}
	if a, b := files[0].(map[string]any)["library"], files[1].(map[string]any)["library"]; a != "Music" || b != "Second" {
		t.Errorf("in %v and %v", a, b)
	}
	if err := e.store.SetSetting(t.Context(), store.SettingLibrariesApart, "on"); err != nil {
		t.Fatal(err)
	}
	if _, out = e.do("POST", "/tagging/heard", credentials(admin, adminPw),
		`{"songs": [{"id": "`+here+`", "duration": 200, "acoustid": "", "recordings": ["rec"]}]}`); len(out["there"].(map[string]any)) != 0 {
		t.Errorf("one of another library though they are kept apart: %v", out)
	}
}

func TestATrackSomebodyChoseIsKept(t *testing.T) {
	e := newEnv(t)
	login := credentials(admin, adminPw)
	song := e.presentSong()
	kept := func() (track string) {
		if err := e.store.DB().QueryRow(`SELECT iif(settled_as = '', '', settled_as ->> 0 || ' ' || (settled_as ->> 2))
			FROM sound_check WHERE song_id = ?`, song).Scan(&track); err != nil {
			t.Fatal(err)
		}
		return track
	}
	for _, q := range []string{
		`DELETE FROM sound_check`,
		`INSERT INTO sound_check (song_id, title, artist, artists, recording, duration, mtime, size, verdict, heard_title, heard_artist, checked_at)
			SELECT id, title, artist, artists, '', duration, mtime, size, 'same', '', '', 1 FROM song`,
	} {
		if _, err := e.store.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	const decided = `{"decided": true, "changes"`
	e.do("POST", "/tagging/save", login, strings.Replace(e.tagBody("One"), `"title"`, `"mb_releasetrack":["XYZ"],"title"`, 1))
	if got := kept(); got != "" {
		t.Errorf("without anybody deciding: %q", got)
	}
	body := strings.Replace(e.tagBody("Two"), `"title"`, `"mb_releasetrack":["ABC"],"title"`, 1)
	if code, out := e.do("POST", "/tagging/save", login, strings.Replace(body, `{"changes"`, decided, 1)); code != http.StatusOK {
		t.Fatalf("saving: %d %v", code, out)
	}
	e.tagsSettled()
	if got := kept(); got != "abc Two" {
		t.Errorf("chosen: %q", got)
	}
	// The one its tags name already, which leaves nothing to write.
	e.tagsSettled()
	if _, err := e.store.DB().Exec(`UPDATE song SET mbz_release_track_id = 'DEF'`); err != nil {
		t.Fatal(err)
	}
	if _, out := e.do("POST", "/tagging/save", login, strings.Replace(e.tagBody("Two"), `{"changes"`, decided, 1)); out["error"] != KeyNothing {
		t.Errorf("the same tags: %v", out)
	}
	if got := kept(); got != "def Two" {
		t.Errorf("chosen again: %q", got)
	}
	// Refused, the file is what it was, and so is the question.
	if _, err := e.store.DB().Exec(`UPDATE sound_check SET settled_as = ''`); err != nil {
		t.Fatal(err)
	}
	stale := regexp.MustCompile(`"revision":"[^"]*"`).ReplaceAllString(e.tagBody("Three"), `"revision":"1-1"`)
	if code, out := e.do("POST", "/tagging/save", login, strings.Replace(stale, `{"changes"`, decided, 1)); code != http.StatusConflict {
		t.Errorf("changed since: %d %v", code, out)
	}
	if got := kept(); got != "" {
		t.Errorf("chosen, but not written: %q", got)
	}
}
