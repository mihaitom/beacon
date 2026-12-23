package api

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func (e *env) arrivingSong() string {
	e.t.Helper()
	album, err := e.imports.Album(e.arriving())
	if err != nil {
		e.t.Fatal(err)
	}
	return album.Songs()[0].ID
}

func TestAWaitingSongCanBeListenedTo(t *testing.T) {
	e := newEnv(t)
	at := e.srv.URL + Prefix + "/import/songs/" + e.arrivingSong() + "/audio?" + credentials(admin, adminPw).Encode()
	want, err := os.ReadFile(filepath.Join(e.inbox, "Tide/one.flac"))
	if err != nil {
		t.Fatal(err)
	}
	get := func(part string) (int, []byte) {
		r, _ := http.NewRequest("GET", at, nil)
		if part != "" {
			r.Header.Set("Range", part)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}
	if code, body := get(""); code != http.StatusOK || !bytes.Equal(body, want) {
		t.Errorf("%d, %d bytes of %d", code, len(body), len(want))
	}
	if code, body := get("bytes=4-7"); code != http.StatusPartialContent || !bytes.Equal(body, want[4:8]) {
		t.Errorf("a part: %d %q", code, body)
	}
	if err := os.Remove(filepath.Join(e.inbox, "Tide/one.flac")); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(""); code != http.StatusNotFound {
		t.Errorf("gone meanwhile: %d", code)
	}
}
