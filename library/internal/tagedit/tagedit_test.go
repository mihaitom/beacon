package tagedit

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"

	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

type memJournal struct {
	mu      sync.Mutex
	next    int64
	entries map[int64]tagwrite.JournalEntry
	doneErr error
}

func newJournal() *memJournal { return &memJournal{entries: map[int64]tagwrite.JournalEntry{}} }

func (j *memJournal) Begin(_ context.Context, e tagwrite.JournalEntry) (int64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.next++
	e.ID = j.next
	j.entries[e.ID] = e
	return e.ID, nil
}

func (j *memJournal) Done(ctx context.Context, id int64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := errors.Join(ctx.Err(), j.doneErr); err != nil {
		return err
	}
	delete(j.entries, id)
	return nil
}

func (j *memJournal) Settled(_ context.Context, id int64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	e := j.entries[id]
	e.Settled = true
	j.entries[id] = e
	return nil
}

func (j *memJournal) Pending(context.Context) ([]tagwrite.JournalEntry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Collect(maps.Values(j.entries)), nil
}

// formats are the kinds of files written, each made by an encoder other
// than TagLib, so the tags are as somebody else leaves them.
var formats = []struct {
	name, file string
	args       []string
}{
	{"mp3", "a.mp3", nil},
	{"mp3 with ID3v2.3", "a.mp3", []string{"-id3v2_version", "3"}},
	{"mp3 without a tag", "a.mp3", []string{"-write_id3v2", "0", "-map_metadata", "-1"}},
	{"mp3 with an ID3v1 tag", "a.mp3", []string{"-write_id3v1", "1"}},
	{"flac", "a.flac", nil},
	{"m4a", "a.m4a", []string{"-c:a", "aac"}},
	{"m4a with the index first", "a.m4a", []string{"-c:a", "aac", "-movflags", "+faststart"}},
	{"alac", "a.m4a", []string{"-c:a", "alac"}},
	{"opus", "a.opus", nil},
	{"ogg", "a.ogg", nil},
	{"wma", "a.wma", nil},
	{"wav", "a.wav", nil},
	{"aiff", "a.aiff", []string{"-write_id3v2", "1"}},
	{"wavpack", "a.wv", nil},
}

func eachFormat(t *testing.T, f func(t *testing.T, path string)) {
	for _, form := range formats {
		t.Run(form.name, func(t *testing.T) { f(t, encode(t, form.file, form.args...)) })
	}
	t.Run("dsf", func(t *testing.T) { f(t, dsfFile(t)) })
}

