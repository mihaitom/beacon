package similar

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// connect fakes connect's route: pictures by name, a status to fail with.
type connect struct {
	pictures map[string]string
	ids      map[string]string
	credit   *store.PictureCredit
	status   int
	asked    []string // for pictures
	askedIDs []string
}

func (f *fixture) connect() *connect {
	c := &connect{pictures: map[string]string{}, ids: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != FanartPath && r.URL.Path != ArtistIDPath || r.Header.Get("X-Library-Token") != "token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if name := r.URL.Query().Get("name"); r.URL.Path == ArtistIDPath {
			c.askedIDs = append(c.askedIDs, name)
		} else {
			c.asked = append(c.asked, name+"/"+r.URL.Query().Get("mbid"))
		}
		if c.status != 0 {
			w.WriteHeader(c.status)
			return
		}
		if r.URL.Path == ArtistIDPath {
			io.WriteString(w, js(map[string]string{"mbid": c.ids[r.URL.Query().Get("name")]}))
			return
		}
		if url := c.pictures[r.URL.Query().Get("name")]; url != "" {
			io.WriteString(w, js(map[string]any{"url": url, "credit": c.credit}))
			return
		}
		io.WriteString(w, `{"url":null}`)
	}))
	f.t.Cleanup(srv.Close)
	f.svc.Fanart = NewFanart(srv.URL+"/", "token")
	return c
}

func (f *fixture) picture(id string) string {
	f.t.Helper()
	url, err := f.st.ArtistPicture(f.ctx, id, f.libs)
	if err != nil {
		f.t.Fatal(err)
	}
	return url
}

func TestFanartFillsInWhereDeezerHasNoPicture(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	alpha, beta, gamma := f.artist("Alpha", "mb-alpha"), f.artist("Beta", ""), f.artist("Gamma", "")
	f.add(alpha, "Alpha", song{title: "One"})
	f.add(beta, "Beta", song{title: "Two"})
	f.add(gamma, "Gamma", song{title: "Three"})
	f.deezerArtist("Alpha", 1, "")
	f.deezerArtist("Beta", 2, f.fake.root+"/pic/beta.jpg")
	c.pictures["Alpha"] = f.fake.root + "/pic/fanart.jpg"
	f.svc.refresh(f.ctx)
	if wait := f.svc.findPictures(f.ctx); wait > time.Minute {
		t.Errorf("the next batch waits %v", wait)
	}

	slices.Sort(c.asked)
	if !slices.Equal(c.asked, []string{"Alpha/mb-alpha", "Gamma/"}) {
		t.Errorf("asked about %v", c.asked)
	}
	if got := f.picture(alpha); got != c.pictures["Alpha"] {
		t.Errorf("alpha: %q", got)
	}
	if got := f.picture(beta); got != f.fake.root+"/pic/beta.jpg" {
		t.Errorf("beta: %q", got)
	}
	// The cover id names the same picture the cover is then loaded from.
	artists, _ := f.st.Artists(f.ctx, f.libs)
	for _, a := range artists {
		if (a.ID == gamma) == (len(a.CoverArt) > len("ar-"+a.ID)) {
			t.Errorf("%s: cover %q", a.Name, a.CoverArt)
		}
	}
	// Answered, with a picture or without: not asked again.
	if f.svc.findPictures(f.ctx); len(c.asked) != 2 {
		t.Errorf("asked again: %v", c.asked)
	}
	// Deezer's comes first once it has one, in the cover id too.
	before := artists[slices.IndexFunc(artists, func(a *store.Artist) bool { return a.ID == alpha })].CoverArt
	f.exec(`UPDATE artist_info SET image_url = 'https://x.dzcdn.net/a.jpg' WHERE artist_id = ?`, alpha)
	artists, _ = f.st.Artists(f.ctx, f.libs)
	after := artists[slices.IndexFunc(artists, func(a *store.Artist) bool { return a.ID == alpha })].CoverArt
	if f.picture(alpha) != "https://x.dzcdn.net/a.jpg" || before == after {
		t.Errorf("not Deezer's: %q, cover %q", f.picture(alpha), after)
	}
}

