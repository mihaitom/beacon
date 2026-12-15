package tagwrite

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// withoutFlacBlocks rewrites a FLAC file's metadata without the blocks of
// the given types, as taggers that drop the padding leave it.
func withoutFlacBlocks(t *testing.T, path string, drop ...byte) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	type block struct {
		typ  byte
		body []byte
	}
	var kept []block
	pos := 4
	for {
		h := b[pos : pos+4]
		n := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		if typ := h[0] & 0x7F; !slices.Contains(drop, typ) {
			kept = append(kept, block{typ, b[pos+4 : pos+4+n]})
		}
		pos += 4 + n
		if h[0]&0x80 != 0 {
			break
		}
	}
	out := append([]byte{}, b[:4]...)
	for i, k := range kept {
		typ := k.typ
		if i == len(kept)-1 {
			typ |= 0x80
		}
		n := len(k.body)
		out = append(out, typ, byte(n>>16), byte(n>>8), byte(n))
		out = append(out, k.body...)
	}
	out = append(out, b[pos:]...)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

// With no room left in the metadata the head is laid out anew: the comment
// where it was (or right after the stream info), padding at the end for the
// next write, the audio as it was.
func TestAFlacWithoutRoomGetsNewPadding(t *testing.T) {
	cases := map[string][]byte{
		"no padding":             {flacPadding},
		"no padding, no comment": {flacPadding, flacComment},
	}
	for name, drop := range cases {
		t.Run(name, func(t *testing.T) {
			p := encode(t, "a.flac")
			withoutFlacBlocks(t, p, drop...)
			audio := audioOf(t, p)

			res := write(t, newJournal(), p, measured, Options{})
			if res.InPlace {
				t.Error("written in place with no room")
			}
			wantTags(t, p, measured)
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			if got := readTags(t, p)["TITLE"]; !slices.Contains(drop, flacComment) && (len(got) != 1 || got[0] != "Tone") {
				t.Errorf("the title went: %q", got)
			}
			f, _ := os.Open(p)
			blocks := blockTypes(t, f)
			f.Close()
			if blocks[0] != 0 || blocks[len(blocks)-1] != flacPadding || bytes.Count(blocks, []byte{flacComment}) != 1 {
				t.Errorf("blocks %v", blocks)
			}

			// The padding left is the room for the next one.
			again := slices.Clone(measured)
			again[0].Value = "-16.00 dB"
			if res := write(t, newJournal(), p, again, Options{Overwrite: true}); !res.InPlace {
				t.Error("the next write did not fit in place")
			}
			wantTags(t, p, again)
		})
	}
}

// A broken Ogg file is refused before anything is written: the first page,
// a header page, or a page that renumbering would have to rewrite.
func TestABrokenOggFileIsNotWritten(t *testing.T) {
	big := []Field{{"LONG", strings.Repeat("x", 3*oggMaxSegs*oggMaxSegs)}}
	cases := map[string]struct {
		fields []Field
		break_ func(t *testing.T, b []byte) []byte
	}{
		"cut in the first page": {measured, func(_ *testing.T, b []byte) []byte { return b[:20] }},
		"a header page's checksum": {measured, func(t *testing.T, b []byte) []byte {
			second := bytes.Index(b[4:], []byte("OggS")) + 4
			b[second+22] ^= 0xFF
			return b
		}},
		"cut in the last page, renumbering": {big, func(_ *testing.T, b []byte) []byte { return b[:len(b)-10] }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := encode(t, "a.opus")
			b, _ := os.ReadFile(p)
			b = c.break_(t, b)
			if err := os.WriteFile(p, b, 0o644); err != nil {
				t.Fatal(err)
			}
			j := newJournal()
			_, err := Write(context.Background(), j, p, expectOf(t, p), c.fields, Options{})
			if !errors.Is(err, ErrUnsupported) {
				t.Errorf("err = %v, want ErrUnsupported", err)
			}
			if after, _ := os.ReadFile(p); !bytes.Equal(after, b) {
				t.Error("the file was written")
			}
			if len(j.entries) != 0 {
				t.Errorf("journal left with %d entries", len(j.entries))
			}
		})
	}
}