func encode(t *testing.T, name string, args ...string) string {
	t.Helper()
	testmusic.Require(t)
	p := filepath.Join(t.TempDir(), name)
	full := append([]string{"-loglevel", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-metadata", "title=Tone", "-metadata", "artist=Someone", "-metadata", "encoded_by=Kept"}, args...)
	if out, err := exec.Command("ffmpeg", append(full, p)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	return p
}

func expectOf(t *testing.T, path string) tagwrite.Expect {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return tagwrite.Expect{ModTime: fi.ModTime(), Size: fi.Size()}
}

func prepare(t *testing.T, j tagwrite.Journal, path string, e Edit) *Prepared {
	t.Helper()
	p, err := Prepare(context.Background(), j, path, expectOf(t, path), e, Options{})
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	return p
}

// write prepares and commits, and checks nothing is left behind.
func write(t *testing.T, path string, e Edit) *Prepared {
	t.Helper()
	j := newJournal()
	p := prepare(t, j, path, e)
	res, err := p.Commit(context.Background())
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if now := expectOf(t, path); !now.ModTime.Equal(res.ModTime) || now.Size != res.Size {
		t.Errorf("the result says %v %d, the file %v %d", res.ModTime, res.Size, now.ModTime, now.Size)
	}
	if res.Written != p.Changed {
		t.Errorf("written = %v, changed = %v", res.Written, p.Changed)
	}
	wantAlone(t, j, path)
	return p
}

func wantAlone(t *testing.T, j *memJournal, path string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Errorf("the folder holds %v", entries)
	}
	if len(j.entries) != 0 {
		t.Errorf("%d journal entries left", len(j.entries))
	}
}

func read(t *testing.T, path string) File {
	t.Helper()
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// audioOf is the audio as ffmpeg hands it on, without decoding: a second
// opinion beside the package's own.
func audioOf(t *testing.T, path string) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-i", path, "-map", "0:a", "-c", "copy", "-f", "md5", "-")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || stderr.Len() > 0 {
		t.Fatalf("ffmpeg: %v: %s", err, stderr.Bytes())
	}
	return string(out)
}

func picJPEG(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, side, side)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func picPNG(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func everyField(path string) map[string][]string {
	f := map[string][]string{
		"title": {"Tïtle / 標題"}, "artist": {"A feat. B"}, "artists": {"A", "B"}, "album": {"Album"},
		"albumartist": {"A & C"}, "albumartists": {"A", "C"}, "track": {"3"}, "tracktotal": {"12"},
		"disc": {"1"}, "disctotal": {"2"}, "discsubtitle": {"Side"}, "date": {"1999-04-05"},
		"originaldate": {"1998-02-03"}, "genre": {"Rock", "Dream Pop"}, "titlesort": {"Title, T"},
		"artistsort": {"A, Sorted"}, "albumsort": {"Album, An"}, "albumartistsort": {"AA, Sorted"},
		"label": {"One", "Two"}, "isrc": {"DEA000000001", "DEA000000002"}, "comment": {"two\nlines; a=b\ttab"},
		"albumversion": {"deluxe"}, "releasetype": {"album", "live"}, "compilation": {"1"}, "media": {"CD"},
		"catalognumber": {"C-1"}, "barcode": {"0123456789012"}, "releasecountry": {"DE"},
		"releasestatus": {"official"}, "mb_recording": {"11111111-1111-1111-1111-111111111111"},
		"mb_releasetrack": {"22222222-2222-2222-2222-222222222222"}, "mb_release": {"33333333-3333-3333-3333-333333333333"},
		"mb_releasegroup": {"44444444-4444-4444-4444-444444444444"},
		"mb_artist":       {"55555555-5555-5555-5555-555555555555", "66666666-6666-6666-6666-666666666666"},
		"mb_albumartist":  {"55555555-5555-5555-5555-555555555555", "77777777-7777-7777-7777-777777777777"},
	}
	if filepath.Ext(path) == ".wma" {
		for _, name := range []string{"albumartists", "compilation", "albumversion"} {
			delete(f, name)
		}
		for name, v := range f {
			f[name] = v[:1]
		}
	}
	return f
}

func TestEveryFieldLandsAndGoesBack(t *testing.T) {
	eachFormat(t, func(t *testing.T, path string) {
		original := read(t, path)
		audio := audioOf(t, path)
		want := everyField(path)
		cover := picJPEG(t, 40)

		p := write(t, path, Edit{Fields: want, Cover: &Cover{Data: cover}})
		got := read(t, path)
		if !reflect.DeepEqual(got.Fields, want) {
			for name := range want {
				if !slices.Equal(got.Fields[name], want[name]) {
					t.Errorf("%s = %q, want %q", name, got.Fields[name], want[name])
				}
			}
		}
		if back, err := FrontCover(path); err != nil || !bytes.Equal(back, cover) {
			t.Errorf("the cover did not come back: %v", err)
		}
		if audioOf(t, path) != audio {
			t.Error("the audio changed")
		}
		for k, v := range original.Tags {
			if _, edited := p.Before[k]; !edited && !slices.Equal(got.Tags[k], v) {
				t.Errorf("%s went from %q to %q", k, v, got.Tags[k])
			}
		}
		wantParsed(t, path, got.Tags)

		// Writing the same again does nothing.
		if again := write(t, path, Edit{Fields: want, Cover: &Cover{Data: cover}}); again.Changed || len(again.After) > 0 {
			t.Errorf("a second write changes %v", again.After)
		}

		// Undone, and done again from what that recorded.
		undo := write(t, path, Edit{Raw: p.Before, Cover: &Cover{Data: p.CoverBefore, Undo: true}})
		if back := read(t, path); !reflect.DeepEqual(back, original) {
			t.Errorf("undone to %v, was %v", back, original)
		}
		write(t, path, Edit{Raw: undo.Before, Cover: &Cover{Data: undo.CoverBefore, Undo: true}})
		if redone := read(t, path); !reflect.DeepEqual(redone, got) {
			t.Errorf("redone to %v, was %v", redone, got)
		}

		// And everything removed.
		none := map[string][]string{}
		for name := range want {
			none[name] = nil
		}
		write(t, path, Edit{Fields: none, Cover: &Cover{}})
		if left := read(t, path); len(left.Fields) > 0 || len(left.Images) > 0 {
			t.Errorf("left %v %v", left.Fields, left.Images)
		}
		if audioOf(t, path) != audio {
			t.Error("the audio changed")
		}
	})
}

// wantParsed checks the library reads everyField as it was meant.
func wantParsed(t *testing.T, path string, raw map[string][]string) {
	t.Helper()
	p := tags.Parse(raw)
	want := map[string][2]any{
		"title": {p.Title, "Tïtle / 標題"}, "artist": {p.DisplayArtist, "A feat. B"},
		"album artist": {p.DisplayAlbumArtist, "A & C"}, "album": {p.Album, "Album"},
		"track": {p.Track, 3}, "disc": {p.Disc, 1}, "disc subtitle": {p.DiscSubtitle, "Side"},
		"date": {p.Date, "1999-04-05"}, "original date": {p.OriginalDate, "1998-02-03"},
		"comment": {p.Comment, "two\nlines; a=b\ttab"}, "recording": {p.MBRecordingID, "11111111-1111-1111-1111-111111111111"},
		"release": {p.MBAlbumID, "33333333-3333-3333-3333-333333333333"},
	}
	if filepath.Ext(path) != ".wma" {
		maps.Copy(want, map[string][2]any{
			"genres":  {strings.Join(p.Genres, "|"), "Rock|Dream Pop"},
			"labels":  {strings.Join(p.Labels, "|"), "One|Two"},
			"types":   {strings.Join(p.ReleaseTypes, "|"), "album|live"},
			"version": {p.AlbumVersion, "deluxe"}, "compilation": {p.Compilation, true},
			"artists":       {p.Artists[1], tags.Credit{Name: "B", MBID: "66666666-6666-6666-6666-666666666666"}},
			"album artists": {p.AlbumArtists[1], tags.Credit{Name: "C", MBID: "77777777-7777-7777-7777-777777777777"}},
		})
	}
	for name, w := range want {
		if w[0] != w[1] {
			t.Errorf("the library reads %s as %v, want %v", name, w[0], w[1])
		}
	}
}

func TestOneChangeLeavesTheRest(t *testing.T) {
	gains := []tagwrite.Field{{Key: tagwrite.TrackGain, Value: "-6.52 dB"}, {Key: tagwrite.TrackPeak, Value: "0.988525"},
		{Key: tagwrite.AlbumGain, Value: "-7.01 dB"}, {Key: tagwrite.AlbumPeak, Value: "1.012207"}, {Key: tagwrite.BPM, Value: "128"}}
	eachFormat(t, func(t *testing.T, path string) {
		write(t, path, Edit{Fields: everyField(path), Cover: &Cover{Data: picPNG(t, 30)}})
		if _, err := tagwrite.Write(context.Background(), newJournal(), path, expectOf(t, path), gains, tagwrite.Options{}); err != nil {
			t.Fatal(err)
		}
		before := read(t, path)
		wmaGains := func() map[string][]string {
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			return tagwrite.ReadASFReplayGain(f)
		}
		gain := wmaGains()

		write(t, path, Edit{Fields: map[string][]string{"title": {"Other"}}})
		after := read(t, path)
		before.Tags["TITLE"], before.Fields["title"] = []string{"Other"}, []string{"Other"}
		if !reflect.DeepEqual(before, after) {
			t.Errorf("got %v, want %v", after, before)
		}
		if len(before.Tags["BPM"]) == 0 {
			t.Error("no BPM to keep")
		}
		if filepath.Ext(path) == ".wma" && (len(gain) == 0 || !reflect.DeepEqual(gain, wmaGains())) {
			t.Errorf("the gain went from %v to %v", gain, wmaGains())
		}
	})
}

func TestNumbersAndTheirTotals(t *testing.T) {
	type tags = map[string][]string
	split := func(p string) bool { return families[filepath.Ext(p)] == vorbis }
	cases := []struct {
		name         string
		before       tags
		edit         tags
		slash, apart tags // what the file holds after: one key, or two
	}{
		{"a number keeps its total", tags{"TRACKNUMBER": {"3/12"}}, tags{"track": {"4"}},
			tags{"TRACKNUMBER": {"4/12"}}, tags{"TRACKNUMBER": {"4"}, "TRACKTOTAL": {"12"}}},
		{"a total keeps its number", tags{"DISCNUMBER": {"1"}}, tags{"disctotal": {"2"}},
			tags{"DISCNUMBER": {"1/2"}}, tags{"DISCNUMBER": {"1"}, "DISCTOTAL": {"2"}}},
		{"the total goes", tags{"TRACKNUMBER": {"3/12"}}, tags{"tracktotal": nil},
			tags{"TRACKNUMBER": {"3"}}, tags{"TRACKNUMBER": {"3"}}},
		{"typed as one", nil, tags{"track": {"5/9"}},
			tags{"TRACKNUMBER": {"5/9"}}, tags{"TRACKNUMBER": {"5"}, "TRACKTOTAL": {"9"}}},
	}
	for _, format := range testmusic.Formats {
		for _, c := range cases {
			t.Run(format+"/"+c.name, func(t *testing.T) {
				path := testmusic.Write(t, t.TempDir(), "a."+format, c.before)
				write(t, path, Edit{Fields: c.edit})
				want := c.slash
				if split(path) {
					want = c.apart
				}
				got := read(t, path).Tags
				for _, k := range []string{"TRACKNUMBER", "TRACKTOTAL", "DISCNUMBER", "DISCTOTAL"} {
					if !slices.Equal(got[k], want[k]) {
						t.Errorf("%s = %q, want %q", k, got[k], want[k])
					}
				}
			})
		}
	}

	t.Run("a total of its own key", func(t *testing.T) {
		for _, format := range []string{"mp3", "flac"} {
			path := testmusic.Write(t, t.TempDir(), "a."+format, tags{"TRACKNUMBER": {"3"}, "TOTALTRACKS": {"12"}})
			if got := read(t, path).Fields["tracktotal"]; !slices.Equal(got, []string{"12"}) {
				t.Errorf("%s: total read as %q", format, got)
			}
			write(t, path, Edit{Fields: tags{"tracktotal": {"13"}}})
			got := read(t, path)
			if !slices.Equal(got.Fields["tracktotal"], []string{"13"}) || slices.Equal(got.Tags["TOTALTRACKS"], []string{"12"}) {
				t.Errorf("%s: %v", format, got.Tags)
			}
		}
	})
	t.Run("a total without a number", func(t *testing.T) {
		for _, format := range testmusic.Formats {
			path := testmusic.Write(t, t.TempDir(), "a."+format, tags{"TRACKNUMBER": {"3/12"}})
			write(t, path, Edit{Fields: tags{"track": nil}})
			got := read(t, path).Fields
			if len(got["track"]) > 0 || !slices.Equal(got["tracktotal"], []string{"12"}) {
				t.Errorf("%s: %v", format, got)
			}
		}
	})
}

// Every key a field is read from has to follow, or the old value stays.
func TestNoOtherNameKeepsTheOldValue(t *testing.T) {
	stale := map[string][]string{
		"ALBUM ARTIST": {"old"}, "ALBUMARTIST": {"old"}, "YEAR": {"1980"}, "ORIGINALYEAR": {"1970"},
		"RELEASECOMMENT": {"old"}, "MUSICBRAINZ_ALBUMCOMMENT": {"old"}, "MUSICBRAINZ ALBUM COMMENT": {"old"},
		"MUSICBRAINZ_ALBUMTYPE": {"ep"},
	}
	for _, format := range append([]string{"wv"}, testmusic.Formats...) {
		t.Run(format, func(t *testing.T) {
			var path string
			if format == "wv" {
				path = encode(t, "a.wv")
				if err := taglib.WriteTags(path, stale, 0); err != nil {
					t.Fatal(err)
				}
			} else {
				path = testmusic.Write(t, t.TempDir(), "a."+format, stale)
			}
			write(t, path, Edit{Fields: map[string][]string{"albumartist": {"new"}, "date": {"1999"}, "originaldate": {"1998"},
				"albumversion": {"new"}, "releasetype": {"album"}}})
			raw := read(t, path).Tags
			p := tags.Parse(raw)
			if p.DisplayAlbumArtist != "new" || p.Year != 1999 || p.OriginalYear != 1998 || p.AlbumVersion != "new" ||
				!slices.Equal(p.ReleaseTypes, []string{"album"}) {
				t.Errorf("read as %+v", p)
			}
			for k, v := range raw {
				if slices.Contains(v, "old") || slices.Contains(v, "ep") {
					t.Errorf("%s still says %q", k, v)
				}
			}
			write(t, path, Edit{Fields: map[string][]string{"date": nil, "originaldate": nil, "albumversion": nil, "releasetype": nil}})
			if p := tags.Parse(read(t, path).Tags); p.Year != 0 || p.OriginalYear != 0 || p.AlbumVersion != "" || len(p.ReleaseTypes) > 0 {
				t.Errorf("after removing: %+v", p)
			}
		})
	}
}

func TestACoverLeavesTheOtherPictures(t *testing.T) {
	back, booklet := picPNG(t, 20), picJPEG(t, 24)
	for _, name := range []string{"a.mp3", "a.flac", "a.opus", "a.ogg", "a.aiff", "a.wav"} {
		t.Run(name, func(t *testing.T) {
			path := encode(t, name)
			taglib.WriteImageOptions(path, back, 0, "Back Cover", "behind", "")
			taglib.WriteImageOptions(path, booklet, 1, "Leaflet Page", "page 1", "")
			before := read(t, path)
			if len(before.Images) != 2 {
				t.Fatalf("made with %v", before.Images)
			}
			if c, err := FrontCover(path); err != nil || c != nil {
				t.Errorf("a front cover among %v (%v)", before.Images, err)
			}
			for _, front := range [][]byte{picJPEG(t, 50), picPNG(t, 60)} {
				p := write(t, path, Edit{Cover: &Cover{Data: front}})
				if !p.CoverChanged || len(p.After) > 0 {
					t.Errorf("changed %v and the cover %v", p.After, p.CoverChanged)
				}
				if got, _ := FrontCover(path); !bytes.Equal(got, front) {
					t.Error("not the new cover")
				}
			}
			p := write(t, path, Edit{Cover: &Cover{}})
			if !bytes.Equal(p.CoverBefore, picPNG(t, 60)) {
				t.Error("the old cover was not handed back")
			}
			after := read(t, path)
			if !reflect.DeepEqual(after, before) {
				t.Errorf("got %v, want %v", after, before)
			}
			for i, want := range [][]byte{back, booklet} {
				if got, _ := taglib.ReadImageOptions(path, i); !bytes.Equal(got, want) {
					t.Errorf("picture %d changed", i)
				}
			}
			if write(t, path, Edit{Cover: &Cover{}}).Changed {
				t.Error("removing no cover changes the file")
			}
		})
	}
}

func TestWhatAFormatCannotHoldIsRefused(t *testing.T) {
	fields := func(name string, v ...string) Edit { return Edit{Fields: map[string][]string{name: v}} }
	raw := func(key string, v ...string) Edit { return Edit{Raw: map[string][]string{key: v}} }
	cover := func(b []byte) Edit { return Edit{Cover: &Cover{Data: b}} }
	big := append(picJPEG(t, 10), make([]byte, 16<<20)...)
	cases := []struct {
		name, file string
		edit       Edit
		field      string
	}{
		{"several genres in WMA", "a.wma", fields("genre", "Rock", "Pop"), "genre"},
		{"a compilation in WMA", "a.wma", fields("compilation", "1"), "compilation"},
		{"a total alone in WMA", "a.wma", fields("tracktotal", "12"), "tracktotal"},
		{"an unknown key in WMA", "a.wma", raw("MADEUP", "x"), "MADEUP"},
		{"a side and number in MP4", "a.m4a", fields("track", "A1"), "track"},
		{"a total too large for MP4", "a.m4a", fields("tracktotal", "70000"), "tracktotal"},
		{"a word for a compilation in MP4", "a.m4a", fields("compilation", "perhaps"), "compilation"},
		{"a genre ID3 has a name for", "a.mp3", fields("genre", "17"), "genre"},
		{"two recordings in ID3", "a.mp3", fields("mb_recording", "a", "b"), "mb_recording"},
		{"two track numbers", "a.flac", fields("track", "1", "2"), "track"},
		{"a zero byte", "a.flac", fields("title", "a\x00b"), "title"},
		{"a vertical tab", "a.mp3", fields("comment", "a\vb"), "comment"},
		{"not UTF-8", "a.flac", fields("title", "a\xffb"), "title"},
		{"a key with a tab", "a.flac", raw("A\tB", "x"), "A\tB"},
		{"a key with an equals sign", "a.flac", raw("A=B", "x"), "A=B"},
		{"a key in small letters", "a.flac", raw("title", "x"), "title"},
		{"a field nobody knows", "a.flac", fields("tittle", "x"), "tittle"},
		{"a GIF", "a.flac", cover([]byte("GIF89a....")), "cover"},
		{"no picture", "a.mp3", cover([]byte("<html>")), "cover"},
		{"a cover over 16 MiB in FLAC", "a.flac", cover(big), "cover"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := encode(t, c.file)
			before, _ := os.ReadFile(path)
			j := newJournal()
			_, err := Prepare(context.Background(), j, path, expectOf(t, path), c.edit, Options{})
			var fe *FieldError
			if !errors.Is(err, ErrField) || !errors.As(err, &fe) || fe.Field != c.field {
				t.Errorf("err = %v, want one about %s", err, c.field)
			}
			if c.edit.Cover == nil {
				if _, err := Result(path, read(t, path).Tags, c.edit); !errors.Is(err, ErrField) {
					t.Errorf("Result says %v", err)
				}
			}
			if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
				t.Error("the file changed")
			}
			wantAlone(t, j, path)
		})
	}

	t.Run("the largest cover a FLAC file holds", func(t *testing.T) {
		path := encode(t, "a.flac")
		jpg := picJPEG(t, 10)
		write(t, path, cover(append(jpg, make([]byte, maxFLACPicture-32-len("image/jpeg")-len(jpg))...)))
		audioOf(t, path)
	})
	t.Run("a front cover another picture would follow", func(t *testing.T) {
		path := encode(t, "a.m4a")
		taglib.WriteImageOptions(path, picJPEG(t, 10), 0, "", "", "")
		taglib.WriteImageOptions(path, picJPEG(t, 20), 1, "", "", "")
		_, err := Prepare(context.Background(), newJournal(), path, expectOf(t, path), Edit{Cover: &Cover{}}, Options{})
		if !errors.Is(err, ErrField) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("one key twice", func(t *testing.T) {
		path := encode(t, "a.flac")
		_, err := Result(path, nil, Edit{Fields: map[string][]string{"title": {"a"}}, Raw: map[string][]string{"TITLE": {"b"}}})
		if err == nil {
			t.Error("taken")
		}
	})
}

func TestResultIsWhatPrepareWrites(t *testing.T) {
	eachFormat(t, func(t *testing.T, path string) {
		e := Edit{Fields: everyField(path)}
		current := read(t, path).Tags
		kept := maps.Clone(current)
		want, err := Result(path, current, e)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(current, kept) {
			t.Error("Result changed the map it was given")
		}
		write(t, path, e)
		if got := read(t, path).Tags; !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

func TestSomebodyElsesChangeStays(t *testing.T) {
	path := encode(t, "a.flac")
	j := newJournal()
	stale := expectOf(t, path)
	p := prepare(t, j, path, Edit{Fields: map[string][]string{"title": {"Ours"}}})
	if err := taglib.WriteTags(path, map[string][]string{"TITLE": {"Theirs"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Commit(context.Background()); !errors.Is(err, tagwrite.ErrChanged) {
		t.Errorf("err = %v", err)
	}
	if got := read(t, path).Fields["title"]; !slices.Equal(got, []string{"Theirs"}) {
		t.Errorf("title = %q", got)
	}
	wantAlone(t, j, path)
	if err := p.Discard(context.Background()); err != nil {
		t.Error(err)
	}
	if _, err := Prepare(context.Background(), j, path, stale, Edit{}, Options{}); !errors.Is(err, tagwrite.ErrChanged) {
		t.Errorf("preparing with an old look at the file: %v", err)
	}
}

func TestGivenUp(t *testing.T) {
	ctx := context.Background()
	path := encode(t, "a.mp3")
	before, _ := os.ReadFile(path)
	j := newJournal()
	p := prepare(t, j, path, Edit{Fields: map[string][]string{"title": {"Other"}}})
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 2 || len(j.entries) != 1 {
		t.Fatalf("prepared as %v with %d entries", entries, len(j.entries))
	}
	for range 2 {
		if err := p.Discard(ctx); err != nil {
			t.Fatal(err)
		}
		wantAlone(t, j, path)
	}
	if _, err := p.Commit(ctx); err == nil {
		t.Error("committed after all")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("the file changed")
	}

	p = prepare(t, j, path, Edit{Fields: map[string][]string{"title": {"Other"}}})
	first, err := p.Commit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Discard(ctx); err != nil {
		t.Error(err)
	}
	if again, err := p.Commit(ctx); err != nil || !reflect.DeepEqual(again, first) {
		t.Errorf("a second commit: %v %v", again, err)
	}
	if got := read(t, path).Fields["title"]; !slices.Equal(got, []string{"Other"}) {
		t.Errorf("title = %q", got)
	}
	wantAlone(t, j, path)
}

// A save cancelled before the swap leaves the file, one whose journal fails
// after it has written it.
func TestInterruptedCommits(t *testing.T) {
	path := encode(t, "a.mp3")
	j := newJournal()
	ctx, cancel := context.WithCancel(context.Background())
	p := prepare(t, j, path, Edit{Fields: map[string][]string{"title": {"Other"}}})
	cancel()
	if _, err := p.Commit(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	wantAlone(t, j, path)

	p = prepare(t, j, path, Edit{Fields: map[string][]string{"title": {"Other"}}})
	j.doneErr = errors.New("database is locked")
	if res, err := p.Commit(context.Background()); err != nil || !res.Written {
		t.Errorf("%v %v", res, err)
	}
	j.doneErr = nil
	if err := tagwrite.Recover(context.Background(), j, nil); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path).Fields["title"]; !slices.Equal(got, []string{"Other"}) {
		t.Errorf("title = %q", got)
	}
	wantAlone(t, j, path)
}

func TestACrashLeavesAWholeFile(t *testing.T) {
	rename := func(t *testing.T, from, to string) {
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	steps := map[string]struct {
		crash func(t *testing.T, path, temp, backup string)
		title string
	}{
		"before the swap":             {func(*testing.T, string, string, string) {}, "Tone"},
		"with the original aside":     {func(t *testing.T, path, _, backup string) { rename(t, path, backup) }, "Tone"},
		"with the backup still there": {func(t *testing.T, path, temp, backup string) { rename(t, path, backup); rename(t, temp, path) }, "Other"},
	}
	for name, step := range steps {
		for _, file := range []string{"a.mp3", "a.flac", "a.m4a"} {
			t.Run(name+"/"+file, func(t *testing.T) {
				path := encode(t, file)
				j := newJournal()
				p := prepare(t, j, path, Edit{Fields: map[string][]string{"title": {"Other"}}})
				temp := p.copy.Name()
				if filepath.Ext(temp) != filepath.Ext(path) || !strings.HasPrefix(filepath.Base(temp), ".beacon-write-") {
					t.Errorf("the copy is called %s", filepath.Base(temp))
				}
				step.crash(t, path, temp, temp+".old")
				if err := tagwrite.Recover(context.Background(), j, nil); err != nil {
					t.Fatal(err)
				}
				wantAlone(t, j, path)
				if got := read(t, path).Fields["title"]; !slices.Equal(got, []string{step.title}) {
					t.Errorf("title = %q, want %s", got, step.title)
				}
			})
		}
	}
}

func TestAFolderNotWritable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may write anywhere")
	}
	path := encode(t, "a.mp3")
	before, _ := os.ReadFile(path)
	j := newJournal()
	p := prepare(t, j, path, Edit{Fields: map[string][]string{"title": {"Other"}}})
	dir := filepath.Dir(path)
	os.Chmod(dir, 0o555)
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if _, err := p.Commit(context.Background()); !errors.Is(err, os.ErrPermission) {
		t.Errorf("err = %v", err)
	}
	if _, err := Prepare(context.Background(), j, path, expectOf(t, path), Edit{Fields: map[string][]string{"title": {"x"}}}, Options{}); !errors.Is(err, os.ErrPermission) {
		t.Errorf("err = %v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("the file changed")
	}
	// The copy could not be cleared away, so the next start has to.
	os.Chmod(dir, 0o755)
	if err := tagwrite.Recover(context.Background(), j, nil); err != nil {
		t.Fatal(err)
	}
	wantAlone(t, j, path)
}

func TestWhatIsNotWrittenAtAll(t *testing.T) {
	ctx, title := context.Background(), Edit{Fields: map[string][]string{"title": {"Other"}}}
	path := encode(t, "a.mp3")

	link := filepath.Join(t.TempDir(), "link.mp3")
	os.Symlink(path, link)
	if _, err := Prepare(ctx, newJournal(), link, expectOf(t, link), title, Options{}); !errors.Is(err, tagwrite.ErrUnsupported) {
		t.Errorf("a symlink: %v", err)
	}
	other := filepath.Join(filepath.Dir(link), "other.mp3")
	if err := os.Link(path, other); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(ctx, newJournal(), path, expectOf(t, path), title, Options{}); !errors.Is(err, tagwrite.ErrHardlinked) {
		t.Errorf("a hardlinked file: %v", err)
	}
	p, err := Prepare(ctx, newJournal(), path, expectOf(t, path), title, Options{Hardlinks: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if a, b := read(t, path).Fields["title"][0], read(t, other).Fields["title"][0]; a != "Other" || b != "Tone" {
		t.Errorf("the file says %s, its other name %s", a, b)
	}

	// Linked between preparing and the swap, by a download client say.
	p = prepare(t, newJournal(), path, Edit{Fields: map[string][]string{"title": {"Third"}}})
	os.Link(path, other+"2")
	if _, err := p.Commit(ctx); !errors.Is(err, tagwrite.ErrHardlinked) {
		t.Errorf("hardlinked meanwhile: %v", err)
	}

	for name, from := range map[string]string{"a.m4a": "a.mp3", "a.mp3": "a.flac", "b.ogg": "a.flac", "a.wav": "a.aiff",
		"a.flac": "a.mp3", "a.wma": "a.mp3", "a.wv": "a.flac", "a.txt": "a.mp3", "a.aac": "a.mp3"} {
		renamed := filepath.Join(t.TempDir(), name)
		b, _ := os.ReadFile(encode(t, from))
		os.WriteFile(renamed, b, 0o644)
		if _, err := Prepare(ctx, newJournal(), renamed, expectOf(t, renamed), title, Options{}); !errors.Is(err, tagwrite.ErrUnsupported) {
			t.Errorf("%s from %s: %v", name, from, err)
		}
	}
	// TagLib writes a file it cannot read any more.
	oga := encode(t, "a.oga", "-c:a", "flac")
	if _, err := Prepare(ctx, newJournal(), oga, expectOf(t, oga), title, Options{}); !errors.Is(err, tagwrite.ErrUnsupported) {
		t.Errorf("FLAC in Ogg: %v", err)
	}
}

func TestAttributesStay(t *testing.T) {
	path := encode(t, "a.flac")
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(path, "user.beacon", []byte("kept"), 0); err != nil {
		t.Skipf("no extended attributes here: %v", err)
	}
	write(t, path, Edit{Fields: map[string][]string{"title": {"Other"}}})
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", fi.Mode())
	}
	b := make([]byte, 16)
	if n, err := unix.Getxattr(path, "user.beacon", b); err != nil || string(b[:n]) != "kept" {
		t.Errorf("attribute %q, %v", b[:max(n, 0)], err)
	}
}

func replaceImage(ctx context.Context, j tagwrite.Journal, path string, expect tagwrite.Expect, data []byte) (tagwrite.Result, error) {
	p, err := PrepareImage(ctx, j, path, expect, Cover{Data: data}, Options{})
	if err != nil {
		return tagwrite.Result{}, err
	}
	return p.Commit(ctx)
}

func TestReplaceImage(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cover.jpg")
	old, new := picJPEG(t, 10), picJPEG(t, 30)
	os.WriteFile(path, old, 0o640)
	j := newJournal()
	res, err := replaceImage(ctx, j, path, expectOf(t, path), new)
	if err != nil || !res.Written {
		t.Fatalf("%v %v", res, err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, new) {
		t.Error("not the new picture")
	}
	if now := expectOf(t, path); now.Size != res.Size || !now.ModTime.Equal(res.ModTime) {
		t.Errorf("result %v, file %v", res, now)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", fi.Mode())
	}
	if res, err := replaceImage(ctx, j, path, expectOf(t, path), new); err != nil || res.Written {
		t.Errorf("the same again: %v %v", res, err)
	}
	if _, err := replaceImage(ctx, j, path, expectOf(t, path), []byte("<html>")); !errors.Is(err, ErrField) {
		t.Errorf("no picture: %v", err)
	}
	if _, err := replaceImage(ctx, j, path, tagwrite.Expect{}, old); !errors.Is(err, tagwrite.ErrChanged) {
		t.Errorf("changed: %v", err)
	}
	wantAlone(t, j, path)
	os.Link(path, filepath.Join(t.TempDir(), "x"))
	if _, err := replaceImage(ctx, j, path, expectOf(t, path), old); !errors.Is(err, tagwrite.ErrHardlinked) {
		t.Errorf("hardlinked: %v", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, new) {
		t.Error("the picture changed")
	}
}

// Pictures that do not say what they are each count as the front cover once
// the one before is gone. APE tags have a place for one front cover only.
func TestAllFrontCoversGoAndComeBack(t *testing.T) {
	first, second, back := picJPEG(t, 20), picPNG(t, 24), picJPEG(t, 28)
	for _, name := range []string{"a.mp3", "a.flac", "a.opus", "a.m4a", "a.aiff", "a.wav", "a.wma"} {
		t.Run(name, func(t *testing.T) {
			path := encode(t, name)
			taglib.WriteImageOptions(path, first, 0, "Front Cover", "", "")
			taglib.WriteImageOptions(path, second, 1, "Other", "some", "")
			mp4 := strings.HasSuffix(name, ".m4a")
			if !mp4 { // where a back cover is none but any picture
				taglib.WriteImageOptions(path, back, 2, "Back Cover", "", "")
			}
			before := pictureSums(t, path)
			front, _ := FrontCover(path)

			p := write(t, path, Edit{Cover: &Cover{All: true}})
			if !bytes.Equal(p.CoverBefore, front) || len(p.CoverMore) != 1 {
				t.Fatalf("handed back %d bytes and %d more", len(p.CoverBefore), len(p.CoverMore))
			}
			if c, _ := FrontCover(path); c != nil {
				t.Error("one is still there")
			}
			if left := pictureSums(t, path); mp4 != (len(left) == 0) {
				t.Errorf("left: %d", len(left))
			}
			write(t, path, Edit{Cover: &Cover{Data: p.CoverBefore, Undo: true, More: p.CoverMore}})
			if got := pictureSums(t, path); !maps.Equal(got, before) {
				t.Errorf("came back as %d of %d", len(got), len(before))
			}
			if c, _ := FrontCover(path); !bytes.Equal(c, front) {
				t.Error("another one is the cover now")
			}
		})
	}
}

func TestAWMAFilesFrontCoversComeBack(t *testing.T) {
	path := encode(t, "a.wma")
	taglib.WriteImageOptions(path, picJPEG(t, 20), 0, "Front Cover", "", "")
	taglib.WriteImageOptions(path, picPNG(t, 24), 1, "Other", "", "")
	before := pictureSums(t, path)
	p := write(t, path, Edit{Cover: &Cover{All: true}})
	write(t, path, Edit{Fields: map[string][]string{"title": {"X"}}, Cover: &Cover{Data: p.CoverBefore, Undo: true, More: p.CoverMore}})
	if got := pictureSums(t, path); len(before) != 2 || !maps.Equal(got, before) {
		t.Errorf("came back as %v, want %v", got, before)
	}
}

func pictureSums(t *testing.T, path string) map[[32]byte]bool {
	t.Helper()
	pictures, err := readPictures(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[[32]byte]bool{}
	for _, p := range pictures {
		out[p.sum] = true
	}
	return out
}
