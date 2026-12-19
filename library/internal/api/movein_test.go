package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
)

// Moving in through the API: checked first without a change, then done,
// and the report kept. connect sends every song with marks, which for a
// large library is far more than the API's usual megabyte.
func TestAnAccountMovesItsMarksIn(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	creds := credentials(member, memberPw)
	u, _ := e.store.UserByName(ctx, member)
	libs, _ := e.store.UserLibraries(ctx, u.ID)
	id := e.presentSong()
	song, err := e.store.Song(ctx, id, libs)
	if err != nil {
		t.Fatal(err)
	}
	in := store.MoveIn{Server: "old", Songs: []store.MoveInSong{{
		Ref: "theirs", Title: song.Title, Artist: song.Artist, Album: song.Album,
		MoveInMarks: store.MoveInMarks{StarredAt: 1000, PlayCount: 3},
	}}}
	// Padding the size of a large library's songs, not found anywhere.
	for i := 0; i < 8000; i++ {
		in.Songs = append(in.Songs, store.MoveInSong{Ref: "x", Title: strings.Repeat("n", 200)})
	}
	body, _ := json.Marshal(in)
	if len(body) < 1<<20 {
		t.Fatalf("only %d bytes", len(body))
	}

	code, out := e.do("POST", "/account/move-in/check", creds, string(body))
	if code != http.StatusOK || out["doneAt"].(float64) != 0 {
		t.Fatalf("%d %v", code, out["songs"])
	}
	if songs := out["songs"].(map[string]any); songs["matched"].(float64) != 1 {
		t.Errorf("check: %v", songs)
	}
	if code, out := e.do("GET", "/account/move-in", creds, ""); code != http.StatusOK || out != nil {
		t.Errorf("before the first: %d %v", code, out)
	}
	if a, _ := e.store.Annotations(ctx, u.ID, "song", []string{id}); a[id].StarredAt != 0 {
		t.Fatal("the check changed something")
	}

	if code, out := e.do("POST", "/account/move-in", creds, string(body)); code != http.StatusOK || out["doneAt"].(float64) == 0 {
		t.Fatalf("%d %v", code, out["songs"])
	}
	if a, _ := e.store.Annotations(ctx, u.ID, "song", []string{id}); a[id].StarredAt != 1000 {
		t.Errorf("not moved in: %+v", a[id])
	}
	if code, out := e.do("GET", "/account/move-in", creds, ""); code != http.StatusOK || out["missingMore"].(float64) == 0 {
		t.Errorf("the report: %d %v", code, out["songs"])
	}
	if code, out := e.do("GET", "/account/move-in/plays", creds, ""); code != http.StatusOK || out["servers"].(map[string]any)["old"].(map[string]any)["theirs"].(float64) != 3 {
		t.Errorf("the plays taken: %d %v", code, out)
	}
	if code, out := e.do("POST", "/account/move-in", creds, `{"songs": [], "extra": 1}`); code != http.StatusBadRequest {
		t.Errorf("an unknown field: %d %v", code, out)
	}
}
