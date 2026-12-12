package tagwrite

import (
	"encoding/binary"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// dsfFile writes a short stereo DSD64 file, with tag (an ID3v2 tag, or
// nil) at its end, as DSF taggers leave it.
func dsfFile(t *testing.T, tag []byte) string {
	t.Helper()
	testmusic.Require(t)
	const blocks, blockLen = 4, 4096
	data := make([]byte, 2*blocks*blockLen)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range data {
		data[i] = byte(rng.Uint32())
	}
	le := binary.LittleEndian
	var b []byte
	b = append(b, "DSD "...)
	b = le.AppendUint64(b, dsfHeaderLen)
	b = le.AppendUint64(b, 0) // the file's size, below
	b = le.AppendUint64(b, 0) // the tag's place, below
	b = append(b, "fmt "...)
	b = le.AppendUint64(b, 52)
	for _, v := range []uint32{1, 0, 2, 2, 2822400, 1} {
		b = le.AppendUint32(b, v)
	}
	b = le.AppendUint64(b, blocks*blockLen*8)
	b = le.AppendUint32(b, blockLen)
	b = le.AppendUint32(b, 0)
	b = append(b, "data"...)
	b = le.AppendUint64(b, uint64(12+len(data)))
	b = append(b, data...)
	if tag != nil {
		le.PutUint64(b[dsfMetaOffset:], uint64(len(b)))
		b = append(b, tag...)
	}
	le.PutUint64(b[dsfSizeOffset:], uint64(len(b)))
	p := filepath.Join(t.TempDir(), "a.dsf")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDSFGetsItsValues(t *testing.T) {
	title := textFrame("TIT2", "", "Tone", 3, textStyle{})
	tag := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 0}
	putSyncsafe(tag[6:], len(title))
	files := map[string]string{"no tag": dsfFile(t, nil), "tagged": dsfFile(t, append(tag, title...))}
	for name, p := range files {
		t.Run(name, func(t *testing.T) {
			audio := audioOf(t, p)
			if !write(t, newJournal(), p, measured, Options{}).Written {
				t.Fatal("not written")
			}
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			decodes(t, p)
			wantTags(t, p, measured)
			if got := readTags(t, p)["TITLE"]; name == "tagged" && (len(got) != 1 || got[0] != "Tone") {
				t.Errorf("the title went: %q", got)
			}
			b, _ := os.ReadFile(p)
			if size := binary.LittleEndian.Uint64(b[dsfSizeOffset:]); size != uint64(len(b)) {
				t.Errorf("the header says %d bytes, the file has %d", size, len(b))
			}
			if string(b[binary.LittleEndian.Uint64(b[dsfMetaOffset:]):][:3]) != "ID3" {
				t.Error("the header does not point to the tag")
			}

			res := write(t, newJournal(), p, []Field{{TrackGain, "-6.61 dB"}}, Options{Overwrite: true})
			if !res.InPlace {
				t.Error("the second write not in place")
			}
			wantTags(t, p, []Field{{TrackGain, "-6.61 dB"}})
		})
	}
}
