package tagedit

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"

	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

var otherTitle = Edit{Fields: map[string][]string{"title": {"Other"}}}

// mp3With is an MP3 with this tag, and end behind the audio.
func mp3With(t *testing.T, tag []byte, end string) string {
	t.Helper()
	p := encode(t, "a.mp3", "-id3v2_version", "0", "-map_metadata", "-1")
	audio, _ := os.ReadFile(p)
	if err := os.WriteFile(p, append(append(bytes.Clone(tag), audio...), end...), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// framesTagLibDoesNotShow are there to stay.
var framesTagLibDoesNotShow = [][2]string{
	{"POPM", "a@b\x00\xc4\x00\x00\x00\x05"},
	{"PCNT", "\x00\x00\x00\x09"},
	{"PRIV", "owner\x00\x00\x01\x02"},
	{"GEOB", "\x00x/y\x00name\x00what\x00\x01\x02data"},
	{"UFID", "http://other\x00abc"},
	{"WCOM", "http://shop"},
	{"MCDI", "\x01\x02\x03"},
	{"RVA2", "track\x00\x01\xfd\x00\x10\x40\x00"},
	{"PCST", "\x00\x00\x00\x00"},
	{"SYLT", "\x03eng\x02\x01\x00a\x00\x00\x00\x00\x01"},
}

func TestFramesTagLibDoesNotShowStay(t *testing.T) {
	for major, frame := range map[byte]func(id, content string) string{3: frame3, 4: frame4} {
		chapter := "c1\x00" + strings.Repeat("\x00", 8) + strings.Repeat("\xff", 8)
		all := []string{frame("TIT2", "\x00Tone"), frame("COMM", "\x00eng\x00text"), frame("TXXX", "\x00replaygain_track_gain\x00-6.50 dB"),
			frame("CHAP", chapter+frame("TIT2", "\x00One")), frame("CTOC", "toc\x00\x03\x01c1\x00")}
		for _, f := range framesTagLibDoesNotShow {
			all = append(all, frame(f[0], f[1]))
		}
		path := mp3With(t, id3Tag(major, all...), "")
		before := read(t, path)
		write(t, path, otherTitle)
		b, _ := os.ReadFile(path)
		for _, f := range framesTagLibDoesNotShow {
			if !bytes.Contains(b, []byte(frame4(f[0], f[1]))) {
				t.Errorf("ID3v2.%d: %s went", major, f[0])
			}
		}
		if !bytes.Contains(b, []byte(chapter)) || !bytes.Contains(b, []byte("toc\x00\x03\x01c1\x00")) {
			t.Errorf("ID3v2.%d: the chapters went", major)
		}
		got := read(t, path)
		before.Tags["TITLE"], before.Fields["title"] = []string{"Other"}, []string{"Other"}
		if !reflect.DeepEqual(got, before) {
			t.Errorf("ID3v2.%d: got %v, want %v", major, got, before)
		}
		if b[3] != 4 {
			t.Errorf("written as ID3v2.%d, not 2.4", b[3])
		}
	}
}

// The frames id3Shown leaves to the comparison of the tags have to be in it.
func TestFramesTakenAsShownAreShown(t *testing.T) {
	for id := range id3Shown {
		content := "\x03Value"
		switch id {
		case "TYER", "TDAT", "TIME", "TORY", "APIC": // see TestADateInPieces and the covers
			continue
		case "TXXX":
			content = "\x03name\x00Value"
		case "WXXX":
			content = "\x03name\x00Value"
		case "COMM", "USLT":
			content = "\x03eng\x00Value"
		}
		if id[0] == 'W' && id != "WXXX" {
			content = "Value"
		}
		if got := read(t, mp3With(t, id3Tag(4, frame4(id, content)), "")).Tags; len(got) != 1 {
			t.Errorf("%s reads as %v", id, got)
		}
	}
}

func TestADateInPieces(t *testing.T) {
	path := mp3With(t, id3Tag(3, frame3("TYER", "\x001999"), frame3("TDAT", "\x000504"), frame3("TORY", "\x001998"),
		frame3("TRDA", "\x00in spring"), frame3("TSIZ", "\x0012345")), "")
	before := tags.Parse(read(t, path).Tags)
	if before.Date != "1999-04-05" || before.OriginalDate != "1998" {
		t.Fatalf("read as %q and %q", before.Date, before.OriginalDate)
	}
	write(t, path, otherTitle)
	if after := tags.Parse(read(t, path).Tags); after.Date != before.Date || after.OriginalDate != before.OriginalDate {
		t.Errorf("now %q and %q", after.Date, after.OriginalDate)
	}
}

func TestID3TagsLeftAlone(t *testing.T) {
	extended := id3Tag(3, "\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00", frame3("TIT2", "\x00Tone"))
	extended[5] = 0x40
	compressed := frame3("TALB", "abcdefgh") // which TagLib does not show then
	compressed = compressed[:9] + "\x80" + compressed[10:]
	cases := map[string][]byte{
		"ID3v2.3 with an extended header":  extended,
		"an old volume adjustment":         id3Tag(3, frame3("TIT2", "\x00Tone"), frame3("RVAD", "\x00\x10\x00\x01\x00\x02")),
		"a compressed frame":               id3Tag(3, frame3("TIT2", "\x00Tone"), compressed),
		"a credit TagLib has no name for":  id3Tag(4, frame4("TIT2", "\x03Tone"), frame4("TIPL", "\x03producer\x00Bob\x00weird role\x00Al")),
		"a frame longer than the tag":      id3Tag(4, "TIT2\x00\x00\x7f\x7f\x00\x00\x03Tone"),
		"an empty frame before others":     id3Tag(4, frame4("TIT2", "\x03Tone"), frame4("TPE2", ""), frame4("TALB", "\x03Album")),
		"the same in 2.3":                  id3Tag(3, frame3("TIT2", "\x00Tone"), frame3("PRIV", ""), frame3("TALB", "\x00Album")),
		"a second tag":                     append(id3Tag(4, frame4("TIT2", "\x03Tone")), id3Tag(3, frame3("POPM", "a@b\x00\xc4"))...),
		"UTF-16 without its byte order":    id3Tag(3, frame3("TIT2", "\x01T\x00o\x00"), frame3("TALB", "\x00Album")),
		"a comment like that":              id3Tag(3, frame3("COMM", "\x01eng\xff\xfe\x00\x00T\x00")),
		"a version from after this Beacon": id3Tag(5, frame4("TIT2", "\x03Tone")),
	}
	for name, tag := range cases {
		t.Run(name, func(t *testing.T) {
			path := mp3With(t, tag, "")
			before, _ := os.ReadFile(path)
			j := newJournal()
			if _, err := Prepare(context.Background(), j, path, expectOf(t, path), otherTitle, Options{}); !errors.Is(err, tagwrite.ErrUnsupported) {
				t.Errorf("err = %v", err)
			}
			if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
				t.Error("the file changed")
			}
			wantAlone(t, j, path)
		})
	}
}

// People TagLib shows are tags like others: they stay with an edit of
// something else, go with the song they are of, and come back with an undo.
func TestPeopleGoOnlyWhenAskedTo(t *testing.T) {
	did := "\x03arranger\x00Ann\x00producer\x00Bob\x00producer\x00Ann\x00mix\x00Cy"
	played := "\x03drums (drum set)\x00Jim\x00drums (drum set)\x00Karen\x00oboe\x00Earle, Red\x00lead vocals\x00Karen"
	for name, tag := range map[string][]byte{
		"2.4": id3Tag(4, frame4("TIT2", "\x03Tone"), frame4("TIPL", did), frame4("TMCL", played)),
		"2.3": id3Tag(3, frame3("TIT2", "\x00Tone"), frame3("IPLS", "\x00"+did[1:]+"\x00guitar\x00Tony")),
	} {
		t.Run(name, func(t *testing.T) {
			path := mp3With(t, tag, "")
			write(t, path, otherTitle)
			before := read(t, path).Tags
			raw := map[string][]string{}
			for _, key := range OfTheSong(before) {
				raw[key] = nil
			}
			if len(raw) < 4 {
				t.Fatalf("shown are %v", before)
			}
			p := write(t, path, Edit{Raw: raw})
			if after := read(t, path).Tags; len(after) != 1 {
				t.Errorf("left are %v", after)
			}
			write(t, path, Edit{Raw: p.Before})
			if back := read(t, path).Tags; !maps.EqualFunc(back, before, slices.Equal) {
				t.Errorf("back are %v, not %v", back, before)
			}
		})
	}
}

// An MP3's APE tag (what mp3gain writes) is not the one read, and stays.
func TestAnAPETagInAnMP3Stays(t *testing.T) {
	gain, loud := apeText("MP3GAIN_MINMAX", "012,210"), apeText("REPLAYGAIN_TRACK_GAIN", "-3.0 dB")
	path := mp3With(t, id3Tag(4, frame4("TIT2", "\x03Tone")), apeTag(gain, loud))
	write(t, path, otherTitle)
	b, _ := os.ReadFile(path)
	for _, want := range []string{gain, loud} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("%q went", want)
		}
	}
	if got := read(t, path).Fields["title"]; !slices.Equal(got, []string{"Other"}) {
		t.Errorf("title = %q", got)
	}
}

