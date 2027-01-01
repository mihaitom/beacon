// Package similar answers similar songs, an artist's top songs and similar
// artists, and finds artists' pictures, as Navidrome does with its default
// sources: ListenBrainz by MusicBrainz id, Deezer by name, then the library
// itself (docs/plans/own-library.md, "Phase 5 so far"). Asking the
// services can be switched off; the library's own answers remain.
package similar

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

const (
	// refreshAfter is how long what was looked up about an artist holds.
	refreshAfter = 7 * 24 * time.Hour
	// remembered is how long similar recordings and top songs are kept in
	// memory: Beacon asks again whenever its queue runs low.
	remembered = time.Hour
	// askFor bounds one question to a service, budget all of them for one
	// answer: what came by then is used, the library tops up the rest.
	askFor = 15 * time.Second
	// similarArtists is how many similar artists a mix draws on.
	similarArtists = 15
	// seeds is how many songs of an album or artist stand for it.
	seeds = 5
)

// Service answers from the services and the library.
type Service struct {
	Store  *store.Store
	LB     *ListenBrainz
	Deezer *Deezer
	// Fanart has pictures of artists Deezer has none of; nil without connect.
	Fanart *Fanart
	Log    *slog.Logger
	// idsPaused is until when RunPictures leaves MusicBrainz alone.
	idsPaused time.Time

	memo memo

	lookMu  sync.Mutex
	looking map[string]*lookup

	wake chan struct{}

	// Budget bounds the services' part of one answer: what came by then is
	// used, the library tops up the rest.
	Budget time.Duration
}

type lookup struct {
	done chan struct{}
	info *store.ArtistInfo
	err  error
}

// Addresses are where the services are asked, and how far apart.
type Addresses struct {
	Labs, ListenBrainz, Deezer string
	// PictureHosts are the domains pictures may be fetched from.
	PictureHosts []string
	// DeezerSpace and ListenBrainzSpace keep requests apart, so a whole
	// library looked up stays under the services' limits.
	DeezerSpace, ListenBrainzSpace time.Duration
}

// Real are the services' own addresses. Deezer allows 50 requests in 5
// seconds; ListenBrainz asks clients to keep it gentle.
var Real = Addresses{
	Labs: ListenBrainzLabs, ListenBrainz: ListenBrainzAPI, Deezer: DeezerAPI, PictureHosts: []string{"dzcdn.net", "fanart.tv", "wikimedia.org"},
	DeezerSpace: 110 * time.Millisecond, ListenBrainzSpace: 250 * time.Millisecond,
}

// New asks the services at their real addresses.
func New(st *store.Store, version string, log *slog.Logger) *Service {
	return NewAt(st, version, log, Real)
}

// NewAt asks the services at the addresses given.
func NewAt(st *store.Store, version string, log *slog.Logger, at Addresses) *Service {
	agent := "Beacon/" + version + " ( https://github.com/mihaitom/beacon )"
	plain := &http.Client{Timeout: 15 * time.Second}
	probe := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return &Service{
		Store: st,
		Log:   log,
		LB: &ListenBrainz{client: client{http: plain, agent: agent, gate: gate{space: at.ListenBrainzSpace}},
			Labs: at.Labs, API: at.ListenBrainz},
		Deezer: &Deezer{client: client{http: plain, agent: agent, gate: gate{space: at.DeezerSpace}},
			API: at.Deezer, probe: probe, PictureHosts: at.PictureHosts},
		looking: map[string]*lookup{},
		wake:    make(chan struct{}, 1),
		Budget:  20 * time.Second,
	}
}

func (s *Service) on(ctx context.Context) bool { return s.Store.ExternalInfoOn(ctx) }

type answerKey struct{}

