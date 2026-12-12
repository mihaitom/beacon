package tempo

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// A click track encoded as an MP3, long enough to be cut to its middle.
func TestAFileIsMeasured(t *testing.T) {
	testmusic.Require(t)
	dir := t.TempDir()
	raw := filepath.Join(dir, "clicks.f32")
	samples := clicks(124, 180, 8)
	buf := make([]byte, 4*len(samples))
	for i, v := range samples {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(v))
	}
	if err := os.WriteFile(raw, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	mp3 := filepath.Join(dir, "clicks.mp3")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "f32le", "-ar", "11025", "-ac", "1",
		"-i", raw, "-ar", "44100", "-b:a", "192k", mp3).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	got, ok, err := MeasureFile(context.Background(), "ffmpeg", mp3, 180)
	if err != nil || !ok || math.Abs(got.BPM-124) > 0.5 {
		t.Errorf("%.2f BPM, ok %v, err %v; want 124", got.BPM, ok, err)
	}
	if _, _, err := MeasureFile(context.Background(), "ffmpeg", raw, 180); err == nil {
		t.Error("a file ffmpeg cannot open was measured")
	}
}

func TestTheMiddleIsAnalysed(t *testing.T) {
	if start, length := window(60); start != 0 || length != 0 {
		t.Errorf("a minute: %v+%v, want all of it", start, length)
	}
	if start, length := window(300); start != 90 || length != Stretch {
		t.Errorf("five minutes: %v+%v, want 90+%v", start, length, Stretch)
	}
}

// What the decode asks of ffmpeg has to be in the bundled build, which is
// made from a hand-written list (build/ffmpeg/README.md).
func TestTheBundledFFmpegIsAskedForWhatItContains(t *testing.T) {
	raw, err := os.ReadFile("../../../build/ffmpeg/required-components")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(strings.SplitN(line, "#", 2)[0]); len(f) == 2 {
			listed[f[0]+" "+f[1]] = true
		}
	}
	args := DecodeArgs("x", 10, 120)
	format := ""
	for i, a := range args[:len(args)-1] {
		if a == "-f" {
			format = args[i+1]
		}
	}
	if format == "" {
		t.Fatal("the decode names no output format")
	}
	// A raw PCM muxer needs the encoder of the same name.
	for _, c := range []string{"muxer " + format, "encoder pcm_" + format} {
		if !listed[c] {
			t.Errorf("%s is not in required-components", c)
		}
	}
}
