package subsonic

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

func (e *env) artistID(name string) string {
	var id string
	e.store.DB().QueryRow(`SELECT id FROM artist WHERE name = ?`, name).Scan(&id)
	return id
}

// The fake Deezer knows Alpha (similar to Beta and to someone the library
// lacks), with a picture, and its top tracks.
func (e *env) alphaOnDeezer() {
	e.services.answer("/dz/search/artist", `{"data": [{"id": 7, "name": "Alpha",
		"picture_xl": "`+e.services.url+`/pic/1000x1000-000000-80-0-0.jpg"}]}`)
	e.services.answer("/dz/artist/7/related", `{"data": [{"name": "Nobody Here"}, {"name": "Beta"}]}`)
	e.services.answer("/dz/artist/7/top", `{"data": [{"title": "Gain"}, {"title": "Opening (Remastered)"}]}`)
}

func TestArtistInfoNamesSimilarArtistsAndThePicture(t *testing.T) {
	e := newEnv(t)
	e.alphaOnDeezer()
	alpha, beta := e.artistID("Alpha"), e.artistID("Beta")
	info := e.ok("getArtistInfo2", "id", alpha, "includeNotPresent", "true")["artistInfo2"].(map[string]any)
	similar := info["similarArtist"].([]any)
	if len(similar) != 2 || similar[0].(map[string]any)["id"] != beta || similar[1].(map[string]any)["id"] != "-1" ||
		similar[1].(map[string]any)["name"] != "Nobody Here" {
		t.Errorf("similar %v", similar)
	}
	if small, _ := info["smallImageUrl"].(string); !strings.Contains(small, "/250x250-") {
		t.Errorf("small picture %v", info["smallImageUrl"])
	}
	without := e.ok("getArtistInfo", "id", alpha)["artistInfo"].(map[string]any)["similarArtist"].([]any)
	if len(without) != 1 {
		t.Errorf("without includeNotPresent: %v", without)
	}

	// The picture is Alpha's cover now, wherever artists are listed.
	artist := e.ok("getArtist", "id", alpha)["artist"].(map[string]any)
	cover, _ := artist["coverArt"].(string)
	if !strings.HasPrefix(cover, "ar-"+alpha+"_") {
		t.Fatalf("cover %q", cover)
	}
	resp := e.raw("getCoverArt", auth(owner, ownerPw, "id", cover, "size", "2"))
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" || len(body) == 0 {
		t.Errorf("picture: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// Switched off: the album's cover again, and nothing more is asked.
	e.store.SetSetting(t.Context(), "external_info", "off")
	artist = e.ok("getArtist", "id", alpha)["artist"].(map[string]any)
	if cover, _ := artist["coverArt"].(string); !strings.HasPrefix(cover, "al-") {
		t.Errorf("cover while off %q", cover)
	}
	if got := e.ok("getArtistInfo2", "id", alpha)["artistInfo2"].(map[string]any); got["similarArtist"] != nil {
		t.Errorf("info while off %v", got)
	}
}

func TestTopSongsAndSimilarSongsComeFromTheLibrary(t *testing.T) {
	e := newEnv(t)
	e.alphaOnDeezer()
	top := e.ok("getTopSongs", "artist", "alpha", "count", "5")["topSongs"].(map[string]any)["song"].([]any)
	if len(top) != 2 || top[0].(map[string]any)["title"] != "Gain" || top[1].(map[string]any)["title"] != "Opening" {
		t.Errorf("top %v", top)
	}
	if none := e.ok("getTopSongs", "artist", "Nobody Here")["topSongs"].(map[string]any); none["song"] != nil {
		t.Errorf("an artist the library lacks: %v", none)
	}
	for _, method := range []string{"getSimilarSongs", "getSimilarSongs2"} {
		key := strings.TrimPrefix(method, "get")
		key = strings.ToLower(key[:1]) + key[1:]
		songs := e.ok(method, "id", e.artistID("Alpha"), "count", "10")[key].(map[string]any)["song"].([]any)
		if len(songs) < 2 {
			t.Errorf("%s: %v", method, songs)
		}
	}
	if r := e.call("getSimilarSongs2", auth(owner, ownerPw, "id", "nothing")); r["status"] != "failed" {
		t.Errorf("an id that is nothing: %v", r)
	}
}

func TestAPictureThatCannotBeFetchedFallsBackToTheAlbum(t *testing.T) {
	e := newEnv(t)
	alpha := e.artistID("Alpha")
	e.store.DB().Exec(`INSERT INTO artist_info (artist_id, image_url, fetched_at) VALUES (?, ?, 1)`,
		alpha, "https://elsewhere.example/picture.jpg")
	artist := e.ok("getArtist", "id", alpha)["artist"].(map[string]any)
	resp := e.raw("getCoverArt", auth(owner, ownerPw, "id", artist["coverArt"].(string)))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") {
		t.Errorf("fallback: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	// And a stranger does not get the picture by its id either.
	resp = e.raw("getCoverArt", auth(stranger, strangPw, "id", artist["coverArt"].(string)))
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Error("a stranger got the picture")
	}
}

func TestArtistInfoNamesThePicturesAuthor(t *testing.T) {
	e := newEnv(t)
	alpha := e.artistID("Alpha")
	credit := &store.PictureCredit{Author: "Viktor Schanz", License: "CC BY-SA 4.0"}
	if err := e.store.SaveFanart(t.Context(), alpha, "https://thumb.wikimedia.org/a.jpg", credit, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	info := e.ok("getArtistInfo2", "id", alpha)["artistInfo2"].(map[string]any)
	if got, _ := info["pictureCredit"].(map[string]any); got["author"] != "Viktor Schanz" || got["license"] != "CC BY-SA 4.0" {
		t.Errorf("credit %v", info["pictureCredit"])
	}
	other := e.ok("getArtistInfo2", "id", e.artistID("Beta"))["artistInfo2"].(map[string]any)
	if _, there := other["pictureCredit"]; there {
		t.Errorf("a credit without a picture: %v", other)
	}
}
