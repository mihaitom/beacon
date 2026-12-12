package tagwrite

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"testing"

	"go.senan.xyz/taglib"
)

// decodes checks the file plays to its end without a single error.
func decodes(t *testing.T, path string) {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", path, "-f", "null", "-").CombinedOutput()
	if err != nil || len(out) > 0 {
		t.Errorf("%s does not decode: %v %s", path, err, out)
	}
}

func topTypes(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fi, _ := f.Stat()
	top, err := topAtoms(io.NewSectionReader(f, 0, fi.Size()))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range top {
		out = append(out, a.typ)
	}
	return out
}

func TestMP4GetsItsValues(t *testing.T) {
	files := map[string]string{
		"AAC, movie box last":   encode(t, "a.m4a", "-c:a", "aac"),
		"AAC, movie box first":  encode(t, "b.m4a", "-c:a", "aac", "-movflags", "+faststart"),
		"ALAC, movie box first": encode(t, "c.m4a", "-c:a", "alac", "-movflags", "+faststart"),
		"audiobook":             encode(t, "d.m4b", "-c:a", "aac", "-f", "mp4"),
	}
	for name, p := range files {
		t.Run(name, func(t *testing.T) {
			audio := audioOf(t, p)
			if !write(t, newJournal(), p, measured, Options{}).Written {
				t.Fatal("not written")
			}
			// Chunk offsets that missed the audio's move would hand on
			// other bytes as packets.
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			decodes(t, p)
			wantTags(t, p, measured)
			if got := readTags(t, p)["TITLE"]; len(got) != 1 || got[0] != "Tone" {
				t.Errorf("the title went: %q", got)
			}

			// The room left makes the next write one in place.
			before, _ := os.ReadFile(p)
			again := []Field{{TrackGain, "-6.61 dB"}, {BPM, "90"}}
			res := write(t, newJournal(), p, again, Options{Overwrite: true})
			if !res.InPlace {
				t.Error("the second write not in place")
			}
			after, _ := os.ReadFile(p)
			if n := changedBytes(before, after); n > 256 {
				t.Errorf("%d bytes changed for two values", n)
			}
			wantTags(t, p, again)
			if audioOf(t, p) != audio {
				t.Error("the audio changed on the second write")
			}
		})
	}
}

// A file TagLib has tagged: iTunes' layout, a meta box with its handler,
// values in its spelling.
func TestMP4TaggedByTagLib(t *testing.T) {
	p := encode(t, "a.m4a", "-c:a", "aac", "-movflags", "+faststart")
	if err := taglib.WriteTags(p, map[string][]string{"TITLE": {"Tagged"}, "REPLAYGAIN_TRACK_GAIN": {"-1.00 dB"}, "BPM": {"60"}}, 0); err != nil {
		t.Fatal(err)
	}
	audio := audioOf(t, p)
	res := write(t, newJournal(), p, measured, Options{})
	if len(res.Kept) != 2 {
		t.Errorf("kept %v", res.Kept)
	}
	tags := readTags(t, p)
	if got := tags[TrackGain]; len(got) != 1 || got[0] != "-1.00 dB" {
		t.Errorf("track gain %q", got)
	}
	if got := tags["TITLE"]; len(got) != 1 || got[0] != "Tagged" {
		t.Errorf("title %q", got)
	}
	wantTags(t, p, []Field{{AlbumGain, "-7.01 dB"}, {AlbumPeak, "1.012207"}, {TrackPeak, "0.988525"}})

	write(t, newJournal(), p, measured, Options{Overwrite: true})
	wantTags(t, p, measured)
	if audioOf(t, p) != audio {
		t.Error("the audio changed")
	}
	decodes(t, p)
}

// A free box right after the movie box gives its room, so the audio stays
// where it is.
func TestAFreeBoxAfterTheMovieBoxGivesWay(t *testing.T) {
	p := encode(t, "a.m4a", "-c:a", "aac", "-movflags", "+faststart")
	b, _ := os.ReadFile(p)
	top := topTypes(t, p)
	if top[1] != "moov" {
		t.Fatalf("boxes %v", top)
	}
	moovLen := int(binary.BigEndian.Uint32(b[findTop(t, b, "moov"):]))
	at := findTop(t, b, "moov") + moovLen
	// 4 KiB of free after moov, and every chunk offset moved along.
	withFree := append(append(append([]byte{}, b[:at]...), freeBox(4096)...), b[at:]...)
	moov, err := shiftChunkOffsets(withFree[findTop(t, b, "moov"):at], int64(at), 4096)
	if err != nil {
		t.Fatal(err)
	}
	copy(withFree[findTop(t, b, "moov"):], moov)
	os.WriteFile(p, withFree, 0o644)
	decodes(t, p)
	audio := audioOf(t, p)
	mdat := bytes.Index(withFree, []byte("mdat"))

	res := write(t, newJournal(), p, measured, Options{})
	if !res.InPlace {
		t.Error("not in place")
	}
	after, _ := os.ReadFile(p)
	if bytes.Index(after, []byte("mdat")) != mdat {
		t.Error("the audio moved")
	}
	if audioOf(t, p) != audio {
		t.Error("the audio changed")
	}
	wantTags(t, p, measured)
}

