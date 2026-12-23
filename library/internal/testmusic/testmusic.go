// Package testmusic writes small real audio files with chosen tags, for
// tests that need files TagLib actually reads.
package testmusic

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.senan.xyz/taglib"
)

var (
	templatesOnce sync.Once
	templateDir   string
	templateErr   error
)

// Formats the generator can write.
var Formats = []string{"mp3", "flac", "m4a", "opus", "ogg"}

// Require skips the test when ffmpeg is not installed, unless
// LIBRARY_TESTS_NEED_FFMPEG is set (as in CI), where it fails instead: a
// suite that quietly skips its scanner tests checks nothing.
func Require(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("LIBRARY_TESTS_NEED_FFMPEG") != "" {
			t.Fatal("ffmpeg is needed for this test")
		}
		t.Skip("ffmpeg not installed")
	}
	templatesOnce.Do(makeTemplates)
	if templateErr != nil {
		t.Fatal(templateErr)
	}
}

// makeTemplates encodes one second of tone per format, once per test run;
// every test file is a copy of one with its own tags.
func makeTemplates() {
	templateDir, templateErr = os.MkdirTemp("", "testmusic-")
	if templateErr != nil {
		return
	}
	// WAV only for the tests that ask for it: its tags are a case of their own.
	for _, f := range append(slices.Clone(Formats), "wav") {
		args := []string{"-loglevel", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1"}
		if f == "m4a" {
			args = append(args, "-c:a", "aac")
		}
		args = append(args, filepath.Join(templateDir, "t."+f))
		if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			templateErr = &ffmpegError{string(out), err}
			return
		}
	}
}

type ffmpegError struct {
	out string
	err error
}

func (e *ffmpegError) Error() string { return "ffmpeg: " + e.err.Error() + ": " + e.out }

// Write puts a file with these tags at root/rel; the format comes from the
// extension.
func Write(t testing.TB, root, rel string, tags map[string][]string) string {
	t.Helper()
	Require(t)
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(templateDir, "t"+filepath.Ext(p)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, src, 0o644); err != nil {
		t.Fatal(err)
	}
	if len(tags) > 0 {
		if err := taglib.WriteTags(p, tags, 0); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// Song is a shorthand for the common tags.
func Song(title, artist, album string, track int) map[string][]string {
	t := map[string][]string{"TITLE": {title}, "ARTIST": {artist}, "ALBUM": {album}}
	if track > 0 {
		t["TRACKNUMBER"] = []string{strconv.Itoa(track)}
	}
	return t
}

// RequireChromaprint answers the ffmpeg that fingerprints: FFMPEG_PATH, as
// the library uses, or ffmpeg. It skips the test when that has no
// chromaprint muxer, or fails where LIBRARY_TESTS_NEED_FFMPEG is set.
func RequireChromaprint(t testing.TB) string {
	t.Helper()
	Require(t)
	ff := fingerprintingFFmpeg()
	out, _ := exec.Command(ff, "-hide_banner", "-muxers").Output()
	if !strings.Contains(string(out), " chromaprint ") {
		if os.Getenv("LIBRARY_TESTS_NEED_FFMPEG") != "" {
			t.Fatalf("%s has no chromaprint muxer", ff)
		}
		t.Skipf("%s has no chromaprint muxer (FFMPEG_PATH names another)", ff)
	}
	return ff
}

func fingerprintingFFmpeg() string {
	if ff := os.Getenv("FFMPEG_PATH"); ff != "" {
		return ff
	}
	return "ffmpeg"
}

// Tune writes seconds of a stepped two-voice melody, a different one for
// each voice, to path in the format its extension names: something
// chromaprint can tell from another tune, which a steady tone is not.
// silence goes before it.
func Tune(t testing.TB, path string, voice int, seconds, silence float64) {
	t.Helper()
	f1, f2 := 220+37*voice, 330+53*voice
	steps := 2 + voice
	expr := fmt.Sprintf("0.4*sin(2*PI*%d*pow(2\\,floor(mod(t*%d\\,8))/4)*t)+0.2*sin(2*PI*%d*pow(2\\,floor(mod(t*3\\,5))/5)*t)",
		f1, steps, f2)
	args := []string{"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", fmt.Sprintf("anullsrc=r=44100:cl=mono:d=%g", silence),
		"-f", "lavfi", "-i", fmt.Sprintf("aevalsrc='%s':s=44100:d=%g", expr, seconds),
		"-filter_complex", "concat=n=2:v=0:a=1", path}
	if silence == 0 {
		args = []string{"-hide_banner", "-loglevel", "error", "-y",
			"-f", "lavfi", "-i", fmt.Sprintf("aevalsrc='%s':s=44100:d=%g", expr, seconds), path}
	}
	// The ffmpeg from PATH, as Require checks: Beacon's bundled one, which
	// FFMPEG_PATH may name for the fingerprints, has no lavfi to make it.
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}
