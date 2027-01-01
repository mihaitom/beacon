package similar

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// The services' addresses; the tests point them elsewhere.
const (
	ListenBrainzLabs = "https://labs.api.listenbrainz.org"
	ListenBrainzAPI  = "https://api.listenbrainz.org"
	DeezerAPI        = "https://api.deezer.com"
)

// listenBrainzAlgorithm is Navidrome's, for artists and recordings alike:
// listening sessions over the whole history, the most similar 50.
const listenBrainzAlgorithm = "session_based_days_9000_session_300_contribution_5_threshold_15_limit_50_skip_30"

var (
	// ErrNotFound: the service does not know it.
	ErrNotFound = errors.New("not known there")
	// ErrBusy: the service asked to come back later.
	ErrBusy = errors.New("service busy")
	// ErrAway: the service failed on its side, for now.
	ErrAway = errors.New("service failed")
)

// Wanted is a song another service named, to be found in the library.
type Wanted struct {
	Title, Artist, Album string
	RecordingMBID        string
}

// gate spaces a service's requests, so a whole library looked up in the
// background stays under its limits (Deezer: 50 requests in 5 seconds).
type gate struct {
	mu    sync.Mutex
	next  time.Time
	space time.Duration
}

func (g *gate) wait(ctx context.Context) error {
	g.mu.Lock()
	now := time.Now()
	at := now
	if g.next.After(now) {
		at = g.next
	}
	g.next = at.Add(g.space)
	g.mu.Unlock()
	select {
	case <-time.After(at.Sub(now)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// client is what both services share: one connection, a user agent that
// says who asks, spaced requests.
type client struct {
	http  *http.Client
	agent string
	gate  gate
}

func (c *client) getJSON(ctx context.Context, address string, into any) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	return c.doJSON(req, into)
}

func (c *client) postJSON(ctx context.Context, address string, body, into any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	_, err = c.doJSON(req, into)
	return err
}

func (c *client) doJSON(req *http.Request, into any) (*http.Response, error) {
	if err := c.gate.wait(req.Context()); err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.agent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp, err
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		return resp, ErrBusy
	case resp.StatusCode == http.StatusNotFound:
		return resp, ErrNotFound
	case resp.StatusCode >= 500:
		return resp, fmt.Errorf("%w: HTTP %d", ErrAway, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return resp, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp, json.Unmarshal(data, into)
}

// ListenBrainz asks by MusicBrainz id, so it is never wrong about who is
// meant, and knows nothing without one. The labs API where it can: the
// main one answered anonymous GETs with a page that verifies a browser
// (2026-12-14) and data again a week later, so only TopSongs relies on it.
type ListenBrainz struct {
	client
	Labs, API string
}

// Recording is one ListenBrainz names as similar.
type recording struct {
	MBID    string `json:"recording_mbid"`
	Name    string `json:"recording_name"`
	Artist  string `json:"artist_credit_name"`
	Release string `json:"release_name"`
	Score   int    `json:"score"`
}

// SimilarRecordings are songs often listened to around the recording, the
// most similar first.
func (lb *ListenBrainz) SimilarRecordings(ctx context.Context, mbid string, limit int) ([]Wanted, error) {
	if mbid == "" {
		return nil, ErrNotFound
	}
	var found []recording
	q := url.Values{"recording_mbids": {mbid}, "algorithm": {listenBrainzAlgorithm}}
	if _, err := lb.getJSON(ctx, lb.Labs+"/similar-recordings/json?"+q.Encode(), &found); err != nil {
		return nil, err
	}
	// The labs API answers neither in order nor without repeats.
	slices.SortFunc(found, func(a, b recording) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.MBID, b.MBID))
	})
	found = slices.CompactFunc(found, func(a, b recording) bool { return a.MBID == b.MBID })
	var out []Wanted
	for _, r := range found[:min(len(found), limit)] {
		out = append(out, Wanted{Title: r.Name, Artist: r.Artist, Album: r.Release, RecordingMBID: r.MBID})
	}
	return out, nil
}

