package tagwrite

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

func (p plan) applied(b []byte) []byte {
	var out []byte
	pos := int64(0)
	for _, e := range p.edits {
		out = append(append(out, b[pos:e.off]...), e.data...)
		pos = e.off + int64(e.oldLen)
	}
	return append(out, b[pos:]...)
}

// damage changes a few bytes near either end, where the tags and the
// lengths are, and sometimes cuts the file short.
func damage(r *rand.Rand, b []byte) []byte {
	b = bytes.Clone(b)
	if r.IntN(5) == 0 {
		b = b[:1+r.IntN(len(b))]
	}
	near := []int{128, 4096}[r.IntN(2)]
	for range 1 + r.IntN(4) {
		i := r.IntN(min(len(b), near))
		if r.IntN(3) == 0 {
			i = len(b) - 1 - i
		}
		switch r.IntN(3) {
		case 0:
			b[i] = byte(r.IntN(256))
		case 1:
			b[i] ^= 1 << r.IntN(8)
		case 2:
			copy(b[i:], bytes.Repeat([]byte{byte(-r.IntN(2))}, 4)) // a length of 0, or huge
		}
	}
	return b
}

// Whatever a file holds, planning ends in a plan inside the file or in
// ErrUnsupported, and what was written is found again: a second write
// that keeps what is there has nothing to do.
func TestADamagedFileIsRefusedOrWrittenSoundly(t *testing.T) {
	for name, args := range map[string][]string{
		"id3v23.mp3": {"-id3v2_version", "3"},
		"id3v24.mp3": {"-id3v2_version", "4"},
		"a.flac":     nil,
		"a.ogg":      {"-c:a", "libvorbis"},
		"a.opus":     {"-c:a", "libopus"},
		"last.m4a":   {"-c:a", "aac"},
		"first.m4a":  {"-c:a", "aac", "-movflags", "+faststart"},
		"a.wv":       nil,
		"a.wav":      nil,
		"a.aiff":     {"-write_id3v2", "1"},
		"a.wma":      nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := encode(t, name, args...)
			untagged, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			planOf := func(b []byte, overwrite bool) (plan, error) {
				return planners[filepath.Ext(name)](io.NewSectionReader(bytes.NewReader(b), 0, int64(len(b))), measured, overwrite)
			}
			p, err := planOf(untagged, true)
			if err != nil {
				t.Fatal(err)
			}
			tagged := p.applied(untagged)

			r := rand.New(rand.NewPCG(1, 2))
			for i := range 3000 {
				b := damage(r, [][]byte{untagged, tagged}[i%2])
				p, err := planOf(b, true)
				if err != nil {
					if !errors.Is(err, ErrUnsupported) {
						t.Fatalf("round %d: %v", i, err)
					}
					continue
				}
				if err := p.check(int64(len(b))); err != nil {
					t.Fatalf("round %d: %v", i, err)
				}
				if len(p.edits) == 0 {
					continue
				}
				again, err := planOf(p.applied(b), false)
				if err != nil || len(again.edits) != 0 {
					t.Fatalf("round %d: the file written is not read back: %d edits, %v", i, len(again.edits), err)
				}
			}
		})
	}
}

// Some taggers put an ID3 tag in front of a FLAC stream.
func TestAnID3TagBeforeAFlacStreamStays(t *testing.T) {
	tag := append([]byte("ID3\x04\x00\x00\x00\x00\x00\x14"), make([]byte, 20)...)
	footer := append([]byte("ID3\x04\x00\x10\x00\x00\x00\x14"), make([]byte, 20)...)
	footer = append(footer, "3DI\x04\x00\x10\x00\x00\x00\x14"...)
	for name, before := range map[string][]byte{"plain": tag, "with a footer": footer} {
		t.Run(name, func(t *testing.T) {
			p := encode(t, "a.flac")
			b, _ := os.ReadFile(p)
			os.WriteFile(p, append(bytes.Clone(before), b...), 0o644)
			audio := audioOf(t, p)
			write(t, newJournal(), p, measured, Options{})
			wantTags(t, p, measured)
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			if b, _ := os.ReadFile(p); !bytes.HasPrefix(b, before) {
				t.Error("the ID3 tag changed")
			}
		})
	}
}

func TestAnMP4FileWithoutTagsGetsThem(t *testing.T) {
	for name, args := range map[string][]string{
		"movie box last":  {"-c:a", "aac"},
		"movie box first": {"-c:a", "aac", "-movflags", "+faststart"},
	} {
		t.Run(name, func(t *testing.T) {
			p := encode(t, "a.m4a", args...)
			b, _ := os.ReadFile(p)
			// ffmpeg always writes the box that holds the tags: hide it.
			if bytes.Count(b, []byte("udta")) != 1 {
				t.Fatal("not one udta box")
			}
			b = bytes.Replace(b, []byte("udta"), []byte("free"), 1)
			b = bytes.Replace(b, []byte("mdirappl"), make([]byte, 8), 1)
			os.WriteFile(p, b, 0o644)
			if len(readTags(t, p)) != 0 {
				t.Fatal("still tagged")
			}
			audio := audioOf(t, p)
			write(t, newJournal(), p, measured, Options{})
			wantTags(t, p, measured)
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			decodes(t, p)
			// TagLib and ffmpeg read the tags without it, Apple's players do not.
			if b, _ := os.ReadFile(p); !bytes.Contains(b, []byte("mdirappl")) {
				t.Error("not marked as iTunes' tags")
			}
		})
	}
}
