package logfmt

import (
	"bytes"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"testing"
)

// The library's lines read like connect's: time, level padded to seven,
// the logger's name padded to nine, the message, then its values.
func TestLinesReadLikeConnects(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(New(slog.LevelInfo, "library", Sink{W: &out}))

	log.Info("library started", "address", "127.0.0.1:7072")
	Named(log, "scanner").Warn("file not readable", "path", "A/b c.mp3", "err", errors.New("bad"))
	log.Debug("not shown")
	Named(log, "backup").WithGroup("g").Error("failed", "n", 2, slog.Group("tags", "bpm", 120))

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{
		`^\d\d:\d\d:\d\d INFO    library   library started address=127\.0\.0\.1:7072$`,
		`^\d\d:\d\d:\d\d WARNING scanner   file not readable path="A/b c\.mp3" err=bad$`,
		`^\d\d:\d\d:\d\d ERROR   backup    failed g\.n=2 g\.tags\.bpm=120$`,
	}
	if len(lines) != len(want) {
		t.Fatalf("%q", lines)
	}
	for i, w := range want {
		if !regexp.MustCompile(w).MatchString(lines[i]) {
			t.Errorf("line %d: %q", i, lines[i])
		}
	}
}

// Only the level is coloured, in connect's colours.
func TestOnlyTheLevelIsColoured(t *testing.T) {
	var out bytes.Buffer
	slog.New(New(slog.LevelInfo, "library", Sink{W: &out, Colour: true})).Warn("careful")
	if !strings.Contains(out.String(), " \033[38;5;208mWARNING\033[0m library   careful") {
		t.Errorf("%q", out.String())
	}
}

// connect's log file gets the date and no colour, as connect writes there,
// so the log view reads the library's lines like its own.
func TestTheFileGetsTheDateAndNoColour(t *testing.T) {
	var term, file bytes.Buffer
	slog.New(New(slog.LevelInfo, "lib.scan", Sink{W: &term, Colour: true}, Sink{W: &file, Dated: true})).
		Warn("scan done", "files", 3)
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d WARNING lib\.scan  scan done files=3\n$`).MatchString(file.String()) {
		t.Errorf("file: %q", file.String())
	}
	if !strings.Contains(term.String(), "\033[") || regexp.MustCompile(`^\d{4}-`).MatchString(term.String()) {
		t.Errorf("terminal: %q", term.String())
	}
}
