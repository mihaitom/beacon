package tagwrite

import (
	"bytes"
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"

	"github.com/mihaitom/beacon/library/internal/testmusic"
)

type memJournal struct {
	mu      sync.Mutex
	next    int64
	entries map[int64]JournalEntry
}

func newJournal() *memJournal { return &memJournal{entries: map[int64]JournalEntry{}} }

func (j *memJournal) Begin(_ context.Context, e JournalEntry) (int64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.next++
	e.ID = j.next
	j.entries[e.ID] = e
	return e.ID, nil
}

func (j *memJournal) Done(_ context.Context, id int64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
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

func (j *memJournal) Pending(context.Context) ([]JournalEntry, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []JournalEntry
	for _, e := range j.entries {
		out = append(out, e)
	}
	return out, nil
}

var measured = []Field{
	{TrackGain, "-6.52 dB"}, {TrackPeak, "0.988525"},
	{AlbumGain, "-7.01 dB"}, {AlbumPeak, "1.012207"},
	{BPM, "128"},
}

// encode writes a second of tone with ffmpeg's own tagging, so the tags
// are as an encoder leaves them, not as TagLib would.
func encode(t *testing.T, name string, args ...string) string {
	t.Helper()
	testmusic.Require(t)
	p := filepath.Join(t.TempDir(), name)
	full := append([]string{"-loglevel", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-metadata", "title=Tone", "-metadata", "artist=Someone"}, args...)
	if out, err := exec.Command("ffmpeg", append(full, p)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	return p
}

func expectOf(t *testing.T, path string) Expect {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return Expect{ModTime: fi.ModTime(), Size: fi.Size()}
}

func write(t *testing.T, j Journal, path string, fields []Field, opts Options) Result {
	t.Helper()
	res, err := Write(context.Background(), j, path, expectOf(t, path), fields, opts)
	if err != nil {
		t.Fatalf("write %s: %v", filepath.Base(path), err)
	}
	return res
}

func readTags(t *testing.T, path string) map[string][]string {
	t.Helper()
	tags, err := taglib.ReadTags(path)
	if err != nil {
		t.Fatal(err)
	}
	return tags
}

func wantTags(t *testing.T, path string, fields []Field) {
	t.Helper()
	tags := readTags(t, path)
	for _, f := range fields {
		if got := tags[f.Key]; len(got) != 1 || got[0] != f.Value {
			t.Errorf("%s: %s = %q, want %q", filepath.Base(path), f.Key, got, f.Value)
		}
	}
}

// audioOf is the file's audio as its demuxer hands it on, packet by
// packet, without decoding: a write must leave every byte of it.
func audioOf(t *testing.T, path string) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-i", path, "-map", "0:a", "-c", "copy", "-f", "md5", "-")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, stderr.Bytes())
	}
	return string(out)
}

func TestValuesLandAndTheAudioStays(t *testing.T) {
	files := map[string]string{
		"ID3v2.4": encode(t, "a.mp3"),
		"ID3v2.3": encode(t, "b.mp3", "-id3v2_version", "3"),
		"no tag":  encode(t, "c.mp3", "-write_id3v2", "0", "-map_metadata", "-1"),
		"FLAC":    encode(t, "d.flac"),
	}
	for name, p := range files {
		t.Run(name, func(t *testing.T) {
			before, _ := os.ReadFile(p)
			audio := audioOf(t, p)
			j := newJournal()
			write(t, j, p, measured, Options{})
			wantTags(t, p, measured)
			if got := readTags(t, p)["TITLE"]; name != "no tag" && (len(got) != 1 || got[0] != "Tone") {
				t.Errorf("the title went: %q", got)
			}
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			after, _ := os.ReadFile(p)
			if filepath.Ext(p) == ".mp3" {
				if name != "no tag" && after[3] != before[3] {
					t.Errorf("ID3v2.%d became ID3v2.%d", before[3], after[3])
				}
				if string(after[len(after)-128:len(after)-125]) == "TAG" {
					t.Error("an ID3v1 tag was added")
				}
			}
			if len(j.entries) != 0 {
				t.Errorf("journal left with %d entries", len(j.entries))
			}
		})
	}
}

// The second write finds the room the first one left, and changes only
// the bytes of its values.
func TestASecondWriteFitsInPlace(t *testing.T) {
	for _, p := range []string{encode(t, "a.mp3"), encode(t, "b.mp3", "-id3v2_version", "3"), encode(t, "c.flac")} {
		j := newJournal()
		write(t, j, p, measured, Options{})
		before, _ := os.ReadFile(p)
		ino := inode(t, p)
		again := []Field{{TrackGain, "-6.53 dB"}, {BPM, "127"}}
		res := write(t, j, p, again, Options{Overwrite: true})
		if !res.InPlace || !res.Written {
			t.Errorf("%s: written %v, in place %v", filepath.Base(p), res.Written, res.InPlace)
		}
		after, _ := os.ReadFile(p)
		if n := changedBytes(before, after); n > 256 {
			t.Errorf("%s: %d bytes changed for two values", filepath.Base(p), n)
		}
		if inode(t, p) != ino {
			t.Errorf("%s: written in place, but a new file", filepath.Base(p))
		}
		wantTags(t, p, again)
		if n := len(readTags(t, p)[TrackGain]); n != 1 {
			t.Errorf("%s: %d track gains", filepath.Base(p), n)
		}
	}
}

func inode(t *testing.T, p string) uint64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Stat(p, &st); err != nil {
		t.Fatal(err)
	}
	return st.Ino
}

func TestAValueThereIsKeptUnlessOverwriting(t *testing.T) {
	for _, p := range []string{encode(t, "a.mp3"), encode(t, "b.flac")} {
		j := newJournal()
		write(t, j, p, []Field{{BPM, "100"}}, Options{})
		before := expectOf(t, p)
		res := write(t, j, p, []Field{{BPM, "128"}}, Options{})
		if res.Written || len(res.Kept) != 1 {
			t.Errorf("%s: written %v, kept %v", filepath.Base(p), res.Written, res.Kept)
		}
		if after := expectOf(t, p); !after.ModTime.Equal(before.ModTime) {
			t.Errorf("%s: touched although nothing changed", filepath.Base(p))
		}
		wantTags(t, p, []Field{{BPM, "100"}})

		res = write(t, j, p, []Field{{BPM, "128"}, {TrackGain, "-1.00 dB"}}, Options{})
		if !res.Written || len(res.Kept) != 1 {
			t.Errorf("%s: with one new: written %v, kept %v", filepath.Base(p), res.Written, res.Kept)
		}
		wantTags(t, p, []Field{{BPM, "100"}, {TrackGain, "-1.00 dB"}})
	}
}

// Another tagger's spelling of a key is found, and replaced rather than
// joined by a second one.
func TestAKeySpelledDifferentlyIsReplaced(t *testing.T) {
	mp3 := encode(t, "a.mp3", "-metadata", "replaygain_track_gain=-3.00 dB")
	flac := encode(t, "b.flac", "-metadata", "replaygain_track_gain=-3.00 dB")
	for _, p := range []string{mp3, flac} {
		write(t, newJournal(), p, []Field{{TrackGain, "-6.52 dB"}}, Options{Overwrite: true})
		tags := readTags(t, p)
		if got := tags[TrackGain]; len(got) != 1 || got[0] != "-6.52 dB" {
			t.Errorf("%s: track gain %q", filepath.Base(p), got)
		}
	}
}

func TestAFileChangedSinceItWasReadIsLeftAlone(t *testing.T) {
	p := encode(t, "a.mp3")
	expect := expectOf(t, p)
	expect.Size++
	before, _ := os.ReadFile(p)
	_, err := Write(context.Background(), newJournal(), p, expect, measured, Options{})
	if !errors.Is(err, ErrChanged) {
		t.Errorf("err = %v, want ErrChanged", err)
	}
	if after, _ := os.ReadFile(p); !bytes.Equal(before, after) {
		t.Error("the file was written")
	}
}

func TestAHardlinkedFileIsLeftAloneUnlessAllowed(t *testing.T) {
	p := encode(t, "a.flac")
	if err := os.Link(p, p+".seed"); err != nil {
		t.Skip(err)
	}
	_, err := Write(context.Background(), newJournal(), p, expectOf(t, p), measured, Options{})
	if !errors.Is(err, ErrHardlinked) {
		t.Fatalf("err = %v, want ErrHardlinked", err)
	}
	write(t, newJournal(), p, measured, Options{Hardlinks: true})
	wantTags(t, p, measured)
}

func TestACopyKeepsPermissionsAndExtendedAttributes(t *testing.T) {
	p := encode(t, "a.mp3")
	if err := os.Chmod(p, 0o640); err != nil {
		t.Fatal(err)
	}
	xattr := unix.Setxattr(p, "user.beacon.test", []byte("kept"), 0) == nil
	if res := write(t, newJournal(), p, measured, Options{}); res.InPlace {
		t.Fatal("written in place, the test checks nothing")
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, want 0640", fi.Mode().Perm())
	}
	if xattr {
		buf := make([]byte, 16)
		n, err := unix.Getxattr(p, "user.beacon.test", buf)
		if err != nil || string(buf[:n]) != "kept" {
			t.Errorf("extended attribute: %q, %v", buf[:n], err)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
}

// A FLAC file whose comment and padding have a cover between them: the
// comment moves into the padding's place instead of the cover moving.
func TestAFlacCoverBetweenCommentAndPaddingStaysPut(t *testing.T) {
	p := encode(t, "a.flac")
	cover := make([]byte, 64*1024)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range cover {
		cover[i] = byte(rng.Uint32())
	}
	if err := taglib.WriteImage(p, append([]byte("\x89PNG\r\n\x1a\n"), cover...)); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(p)
	blocks := blockTypes(t, f)
	f.Close()
	if !between(blocks, flacComment, 6, flacPadding) {
		t.Skipf("blocks %v: no cover between comment and padding", blocks)
	}
	before, _ := os.ReadFile(p)
	res := write(t, newJournal(), p, measured, Options{})
	after, _ := os.ReadFile(p)
	if !res.InPlace {
		t.Fatal("not written in place")
	}
	if n := changedBytes(before, after); n > len(cover)/2 {
		t.Errorf("%d bytes changed, the cover is %d", n, len(cover))
	}
	wantTags(t, p, measured)
	if img, err := taglib.ReadImage(p); err != nil || !bytes.Contains(img, cover) {
		t.Errorf("the cover: %v", err)
	}
}

func blockTypes(t *testing.T, f *os.File) []byte {
	t.Helper()
	pos := int64(4)
	var out []byte
	for {
		h := make([]byte, 4)
		if _, err := f.ReadAt(h, pos); err != nil {
			t.Fatal(err)
		}
		out = append(out, h[0]&0x7F)
		pos += 4 + int64(int(h[1])<<16|int(h[2])<<8|int(h[3]))
		if h[0]&0x80 != 0 {
			return out
		}
	}
}

func between(blocks []byte, a, mid, b byte) bool {
	ai, mi, bi := bytes.IndexByte(blocks, a), bytes.IndexByte(blocks, mid), bytes.IndexByte(blocks, b)
	return ai >= 0 && mi > ai && bi > mi
}

func TestTagsItCannotFollowAreLeftAlone(t *testing.T) {
	cases := map[string]func([]byte) []byte{
		"ID3v2.2":        func(b []byte) []byte { b[3] = 2; return b },
		"unsynchronised": func(b []byte) []byte { b[5] |= 0x80; return b },
		"frame past the tag": func(b []byte) []byte {
			b[10+4] = 0x7F // the first frame's size
			return b
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := encode(t, "a.mp3")
			b, _ := os.ReadFile(p)
			b = mutate(b)
			if err := os.WriteFile(p, b, 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Write(context.Background(), newJournal(), p, expectOf(t, p), measured, Options{})
			if !errors.Is(err, ErrUnsupported) {
				t.Errorf("err = %v, want ErrUnsupported", err)
			}
			if after, _ := os.ReadFile(p); !bytes.Equal(after, b) {
				t.Error("the file was written")
			}
		})
	}
}

func TestRecoveryUndoesATornWriteAndKeepsAFinishedOne(t *testing.T) {
	dir := t.TempDir()
	const orig = "0123456789abcdefghij"
	file := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Two runs: "4567" becomes "XYZW", "fghi" becomes "FGHI".
	runs := []Run{
		{Offset: 4, Old: []byte("4567"), New: []byte("XYZW")},
		{Offset: 15, Old: []byte("fghi"), New: []byte("FGHI")},
	}
	cases := map[string]struct{ on, want string }{
		"torn inside a run":    {"0123XY6789abcdefghij", orig},
		"one run of two":       {"0123XYZW89abcdefghij", orig},
		"the other run of two": {"0123456789abcdeFGHIj", orig},
		"finished":             {"0123XYZW89abcdeFGHIj", "0123XYZW89abcdeFGHIj"},
		"not started":          {orig, orig},
		"someone else's since": {"0123QQQQ89abcdefghij", "0123QQQQ89abcdefghij"},
	}
	j := newJournal()
	ctx := context.Background()
	paths := map[string]string{}
	for name, c := range cases {
		paths[name] = file(name+".mp3", c.on)
		j.Begin(ctx, JournalEntry{Path: paths[name], Runs: runs})
	}
	temp := file(".beacon-write-1.tmp", orig)
	j.Begin(ctx, JournalEntry{Path: filepath.Join(dir, "x.mp3"), Temp: temp})

	if err := Recover(ctx, j, nil); err != nil {
		t.Fatal(err)
	}
	for name, c := range cases {
		if got, _ := os.ReadFile(paths[name]); string(got) != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Error("the copy was left")
	}
	if len(j.entries) != 0 {
		t.Errorf("%d entries left", len(j.entries))
	}
}

func TestJournalRunsSurviveEncoding(t *testing.T) {
	runs := []Run{{Offset: 1 << 40, Old: []byte("ab"), New: []byte("cd")}, {Offset: 7, Old: []byte{}, New: []byte{}}}
	got, err := DecodeRuns(EncodeRuns(runs))
	if err != nil || len(got) != 2 || got[0].Offset != 1<<40 || string(got[0].New) != "cd" {
		t.Errorf("%+v, %v", got, err)
	}
	if _, err := DecodeRuns([]byte{1, 2, 3}); err == nil {
		t.Error("a broken entry decoded")
	}
}

func TestUnsupportedFormatsAreNotWritten(t *testing.T) {
	for _, name := range []string{"a.aac", "a.shn", "a.dff", "a.txt"} {
		if Supported(name) {
			t.Errorf("%s: supported", name)
		}
	}
	for _, name := range []string{"A.MP3", "a.flac", "a.ogg", "a.opus", "a.m4a", "a.wv", "a.wav", "a.aiff", "a.dsf", "a.wma"} {
		if !Supported(name) {
			t.Errorf("%s: not supported", name)
		}
	}
}

// A v2.4 extended header is copied along; a v2.3 one is left alone, as
// TagLib cannot read past it.
func TestAnExtendedID3HeaderIsKept(t *testing.T) {
	bare := encode(t, "bare.mp3", "-write_id3v2", "0", "-map_metadata", "-1")
	audio, _ := os.ReadFile(bare)
	build := func(major byte, ext []byte) string {
		title := append([]byte("TIT2\x00\x00\x00\x05\x00\x00\x00"), "Tone"...)
		size := len(ext) + len(title) + 1024
		tag := []byte{'I', 'D', '3', major, 0, 0x40, 0, 0, 0, 0}
		putSyncsafe(tag[6:], size)
		tag = append(tag, ext...)
		tag = append(tag, title...)
		tag = append(tag, make([]byte, 1024)...)
		p := filepath.Join(t.TempDir(), "ext.mp3")
		if err := os.WriteFile(p, append(tag, audio...), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	v4 := build(4, []byte{0, 0, 0, 6, 1, 0})
	wantTags(t, v4, []Field{{"TITLE", "Tone"}})
	if res := write(t, newJournal(), v4, measured, Options{}); !res.InPlace {
		t.Error("v2.4: not written in place")
	}
	wantTags(t, v4, append(measured, Field{"TITLE", "Tone"}))

	v3 := build(3, []byte{0, 0, 0, 6, 0, 0, 0, 0, 4, 0})
	_, err := Write(context.Background(), newJournal(), v3, expectOf(t, v3), measured, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("v2.3: err = %v, want ErrUnsupported", err)
	}
}

// A value replaced in the frame another tagger wrote keeps that frame's
// encoding and terminator, so its length stays and the big frame after it
// does not move.
func TestAReplacedFrameKeepsItsLength(t *testing.T) {
	bare := encode(t, "bare.mp3", "-write_id3v2", "0", "-map_metadata", "-1")
	audio, _ := os.ReadFile(bare)
	big := make([]byte, 64*1024)
	rng := rand.New(rand.NewPCG(3, 4))
	for i := range big {
		big[i] = byte(rng.Uint32())
	}
	frame := func(id string, content []byte) []byte {
		h := make([]byte, 10)
		copy(h, id)
		putSyncsafe(h[4:8], len(content))
		return append(h, content...)
	}
	styles := map[string]textStyle{"UTF-8, terminated": {3, true}, "UTF-16, terminated": {1, true}, "Latin-1": {0, false}}
	for name, st := range styles {
		t.Run(name, func(t *testing.T) {
			txxx := append([]byte{st.enc}, encodeString(st.enc, TrackGain, true)...)
			txxx = append(txxx, encodeString(st.enc, "-4.11 dB", st.terminated)...)
			tbpm := append([]byte{st.enc}, encodeString(st.enc, "120", st.terminated)...)
			var body []byte
			body = append(body, frame("TXXX", txxx)...)
			body = append(body, frame("TBPM", tbpm)...)
			body = append(body, frame("PRIV", append([]byte("beacon\x00"), big...))...)
			body = append(body, make([]byte, 256)...)
			tag := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0}
			putSyncsafe(tag[6:], len(body))
			p := filepath.Join(t.TempDir(), "a.mp3")
			if err := os.WriteFile(p, append(append(tag, body...), audio...), 0o644); err != nil {
				t.Fatal(err)
			}
			wantTags(t, p, []Field{{TrackGain, "-4.11 dB"}, {BPM, "120"}})

			before, _ := os.ReadFile(p)
			again := []Field{{TrackGain, "-6.52 dB"}, {BPM, "128"}}
			if res := write(t, newJournal(), p, again, Options{Overwrite: true}); !res.InPlace {
				t.Error("not written in place")
			}
			after, _ := os.ReadFile(p)
			if n := changedBytes(before, after); n > 64 {
				t.Errorf("%d bytes changed", n)
			}
			wantTags(t, p, again)
		})
	}
}

// A value of a new length before a big frame moves all of it; past
// maxInPlace that goes into a copy instead of the journal.
func TestABigShiftIsWrittenByCopy(t *testing.T) {
	bare := encode(t, "bare.mp3", "-write_id3v2", "0", "-map_metadata", "-1")
	audio, _ := os.ReadFile(bare)
	big := make([]byte, maxInPlace+1024)
	rng := rand.New(rand.NewPCG(5, 6))
	for i := range big {
		big[i] = byte(rng.Uint32())
	}
	tbpm := textFrame("TBPM", "", "82", 4, textStyle{3, true})
	priv := append([]byte("PRIV\x00\x00\x00\x00\x00\x00beacon\x00"), big...)
	putSyncsafe(priv[4:8], len(priv)-10)
	body := append(append(tbpm, priv...), make([]byte, 256)...)
	tag := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0}
	putSyncsafe(tag[6:], len(body))
	p := filepath.Join(t.TempDir(), "a.mp3")
	if err := os.WriteFile(p, append(append(tag, body...), audio...), 0o644); err != nil {
		t.Fatal(err)
	}
	j := newJournal()
	if res := write(t, j, p, []Field{{BPM, "128"}}, Options{Overwrite: true}); res.InPlace {
		t.Error("written in place")
	}
	wantTags(t, p, []Field{{BPM, "128"}})
}

// A planner's edits that overlap or leave the file are refused, not
// written.
func TestEditsOutsideTheFileOrOverlappingAreRefused(t *testing.T) {
	for _, edits := range [][]edit{
		{{off: 0, oldLen: 10}, {off: 5, oldLen: 1}},
		{{off: 95, oldLen: 10}},
		{{off: 10, oldLen: 1}, {off: 0, oldLen: 1}},
	} {
		if err := (plan{edits: edits}).check(100); err == nil {
			t.Errorf("%v: accepted", edits)
		}
	}
	if err := (plan{edits: []edit{{off: 0, oldLen: 10}, {off: 10, oldLen: 90}}}).check(100); err != nil {
		t.Error(err)
	}
}

// A write in place that fails halfway (a full copy-on-write disk, a share
// gone) puts the old bytes back at once, not only at the next start.
func TestAWriteInPlaceThatFailsHalfwayIsUndoneAtOnce(t *testing.T) {
	p := encode(t, "a.flac")
	before, _ := os.ReadFile(p)
	calls := 0
	writeAt = func(f *os.File, b []byte, off int64) (int, error) {
		calls++
		if calls == 1 {
			n, _ := f.WriteAt(b[:len(b)/2], off)
			return n, errors.New("no space left on device")
		}
		return f.WriteAt(b, off)
	}
	t.Cleanup(func() { writeAt = (*os.File).WriteAt })
	j := newJournal()
	if _, err := Write(context.Background(), j, p, expectOf(t, p), measured, Options{}); err == nil {
		t.Fatal("no error")
	}
	if calls < 2 {
		t.Fatal("not written in place, which this does not test")
	}
	if after, _ := os.ReadFile(p); !bytes.Equal(after, before) {
		t.Error("the file is left half written")
	}
	if len(j.entries) != 0 {
		t.Errorf("%d entries left", len(j.entries))
	}
}
