// Package testmusic writes small real audio files with chosen tags, for
// tests that need files TagLib actually reads.
package testmusic

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
	for _, f := range Formats {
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
