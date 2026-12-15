package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// Nothing about the library comes from the environment any more: the
// prototype's variables are ignored, the image's defaults hold, and the
// flags are for running it outside the image.
func TestTheLibraryTakesNothingFromTheEnvironment(t *testing.T) {
	for _, v := range []string{"LIBRARY_MUSIC_FOLDER", "LIBRARY_DATA_DIR", "LIBRARY_ADDRESS", "LIBRARY_PORT"} {
		t.Setenv(v, "/elsewhere")
	}
	t.Setenv("CONNECT_DATA_DIR", "")
	cfg, err := loadConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.musicFolder != "/music" || cfg.dataDir != "/data" || cfg.address != "127.0.0.1:7072" {
		t.Errorf("%+v", cfg)
	}

	// connect's data folder is the library's too, in the image as outside.
	t.Setenv("CONNECT_DATA_DIR", "/srv/beacon")
	if cfg, _ := loadConfig(nil); cfg.dataDir != "/srv/beacon" {
		t.Errorf("data %s", cfg.dataDir)
	}

	cfg, err = loadConfig([]string{"-music", "music", "-data", "/tmp/d", "-listen", "127.0.0.1:9", "-log-file", "/tmp/l"})
	if err != nil {
		t.Fatal(err)
	}
	if abs, _ := filepath.Abs("music"); cfg.musicFolder != abs || cfg.dataDir != "/tmp/d" || cfg.address != "127.0.0.1:9" || cfg.logFile != "/tmp/l" {
		t.Errorf("%+v", cfg)
	}
	if _, err := loadConfig([]string{"-user", "x"}); err == nil {
		t.Error("an unknown flag was taken")
	}
}

// A setup code pushed out of the log by a long scan can be had again in the
// container: before the first account a new first-setup code, after it a
// reset code.
func TestSetupCodeGivesANewCodeForWhatIsWaiting(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	codeFrom := func() string {
		var out bytes.Buffer
		if err := setupCode([]string{"-data", dir}, &out); err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`Setup code: (\S+)`).FindStringSubmatch(out.String())
		if m == nil {
			t.Fatalf("no code in %q", out.String())
		}
		return m[1]
	}
	check := func(kind store.SetupKind, code string) bool {
		st, err := store.Open(ctx, filepath.Join(dir, "library", "library.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		ok, err := st.CheckSetupCode(ctx, kind, code)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	first := codeFrom()
	if !check(store.SetupFirst, first) {
		t.Error("no first-setup code before any account")
	}
	if again := codeFrom(); check(store.SetupFirst, first) || !check(store.SetupFirst, again) {
		t.Error("the new code did not replace the old one")
	}

	st, err := store.Open(ctx, filepath.Join(dir, "library", "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, "owner", "secret", true); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if reset := codeFrom(); !check(store.SetupReset, reset) {
		t.Error("no reset code once there is an account")
	}
}

// The log says the code again while it waits, and stops once it is used.
func TestTheLogRepeatsTheSetupCodeUntilItIsUsed(t *testing.T) {
	old := setupReminder
	setupReminder = 20 * time.Millisecond
	t.Cleanup(func() { setupReminder = old })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var buf safeBuffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	if err := announceSetup(ctx, st, log); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if n := strings.Count(buf.String(), "setup_code="); n < 3 {
		t.Fatalf("said %d times", n)
	}
	if err := st.ClearSetupCode(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	said := strings.Count(buf.String(), "setup_code=")
	time.Sleep(100 * time.Millisecond)
	if strings.Count(buf.String(), "setup_code=") != said {
		t.Error("still repeated after the code was used")
	}
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// The code stands out in `docker logs`: framed, coloured unless NO_COLOR.
func TestTheSetupCodeIsFramedAndColoured(t *testing.T) {
	banner := setupBanner("abcde-fghij", true)
	if !strings.Contains(banner, "abcde-fghij") || !strings.Contains(banner, "\033[") {
		t.Errorf("%q", banner)
	}
	if plain := setupBanner("abcde-fghij", false); strings.Contains(plain, "\033[") {
		t.Errorf("coloured without colour: %q", plain)
	}

	var out safeBuffer
	old := setupOut
	setupOut = &out
	t.Cleanup(func() { setupOut = old })
	t.Setenv("NO_COLOR", "1")
	showSetupCode(slog.New(slog.NewTextHandler(io.Discard, nil)), "abcde-fghij")
	if !strings.Contains(out.String(), "│  Beacon setup code:  abcde-fghij  │") {
		t.Errorf("%q", out.String())
	}
}

func TestTheScanAfterDecisionsWaitsForQuietAndForMeasuringToEnd(t *testing.T) {
	var mu sync.Mutex
	measuring, runs := false, 0
	ready := func() bool { mu.Lock(); defer mu.Unlock(); return !measuring }
	soon := debounce(20*time.Millisecond, ready, func() { mu.Lock(); runs++; mu.Unlock() })
	count := func() int { mu.Lock(); defer mu.Unlock(); return runs }

	for range 5 {
		soon()
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	if n := count(); n != 1 {
		t.Fatalf("%d scans after five quick decisions", n)
	}

	mu.Lock()
	measuring = true
	mu.Unlock()
	soon()
	time.Sleep(80 * time.Millisecond)
	if n := count(); n != 1 {
		t.Fatalf("scanned while measuring")
	}
	mu.Lock()
	measuring = false
	mu.Unlock()
	time.Sleep(60 * time.Millisecond)
	if n := count(); n != 2 {
		t.Fatalf("%d scans once measuring ended", n)
	}
}

// The watcher's and the hourly scans wait for no measuring to run.
func TestNoScanStartsWhileMeasuring(t *testing.T) {
	measuring, scans := true, 0
	scan := unlessMeasuring(func() bool { return measuring }, func() { scans++ })
	scan()
	if scans != 0 {
		t.Error("a scan started while measuring")
	}
	measuring = false
	scan()
	if scans != 1 {
		t.Error("no scan once measuring ended")
	}
}
