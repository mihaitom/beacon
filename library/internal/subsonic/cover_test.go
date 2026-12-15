package subsonic

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// Apps ask a song's cover by the song's id, bare or as `mf-`: the album's,
// and only for an account that sees the song.
func TestASongsCoverIsItsAlbums(t *testing.T) {
	e := newEnv(t)
	cover := func(user, pw, id string) (int, []byte) {
		t.Helper()
		resp := e.raw("getCoverArt", auth(user, pw, "id", id, "size", "60"))
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}
	song := e.ids["Opening"]
	code, album := cover(owner, ownerPw, "al-"+e.albums["First"])
	if code != http.StatusOK || len(album) == 0 {
		t.Fatalf("the album's cover: %d", code)
	}
	for _, id := range []string{song, "mf-" + song, "mf-" + song + "_0"} {
		if code, body := cover(owner, ownerPw, id); code != http.StatusOK || !bytes.Equal(body, album) {
			t.Errorf("%s: %d, the album's cover: %v", id, code, bytes.Equal(body, album))
		}
		if code, _ := cover(stranger, strangPw, id); code == http.StatusOK {
			t.Errorf("%s: a stranger got it", id)
		}
	}
}

// A "cover" that is a page is no cover: sent as one, it would run on
// Beacon's own address with whatever account opens the link.
func TestACoverThatIsAPageIsNotServed(t *testing.T) {
	e := newEnvWith(t, func(t *testing.T, root string) {
		testmusic.Write(t, root, "Evil/Album/01.mp3", testmusic.Song("Evil", "Evil", "Album", 1))
		os.WriteFile(filepath.Join(root, "Evil/Album/cover.jpg"), []byte("<html><script>alert(1)</script>"), 0o644)
	})
	for _, size := range []string{"", "0", "300"} {
		params := auth(owner, ownerPw, "id", "al-"+e.albums["Album"])
		if size != "" {
			params.Set("size", size)
		}
		resp := e.raw("getCoverArt", params)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("size %q: %d %q %q", size, resp.StatusCode, resp.Header.Get("Content-Type"), body)
		}
	}
}

// Whatever an answer holds, a browser does not run it as a page.
func TestNoAnswerIsRunAsAPage(t *testing.T) {
	e := newEnv(t)
	for _, method := range []string{"ping", "getCoverArt", "getSong"} {
		resp := e.raw(method, auth(owner, ownerPw, "id", "al-"+e.albums["First"]))
		resp.Body.Close()
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("%s: %v", method, resp.Header)
		}
	}
}
