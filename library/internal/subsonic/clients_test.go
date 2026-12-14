package subsonic

import (
	"io"
	"strings"
	"testing"
)

func (e *env) as(client, method string, extra ...string) map[string]any {
	e.t.Helper()
	v := auth(owner, ownerPw, extra...)
	v.Set("c", client)
	r := e.call(method, v)
	if r["status"] != "ok" {
		e.t.Fatalf("%s as %s: %v", method, client, r["error"])
	}
	return r
}

func TestDSubGetsNoOpenSubsonicFields(t *testing.T) {
	e := newEnv(t)
	song := e.ids["Gain"]
	albumID := e.ok("getSong", "id", song)["song"].(map[string]any)["albumId"].(string)
	e.ok("createPlaylist", "name", "Mix", "songId", song)

	osFields := []string{"mediaType", "displayArtist", "genres", "replayGain", "musicBrainzId", "sortName"}
	full := e.as("Feishin", "getAlbum", "id", albumID)["album"].(map[string]any)
	if _, ok := full["displayArtist"]; !ok {
		t.Fatalf("an OpenSubsonic app gets no OpenSubsonic fields: %v", full)
	}

	album := e.as("DSub", "getAlbum", "id", albumID)["album"].(map[string]any)
	got := album["song"].([]any)[0].(map[string]any)
	for _, f := range append(osFields, "userRating") {
		if _, ok := album[f]; ok {
			t.Errorf("album has %s", f)
		}
	}
	for _, f := range osFields {
		if _, ok := got[f]; ok {
			t.Errorf("song has %s", f)
		}
	}
	if got["title"] == nil || got["duration"] == nil || got["album"] == nil {
		t.Errorf("the Subsonic fields went too: %v", got)
	}
	pl := e.as("DSub", "getPlaylists")["playlists"].(map[string]any)["playlist"].([]any)[0].(map[string]any)
	if _, ok := pl["readonly"]; ok || pl["owner"] != owner {
		t.Errorf("playlist %v", pl)
	}
	artist := e.as("DSub", "getArtist", "id", album["artistId"].(string))["artist"].(map[string]any)
	if _, ok := artist["roles"]; ok {
		t.Errorf("artist %v", artist)
	}

	// DSub reads XML.
	v := auth(owner, ownerPw, "id", albumID)
	v.Set("c", "DSub")
	v.Del("f")
	resp := e.raw("getAlbum", v)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	for _, tag := range []string{"<genres", "<artists", "<replayGain", "displayArtist="} {
		if strings.Contains(string(body), tag) {
			t.Errorf("XML has %s:\n%s", tag, body)
		}
	}
	if !strings.Contains(string(body), "<song ") {
		t.Errorf("XML has no songs:\n%s", body)
	}
}

func TestSubMusicGetsSongsAndPlaylistsCutDown(t *testing.T) {
	e := newEnv(t)
	song := e.ids["Gain"]
	e.ok("createPlaylist", "name", "Mix", "songId", song)

	got := e.as("SubMusic", "getSong", "id", song)["song"].(map[string]any)
	if len(got) != 3 || got["id"] != song || got["title"] == nil || got["isDir"] != false {
		t.Errorf("song %v", got)
	}
	pl := e.as("SubMusic", "getPlaylists")["playlists"].(map[string]any)["playlist"].([]any)[0].(map[string]any)
	if pl["name"] != "Mix" || pl["songCount"] != float64(1) || pl["owner"] != nil || pl["coverArt"] != nil {
		t.Errorf("playlist %v", pl)
	}
	// Albums keep what a watch needs to show them.
	albums := e.as("SubMusic", "getAlbumList", "type", "newest")["albumList"].(map[string]any)["album"].([]any)
	if a := albums[0].(map[string]any); a["isDir"] != true || a["title"] == nil || a["coverArt"] == nil {
		t.Errorf("album %v", a)
	}

	// Only the exact name counts.
	if got := e.as("SubMusicPlus", "getSong", "id", song)["song"].(map[string]any); got["mediaType"] != "song" {
		t.Errorf("another app was cut down: %v", got)
	}
}
