package similar

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestArtistsOfOneNameGetTheWordsThatTellThemApart(t *testing.T) {
	f := newFixture(t)
	notes := map[string]string{"m-singer": "American singer", "m-dj": "hardhouse DJ", "m-alone": "never asked"}
	busy := true
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mbid := r.URL.Query().Get("mbid")
		asked = append(asked, mbid)
		if r.URL.Path != ArtistNotePath || busy {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, js(map[string]string{"note": notes[mbid]}))
	}))
	t.Cleanup(srv.Close)
	f.svc.Fanart = NewFanart(srv.URL, "token")
	singer, dj, alone := f.artist("Gamma", "m-singer"), f.artist("gamma", "m-dj"), f.artist("Alone", "m-alone")
	f.add(singer, "Gamma", song{title: "One"})
	f.add(dj, "gamma", song{title: "Two"})
	f.add(alone, "Alone", song{title: "Three"})

	// A busy MusicBrainz is left alone, not asked about the next one.
	if wait := f.svc.findNotes(f.ctx); wait < time.Minute || len(asked) != 1 {
		t.Errorf("waits %v after %v", wait, asked)
	}
	busy, asked = false, nil
	f.svc.findNotes(f.ctx)
	f.svc.findNotes(f.ctx)
	slices.Sort(asked)
	if !slices.Equal(asked, []string{"m-dj", "m-singer"}) {
		t.Errorf("asked about %v", asked)
	}
	shown := func() map[string]string {
		artists, err := f.st.Artists(f.ctx, f.libs)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, a := range artists {
			out[a.ID] = a.Note
		}
		return out
	}
	if got := shown(); got[singer] != "American singer" || got[dj] != "hardhouse DJ" || got[alone] != "" {
		t.Errorf("list: %v", got)
	}
	if a, _, err := f.st.Artist(f.ctx, dj, f.libs); err != nil || a.Note != "hardhouse DJ" {
		t.Errorf("page: %+v %v", a, err)
	}
	// Alone with the name, the words have nothing left to say.
	f.exec(`UPDATE artist SET name = 'Delta' WHERE id = ?`, dj)
	if got := shown(); got[singer] != "" {
		t.Errorf("still %q", got[singer])
	}
}
