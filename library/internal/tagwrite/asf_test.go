package tagwrite

import (
	"encoding/binary"
	"io"
	"os"
	"testing"
)

func asfReplayGain(t *testing.T, p string) map[string][]string {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return ReadASFReplayGain(f)
}

func wantASF(t *testing.T, p string, fields []Field) {
	t.Helper()
	gains := asfReplayGain(t, p)
	tags := readTags(t, p)
	for _, f := range fields {
		got := gains[f.Key]
		if f.Key == BPM {
			got = tags[BPM]
		}
		if len(got) != 1 || got[0] != f.Value {
			t.Errorf("%s = %q, want %q", f.Key, got, f.Value)
		}
	}
}

func TestWMAGetsItsValues(t *testing.T) {
	p := encode(t, "a.wma", "-c:a", "wmav2")
	audio := audioOf(t, p)
	if !write(t, newJournal(), p, measured, Options{}).Written {
		t.Fatal("not written")
	}
	if audioOf(t, p) != audio {
		t.Error("the audio changed")
	}
	decodes(t, p)
	wantASF(t, p, measured)
	if got := readTags(t, p)["TITLE"]; len(got) != 1 || got[0] != "Tone" {
		t.Errorf("the title went: %q", got)
	}
	fileSizeFits(t, p)

	before, _ := os.ReadFile(p)
	again := []Field{{TrackGain, "-6.61 dB"}, {BPM, "127"}}
	if !write(t, newJournal(), p, again, Options{Overwrite: true}).InPlace {
		t.Error("the second write not in place")
	}
	after, _ := os.ReadFile(p)
	if n := changedBytes(before, after); n > 32 {
		t.Errorf("%d bytes changed", n)
	}
	wantASF(t, p, again)
	if audioOf(t, p) != audio {
		t.Error("the audio changed on the second write")
	}

	// Longer: the padding gives way.
	longer := []Field{{TrackGain, "-16.61 dB"}}
	if !write(t, newJournal(), p, longer, Options{Overwrite: true}).InPlace {
		t.Error("a longer value not in place")
	}
	wantASF(t, p, longer)
	fileSizeFits(t, p)
	decodes(t, p)
}

func fileSizeFits(t *testing.T, p string) {
	t.Helper()
	f, _ := os.Open(p)
	defer f.Close()
	fi, _ := f.Stat()
	_, objects, err := readASFHeader(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if o.guid == asfFileProperties {
			if n := binary.LittleEndian.Uint64(o.data[16:]); n != uint64(fi.Size()) {
				t.Errorf("the header says %d bytes, the file has %d", n, fi.Size())
			}
		}
	}
}

func TestAWMAValueKeepsItsSpellingAndIsKeptUnlessOverwriting(t *testing.T) {
	p := encode(t, "a.wma", "-c:a", "wmav2", "-metadata", "REPLAYGAIN_TRACK_GAIN=-1.00 dB")
	res := write(t, newJournal(), p, measured, Options{})
	if len(res.Kept) != 1 || res.Kept[0] != TrackGain {
		t.Errorf("kept %v", res.Kept)
	}
	wantASF(t, p, []Field{{TrackGain, "-1.00 dB"}, {AlbumGain, "-7.01 dB"}})
	write(t, newJournal(), p, measured, Options{Overwrite: true})
	wantASF(t, p, measured)

	f, _ := os.Open(p)
	defer f.Close()
	fi, _ := f.Stat()
	_, objects, _ := readASFHeader(io.NewSectionReader(f, 0, fi.Size()))
	for _, o := range objects {
		if o.guid != asfExtendedContent {
			continue
		}
		ds, _ := parseDescriptors(o.data)
		n := 0
		for _, d := range ds {
			if d.name == "REPLAYGAIN_TRACK_GAIN" {
				n++
			}
			if d.name == "replaygain_track_gain" {
				t.Error("a second spelling")
			}
		}
		if n != 1 {
			t.Errorf("%d track gains", n)
		}
	}
}

// A value in the header extension's metadata objects, which readers take
// besides, leaves the file alone.
func TestAWMAValueInTheMetadataObjectsIsNotContradicted(t *testing.T) {
	name := encodeUTF16LE(asfBPM)
	rec := binary.LittleEndian.AppendUint16(nil, 1) // count
	rec = binary.LittleEndian.AppendUint16(rec, 0)  // reserved / language
	rec = binary.LittleEndian.AppendUint16(rec, 0)  // stream
	rec = binary.LittleEndian.AppendUint16(rec, uint16(len(name)))
	rec = binary.LittleEndian.AppendUint16(rec, 0) // type
	rec = binary.LittleEndian.AppendUint32(rec, 4) // data length
	rec = append(rec, name...)
	rec = append(rec, '9', 0, '9', 0)
	meta := asfObject{guid: asfMetadataLibrary, data: rec}.bytes()
	ext := make([]byte, asfHeaderExtSkip)
	binary.LittleEndian.PutUint32(ext[18:], uint32(len(meta)))
	ext = append(ext, meta...)
	if !elsewhere(ext, map[string]bool{"wm/beatsperminute": true}) {
		t.Error("not found")
	}
	if elsewhere(ext, map[string]bool{"replaygain_track_gain": true}) {
		t.Error("found what is not there")
	}
}
