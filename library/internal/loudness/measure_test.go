package loudness

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// reference measures a file with ffmpeg's own ebur128 filter, an
// independent implementation of the same standard: integrated loudness in
// LUFS and true peak in dBFS, both to 0.1.
func reference(t *testing.T, path string) (lufs, peakDB float64) {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-hide_banner", "-nostats", "-i", path,
		"-af", "ebur128=peak=true", "-f", "null", "-").CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "ebur128") {
			t.Skip("this ffmpeg has no ebur128 filter")
		}
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	summary := string(out)
	summary = summary[strings.LastIndex(summary, "Summary:"):]
	lufs = number(t, summary, `I:\s+(-?[\d.]+) LUFS`)
	peakDB = number(t, summary, `Peak:\s+(-?[\d.]+) dBFS`)
	return lufs, peakDB
}

func number(t *testing.T, s, pattern string) float64 {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("no %s in ffmpeg's summary:\n%s", pattern, s)
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Music-like test audio: pink noise with a beat, loud enough that a lossy
// encoder's output goes over full scale between samples. Seeded: with new
// noise every run, the two true-peak oversamplers now and then disagreed
// by just over the tolerance on a peak neither got wrong.
func writeTestAudio(t *testing.T, name string, args ...string) string {
	t.Helper()
	testmusic.Require(t)
	p := filepath.Join(t.TempDir(), name)
	cmd := append([]string{"-loglevel", "error", "-y", "-f", "lavfi", "-i",
		"anoisesrc=color=pink:amplitude=0.9:duration=20:sample_rate=44100:seed=1,volume='0.4+0.6*gt(mod(t,0.5),0.25)':eval=frame",
		"-ac", "2"}, args...)
	if out, err := exec.Command("ffmpeg", append(cmd, p)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	return p
}

func TestAFileMeasuresAsFFmpegsEBUR128MeasuresIt(t *testing.T) {
	files := map[string]string{
		"flac": writeTestAudio(t, "a.flac"),
		"mp3":  writeTestAudio(t, "a.mp3", "-b:a", "192k"),
		"opus": writeTestAudio(t, "a.opus", "-ar", "48000"),
		"mono": writeTestAudio(t, "m.flac", "-ac", "1"),
	}
	rates := map[string]int{"flac": 44100, "mp3": 44100, "opus": 48000, "mono": 44100}
	for name, path := range files {
		channels := 2
		if name == "mono" {
			channels = 1
		}
		got, err := MeasureFile(context.Background(), FFmpeg(), path, rates[name], channels)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		lufs, peakDB := reference(t, path)
		if name == "mono" {
			// ebur128 counts one channel once; ReplayGain counts a mono
			// file as the two equal channels it plays on, 3 dB more.
			lufs += 3.01
		}
		if math.Abs(got.LUFS-lufs) > 0.1 {
			t.Errorf("%s: %.2f LUFS, ebur128 says %.1f", name, got.LUFS, lufs)
		}
		if gotDB := 20 * math.Log10(got.Peak); math.Abs(gotDB-peakDB) > 0.15 {
			t.Errorf("%s: true peak %.2f dBFS, ebur128 says %.1f", name, gotDB, peakDB)
		}
	}
}

func TestAFileFFmpegCannotDecodeIsAnError(t *testing.T) {
	testmusic.Require(t)
	p := filepath.Join(t.TempDir(), "broken.mp3")
	os.WriteFile(p, []byte("not audio at all"), 0o644)
	if _, err := MeasureFile(context.Background(), FFmpeg(), p, 44100, 2); err == nil {
		t.Error("measured a file that is not audio")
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
	args := DecodeArgs("x", 44100, 2)
	for i, a := range args[:len(args)-1] {
		if a == "-f" && !listed["muxer "+args[i+1]] {
			t.Errorf("muxer %s is not in required-components", args[i+1])
		}
	}
	// A raw PCM muxer needs the encoder of the same name.
	if !listed["encoder pcm_f32le"] {
		t.Error("encoder pcm_f32le is not in required-components")
	}
}
