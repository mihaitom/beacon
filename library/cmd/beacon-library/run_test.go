package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// asLibrary has the test binary be the library itself, so main runs as it
// does in the image.
const asLibrary = "BEACON_TEST_AS_LIBRARY"

func TestMain(m *testing.M) {
	if os.Getenv(asLibrary) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func library(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, args...)
	cmd.Env = append(os.Environ(), asLibrary+"=1", "NO_COLOR=1", "BEACON_LIBRARY_TOKEN=", "LIBRARY_METRICS_PASSWORD=secret")
	return cmd
}

// eventually tries until ok, and fails with what the library logged.
func eventually(t *testing.T, what, logFile string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(logFile)
			t.Fatalf("%s: not in 30 s; the log:\n%s", what, log)
		}
	}
}

// From an empty data folder to a song that is found: what main puts
// together works together, and it stops when told to.
func TestTheLibraryStartsIsSetUpScansAndStops(t *testing.T) {
	testmusic.Require(t)
	music, data := t.TempDir(), t.TempDir()
	testmusic.Write(t, music, "A/1.mp3", testmusic.Song("Opening", "Alpha", "One", 1))
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	logFile := filepath.Join(data, "beacon.log")

	cmd := library(t, "-music", music, "-data", data, "-listen", address, "-log-file", logFile)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	get := func(path string) (int, string) {
		resp, err := client.Get("http://" + address + path)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	eventually(t, "answering", logFile, func() bool { code, _ := get("/health"); return code == http.StatusOK })

	log, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	code := regexp.MustCompile(`setup_code\W+([\w-]+)`).FindStringSubmatch(string(log))
	if code == nil {
		t.Fatalf("no setup code in the log:\n%s", log)
	}
	resp, err := client.Post("http://"+address+"/library/v1/setup", "application/json",
		strings.NewReader(fmt.Sprintf(`{"code": %q, "username": "owner", "password": "pw", "name": "test"}`, code[1])))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var signIn struct{ Password string }
	if err := json.NewDecoder(resp.Body).Decode(&signIn); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("setup: %d, %v", resp.StatusCode, err)
	}

	q := url.Values{"u": {"owner"}, "p": {signIn.Password}, "v": {"1.16.1"}, "c": {"test"}, "f": {"json"}, "query": {"Opening"}}
	eventually(t, "the song found", logFile, func() bool {
		_, body := get("/rest/search3?" + q.Encode())
		return strings.Contains(body, `"title":"Opening"`)
	})
	if status, _ := get("/metrics"); status != http.StatusUnauthorized {
		t.Errorf("metrics without the password: %d", status)
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		log, _ := os.ReadFile(logFile)
		t.Errorf("stopped with %v; the log:\n%s", err, log)
	}
}

// start.sh starts the library again after any exit but this one: a
// restart would only repeat the mistake.
func TestAStartThatCannotWorkExitsWithItsOwnCode(t *testing.T) {
	newer := t.TempDir()
	if err := os.Mkdir(filepath.Join(newer, "library"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.Context(), filepath.Join(newer, "library", "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`PRAGMA user_version = 999`); err != nil {
		t.Fatal(err)
	}
	st.Close()

	for name, args := range map[string][]string{
		"an unknown flag":           {"-data", t.TempDir(), "-nonsense"},
		"a newer version's library": {"-data", newer, "-listen", "127.0.0.1:0"},
	} {
		out, err := library(t, args...).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != exitConfig {
			t.Errorf("%s: %v, want exit code %d\n%s", name, err, exitConfig, out)
		}
	}
}