// SimilarArtists are artists often listened to around it.
func (lb *ListenBrainz) SimilarArtists(ctx context.Context, mbid string, limit int) ([]store.SimilarArtist, error) {
	if mbid == "" {
		return nil, ErrNotFound
	}
	var found []struct {
		MBID  string `json:"artist_mbid"`
		Name  string `json:"name"`
		Score int    `json:"score"`
	}
	q := url.Values{"artist_mbids": {mbid}, "algorithm": {listenBrainzAlgorithm}}
	if _, err := lb.getJSON(ctx, lb.Labs+"/similar-artists/json?"+q.Encode(), &found); err != nil {
		return nil, err
	}
	slices.SortStableFunc(found, func(a, b struct {
		MBID  string `json:"artist_mbid"`
		Name  string `json:"name"`
		Score int    `json:"score"`
	}) int {
		return cmp.Compare(b.Score, a.Score)
	})
	var out []store.SimilarArtist
	for _, a := range found[:min(len(found), limit)] {
		out = append(out, store.SimilarArtist{Name: a.Name, MBID: a.MBID})
	}
	return out, nil
}

// wholeTenth is more than the most listened tenth of any artist's recordings.
const wholeTenth = 5000

// played is a recording and how often it was listened to.
type played struct {
	MBID  string `json:"recording_mbid"`
	Count int    `json:"total_listen_count"`
}

// TopSongs are the most listened songs, best first, of the artist and of up
// to similar others like it, at most each of every one, by MusicBrainz id.
// The endpoint is LB Radio's: the one for an artist's top recordings has
// wanted a token at times. It draws at random from the range asked for, so
// the top tenth is asked for whole and sorted here, and an artist alone with
// too few recordings for that is asked for whole. It names recordings by id
// only, so another request asks what they are called.
func (lb *ListenBrainz) TopSongs(ctx context.Context, mbid string, similar, each int) (map[string][]Wanted, error) {
	found, err := lb.radio(ctx, mbid, similar, 90)
	if err == nil && similar == 0 && len(found[mbid]) < each {
		found, err = lb.radio(ctx, mbid, 0, 0)
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for artist, recordings := range found {
		slices.SortStableFunc(recordings, func(a, b played) int { return cmp.Compare(b.Count, a.Count) })
		found[artist] = recordings[:min(each, len(recordings))]
		for _, r := range found[artist] {
			ids = append(ids, r.MBID)
		}
	}
	if len(ids) == 0 {
		return nil, ErrNotFound
	}
	type named struct {
		Name string `json:"name"`
	}
	var names map[string]struct {
		Recording, Artist, Release named
	}
	body := map[string]any{"recording_mbids": ids, "inc": "artist release"}
	if err := lb.postJSON(ctx, lb.API+"/1/metadata/recording/", body, &names); err != nil {
		return nil, err
	}
	out := map[string][]Wanted{}
	for artist, recordings := range found {
		for _, r := range recordings {
			if n, ok := names[r.MBID]; ok && n.Recording.Name != "" {
				out[artist] = append(out[artist], Wanted{Title: n.Recording.Name, Artist: n.Artist.Name,
					Album: n.Release.Name, RecordingMBID: r.MBID})
			}
		}
	}
	return out, nil
}

// radio is what LB Radio has for an artist and up to similar others, from
// the given percentile of listens on.
func (lb *ListenBrainz) radio(ctx context.Context, mbid string, similar, from int) (map[string][]played, error) {
	var found map[string][]played
	q := url.Values{"mode": {"easy"}, "pop_begin": {strconv.Itoa(from)}, "pop_end": {"100"},
		"count": {strconv.Itoa(wholeTenth * (similar + 1))}, "max_similar_artists": {strconv.Itoa(similar)},
		"max_recordings_per_artist": {strconv.Itoa(wholeTenth)}}
	_, err := lb.getJSON(ctx, lb.API+"/1/lb-radio/artist/"+url.PathEscape(mbid)+"?"+q.Encode(), &found)
	return found, err
}

// Deezer asks by name: it finds an artist only when the name matches.
type Deezer struct {
	client
	API string
	// probe asks for a picture without following its redirect.
	probe *http.Client
	// PictureHosts are the domains pictures come from, Fanart.tv's too: an
	// address an answer names elsewhere is not fetched.
	PictureHosts []string
}

type deezerArtist struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	PictureXL  string `json:"picture_xl"`
	PictureBig string `json:"picture_big"`
	Fans       int    `json:"nb_fan"`
}

