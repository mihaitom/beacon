package tagwrite

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// oggPages reads every page of a file, each checked against its checksum.
func oggPages(t *testing.T, path string) []oggPage {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	br := bufio.NewReader(f)
	var pages []oggPage
	for {
		p, err := readOggPage(br)
		if errors.Is(err, io.EOF) {
			return pages
		}
		if err != nil {
			t.Fatalf("page %d: %v", len(pages), err)
		}
		pages = append(pages, p)
	}
}

// wellFormed: one stream, numbered without a gap.
func wellFormed(t *testing.T, path string) {
	t.Helper()
	pages := oggPages(t, path)
	for i, p := range pages {
		if p.serial != pages[0].serial || p.seq != uint32(i) {
			t.Fatalf("page %d: serial %x seq %d", i, p.serial, p.seq)
		}
		// A page goes on with a packet exactly when the one before ended
		// in the middle of it.
		goesOn := i > 0 && pages[i-1].segs[len(pages[i-1].segs)-1] == oggMaxSegs
		if (p.flags&oggContinued != 0) != goesOn {
			t.Fatalf("page %d: flags %x", i, p.flags)
		}
	}
}

func TestOggVorbisAndOpusGetTheirValues(t *testing.T) {
	files := map[string]string{
		"vorbis":      encode(t, "a.ogg", "-c:a", "libvorbis"),
		"vorbis .oga": encode(t, "a.oga", "-c:a", "libvorbis"),
		"opus":        encode(t, "a.opus"),
	}
	for name, p := range files {
		t.Run(name, func(t *testing.T) {
			audio := audioOf(t, p)
			res := write(t, newJournal(), p, measured, Options{})
			if !res.Written {
				t.Fatal("not written")
			}
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			wellFormed(t, p)
			tags := readTags(t, p)
			if got := tags["TITLE"]; len(got) != 1 || got[0] != "Tone" {
				t.Errorf("the title went: %q", got)
			}
			if name != "opus" {
				wantTags(t, p, measured)
				return
			}
			// -6.52 dB against -18 LUFS is -11.52 dB against -23, in
			// 1/256 dB; -7.01 dB, -12.01 dB.
			want := map[string]string{"R128_TRACK_GAIN": "-2949", "R128_ALBUM_GAIN": "-3075", "BPM": "128"}
			for k, v := range want {
				if got := tags[k]; len(got) != 1 || got[0] != v {
					t.Errorf("%s = %q, want %s", k, got, v)
				}
			}
			for _, k := range []string{TrackGain, TrackPeak, AlbumGain, AlbumPeak} {
				if len(tags[k]) != 0 {
					t.Errorf("%s written into an Opus file", k)
				}
			}
			if res.Kept == nil {
				t.Error("the peaks, not written, are not reported as kept")
			}
		})
	}
}

func TestAnOpusFileWithReplayGainKeysKeepsThem(t *testing.T) {
	p := encode(t, "a.opus", "-metadata", "REPLAYGAIN_TRACK_GAIN=-1.00 dB")
	write(t, newJournal(), p, measured, Options{Overwrite: true})
	wantTags(t, p, measured)
	if tags := readTags(t, p); len(tags["R128_TRACK_GAIN"]) != 0 {
		t.Error("an R128 gain beside ReplayGain's")
	}
}

func TestAnOpusValueThereIsKeptUnlessOverwriting(t *testing.T) {
	p := encode(t, "a.opus", "-metadata", "R128_TRACK_GAIN=-100")
	write(t, newJournal(), p, []Field{{TrackGain, "-6.52 dB"}}, Options{})
	if got := readTags(t, p)["R128_TRACK_GAIN"]; len(got) != 1 || got[0] != "-100" {
		t.Errorf("overwritten: %q", got)
	}
	write(t, newJournal(), p, []Field{{TrackGain, "-6.52 dB"}}, Options{Overwrite: true})
	if got := readTags(t, p)["R128_TRACK_GAIN"]; len(got) != 1 || got[0] != "-2949" {
		t.Errorf("not overwritten: %q", got)
	}
}