// answer is what one answer shares across everything it asks: the
// services' budget, and the artist index, built once.
type answer struct {
	deadline time.Time
	mu       sync.Mutex
	idx      *artistIndex

	topsMu sync.Mutex
	// mixOf is the artist an artist mix is made around, tops what
	// ListenBrainz said when it was asked for this answer.
	mixOf string
	tops  map[string][]Wanted
}

// answering marks ctx as one answer, unless it is one already: every
// public call starts here, so the calls an answer makes share it.
func (s *Service) answering(ctx context.Context) context.Context {
	if _, ok := ctx.Value(answerKey{}).(*answer); ok {
		return ctx
	}
	return context.WithValue(ctx, answerKey{}, &answer{deadline: time.Now().Add(s.Budget)})
}

// asking is the context to ask a service in: ctx's, bounded by askFor and
// by what is left of the answer's budget. The library's own queries keep
// ctx, so a spent budget never fails them.
func asking(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline := time.Now().Add(askFor)
	if a, ok := ctx.Value(answerKey{}).(*answer); ok && a.deadline.Before(deadline) {
		deadline = a.deadline
	}
	return context.WithDeadline(ctx, deadline)
}

// transient is a failure worth asking again soon: the service busy or
// away, or the time up. Anything else (an answer not understood, a status
// not expected) would fail the same way next time.
func transient(err error) bool {
	var urlErr *url.Error
	return errors.Is(err, ErrBusy) || errors.Is(err, ErrAway) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, context.Canceled) || errors.As(err, &urlErr)
}

// FetchPicture downloads an artist's picture, for the cover cache.
func (s *Service) FetchPicture(ctx context.Context, url string) ([]byte, error) {
	if !s.on(ctx) {
		return nil, errors.New("asking other services is off")
	}
	return s.Deezer.FetchPicture(ctx, url)
}

// Info is what is known about an artist. One never asked about is looked
// up now; a stale one is answered as it is and asked again in the
// background. Nil while asking is off, or when nobody could be asked;
// with only Deezer away it is ListenBrainz's part.
func (s *Service) Info(ctx context.Context, a *store.Artist) *store.ArtistInfo {
	ctx = s.answering(ctx)
	if !s.on(ctx) {
		return nil
	}
	info, err := s.Store.ArtistInfo(ctx, a.ID)
	switch {
	case err == nil:
		if time.Since(time.Unix(info.FetchedAt, 0)) > refreshAfter {
			s.Wake()
		}
		return info
	case !errors.Is(err, store.ErrNotFound):
		s.Log.Warn("artist info not read", "artist", a.Name, "err", err)
		return nil
	}
	info, err = s.lookUp(ctx, a)
	if err != nil {
		s.Log.Debug("artist not looked up", "artist", a.Name, "err", err)
	}
	return info
}