func findTop(t *testing.T, b []byte, typ string) int {
	t.Helper()
	off := 0
	for off+8 <= len(b) {
		if string(b[off+4:off+8]) == typ {
			return off
		}
		off += int(binary.BigEndian.Uint32(b[off:]))
	}
	t.Fatalf("no %s", typ)
	return 0
}

func TestAnMP4ValueThereIsKeptUnlessOverwriting(t *testing.T) {
	p := encode(t, "a.m4a", "-c:a", "aac")
	write(t, newJournal(), p, []Field{{BPM, "100"}}, Options{})
	res := write(t, newJournal(), p, measured, Options{})
	if len(res.Kept) != 1 || res.Kept[0] != BPM {
		t.Errorf("kept %v", res.Kept)
	}
	wantTags(t, p, []Field{{BPM, "100"}, {TrackGain, "-6.52 dB"}})
	write(t, newJournal(), p, measured, Options{Overwrite: true})
	wantTags(t, p, measured)
	if n := len(readTags(t, p)[TrackGain]); n != 1 {
		t.Errorf("%d track gains", n)
	}
}

func TestChunkOffsetsBeforeTheMovieBoxStay(t *testing.T) {
	stco := []byte{0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 10, 0, 0, 1, 0}
	if err := shiftTable(stco, false, 100, 50); err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(stco[8:]) != 10 || binary.BigEndian.Uint32(stco[12:]) != 256+50 {
		t.Errorf("offsets %v", stco[8:])
	}
	big := []byte{0, 0, 0, 0, 0, 0, 0, 1, 0xFF, 0xFF, 0xFF, 0x00}
	if err := shiftTable(big, false, 0, 0x1000); err == nil {
		t.Error("an offset past 4 GiB")
	}
}

func TestWideChunkOffsetsMoveToo(t *testing.T) {
	co64 := []byte{0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 10, 0, 0, 0, 1, 0, 0, 0, 0}
	if err := shiftTable(co64, true, 100, 50); err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint64(co64[8:]) != 10 || binary.BigEndian.Uint64(co64[16:]) != 1<<32+50 {
		t.Errorf("offsets %v", co64[8:])
	}
}

// The room left by the first write takes a value that was not there
// before.
func TestANewMP4ValueFitsTheRoomLeft(t *testing.T) {
	p := encode(t, "a.m4a", "-c:a", "aac", "-movflags", "+faststart")
	write(t, newJournal(), p, []Field{{TrackGain, "-6.52 dB"}}, Options{})
	if !write(t, newJournal(), p, []Field{{AlbumGain, "-7.01 dB"}, {BPM, "128"}}, Options{}).InPlace {
		t.Error("not in place")
	}
	wantTags(t, p, []Field{{TrackGain, "-6.52 dB"}, {AlbumGain, "-7.01 dB"}, {BPM, "128"}})
	decodes(t, p)
}

func TestAnMP4ItemKeepsItsSpellingAndAnEmptyOneIsFilled(t *testing.T) {
	items := []mp4Atom{freeform("REPLAYGAIN_TRACK_GAIN", "-1.00 dB"), freeform("replaygain_album_gain", "")}
	got, kept, changed, err := applyIlst(items, []Field{{TrackGain, "-6.52 dB"}, {AlbumGain, "-7.01 dB"}}, false)
	if err != nil || !changed || len(kept) != 1 || len(got) != 2 {
		t.Fatalf("%v %v %v %v", got, kept, changed, err)
	}
	if !itemHasValue(got[1]) {
		t.Error("the empty album gain not filled")
	}
	got, _, _, _ = applyIlst(items, []Field{{TrackGain, "-6.52 dB"}}, true)
	if name := freeformName(got[0]); name != "REPLAYGAIN_TRACK_GAIN" || len(got) != 2 {
		t.Errorf("%q, %d items", name, len(got))
	}
}