// Its cover goes with the one shown, and all else in it stays.
func TestAnMP3sCoverInAnAPETagIsReplacedToo(t *testing.T) {
	old, other, new := picJPEG(t, 20), picPNG(t, 24), picJPEG(t, 28)
	gain := apeText("MP3GAIN_MINMAX", "012,210")
	for name, inID3 := range map[string][]byte{"only there": nil, "the same in ID3": old, "another in ID3": other} {
		t.Run(name, func(t *testing.T) {
			tag := []string{frame4("TIT2", "\x03Tone")}
			shown := old
			if inID3 != nil {
				shown = inID3
				tag = append(tag, frame4("APIC", "\x00"+imageType(inID3)+"\x00\x03\x00"+string(inID3)))
			}
			path := mp3With(t, id3Tag(4, tag...), apeTag(gain, apeItem("Cover Art (Front)", "cover.jpg\x00"+string(old), 2)))
			has := func(part []byte) bool {
				b, _ := os.ReadFile(path)
				return bytes.Contains(b, part)
			}
			front := func() []byte {
				b, err := FrontCover(path)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			if !bytes.Equal(front(), shown) {
				t.Fatal("made with another cover")
			}
			write(t, path, otherTitle)
			if !has(old) {
				t.Error("a new title took the cover")
			}
			p := write(t, path, Edit{Cover: &Cover{Data: new}})
			if !bytes.Equal(front(), new) || has(old) || !has([]byte(gain)) {
				t.Errorf("new cover: %v, old one left: %v, gain left: %v", bytes.Equal(front(), new), has(old), has([]byte(gain)))
			}
			write(t, path, Edit{Cover: &Cover{Data: p.CoverBefore, Undo: true}})
			if !bytes.Equal(front(), shown) {
				t.Error("an undo did not bring it back")
			}
			write(t, path, Edit{Cover: &Cover{All: true}})
			if front() != nil || !has([]byte(gain)) {
				t.Error("removed, there is still one, or the rest went too")
			}
		})
	}
}

// m4aWith is an M4A with freeform items of these names and values, spelled
// as given; TagLib would write them in capitals.
func m4aWith(t *testing.T, items ...[2]string) string {
	t.Helper()
	path := encode(t, "a.m4a", "-c:a", "aac")
	raw := map[string][]string{}
	for i, it := range items {
		// Placeholders of the same length, unlike each other.
		raw[strings.Repeat(string(rune('A'+i)), len(it[0]))] = []string{it[1]}
	}
	if err := taglib.WriteTags(path, raw, 0); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	for i, it := range items {
		b = bytes.Replace(b, []byte("\x00"+strings.Repeat(string(rune('A'+i)), len(it[0]))+"\x00"), []byte("\x00"+it[0]+"\x00"), 1)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func namesIn(t *testing.T, path string) []string {
	t.Helper()
	places, err := freeformPlaces(path)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range places {
		names = append(names, p.name)
	}
	slices.Sort(names)
	return names
}

func TestMP4NamesKeepTheirSpelling(t *testing.T) {
	path := m4aWith(t, [2]string{"originaldate", "1998"}, [2]string{"iTunSMPB", " 0 0 0"},
		[2]string{"replaygain_track_gain", "-6.50 dB"}, [2]string{"MusicBrainz Album Id", "old"})
	names := namesIn(t, path)
	if want := []string{"MusicBrainz Album Id", "iTunSMPB", "originaldate", "replaygain_track_gain"}; !slices.Equal(names, want) {
		t.Fatalf("made with %q", names)
	}
	write(t, path, otherTitle)
	if got := namesIn(t, path); !slices.Equal(got, names) {
		t.Errorf("now %q", got)
	}
	write(t, path, Edit{Fields: map[string][]string{"originaldate": {"1997-01-02"}, "mb_release": {"new"}}})
	if got := namesIn(t, path); !slices.Equal(got, names) {
		t.Errorf("after an edit of them %q", got)
	}
	if p := tags.Parse(read(t, path).Tags); p.OriginalDate != "1997-01-02" || p.MBAlbumID != "new" || *p.ReplayGain.TrackGain != -6.5 {
		t.Errorf("read as %+v", p)
	}
	write(t, path, Edit{Fields: map[string][]string{"originaldate": nil}})
	if got := namesIn(t, path); slices.Contains(got, "originaldate") || slices.Contains(got, "ORIGINALDATE") {
		t.Errorf("after removing it %q", got)
	}
}

// What a TagLib tagger before this one left of a Picard file.
func TestMP4NamesInTwoSpellings(t *testing.T) {
	path := m4aWith(t, [2]string{"originaldate", "1998"}, [2]string{"ORIGINALDATE", "1999"})
	names := namesIn(t, path)
	write(t, path, otherTitle)
	if got := namesIn(t, path); !slices.Equal(got, names) {
		t.Errorf("now %q", got)
	}
	write(t, path, Edit{Fields: map[string][]string{"originaldate": {"2000"}}})
	if got := read(t, path).Tags["ORIGINALDATE"]; !slices.Equal(got, []string{"2000"}) {
		t.Errorf("reads %q", got)
	}
	if got := namesIn(t, path); len(got) != 1 {
		t.Errorf("still %q", got)
	}
}

func TestMP4ChaptersAndOwnItemsStay(t *testing.T) {
	testmusic.Require(t)
	meta := filepath.Join(t.TempDir(), "meta")
	os.WriteFile(meta, []byte(";FFMETADATA1\ntitle=Book\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=500\ntitle=One\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=500\nEND=1000\ntitle=Two\n"), 0o644)
	path := filepath.Join(t.TempDir(), "a.m4b")
	out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=1", "-i", meta, "-map", "0:a",
		"-map_metadata", "1", "-map_chapters", "1", "-c:a", "aac", "-f", "mp4", "-movflags", "+faststart", path).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	chapters := func() string {
		out, err := exec.Command("ffprobe", "-loglevel", "error", "-show_chapters", path).CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	before := chapters()
	if !strings.Contains(before, "Two") {
		t.Fatalf("made without chapters: %s", before)
	}
	write(t, path, Edit{Fields: everyField(path), Cover: &Cover{Data: picJPEG(t, 200)}})
	if after := chapters(); after != before {
		t.Errorf("the chapters went from %s to %s", before, after)
	}
}

func TestSeveralValuesInWMAKeepTheirOrder(t *testing.T) {
	path := encode(t, "a.wma")
	// TagLib puts the first of them last.
	if err := taglib.WriteTags(path, map[string][]string{"GENRE": {"C", "A", "B"}, "ISRC": {"2", "1"}}, 0); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := taglib.WriteImageOptions(path, picJPEG(t, 10+i), i, "Other", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	before := read(t, path)
	pictures, err := readPictures(path)
	if err != nil || len(before.Fields["genre"]) != 3 || len(pictures) != 3 {
		t.Fatalf("made with %v and %d pictures", before.Tags, len(pictures))
	}
	write(t, path, otherTitle)
	after := read(t, path)
	if !slices.Equal(after.Fields["genre"], before.Fields["genre"]) || !slices.Equal(after.Fields["isrc"], before.Fields["isrc"]) {
		t.Errorf("genre %q isrc %q, were %q %q", after.Fields["genre"], after.Fields["isrc"], before.Fields["genre"], before.Fields["isrc"])
	}
	if got, _ := readPictures(path); !slices.Equal(got, pictures) {
		t.Error("the pictures are in another order")
	}
	// Replaced by one value and put back.
	p := write(t, path, Edit{Fields: map[string][]string{"genre": {"One"}}})
	write(t, path, Edit{Raw: p.Before})
	if got := read(t, path).Fields["genre"]; !slices.Equal(got, before.Fields["genre"]) {
		t.Errorf("put back as %q, was %q", got, before.Fields["genre"])
	}
	if _, err := Prepare(context.Background(), newJournal(), path, expectOf(t, path), Edit{Cover: &Cover{Data: picJPEG(t, 50)}}, Options{}); !errors.Is(err, ErrField) {
		t.Errorf("a cover among several: %v", err)
	}
}

func riffChunkOf(id string, data string) string {
	b := id + string(binary.LittleEndian.AppendUint32(nil, uint32(len(data)))) + data
	if len(data)%2 == 1 {
		b += "\x00"
	}
	return b
}

func wavWith(t *testing.T, chunks string) string {
	t.Helper()
	path := encode(t, "a.wav")
	b, _ := os.ReadFile(path)
	// ffmpeg's own list goes.
	list, data := bytes.Index(b, []byte("LIST")), bytes.Index(b, []byte("data"))
	b = append(append(b[:list:list], b[data:]...), chunks...)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAWAVsOtherChunksStay(t *testing.T) {
	bext := riffChunkOf("bext", "broadcast data, odd")
	info := riffChunkOf("LIST", "INFO"+riffChunkOf("INAM", "Tone\x00")+riffChunkOf("IGNR", "Rock\x00")+riffChunkOf("IXYZ", "own\x00"))
	path := wavWith(t, bext+info)
	if got := read(t, path).Fields; !slices.Equal(got["title"], []string{"Tone"}) {
		t.Fatalf("made with %v", got)
	}
	write(t, path, otherTitle)
	b, _ := os.ReadFile(path)
	if !bytes.Contains(b, []byte(bext)) || !bytes.Contains(b, []byte("IXYZ\x04\x00\x00\x00own\x00")) {
		t.Error("a chunk or an INFO field went")
	}
	if got := read(t, path).Fields; !slices.Equal(got["genre"], []string{"Rock"}) || !slices.Equal(got["title"], []string{"Other"}) {
		t.Errorf("got %v", got)
	}

	// Beside an ID3 tag TagLib does not look at the list, and drops from it
	// what the tag lacks.
	path = wavWith(t, riffChunkOf("LIST", "INFO"+riffChunkOf("IGNR", "Rock\x00"))+riffChunkOf("ID3 ", string(id3Tag(4, frame4("TIT2", "\x03Tone")))))
	if _, err := Prepare(context.Background(), newJournal(), path, expectOf(t, path), otherTitle, Options{}); !errors.Is(err, tagwrite.ErrUnsupported) {
		t.Errorf("err = %v", err)
	}
	write(t, path, Edit{Fields: map[string][]string{"genre": {"Pop"}}})
}

func TestAFLACFilesOtherBlocksStay(t *testing.T) {
	path := encode(t, "a.flac")
	b, _ := os.ReadFile(path)
	block := "\x02\x00\x00\x0aBCONsixsix" // an application's
	at := 4 + 4 + 34
	b = slices.Concat(b[:at], []byte(block), b[at:])
	os.WriteFile(path, b, 0o644)
	write(t, path, Edit{Fields: everyField(path), Cover: &Cover{Data: picPNG(t, 100)}})
	if b, _ := os.ReadFile(path); !bytes.Contains(b, []byte(block)) {
		t.Error("the block went")
	}
}

// A comment past one Ogg page numbers every page after it anew.
func TestAnOggCoverOverSeveralPages(t *testing.T) {
	for _, name := range []string{"a.ogg", "a.opus"} {
		path := encode(t, name)
		audio := audioOf(t, path)
		cover := append(picJPEG(t, 10), bytes.Repeat([]byte("noise"), 60000)...)
		write(t, path, Edit{Cover: &Cover{Data: cover}})
		if got, _ := FrontCover(path); !bytes.Equal(got, cover) || audioOf(t, path) != audio {
			t.Errorf("%s: another cover or other audio", name)
		}
		write(t, path, Edit{Cover: &Cover{}})
		if audioOf(t, path) != audio {
			t.Errorf("%s: other audio", name)
		}
	}
}

// The comparison has to see any damage: one byte of the audio, in every
// format.
func TestTheCheckSeesDamagedAudio(t *testing.T) {
	eachFormat(t, func(t *testing.T, path string) {
		shown := read(t, path).Tags
		before, err := readContent(path, shown)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(path)
		at := len(b) / 2
		b[at] ^= 1
		if ext := filepath.Ext(path); ext == ".ogg" || ext == ".opus" {
			page := bytes.LastIndex(b[:at], []byte("OggS"))
			end := page + bytes.Index(b[page+4:], []byte("OggS")) + 4
			if end < page+4 {
				end = len(b)
			}
			binary.LittleEndian.PutUint32(b[page+22:], 0)
			binary.LittleEndian.PutUint32(b[page+22:], oggCRC(0, b[page:end]))
		}
		damaged := filepath.Join(t.TempDir(), filepath.Base(path))
		os.WriteFile(damaged, b, 0o644)
		after, err := readContent(damaged, shown)
		if err == nil {
			err = before.compare(after)
		}
		if !errors.Is(err, ErrCheck) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestTheCheckSeesOtherTagsAndPictures(t *testing.T) {
	path := encode(t, "a.flac")
	write(t, path, Edit{Cover: &Cover{Data: picJPEG(t, 10)}})
	good := read(t, path).Tags
	pictures, err := readPictures(path)
	if err != nil {
		t.Fatal(err)
	}
	before, err := readContent(path, good)
	if err != nil {
		t.Fatal(err)
	}
	if err := check(path, good, coverPlan{want: pictures}, before, good); err != nil {
		t.Fatal(err)
	}
	other := pictures[0]
	other.sum[0] ^= 1
	described := pictures[0]
	described.Description = "another"
	for name, c := range map[string]struct {
		tags     map[string][]string
		pictures []picture
	}{
		"a value":       {map[string][]string{"TITLE": {"Tune"}, "ARTIST": good["ARTIST"], "ENCODER": good["ENCODER"]}, pictures},
		"a tag less":    {map[string][]string{"TITLE": good["TITLE"]}, pictures},
		"no picture":    {good, nil},
		"other data":    {good, []picture{other}},
		"other caption": {good, []picture{described}},
	} {
		if err := check(path, c.tags, coverPlan{want: c.pictures}, before, good); !errors.Is(err, ErrCheck) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestANewCoverKeepsTheOldOnesCaption(t *testing.T) {
	path := encode(t, "a.mp3")
	if err := taglib.WriteImageOptions(path, picJPEG(t, 10), 0, "Other", "scan", ""); err != nil {
		t.Fatal(err)
	}
	before := read(t, path)
	p := write(t, path, Edit{Cover: &Cover{Data: picJPEG(t, 20)}})
	if got := read(t, path).Images; !reflect.DeepEqual(got, before.Images) {
		t.Errorf("now %v, was %v", got, before.Images)
	}
	write(t, path, Edit{Cover: &Cover{Data: p.CoverBefore}})
	if got, _ := FrontCover(path); !bytes.Equal(got, picJPEG(t, 10)) {
		t.Error("not the old one back")
	}
}