// A comment too large for the old header pages takes more of them; every
// later page is numbered again and still checks.
func TestAnOggCommentOutgrowingItsPagesRenumbersTheRest(t *testing.T) {
	for _, name := range []string{"a.ogg", "a.opus"} {
		args := []string{}
		if name == "a.ogg" {
			args = []string{"-c:a", "libvorbis"}
		}
		p := encode(t, name, args...)
		audio := audioOf(t, p)
		before := len(oggPages(t, p))
		big := []Field{{"LONG", strings.Repeat("x", 3*oggMaxSegs*oggMaxSegs)}, {BPM, "128"}}
		write(t, newJournal(), p, big, Options{})
		after := len(oggPages(t, p))
		if after <= before {
			t.Fatalf("%s: %d pages, then %d", name, before, after)
		}
		wellFormed(t, p)
		if audioOf(t, p) != audio {
			t.Errorf("%s: the audio changed", name)
		}
		if got := readTags(t, p)["LONG"]; len(got) != 1 || len(got[0]) != len(big[0].Value) {
			t.Errorf("%s: the long value did not land", name)
		}

		// Smaller again: fewer pages, as each needs a segment of its own
		// (Vorbis' setup header has enough to keep them).
		write(t, newJournal(), p, []Field{{"LONG", "x"}}, Options{Overwrite: true})
		if n := len(oggPages(t, p)); n > after {
			t.Errorf("%s: %d pages, then %d", name, after, n)
		}
		wellFormed(t, p)
		if audioOf(t, p) != audio {
			t.Errorf("%s: the audio changed", name)
		}
		wantTags(t, p, []Field{{"LONG", "x"}, {BPM, "128"}})
	}
}

func TestASecondOggWriteOfTheSameLengthIsInPlace(t *testing.T) {
	for _, p := range []string{encode(t, "a.ogg", "-c:a", "libvorbis"), encode(t, "a.opus")} {
		write(t, newJournal(), p, measured, Options{})
		before, _ := os.ReadFile(p)
		res := write(t, newJournal(), p, []Field{{TrackGain, "-6.61 dB"}}, Options{Overwrite: true})
		if !res.InPlace {
			t.Errorf("%s: not in place", p)
		}
		after, _ := os.ReadFile(p)
		// The value's digits and the page's checksum.
		if n := changedBytes(before, after); n > 160 {
			t.Errorf("%s: %d bytes changed", p, n)
		}
		wellFormed(t, p)
	}
}

