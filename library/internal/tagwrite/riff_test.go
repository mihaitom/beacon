package tagwrite

import (
	"bytes"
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

// oddForm is a WAV or AIFF file whose last chunk is audio of odd length,
// without its pad byte, as some programs leave it.
func oddForm(t *testing.T, name, codec string) (string, binary.ByteOrder) {
	t.Helper()
	p := encode(t, name, "-c:a", codec, "-ac", "1", "-af", "atrim=end_sample=44099",
		"-map_metadata", "-1", "-fflags", "+bitexact")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var order binary.ByteOrder = binary.LittleEndian
	id := "data"
	if string(b[:4]) == "FORM" {
		order, id = binary.BigEndian, "SSND"
	}
	at := bytes.Index(b, []byte(id))
	n := int(order.Uint32(b[at+4:]))
	if n%2 == 0 {
		t.Fatalf("%d bytes of audio, not an odd number", n)
	}
	b = b[:at+8+n]
	order.PutUint32(b[4:], uint32(len(b)-8))
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p, order
}

// tagChunkAligned checks the ID3 chunk is where a reader going from chunk
// to chunk, each padded to an even length, comes by.
func tagChunkAligned(t *testing.T, p string, order binary.ByteOrder) {
	t.Helper()
	b, _ := os.ReadFile(p)
	for off := 12; off+8 <= len(b); {
		if string(b[off:off+4]) == "ID3 " {
			return
		}
		n := int(order.Uint32(b[off+4:]))
		off += 8 + n + n&1
	}
	t.Error("no ID3 chunk at a chunk's place")
}

func TestAudioWithoutItsPadByteGetsOneBeforeTheTag(t *testing.T) {
	for name, codec := range map[string]string{"a.wav": "pcm_s24le", "b.aiff": "pcm_s24be"} {
		t.Run(name, func(t *testing.T) {
			p, order := oddForm(t, name, codec)
			audio := audioOf(t, p)
			write(t, newJournal(), p, measured, Options{})
			tagChunkAligned(t, p, order)
			formSizeFits(t, p)
			wantTags(t, p, measured)
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			if !write(t, newJournal(), p, []Field{{TrackGain, "-6.61 dB"}}, Options{Overwrite: true}).InPlace {
				t.Error("the second write not in place")
			}
		})
	}
}

// Beacon 2.0.0 put the tag right after such audio, without the pad byte,
// and then refused the file. The next write puts it right.
func TestATagWrittenWithoutThePadByteIsPutRight(t *testing.T) {
	for name, codec := range map[string]string{"a.wav": "pcm_s24le", "b.aiff": "pcm_s24be"} {
		t.Run(name, func(t *testing.T) {
			p, order := oddForm(t, name, codec)
			bare, _ := os.ReadFile(p)
			audio := audioOf(t, p)
			write(t, newJournal(), p, measured, Options{})
			b, _ := os.ReadFile(p)
			b = append(b[:len(bare)], b[len(bare)+1:]...)
			order.PutUint32(b[4:], uint32(len(b)-8))
			os.WriteFile(p, b, 0o644)

			write(t, newJournal(), p, []Field{{TrackGain, "-6.61 dB"}}, Options{Overwrite: true})
			tagChunkAligned(t, p, order)
			formSizeFits(t, p)
			wantTags(t, p, append([]Field{{TrackGain, "-6.61 dB"}}, measured[1:]...))
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
		})
	}
}

func TestStrayBytesAfterTheLastChunkLeaveTheFileAlone(t *testing.T) {
	p := encode(t, "a.wav")
	b, _ := os.ReadFile(p)
	b = append(b, 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	os.WriteFile(p, b, 0o644)
	if _, err := Write(t.Context(), newJournal(), p, expectOf(t, p), measured, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("written: %v", err)
	}
}

// A recording cut short, or one written to a pipe, says it holds nothing.
// A tag put at the end it names would tear its header apart.
func TestAFormSayingItHoldsNoAudioIsLeftAlone(t *testing.T) {
	for _, name := range []string{"a.wav", "b.aiff"} {
		for _, size := range []uint32{0, 4} {
			p := encode(t, name)
			b, _ := os.ReadFile(p)
			binary.BigEndian.PutUint32(b[4:], size)
			if name == "a.wav" {
				binary.LittleEndian.PutUint32(b[4:], size)
			}
			os.WriteFile(p, b, 0o644)
			if _, err := Write(t.Context(), newJournal(), p, expectOf(t, p), measured, Options{}); !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s of %d bytes written: %v", name, size, err)
			}
			if a, _ := os.ReadFile(p); !bytes.Equal(a, b) {
				t.Errorf("%s of %d bytes changed", name, size)
			}
		}
	}
}