// lookUp asks the services about an artist and keeps the answer: one ask
// per artist at a time, the others wait for it. An artist neither knows
// is kept as such, so it is not asked again before the next refresh.
func (s *Service) lookUp(ctx context.Context, a *store.Artist) (*store.ArtistInfo, error) {
	s.lookMu.Lock()
	if l, ok := s.looking[a.ID]; ok {
		s.lookMu.Unlock()
		select {
		case <-l.done:
			return l.info, l.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	l := &lookup{done: make(chan struct{})}
	s.looking[a.ID] = l
	s.lookMu.Unlock()

	l.info, l.err = s.ask(ctx, a)
	close(l.done)
	s.lookMu.Lock()
	delete(s.looking, a.ID)
	s.lookMu.Unlock()
	return l.info, l.err
}

// ask keeps what the services said. ListenBrainz goes first, so a Deezer
// that hangs does not use up its time. A transient failure keeps the
// answer from being kept, so it is asked again soon; the info then returned
// beside the error is what is known without Deezer. On any other failure
// of Deezer's its part stays as it was kept before: a service that starts
// refusing says nothing about the artist.
func (s *Service) ask(ctx context.Context, a *store.Artist) (*store.ArtistInfo, error) {
	before, err := s.Store.ArtistInfo(ctx, a.ID)
	if errors.Is(err, store.ErrNotFound) {
		before = &store.ArtistInfo{}
	} else if err != nil {
		return nil, err
	}
	net, cancel := asking(ctx)
	defer cancel()
	lb, err := remember(&s.memo, "lb-artists:"+a.MBID, func() ([]store.SimilarArtist, error) {
		return s.LB.SimilarArtists(net, a.MBID, similarArtists)
	})
	if transient(err) {
		return nil, err
	}
	s.partly(a, "listenbrainz", err)

	info, err := s.askDeezer(net, a, before)
	if a.MBID == "" && len(info.Similar) == 0 {
		byName, nameErr := s.similarByName(net, a)
		if transient(nameErr) && err == nil {
			return nil, nameErr
		}
		lb = byName
	}
	info.ArtistID = a.ID
	info.Similar = mergeArtists(info.Similar, lb)
	if err != nil {
		if info.DeezerID == 0 && len(info.Similar) == 0 {
			return nil, err
		}
		return &info, err
	}
	info.FetchedAt = time.Now().Unix()
	if err := s.Store.SaveArtistInfo(ctx, info); err != nil {
		return nil, err
	}
	return &info, nil
}

// similarByName are ListenBrainz's similar artists for one whose files name
// no MusicBrainz id. Only where Deezer has none: the id costs a request to
// MusicBrainz, which allows one a second.
func (s *Service) similarByName(ctx context.Context, a *store.Artist) ([]store.SimilarArtist, error) {
	mbid, err := s.mbidOf(ctx, a)
	if err != nil {
		return nil, err
	}
	return remember(&s.memo, "lb-artists:"+mbid, func() ([]store.SimilarArtist, error) {
		return s.LB.SimilarArtists(ctx, mbid, similarArtists)
	})
}

// mbidOf is the artist's MusicBrainz id, from its files or by its name.
func (s *Service) mbidOf(ctx context.Context, a *store.Artist) (string, error) {
	if a.MBID != "" {
		return a.MBID, nil
	}
	if s.Fanart == nil {
		return "", ErrNotFound
	}
	return remember(&s.memo, "mbid:"+a.Name, func() (string, error) {
		return s.Fanart.ArtistID(ctx, a.Name)
	})
}

// askDeezer is Deezer's part of an artist's info: what it does not answer
// is taken from before. The error is a transient one, or nil.
func (s *Service) askDeezer(ctx context.Context, a *store.Artist, before *store.ArtistInfo) (store.ArtistInfo, error) {
	kept := store.ArtistInfo{DeezerID: before.DeezerID, ImageURL: before.ImageURL, Similar: before.Similar}
	shared, err := s.Store.SharesName(ctx, a.ID)
	if err != nil {
		return kept, err
	}
	dz, err := s.findOnDeezer(ctx, a, shared)
	switch {
	case errors.Is(err, ErrNotFound) && before.DeezerID != 0 && !shared:
		// It was there: a search gone empty is no reason to lose the picture.
		return kept, nil
	case errors.Is(err, ErrNotFound):
		return store.ArtistInfo{}, nil
	case transient(err):
		return kept, err
	case err != nil:
		s.partly(a, "deezer", err)
		return kept, nil
	}
	info := store.ArtistInfo{DeezerID: dz.ID}
	info.Similar, err = s.Deezer.Related(ctx, dz.ID, similarArtists)
	if transient(err) {
		return kept, err
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.partly(a, "related", err)
		info.Similar = before.Similar
	}
	info.ImageURL, err = s.Deezer.Picture(ctx, dz)
	if ctx.Err() != nil {
		return kept, ctx.Err()
	}
	if err != nil {
		s.partly(a, "picture", err)
		if dz.ID == before.DeezerID {
			info.ImageURL = before.ImageURL
		}
	}
	return info, nil
}

// findOnDeezer is the artist at Deezer. The name alone does not say who is
// meant where the library has several of it, so there its titles decide.
func (s *Service) findOnDeezer(ctx context.Context, a *store.Artist, shared bool) (*deezerArtist, error) {
	if !shared {
		return s.Deezer.FindArtist(ctx, a.Name)
	}
	titles, err := s.Store.ArtistTitles(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	return s.Deezer.FindByTitles(ctx, a.Name, titles)
}

func (s *Service) partly(a *store.Artist, part string, err error) {
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.Log.Debug("artist only partly looked up", "artist", a.Name, "part", part, "err", err)
	}
}

// mergeArtists adds to Deezer's related artists ListenBrainz's not named
// yet, ListenBrainz's id kept for one named by both.
func mergeArtists(deezer, lb []store.SimilarArtist) []store.SimilarArtist {
	at := map[string]int{}
	for i, a := range deezer {
		at[nameKey(a.Name)] = i
	}
	for _, a := range lb {
		if i, ok := at[nameKey(a.Name)]; ok {
			deezer[i].MBID = a.MBID
			continue
		}
		at[nameKey(a.Name)] = len(deezer)
		deezer = append(deezer, a)
	}
	return deezer
}

// Wake asks the background lookups to start soon; never blocks.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run looks up, in the background, the artists never asked about and
// those whose answer is old, a few at a time, so the pictures are there
// before anyone opens the artist list.
func (s *Service) Run(ctx context.Context) {
	for {
		wait := s.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

// refresh looks up one batch and says when to look again.
func (s *Service) refresh(ctx context.Context) time.Duration {
	if !s.on(ctx) {
		return time.Hour
	}
	artists, err := s.Store.ArtistsToLookUp(ctx, time.Now().Add(-refreshAfter), 20)
	if err != nil {
		s.Log.Error("artists to look up not read", "err", err)
		return time.Hour
	}
	looked := 0
	for _, a := range artists {
		_, err := s.lookUp(ctx, a)
		switch {
		case err == nil:
			looked++
		case ctx.Err() != nil:
			return time.Hour
		case errors.Is(err, ErrBusy):
			// The service said to come back later: the rest wait too.
			return 10 * time.Minute
		default:
			// One artist away or too slow is no reason to leave the others.
			s.Log.Debug("artist not looked up", "artist", a.Name, "err", err)
		}
	}
	switch {
	case len(artists) == 0:
		return time.Hour
	case looked == 0:
		return 10 * time.Minute
	}
	return time.Second
}

// SimilarSongs answers getSimilarSongs for a song, album or artist.
func (s *Service) SimilarSongs(ctx context.Context, id string, count int, userID string, libs store.Libraries) ([]*store.Song, error) {
	if count <= 0 {
		return nil, nil
	}
	count = min(count, 500)
	ctx = s.answering(ctx)
	kind, err := s.Store.ItemType(ctx, id, libs)
	if err != nil {
		return nil, err
	}
	switch kind {
	case store.ItemSong:
		song, err := s.Store.Song(ctx, id, libs)
		if err != nil {
			return nil, err
		}
		return s.similarToSong(ctx, song, count, userID, libs)
	case store.ItemAlbum:
		return s.seedMix(ctx, "album", id, count, libs)
	default:
		artist, _, err := s.Store.Artist(ctx, id, libs)
		if err != nil {
			return nil, err
		}
		mix, err := s.artistMix(ctx, artist, count, userID, libs)
		if err != nil || len(mix) >= count {
			return mix, err
		}
		more, err := s.seedMix(ctx, "artist", id, count, libs)
		return topUp(mix, more, count), err
	}
}

// similarToSong: ListenBrainz's similar recordings, then the weighted top
// songs of the artist and its similar ones, then songs sharing a genre.
func (s *Service) similarToSong(ctx context.Context, song *store.Song, count int, userID string, libs store.Libraries) ([]*store.Song, error) {
	var mix []*store.Song
	if s.on(ctx) {
		recordings, err := s.similarRecordings(ctx, song.MBRecordingID)
		if err == nil {
			if mix, err = s.match(ctx, recordings, libs); err != nil {
				return nil, err
			}
		}
		if len(mix) < count && len(song.Artists) > 0 {
			if artist, _, err := s.Store.Artist(ctx, song.Artists[0].ID, libs); err == nil {
				more, err := s.artistMix(ctx, artist, count, userID, libs)
				if err != nil {
					return nil, err
				}
				mix = topUp(mix, more, count)
			}
		}
	}
	mix = without(mix, song.ID)
	if len(mix) < count {
		more, err := s.Store.SongsSharingGenre(ctx, song.ID, count, libs)
		if err != nil {
			return nil, err
		}
		mix = topUp(mix, more, count)
	}
	return mix[:min(len(mix), count)], nil
}

func (s *Service) similarRecordings(ctx context.Context, mbid string) ([]Wanted, error) {
	ctx, cancel := asking(ctx)
	defer cancel()
	return remember(&s.memo, "lb-rec:"+mbid, func() ([]Wanted, error) {
		return s.LB.SimilarRecordings(ctx, mbid, 100)
	})
}

// seedMix stands a few songs of an album or artist for it: their similar
// recordings merged and shuffled, those of their genres where there are
// none, the seeds themselves where there is nothing at all.
func (s *Service) seedMix(ctx context.Context, kind, id string, count int, libs store.Libraries) ([]*store.Song, error) {
	picked, err := s.Store.SampleSongs(ctx, kind, id, seeds, libs)
	if err != nil || len(picked) == 0 {
		return nil, err
	}
	on := s.on(ctx)
	var mix []*store.Song
	for _, seed := range picked {
		var found []*store.Song
		if on {
			if recordings, err := s.similarRecordings(ctx, seed.MBRecordingID); err == nil {
				if found, err = s.match(ctx, recordings, libs); err != nil {
					return nil, err
				}
			}
		}
		if len(found) == 0 {
			if found, err = s.Store.SongsSharingGenre(ctx, seed.ID, count, libs); err != nil {
				return nil, err
			}
		}
		mix = topUp(mix, found, len(mix)+len(found))
	}
	if len(mix) == 0 {
		mix = picked
	}
	rand.Shuffle(len(mix), func(i, j int) { mix[i], mix[j] = mix[j], mix[i] })
	return mix[:min(len(mix), count)], nil
}

// artistMix picks from the top songs of the artist and of its similar
// artists the library holds, weighted exactly as Navidrome: a song's
// weight is perArtist*4 less 4 per rank, the artist's own songs perArtist*10
// more, so its whole list outweighs the others' first songs.
func (s *Service) artistMix(ctx context.Context, artist *store.Artist, count int, userID string, libs store.Libraries) ([]*store.Song, error) {
	if a, ok := ctx.Value(answerKey{}).(*answer); ok {
		a.mixOf = artist.ID
	}
	artists := []*store.Artist{artist}
	if info := s.Info(ctx, artist); info != nil {
		idx, err := s.artistIndex(ctx)
		if err != nil {
			return nil, err
		}
		taken := map[string]bool{artist.ID: true}
		for _, sim := range info.Similar {
			for _, id := range idx.find(sim.Name, sim.MBID) {
				if taken[id] {
					continue
				}
				taken[id] = true
				if a, _, err := s.Store.Artist(ctx, id, libs); err == nil {
					artists = append(artists, a)
				}
			}
			if len(artists) > similarArtists {
				break
			}
		}
	}
	perArtist := max(count, 20)
	var chooser weighted
	for i, a := range artists {
		top, err := s.TopSongs(ctx, a, perArtist, userID, libs)
		if err != nil {
			return nil, err
		}
		if len(top) == 0 {
			if top, err = s.Store.SampleSongs(ctx, "artist", a.ID, 10, libs); err != nil {
				return nil, err
			}
		}
		bonus := 0
		if i == 0 {
			bonus = 10
		}
		weight := perArtist * (4 + bonus)
		for _, sg := range top {
			chooser.add(sg, max(weight, 1))
			weight -= 4
		}
	}
	return chooser.pick(count), nil
}

// TopSongs are an artist's most played songs the library holds, Deezer's
// or ListenBrainz's, topped up with the user's own most played and favourites.
func (s *Service) TopSongs(ctx context.Context, artist *store.Artist, count int, userID string, libs store.Libraries) ([]*store.Song, error) {
	ctx = s.answering(ctx)
	var top []*store.Song
	if s.on(ctx) {
		wanted, err := s.topWanted(ctx, artist, count)
		if err == nil {
			if top, err = s.match(ctx, wanted, libs); err != nil {
				return nil, err
			}
		}
	}
	if len(top) < count {
		own, err := s.Store.FavouriteSongsOf(ctx, artist.ID, userID, count, libs)
		if err != nil {
			return nil, err
		}
		top = topUp(top, own, count)
	}
	return top[:min(len(top), count)], nil
}

func (s *Service) topWanted(ctx context.Context, artist *store.Artist, count int) ([]Wanted, error) {
	var deezerID int64
	if info := s.Info(ctx, artist); info != nil {
		deezerID = info.DeezerID
	}
	net, cancel := asking(ctx)
	defer cancel()
	// Asked for generously: what the library lacks falls out in matching.
	limit := max(count*2, 50)
	// Not remembered without an id: the artist may be looked up a moment later.
	if deezerID != 0 {
		wanted, err := remember(&s.memo, "top:"+artist.ID, func() ([]Wanted, error) {
			return s.Deezer.Top(net, deezerID, artist.Name, limit)
		})
		if err == nil && len(wanted) > 0 {
			return wanted, nil
		}
	}
	return s.listenBrainzTop(net, artist, limit)
}

// listenBrainzTop is an artist's top songs where Deezer has none. For a mix
// ListenBrainz is asked once, about the artist it is made around and the
// similar ones together: its answers take seconds, too long for one each.
func (s *Service) listenBrainzTop(ctx context.Context, artist *store.Artist, limit int) ([]Wanted, error) {
	a, ok := ctx.Value(answerKey{}).(*answer)
	// In a mix only the artist it is made around is worth asking an id for.
	if !ok || artist.MBID == "" && a.mixOf != "" && a.mixOf != artist.ID {
		return nil, ErrNotFound
	}
	mbid, err := s.mbidOf(ctx, artist)
	if err != nil {
		return nil, err
	}
	a.topsMu.Lock()
	defer a.topsMu.Unlock()
	if a.tops == nil {
		others, each := 0, limit
		if a.mixOf != "" {
			if a.mixOf != artist.ID {
				return nil, ErrNotFound
			}
			others, each = similarArtists, 20
		}
		// Once per answer, whatever comes of it.
		a.tops = map[string][]Wanted{}
		tops, err := remember(&s.memo, fmt.Sprintf("lb-top:%s:%d", mbid, others), func() (map[string][]Wanted, error) {
			return s.LB.TopSongs(ctx, mbid, others, each)
		})
		if err != nil {
			return nil, err
		}
		if tops != nil {
			a.tops = tops
		}
	}
	if len(a.tops[mbid]) == 0 {
		return nil, ErrNotFound
	}
	return a.tops[mbid], nil
}

// ArtistByName is the library artist getTopSongs names, as Navidrome finds
// it: the name as spelled, else folded.
func (s *Service) ArtistByName(ctx context.Context, name string, libs store.Libraries) (*store.Artist, error) {
	idx, err := s.artistIndex(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range idx.byName[nameKey(name)] {
		if a, _, err := s.Store.Artist(ctx, id, libs); err == nil {
			return a, nil
		}
	}
	return nil, store.ErrNotFound
}

// SimilarArtists are the artists similar to one: those the library holds,
// and with notPresent the others by name.
func (s *Service) SimilarArtists(ctx context.Context, artist *store.Artist, count int, notPresent bool, libs store.Libraries) (present []*store.Artist, others []string, err error) {
	ctx = s.answering(ctx)
	info := s.Info(ctx, artist)
	if info == nil {
		return nil, nil, nil
	}
	idx, err := s.artistIndex(ctx)
	if err != nil {
		return nil, nil, err
	}
	taken := map[string]bool{artist.ID: true}
	for _, sim := range info.Similar {
		if len(present)+len(others) >= count {
			break
		}
		var found *store.Artist
		for _, id := range idx.find(sim.Name, sim.MBID) {
			if taken[id] {
				continue
			}
			if a, _, err := s.Store.Artist(ctx, id, libs); err == nil {
				found = a
				break
			}
		}
		switch {
		case found != nil:
			taken[found.ID] = true
			present = append(present, found)
		case notPresent && !strings.EqualFold(sim.Name, artist.Name) && sim.Name != tags.VariousArtists:
			others = append(others, sim.Name)
		}
	}
	return present, others, nil
}

// topUp adds more's songs not in mix yet, up to count.
func topUp(mix, more []*store.Song, count int) []*store.Song {
	in := make(map[string]bool, len(mix))
	for _, sg := range mix {
		in[sg.ID] = true
	}
	for _, sg := range more {
		if len(mix) >= count {
			break
		}
		if !in[sg.ID] {
			in[sg.ID] = true
			mix = append(mix, sg)
		}
	}
	return mix
}

func without(songs []*store.Song, id string) []*store.Song {
	out := songs[:0]
	for _, sg := range songs {
		if sg.ID != id {
			out = append(out, sg)
		}
	}
	return out
}

// weighted picks songs at random, each as likely as its weight, each once.
type weighted struct {
	songs   []*store.Song
	weights []int
	total   int
}

func (w *weighted) add(sg *store.Song, weight int) {
	w.songs = append(w.songs, sg)
	w.weights = append(w.weights, weight)
	w.total += weight
}

func (w *weighted) pick(count int) []*store.Song {
	var out []*store.Song
	taken := map[string]bool{}
	for len(out) < count && w.total > 0 {
		r := rand.IntN(w.total)
		i := 0
		for ; r >= w.weights[i]; i++ {
			r -= w.weights[i]
		}
		sg := w.songs[i]
		w.total -= w.weights[i]
		w.weights[i] = 0
		// A song credited to two of the artists is in twice: once is enough.
		if !taken[sg.ID] {
			taken[sg.ID] = true
			out = append(out, sg)
		}
	}
	return out
}

// memo keeps answers for a while, at most a few thousand.
type memo struct {
	mu      sync.Mutex
	entries map[string]memoEntry
}

type memoEntry struct {
	value any
	until time.Time
}

const memoMax = 5000

func remember[T any](m *memo, key string, ask func() (T, error)) (T, error) {
	m.mu.Lock()
	if e, ok := m.entries[key]; ok && time.Now().Before(e.until) {
		m.mu.Unlock()
		return e.value.(T), nil
	}
	m.mu.Unlock()
	v, err := ask()
	if err != nil && !errors.Is(err, ErrNotFound) {
		return v, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil || len(m.entries) >= memoMax {
		now := time.Now()
		kept := map[string]memoEntry{}
		for k, e := range m.entries {
			if now.Before(e.until) && len(kept) < memoMax/2 {
				kept[k] = e
			}
		}
		m.entries = kept
	}
	m.entries[key] = memoEntry{value: v, until: time.Now().Add(remembered)}
	return v, err
}
