package tagwrite

import (
	"encoding/binary"
	"errors"
	"os"
	"testing"
)

func TestWavAndAiffGetTheirValues(t *testing.T) {
	files := map[string]string{
		"WAV, INFO list": encode(t, "a.wav", "-metadata", "album=Album", "-metadata", "comment=Hi",
			"-metadata", "date=2001", "-metadata", "track=3", "-metadata", "genre=Rock", "-metadata", "language=de",
			"-metadata", "encoded_by=Someone else", "-metadata", "copyright=C", "-metadata", "title=Café"),
		"WAV, no tags":    encode(t, "b.wav", "-map_metadata", "-1", "-fflags", "+bitexact"),
		"AIFF":            encode(t, "c.aiff"),
		"AIFF, ID3 chunk": encode(t, "d.aif", "-write_id3v2", "1"),
		"AIFF, odd tag":   encode(t, "e.aiff", "-write_id3v2", "1", "-metadata", "title=Odd"),
	}
	for name, p := range files {
		t.Run(name, func(t *testing.T) {
			before := readTags(t, p)
			audio := audioOf(t, p)
			if !write(t, newJournal(), p, measured, Options{}).Written {
				t.Fatal("not written")
			}
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			decodes(t, p)
			wantTags(t, p, measured)
			// What TagLib read before, it still reads.
			after := readTags(t, p)
			for k, v := range before {
				if len(after[k]) != len(v) || after[k][0] != v[0] {
					t.Errorf("%s: %q, then %q", k, v, after[k])
				}
			}
			formSizeFits(t, p)

			b, _ := os.ReadFile(p)
			res := write(t, newJournal(), p, []Field{{TrackGain, "-6.61 dB"}}, Options{Overwrite: true})
			if !res.InPlace {
				t.Error("the second write not in place")
			}
			a, _ := os.ReadFile(p)
			if n := changedBytes(b, a); n > 8 {
				t.Errorf("%d bytes changed", n)
			}
		})
	}
}

func formSizeFits(t *testing.T, p string) {
	t.Helper()
	b, _ := os.ReadFile(p)
	var n uint32
	if string(b[:4]) == "RIFF" {
		n = binary.LittleEndian.Uint32(b[4:])
	} else {
		n = binary.BigEndian.Uint32(b[4:])
	}
	if int(n)+8 != len(b) {
		t.Errorf("the form says %d bytes, the file has %d", n+8, len(b))
	}
}

// A field of the INFO list an ID3 tag could not carry: the file stays as
// it is, rather than the tag hiding it.
func TestAnInfoFieldNoID3FrameCarriesLeavesTheWavAlone(t *testing.T) {
	p := encode(t, "a.wav", "-map_metadata", "-1", "-fflags", "+bitexact")
	b, _ := os.ReadFile(p)
	list := []byte("INFOIXYZ\x04\x00\x00\x00abc\x00")
	chunk := append([]byte("LIST"), binary.LittleEndian.AppendUint32(nil, uint32(len(list)))...)
	b = append(b, append(chunk, list...)...)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	os.WriteFile(p, b, 0o644)

	_, err := Write(t.Context(), newJournal(), p, expectOf(t, p), measured, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("written: %v", err)
	}
	if a, _ := os.ReadFile(p); string(a) != string(b) {
		t.Error("changed")
	}
}

// An ID3 chunk of odd length gets its pad byte, so a chunk after it is
// still found.
func TestAChunkAfterTheTagIsStillFound(t *testing.T) {
	p := encode(t, "a.aiff", "-write_id3v2", "1", "-metadata", "title=Odd")
	b, _ := os.ReadFile(p)
	b = append(b, "ANNO\x00\x00\x00\x03abc\x00"...)
	binary.BigEndian.PutUint32(b[4:], uint32(len(b)-8))
	os.WriteFile(p, b, 0o644)

	write(t, newJournal(), p, []Field{{BPM, "128"}, {TrackGain, "-6.5 dB"}}, Options{})
	b, _ = os.ReadFile(p)
	var ids []string
	for off := 12; off+8 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[off+4:]))
		ids = append(ids, string(b[off:off+4]))
		off += 8 + n + n&1
	}
	if ids[len(ids)-1] != "ANNO" {
		t.Errorf("chunks %q", ids)
	}
	formSizeFits(t, p)
}
