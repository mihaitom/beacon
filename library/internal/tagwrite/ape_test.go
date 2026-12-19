package tagwrite

import (
	"bytes"
	"os"
	"testing"
)

func TestWavPackGetsItsValues(t *testing.T) {
	tagged := encode(t, "a.wv", "-c:a", "wavpack")
	bare := encode(t, "b.wv", "-c:a", "wavpack", "-map_metadata", "-1", "-fflags", "+bitexact")
	withV1 := encode(t, "c.wv", "-c:a", "wavpack")
	v1 := make([]byte, id3v1Len)
	copy(v1, "TAGOld title")
	b, _ := os.ReadFile(withV1)
	os.WriteFile(withV1, append(b, v1...), 0o644)

	for name, p := range map[string]string{"tagged": tagged, "no tag": bare, "ID3v1 after": withV1} {
		t.Run(name, func(t *testing.T) {
			audio := audioOf(t, p)
			if !write(t, newJournal(), p, measured, Options{}).Written {
				t.Fatal("not written")
			}
			if audioOf(t, p) != audio {
				t.Error("the audio changed")
			}
			if name != "ID3v1 after" {
				// ffmpeg's WavPack demuxer takes an ID3v1 tag for a
				// broken block, written or not.
				decodes(t, p)
			}
			wantTags(t, p, measured)
			if name != "no tag" {
				if got := readTags(t, p)["TITLE"]; len(got) != 1 || got[0] != "Tone" {
					t.Errorf("the title went: %q", got)
				}
			}
			after, _ := os.ReadFile(p)
			if name == "ID3v1 after" && !bytes.Equal(after[len(after)-id3v1Len:], v1) {
				t.Error("the ID3v1 tag is not last any more")
			}

			before := after
			res := write(t, newJournal(), p, []Field{{TrackGain, "-6.61 dB"}}, Options{Overwrite: true})
			if !res.InPlace {
				t.Error("a value of the same length not in place")
			}
			after, _ = os.ReadFile(p)
			if n := changedBytes(before, after); n > 8 {
				t.Errorf("%d bytes changed", n)
			}
		})
	}
}

func TestAnAPEValueThereIsKeptUnlessOverwriting(t *testing.T) {
	items := []apeItem{{key: "Bpm", value: []byte("100")}, {key: "Cover Art (Front)", flags: 2, value: []byte{0, 1, 2}}}
	got, kept, changed := applyApe(items, []Field{{BPM, "128"}, {TrackGain, "-6.52 dB"}}, false)
	if !changed || len(kept) != 1 || string(got[0].value) != "100" || got[2].key != TrackGain {
		t.Errorf("%v %v %v", got, kept, changed)
	}
	got, _, _ = applyApe(items, []Field{{BPM, "128"}}, true)
	if got[0].key != "Bpm" || string(got[0].value) != "128" || len(got) != 2 {
		t.Errorf("overwritten: %v", got)
	}
	// What the tag holds besides is carried as it was.
	again, err := parseApeItems(buildApe(got)[apeHeaderLen:], len(got))
	if err != nil || again[1].flags != 2 || !bytes.Equal(again[1].value, []byte{0, 1, 2}) {
		t.Errorf("%v %v", again, err)
	}
}