func TestFanartIsAskedAgainInTime(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	alpha, beta := f.artist("Alpha", ""), f.artist("Beta", "")
	f.add(alpha, "Alpha", song{title: "One"})
	f.add(beta, "Beta", song{title: "Two"})
	f.svc.refresh(f.ctx)

	// A failure is not an answer.
	c.status = http.StatusServiceUnavailable
	if wait := f.svc.findPictures(f.ctx); wait < time.Minute {
		t.Errorf("tries again after %v", wait)
	}
	c.status, c.asked = 0, nil
	c.pictures["Alpha"] = f.fake.root + "/pic/alpha.jpg"
	f.svc.findPictures(f.ctx)
	if len(c.asked) != 2 {
		t.Errorf("after a failure asked %v", c.asked)
	}
	// Eight days on, only the one without a picture.
	c.asked = nil
	f.exec(`UPDATE artist_fanart SET fetched_at = fetched_at - 8 * 86400`)
	f.svc.findPictures(f.ctx)
	if !slices.Equal(c.asked, []string{"Beta/"}) {
		t.Errorf("after a week asked %v", c.asked)
	}
	// Later a failure leaves the picture there is.
	f.exec(`UPDATE artist_fanart SET fetched_at = 1`)
	c.status = http.StatusServiceUnavailable
	f.svc.findPictures(f.ctx)
	if f.picture(alpha) == "" {
		t.Error("a failure took the picture")
	}
}

func TestADeezerThatIsGoneDoesNotKeepFanartWaiting(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "One"})
	c.pictures["Alpha"] = f.fake.root + "/pic/alpha.jpg"
	f.deezerFails("Alpha", http.StatusBadGateway)
	f.svc.refresh(f.ctx)

	// Just found by the scan: Deezer has its hour first.
	f.exec(`UPDATE artist SET created_at = ?`, time.Now().Unix())
	if f.svc.findPictures(f.ctx); len(c.asked) != 0 {
		t.Errorf("asked before Deezer had its turn: %v", c.asked)
	}
	f.exec(`UPDATE artist SET created_at = ?`, time.Now().Add(-2*time.Hour).Unix())
	f.svc.findPictures(f.ctx)
	if f.picture(alpha) == "" {
		t.Error("no picture without Deezer")
	}
}

func TestSwitchedOffFanartIsNotAsked(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	f.add(f.artist("Alpha", ""), "Alpha", song{title: "One"})
	f.st.SetSetting(f.ctx, store.SettingExternalInfo, "off")
	if f.svc.findPictures(f.ctx); len(c.asked) != 0 {
		t.Errorf("asked %v", c.asked)
	}
}

func TestWithoutDeezerAnArtistsIDIsFoundByName(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	c.ids["Alpha"] = "mb-alpha"
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "One"})
	f.add(f.artist("Beta", ""), "Beta", song{title: "Two"})
	f.fake.answer("/labs/similar-artists/json?mb-alpha", js([]map[string]any{{"artist_mbid": "mb-beta", "name": "Beta", "score": 9}}))
	a, _, err := f.st.Artist(f.ctx, alpha, f.libs)
	if err != nil {
		t.Fatal(err)
	}
	similar := func() []string {
		present, _, err := f.svc.SimilarArtists(f.ctx, a, 5, false, f.libs)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, p := range present {
			names = append(names, p.Name)
		}
		return names
	}
	// MusicBrainz not answering is no answer to keep.
	c.status = http.StatusServiceUnavailable
	if got := similar(); len(got) != 0 {
		t.Errorf("without an id: %v", got)
	}
	c.status = 0
	if got := similar(); !slices.Equal(got, []string{"Beta"}) {
		t.Errorf("similar: %v", got)
	}
}

func TestWhereDeezerKnowsTheArtistNoIDIsAskedFor(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	f.add(f.artist("Alpha", ""), "Alpha", song{title: "One"})
	f.deezerArtist("Alpha", 1, "", "Beta")
	if f.svc.refresh(f.ctx); len(c.askedIDs) != 0 {
		t.Errorf("asked connect about %v", c.askedIDs)
	}
}

func TestAPicturesCreditIsKeptWithIt(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	alpha := f.artist("Alpha", "mb-alpha")
	f.add(alpha, "Alpha", song{title: "One"})
	f.svc.refresh(f.ctx)
	c.pictures["Alpha"] = f.fake.root + "/pic/commons.jpg"
	c.credit = &store.PictureCredit{Author: "Viktor Schanz", License: "CC BY-SA 4.0"}
	f.svc.findPictures(f.ctx)
	got, err := f.st.ArtistPictureCredit(f.ctx, alpha, f.picture(alpha))
	if err != nil || got == nil || *got != *c.credit {
		t.Errorf("credit %+v, %v", got, err)
	}
	// Deezer's picture is not that author's.
	if got, err := f.st.ArtistPictureCredit(f.ctx, alpha, "https://x.dzcdn.net/a.jpg"); got != nil || err != nil {
		t.Errorf("another picture's: %+v, %v", got, err)
	}
	// A later picture without a credit takes it away.
	f.exec(`UPDATE artist_fanart SET fetched_at = 1`)
	c.credit = nil
	f.svc.findPictures(f.ctx)
	if got, _ := f.st.ArtistPictureCredit(f.ctx, alpha, f.picture(alpha)); got != nil {
		t.Errorf("still %+v", got)
	}
}
