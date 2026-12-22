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
	unknown  bool // MusicBrainz knows none of them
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
		io.WriteString(w, js(map[string]any{"url": nil, "unknown": c.unknown}))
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

// later lets time pass for the pictures, and for the pause after a busy
// MusicBrainz.
func (f *fixture) later(d time.Duration) {
	f.exec(`UPDATE artist_fanart SET ask_at = ask_at - ?`, int64(d/time.Second))
	f.svc.idsPaused = f.svc.idsPaused.Add(-d)
}

func TestFanartIsAskedAgainInTime(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	alpha, beta := f.artist("Alpha", "mb-alpha"), f.artist("Beta", "mb-beta")
	f.add(alpha, "Alpha", song{title: "One"})
	f.add(beta, "Beta", song{title: "Two"})
	f.svc.refresh(f.ctx)
	asks := func(when string, want ...string) {
		t.Helper()
		c.asked = nil
		f.svc.findPictures(f.ctx)
		if slices.Sort(c.asked); !slices.Equal(c.asked, want) {
			t.Errorf("%s asked %v, want %v", when, c.asked, want)
		}
	}

	// A failure is not an answer, and not asked again right away.
	c.status = http.StatusServiceUnavailable
	if wait := f.svc.findPictures(f.ctx); wait < time.Minute {
		t.Errorf("tries again after %v", wait)
	}
	c.status = 0
	c.pictures["Alpha"] = f.fake.root + "/pic/alpha.jpg"
	asks("right after a failure")
	f.later(2 * time.Hour)
	asks("two hours after a failure", "Alpha/mb-alpha", "Beta/mb-beta")
	// Eight days on, only the one without a picture.
	f.later(8 * 24 * time.Hour)
	asks("after a week", "Beta/mb-beta")
	// Later a failure leaves the picture there is.
	f.later(31 * 24 * time.Hour)
	c.status = http.StatusServiceUnavailable
	asks("after a month", "Alpha/mb-alpha", "Beta/mb-beta")
	if f.picture(alpha) == "" {
		t.Error("a failure took the picture")
	}
}

func TestANameMusicBrainzDoesNotKnowIsAskedAboutRarely(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	f.add(f.artist("Alpha & Beta", ""), "Alpha", song{title: "One"})
	f.svc.refresh(f.ctx)
	c.unknown = true
	f.svc.findPictures(f.ctx)
	f.later(60 * 24 * time.Hour)
	if f.svc.findPictures(f.ctx); len(c.asked) != 1 {
		t.Errorf("after two months asked %v", c.asked)
	}
	f.later(31 * 24 * time.Hour)
	if f.svc.findPictures(f.ctx); len(c.asked) != 2 {
		t.Errorf("after three months asked %v", c.asked)
	}
}

func TestABusyMusicBrainzIsLeftAloneForAWhile(t *testing.T) {
	f := newFixture(t)
	c := f.connect()
	for _, name := range []string{"Alpha", "Beta", "Gamma"} {
		f.add(f.artist(name, ""), name, song{title: name})
	}
	f.svc.refresh(f.ctx)
	c.status = http.StatusServiceUnavailable
	if wait := f.svc.findPictures(f.ctx); len(c.asked) != 1 || wait > time.Minute {
		t.Errorf("asked %v, then waits %v", c.asked, wait)
	}
	// Meanwhile the ones that need no MusicBrainz.
	c.status = 0
	f.add(f.artist("Delta", "mb-delta"), "Delta", song{title: "Four"})
	first := c.asked[0]
	c.asked = nil
	if f.svc.findPictures(f.ctx); !slices.Equal(c.asked, []string{"Delta/mb-delta"}) {
		t.Errorf("during the pause asked %v", c.asked)
	}
	if wait := f.svc.findPictures(f.ctx); wait > idsPause || wait < idsPause/2 {
		t.Errorf("nothing left to ask, waits %v", wait)
	}
	// Then the others, not the one that failed.
	f.later(idsPause)
	c.asked = nil
	if f.svc.findPictures(f.ctx); len(c.asked) != 2 || slices.Contains(c.asked, first) {
		t.Errorf("after the pause asked %v, %s failed before", c.asked, first)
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
	f.exec(`UPDATE artist_fanart SET ask_at = 1`)
	c.credit = nil
	f.svc.findPictures(f.ctx)
	if got, _ := f.st.ArtistPictureCredit(f.ctx, alpha, f.picture(alpha)); got != nil {
		t.Errorf("still %+v", got)
	}
}
