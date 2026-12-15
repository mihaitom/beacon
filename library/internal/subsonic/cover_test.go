package subsonic

import (
	"bytes"
	"io"
	"net/http"
	"testing"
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