// deezerError is how Deezer refuses, with 200: quota (4) means later.
type deezerError struct {
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (d *Deezer) get(ctx context.Context, path string, into any) error {
	var raw json.RawMessage
	if _, err := d.getJSON(ctx, d.API+path, &raw); errors.Is(err, ErrNotFound) {
		// An artist Deezer does not know is a 200 with an error; a real 404
		// is the address gone, which says nothing about the artist.
		return errors.New("deezer HTTP 404")
	} else if err != nil {
		return err
	}
	var refused deezerError
	if json.Unmarshal(raw, &refused) == nil && refused.Error != nil {
		if refused.Error.Code == 4 {
			return ErrBusy
		}
		if refused.Error.Code == 800 {
			return ErrNotFound
		}
		return fmt.Errorf("deezer %d: %s", refused.Error.Code, refused.Error.Message)
	}
	return json.Unmarshal(raw, into)
}

// FindArtist is the artist of that name, the first of artistsNamed.
func (d *Deezer) FindArtist(ctx context.Context, name string) (*deezerArtist, error) {
	named, err := d.artistsNamed(ctx, name)
	if err != nil {
		return nil, err
	}
	return &named[0], nil
}

// namesakesAsked is how many artists of one name FindByTitles looks at: two
// requests each.
const namesakesAsked = 5

// FindByTitles is the artist of that name Deezer has most of the titles of,
// for a name several artists share. ErrNotFound when it has none of anyone.
func (d *Deezer) FindByTitles(ctx context.Context, name string, titles []string) (*deezerArtist, error) {
	named, err := d.artistsNamed(ctx, name)
	if err != nil {
		return nil, err
	}
	ours := map[string]bool{}
	for _, t := range titles {
		ours[bareTitle(t)] = true
	}
	// What says nothing about who it is: an album called like the artist.
	delete(ours, bareTitle(name))
	delete(ours, "")
	var found *deezerArtist
	most := 0
	for i := range named[:min(len(named), namesakesAsked)] {
		theirs, err := d.titles(ctx, named[i].ID)
		if err != nil {
			return nil, err
		}
		shared := map[string]bool{}
		for _, t := range theirs {
			if key := bareTitle(t); ours[key] {
				shared[key] = true
			}
		}
		if len(shared) > most {
			found, most = &named[i], len(shared)
		}
	}
	if found == nil {
		return nil, ErrNotFound
	}
	return found, nil
}

// titles are the names of an artist's albums, singles and most played tracks.
func (d *Deezer) titles(ctx context.Context, id int64) ([]string, error) {
	var out []string
	for _, list := range []string{"albums", "top"} {
		var found struct {
			Data []struct {
				Title string `json:"title"`
			} `json:"data"`
		}
		err := d.get(ctx, "/artist/"+strconv.FormatInt(id, 10)+"/"+list+"?limit=100", &found)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		for _, t := range found.Data {
			out = append(out, t.Title)
		}
	}
	return out, nil
}

// artistsNamed are the artists of that name, at least one: an exact match
// before one in other case, then the one with the most fans, as Deezer's own
// order puts namesakes anywhere.
func (d *Deezer) artistsNamed(ctx context.Context, name string) ([]deezerArtist, error) {
	var found struct {
		Data []deezerArtist `json:"data"`
	}
	q := url.Values{"q": {name}, "order": {"RANKING"}, "limit": {"50"}}
	if err := d.get(ctx, "/search/artist?"+q.Encode(), &found); err != nil {
		return nil, err
	}
	rank := func(a deezerArtist) int {
		switch {
		case a.Name == name:
			return 2
		case strings.EqualFold(a.Name, name):
			return 1
		}
		return 0
	}
	slices.SortStableFunc(found.Data, func(a, b deezerArtist) int {
		return cmp.Or(cmp.Compare(rank(b), rank(a)), cmp.Compare(b.Fans, a.Fans))
	})
	named := slices.DeleteFunc(found.Data, func(a deezerArtist) bool { return rank(a) == 0 })
	if len(named) == 0 {
		return nil, ErrNotFound
	}
	return named, nil
}

// Related are the artists Deezer relates to one.
func (d *Deezer) Related(ctx context.Context, id int64, limit int) ([]store.SimilarArtist, error) {
	var found struct {
		Data []deezerArtist `json:"data"`
	}
	if err := d.get(ctx, "/artist/"+strconv.FormatInt(id, 10)+"/related", &found); err != nil {
		return nil, err
	}
	var out []store.SimilarArtist
	for _, a := range found.Data[:min(len(found.Data), limit)] {
		out = append(out, store.SimilarArtist{Name: a.Name})
	}
	return out, nil
}

// Top are an artist's most played tracks on Deezer.
func (d *Deezer) Top(ctx context.Context, id int64, artist string, limit int) ([]Wanted, error) {
	var found struct {
		Data []struct {
			Title string `json:"title"`
			Album struct {
				Title string `json:"title"`
			} `json:"album"`
		} `json:"data"`
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if err := d.get(ctx, "/artist/"+strconv.FormatInt(id, 10)+"/top?"+q.Encode(), &found); err != nil {
		return nil, err
	}
	var out []Wanted
	for _, t := range found.Data {
		out = append(out, Wanted{Title: t.Title, Artist: artist, Album: t.Album.Title})
	}
	return out, nil
}

// emptyPicture is the address Deezer gives an artist without a picture;
// emptyPictureHash is where its CDN sends one that turned out empty.
var emptyPicture = regexp.MustCompile(`/images/[^/]+//`)

const emptyPictureHash = "/d41d8cd98f00b204e9800998ecf8427e/"

// Picture is the address of the artist's picture, "" for none.
func (d *Deezer) Picture(ctx context.Context, a *deezerArtist) (string, error) {
	picture := cmp.Or(a.PictureXL, a.PictureBig)
	if picture == "" || emptyPicture.MatchString(picture) {
		return "", nil
	}
	if err := d.gate.wait(ctx); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, picture, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", d.agent)
	resp, err := d.probe.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	switch {
	// A CDN that will not answer HEAD still has the picture; fetching it
	// tells, and falls back to the album's cover when it is not there.
	case resp.StatusCode == http.StatusOK, resp.StatusCode == http.StatusMethodNotAllowed:
		return picture, nil
	case resp.StatusCode >= 300 && resp.StatusCode < 400 && strings.Contains(resp.Header.Get("Location"), emptyPictureHash):
		return "", nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		return "", ErrBusy
	}
	return "", fmt.Errorf("picture HTTP %d", resp.StatusCode)
}

// FetchPicture downloads a picture for the cover cache.
func (d *Deezer) FetchPicture(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || !slices.ContainsFunc(d.PictureHosts, func(host string) bool {
		return u.Hostname() == host || strings.HasSuffix(u.Hostname(), "."+host)
	}) {
		return nil, fmt.Errorf("not an artist picture's address: %q", address)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", d.agent)
	// Without following a redirect: the host was checked, not where it
	// would send.
	resp, err := d.probe.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("picture HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 20<<20))
}