// Opus padding, where there is some, gives way to a longer value, so the
// header keeps its length and the file is written in place.
func TestOpusPaddingMakesRoom(t *testing.T) {
	body := []byte("\x06\x00\x00\x00Beacon\x00\x00\x00\x00")
	rest := append([]byte{1}, make([]byte, 99)...)
	padded := append(append([]byte{}, body...), rest...)
	out, _, _, err := applyVorbis(padded, []Field{{BPM, "128"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	fitted := fitOpusPadding(out, len(padded), rest)
	if len(fitted) != len(padded) {
		t.Fatalf("%d bytes, was %d", len(fitted), len(padded))
	}
	_, entries, kept, err := parseVorbis(fitted)
	if err != nil || len(entries) != 1 || entries[0] != "BPM=128" || kept[0] != 1 {
		t.Errorf("%v %q %v", err, entries, kept)
	}
	// No padding: nothing to give.
	if got := fitOpusPadding(out[:len(out)-len(rest)], len(body), nil); len(got) == len(body) {
		t.Error("shrunk without padding")
	}
}

func TestOtherOggStreamsAreLeftAlone(t *testing.T) {
	p := encode(t, "a.oga", "-c:a", "flac")
	before, _ := os.ReadFile(p)
	_, err := Write(t.Context(), newJournal(), p, expectOf(t, p), measured, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("FLAC in Ogg: %v", err)
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("changed")
	}
}

// Pages keep within 255 segments, however the old ones were filled: a
// first page with one segment before a full one cannot keep its count.
func TestPagesNeverPassTheirSegmentLimit(t *testing.T) {
	old := []oggPage{{segs: make([]byte, 1)}, {segs: make([]byte, oggMaxSegs)}}
	packets := [][]byte{bytes.Repeat([]byte{1}, 300), bytes.Repeat([]byte{2}, 254*oggMaxSegs)}
	pages, err := paginate(packets, old)
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	for i, p := range pages {
		if len(p.segs) > oggMaxSegs || len(p.segs) == 0 {
			t.Errorf("page %d: %d segments", i, len(p.segs))
		}
		data = append(data, p.data...)
	}
	if !bytes.Equal(data, append(append([]byte{}, packets[0]...), packets[1]...)) {
		t.Error("the packets did not survive")
	}
}

// A chained file: the next stream's pages keep their numbers when the
// first one's are moved.
func TestRenumberingLeavesTheNextStreamAlone(t *testing.T) {
	a := encode(t, "a.ogg", "-c:a", "libvorbis")
	b := encode(t, "b.ogg", "-c:a", "libvorbis")
	first, _ := os.ReadFile(a)
	second, _ := os.ReadFile(b)
	if bytes.Equal(first[14:18], second[14:18]) {
		second[14]++ // another serial number, as two encodes nearly always have
		os.WriteFile(b, second, 0o644)
		second = fixCRCs(t, b)
	}
	os.WriteFile(a, append(first, second...), 0o644)

	write(t, newJournal(), a, []Field{{"LONG", strings.Repeat("x", 3*oggMaxSegs*oggMaxSegs)}}, Options{})
	after, _ := os.ReadFile(a)
	if !bytes.HasSuffix(after, second) {
		t.Error("the second stream changed")
	}
}

func fixCRCs(t *testing.T, path string) []byte {
	t.Helper()
	var out []byte
	for _, p := range oggPages2(t, path) {
		out = append(out, p.bytes()...)
	}
	os.WriteFile(path, out, 0o644)
	return out
}

// oggPages2 reads pages without checking their checksums.
func oggPages2(t *testing.T, path string) []oggPage {
	t.Helper()
	b, _ := os.ReadFile(path)
	var pages []oggPage
	for len(b) >= oggHeaderLen {
		n := int(b[26])
		p := oggPage{flags: b[5], granule: binary.LittleEndian.Uint64(b[6:]), serial: binary.LittleEndian.Uint32(b[14:]),
			seq: binary.LittleEndian.Uint32(b[18:]), segs: b[27 : 27+n]}
		size := 0
		for _, s := range p.segs {
			size += int(s)
		}
		p.data = b[27+n : 27+n+size]
		pages = append(pages, p)
		b = b[27+n+size:]
	}
	return pages
}

// An Opus file whose comment header has padding: a write that fits it is
// one in place, and the padding stays padding.
func TestAnOpusFileWithPaddingIsWrittenInPlace(t *testing.T) {
	p := encode(t, "a.opus")
	pages := oggPages(t, p)
	tags := pages[1]
	if !bytes.HasPrefix(tags.data, []byte("OpusTags")) || tags.segs[len(tags.segs)-1] == oggMaxSegs {
		t.Fatal("the comment header is not alone on the second page")
	}
	tags.data = append(append([]byte{}, tags.data...), append([]byte{1}, make([]byte, 199)...)...)
	tags.segs = nil
	for n := len(tags.data); ; n -= oggMaxSegs {
		if n < oggMaxSegs {
			tags.segs = append(tags.segs, byte(n))
			break
		}
		tags.segs = append(tags.segs, oggMaxSegs)
	}
	var b []byte
	for i, pg := range pages {
		if i == 1 {
			pg = tags
		}
		b = append(b, pg.bytes()...)
	}
	os.WriteFile(p, b, 0o644)
	audio := audioOf(t, p)

	if !write(t, newJournal(), p, measured, Options{}).InPlace {
		t.Error("not in place")
	}
	wellFormed(t, p)
	if audioOf(t, p) != audio {
		t.Error("the audio changed")
	}
	after := oggPages(t, p)[1].data
	_, _, rest, err := parseVorbis(after[len("OpusTags"):])
	if err != nil || len(rest) == 0 || rest[0] != 1 {
		t.Errorf("the padding went: %v %d", err, len(rest))
	}
	if got := readTags(t, p)["BPM"]; len(got) != 1 || got[0] != "128" {
		t.Errorf("BPM %q", got)
	}
}
