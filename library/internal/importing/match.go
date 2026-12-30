package importing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/mihaitom/beacon/library/internal/playreport"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// Match is the release an album likely is (connect/core/tag_match.py, best).
type Match struct {
	// Release is passed on to the page as it came.
	Release json.RawMessage                `json:"release"`
	Fields  map[string]map[string][]string `json:"fields"` // by the song's id
	Clear   bool                           `json:"clear"`
	// Incomplete: songs of the album are missing, but those there are its
	// without a doubt.
	Incomplete bool    `json:"incomplete"`
	Doubts     []Doubt `json:"doubts"`
	// Joins: asked Together, one release has a track of its own for every
	// file.
	Joins bool `json:"joins"`
	// Unlikely: it can hardly be the album, but no shop has one either.
	Unlikely bool `json:"unlikely,omitempty"`
	// Shops: they were asked as well, had MusicBrainz none.
	Shops bool `json:"shops,omitempty"`
	// Judged is the Judging it was found by.
	Judged int `json:"judged,omitempty"`

	// Here is the match in a library that has the album in another edition,
	// by the library's id (Album.In).
	Here map[int64]*Match `json:"here,omitempty"`

	// named are the Fields with the ids the songs have (Named).
	named map[string]map[string][]string
	// as are the songs as their tags would then describe them.
	as map[string]store.AlbumSong
}

// Judging counts the changes to how connect judges a match (tag_match.py,
// best). What was doubtful by an earlier one is asked for again.
const Judging = 4

// The last changes that took doubts away, and that found new ones: only
// those change what is thought of a doubtful match, and of a sure one.
const (
	fewerDoubts = 4
	moreDoubts  = 4
)

// JudgedAnew says whether a match may be thought of differently by now.
func JudgedAnew(sure bool, judged int) bool {
	if sure {
		return judged < moreDoubts
	}
	return judged < fewerDoubts
}

// Outdated: it may be in doubt by now, or no longer.
func (m *Match) Outdated() bool {
	return m != nil && JudgedAnew(m.Clear || m.Incomplete, m.Judged)
}

// DoubtLengths: most songs are of another length than their tracks.
const DoubtLengths = "lengths"

// Doubt is a reason to look first: have of so many.
type Doubt struct {
	Kind string `json:"kind"`
	Have int    `json:"have"`
	Of   int    `json:"of"`
}

// release is what of a Match's release is needed here.
type release struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
	ReleaseGroup string `json:"releaseGroup"`
	Own          bool   `json:"own"` // the files name it
	// Source is the shop it is from, "" for MusicBrainz.
	Source string `json:"source"`
}

func (m *Match) release() release {
	var r release
	_ = json.Unmarshal(m.Release, &r)
	return r
}

// fromShop: only Deezer or the iTunes Store has it, so it has no ids.
func (m *Match) fromShop() bool { return m != nil && m.release().Source != "" }

// passing: MusicBrainz may soon have the album, or a better one.
func (m *Match) passing() bool { return m == nil || m.fromShop() || m.Unlikely }

// ReleaseID is the release's id at MusicBrainz, or in the shop it is from.
func (m *Match) ReleaseID() string { return m.release().ID }

// MatchFile is a file as connect wants it described.
type MatchFile struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Artist         string  `json:"artist"`
	Album          string  `json:"album"`
	AlbumArtist    string  `json:"albumartist"`
	Track          string  `json:"track"`
	Disc           string  `json:"disc"`
	Duration       float64 `json:"duration"`
	MBRelease      string  `json:"mb_release"`
	MBRecording    string  `json:"mb_recording"`
	MBReleaseTrack string  `json:"mb_releasetrack"`
}

// MatchRequest is an album to look for. Artist and Album are its folder's,
// for files that name none.
type MatchRequest struct {
	Files          []MatchFile     `json:"files"`
	Artist         string          `json:"artist"`
	Album          string          `json:"album"`
	TagPreferences json.RawMessage `json:"tagPreferences"`
	// Together: the files are parts that may be one album (Match.Joins).
	Together bool `json:"together,omitempty"`
	// Editions: only these releases are asked about, the first that the files
	// fit without a doubt, and Complete, with none missing.
	Editions []string `json:"editions,omitempty"`
	Complete bool     `json:"complete,omitempty"`
	// Shops: Deezer and the iTunes Store are asked where MusicBrainz has none.
	Shops bool `json:"shops,omitempty"`
	// ShopFound: one of theirs is known, so only MusicBrainz is asked, and
	// what it has said to be Unlikely or not.
	ShopFound bool `json:"shopFound,omitempty"`
	// Sounds are what a Listener heard in the files, by their id.
	Sounds map[string]Sound `json:"sounds,omitempty"`
}

// Sound is what AcoustID knows a song's sound as: nothing without ID.
type Sound struct {
	ID    string          `json:"id"`
	Sure  bool            `json:"sure"`
	Songs json.RawMessage `json:"songs"` // passed on as it came
	// Tagged: "same" or "other" than the title it was asked with, "" where
	// that cannot be said.
	Tagged string `json:"tagged,omitempty"`
}

// SongSound is a song to be recognised: by the AcoustID its file names, or
// else by its fingerprint.
type SongSound struct {
	ID          string  `json:"id"`
	AcoustID    string  `json:"acoustid,omitempty"`
	Fingerprint string  `json:"fingerprint,omitempty"`
	Duration    float64 `json:"duration"`
	// What the tags say, to have the sound held against them.
	Title     string `json:"title,omitempty"`
	Artist    string `json:"artist,omitempty"`
	Recording string `json:"recording,omitempty"`
}

// MaxSounds is how many songs a Listener takes at once.
const MaxSounds = 50

// ErrSoundKey: AcoustID wants a key of the administrator's.
var ErrSoundKey = errors.New("AcoustID needs to be connected")

// Listener asks AcoustID.
type Listener interface {
	Listen(ctx context.Context, songs []SongSound) (map[string]Sound, error)
}

// HeardSong is a song's tags and what was heard in it before.
type HeardSong struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Recording string `json:"recording"`
	Sound     Sound  `json:"sound"`
}

// Judge holds what was heard against the tags, as Sound.Tagged, without
// asking AcoustID. It takes MaxSounds songs at once.
type Judge interface {
	Judge(ctx context.Context, songs []HeardSong) (map[string]string, error)
}

// TaggedTrack is what a song's tags name: a recording, and where it is on a
// release.
type TaggedTrack struct {
	ID        string `json:"id"`
	Recording string `json:"recording"`
	Track     string `json:"track"`
}

// RivalSong is a song with the tags of another file too, and what it was heard
// as.
type RivalSong struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Artist    string  `json:"artist"`
	Recording string  `json:"recording"`
	Duration  float64 `json:"duration"`
	Sound     Sound   `json:"sound"`
}

// Lengths tells how long the tracks are, in seconds, by the songs' ids:
// without those MusicBrainz has no length of. It takes MaxSounds songs at
// once.
type Lengths interface {
	Lengths(ctx context.Context, songs []TaggedTrack) (map[string]float64, error)
	// Versions answers which of the songs are likely another version than
	// their tags name, one on a release of its own. As many at once.
	Versions(ctx context.Context, songs []RivalSong) ([]string, error)
}

// Matcher asks MusicBrainz and the cover archives.
type Matcher interface {
	// Match is nil for an album nobody asked has; an error says nothing about
	// it, but for ErrShopsAway.
	Match(ctx context.Context, r MatchRequest) (*Match, error)
	// Cover is nil when nobody has one.
	Cover(ctx context.Context, id, releaseGroup, artist, album string) ([]byte, error)
}

// Pictures says whether somebody else has a cover for a release whose own has
// none: another edition's in the archive, or a shop's. An error says nothing
// about it.
type Pictures interface {
	HasCover(ctx context.Context, releaseGroup, artist, album string) (bool, error)
}

// MaxMatched is how many files connect takes (routes/tagging.py).
const MaxMatched = 500

// askAgain is how long after no answer an album is asked for again, and
// askShopsAgain how long after only a shop gave none.
const (
	askAgain      = 5 * time.Minute
	askShopsAgain = 24 * time.Hour
)

// ErrShopsAway comes with what was found without them, which is not the last
// word.
var ErrShopsAway = errors.New("a shop did not answer")

func (j *Job) runMatches(ctx context.Context) {
	for ctx.Err() == nil {
		if j.matchNext(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-j.askNow:
		case <-time.After(askAgain):
		}
	}
}

// matchNext asks for one album; false when none waits.
func (j *Job) matchNext(ctx context.Context) bool {
	q, waits := j.nextToMatch()
	if !waits {
		return false
	}
	a := q.albums[0]
	if len(q.albums) > 1 {
		var parts []*Album
		for _, one := range q.albums {
			parts = append(parts, one.each()...)
		}
		a = joinedAlbum(joinedID(parts), parts)
	}
	match, err := j.ask(ctx, a, q.key != "")
	if ctx.Err() != nil {
		return false
	}
	partial := errors.Is(err, ErrShopsAway)
	if partial {
		err = nil
	}
	if err != nil {
		j.log.Info("no answer about an album in the import folder yet", "album", a.Name, "err", err)
	}
	// What a shop has holds until MusicBrainz has the album.
	if err == nil && q.key == "" && a.Match.fromShop() && (match == nil || match.Unlikely) {
		match = a.Match
	}
	// Not where nobody was asked: that costs nothing to find out again.
	keeps := err == nil && !partial && (match != nil || j.asks(a))
	if keeps && q.key != "" {
		j.keepAnswer(ctx, q.key, idsOf(a.each()), match)
	} else if keeps {
		j.keepAnswer(ctx, keyOf([]*Album{a}), nil, match)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if keeps && q.key == "" && j.matched != nil {
		j.matched[keyOf([]*Album{a})] = known{match, j.now()}
	}
	if q.key != "" {
		j.answeredTogether(q, a.parts, match, err)
		j.arrange(j.albums)
		return true
	}
	// Shown as it is now, unless its files changed meanwhile.
	now := j.albums[a.ID]
	if now == nil || now.files != a.files || now.State == Queued || now.State == Taking {
		return true
	}
	next := *now
	switch {
	case err != nil && (now.Matching == MatchFound || now.Matching == MatchNone):
		next.againAt = j.now().Add(askAgain) // what was found before still holds
	case err != nil:
		next.Matching, next.awayAt = MatchUnavailable, j.now()
	case match == nil && len(a.songs) > MaxMatched:
		next.Matching = MatchTooMany
	default:
		next = *now.answered(match)
		if partial {
			next.againAt = j.now().Add(askShopsAgain)
		} else if keeps && match.passing() {
			next.againAt = j.now().Add(noneKept)
		}
	}
	j.albums[a.ID] = &next
	if match != nil {
		j.arrange(j.albums) // two may turn out to be of one album
	}
	return true
}

// revisionOf is an album's songs and what was found for them, filesIn the
// first of the two.
func revisionOf(files, release string) string { return files + "-" + idOf(release) }

func filesIn(revision string) string {
	files, _, _ := strings.Cut(revision, "-")
	return files
}

// nextToMatch is what to ask for next: first those that may be parts of one
// album, which saves asking for each.
func (j *Job) nextToMatch() (inquiry, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	due := func(at time.Time) bool { return j.now().Sub(at) > askAgain }
	name := func(a *Album) string { return a.Folder + a.Name }
	var first *inquiry
	for i, q := range j.maybes {
		v := j.verdicts[q.key]
		if (v == nil || due(v.at)) && (first == nil || name(q.albums[0]) < name(first.albums[0])) {
			first = &j.maybes[i]
		}
	}
	if first != nil {
		return *first, true
	}
	var next *Album
	for _, a := range j.albums {
		if (a.State != Ready && a.State != Failed) || j.held[a.ID] {
			continue
		}
		waits := a.Matching == MatchWaiting || (a.Matching == MatchUnavailable && due(a.awayAt)) ||
			(!a.againAt.IsZero() && j.now().After(a.againAt))
		if waits && (next == nil || name(a) < name(next)) {
			next = a
		}
	}
	if next == nil {
		return inquiry{}, false
	}
	q := inquiry{albums: []*Album{next}}
	// Joined by hand: a release with all of its songs is wanted first.
	if v := j.verdicts[next.key]; next.said && !v.answered() && (v == nil || v.tries < triesTogether) {
		q.key = next.key
	}
	return q, true
}

func one(fields map[string][]string, name string) string {
	return strings.Join(fields[name], " / ")
}

// MatchFileOf describes a file by its fields.
func MatchFileOf(id string, f map[string][]string, duration float64) MatchFile {
	return MatchFile{ID: id, Title: one(f, "title"), Artist: one(f, "artist"), Album: one(f, "album"),
		AlbumArtist: one(f, "albumartist"), Track: one(f, "track"), Disc: one(f, "disc"), Duration: duration,
		MBRelease: one(f, "mb_release"), MBRecording: one(f, "mb_recording"), MBReleaseTrack: one(f, "mb_releasetrack")}
}

// TagPreferences are the administrator's, as a MatchRequest takes them.
func TagPreferences(ctx context.Context, s *store.Store) (json.RawMessage, error) {
	kept, err := s.Setting(ctx, "tag_preferences", "{}")
	return json.RawMessage(kept), err
}

// asks: MusicBrainz can be asked about an album.
func (j *Job) asks(a *Album) bool {
	n := 0
	for _, s := range a.songs {
		if s.Locked != tagging.LockedUnreadable {
			n++
		}
	}
	return j.matcher != nil && n > 0 && n <= MaxMatched
}

func (j *Job) ask(ctx context.Context, a *Album, together bool) (*Match, error) {
	req := MatchRequest{Together: together, Shops: !together, ShopFound: !together && a.Match.fromShop()}
	named := false
	for _, s := range a.songs {
		if s.Locked == tagging.LockedUnreadable {
			continue
		}
		f := s.Fields
		named = named || one(f, "album") != ""
		req.Files = append(req.Files, MatchFileOf(s.ID, f, s.Duration))
	}
	if !j.asks(a) {
		return nil, nil
	}
	if !named {
		req.Artist, req.Album = a.Artist, a.Name
	}
	var err error
	if req.TagPreferences, err = TagPreferences(ctx, j.store); err != nil {
		return nil, err
	}
	m, away := j.matcher.Match(ctx, req)
	if (away != nil && !errors.Is(away, ErrShopsAway)) || m == nil {
		return nil, away
	}
	if err = j.asThere(ctx, req, m); err != nil {
		return nil, err
	}
	m.Judged, m.Shops = Judging, req.Shops
	m.describe(a.songs)
	return m, away
}

// asThere adds the match with the edition each library has the album in, where
// the files fit that as surely: else the new songs would be a second album
// beside the others. Which library they go to is said only when they are taken
// in.
func (j *Job) asThere(ctx context.Context, req MatchRequest, m *Match) error {
	r := m.release()
	if r.Own || (req.Together && !m.Joins) {
		return nil
	}
	libraries, err := j.store.Editions(ctx, r.ReleaseGroup)
	if err != nil {
		return err
	}
	req.Together, req.Shops, req.Complete = false, false, m.Clear
	asked := map[string]*Match{}
	for library, editions := range libraries {
		if slices.Contains(editions, strings.ToLower(r.ID)) {
			continue
		}
		req.Editions = editions[:min(len(editions), maxEditions)]
		key := strings.Join(req.Editions, " ")
		there, known := asked[key]
		if !known {
			if there, err = j.matcher.Match(ctx, req); err != nil {
				return err
			}
			asked[key] = there
		}
		if there != nil {
			if m.Here == nil {
				m.Here = map[int64]*Match{}
			}
			m.Here[library] = there
		}
	}
	return nil
}

// In is the album as it would go into a library: with the edition that has it
// in already.
func (a Album) In(library int64) Album {
	if a.Match != nil && a.Match.Here[library] != nil {
		a.Match = a.Match.Here[library]
		a.Revision = revisionOf(a.files, a.Match.ReleaseID())
	}
	return a
}

// maxEditions is how many editions of an album are asked about.
const maxEditions = 5

// describe works out what the songs' tags would be, unless that is known.
func (m *Match) describe(songs []*song) {
	if m == nil || m.as != nil {
		return
	}
	for _, there := range m.Here {
		there.describe(songs)
	}
	has := map[string]map[string][]string{}
	for _, s := range songs {
		has[s.ID] = s.Fields
	}
	m.named = Named(has, m.Fields)
	m.as = map[string]store.AlbumSong{}
	for _, s := range songs {
		if fields := m.fieldsOf(s); len(fields) > 0 && s.Locked == "" {
			if after, err := tagedit.Result(s.abs, s.raw, tagedit.Edit{Fields: fitted(s, fields)}); err == nil {
				m.as[s.ID] = songAs(s, tags.Parse(after))
			}
		}
	}
}

// ofNames are what goes with names. That of other names would go on counting:
// the library tells artists by their ids, and sorts by the sort names.
var ofNames = []struct{ names, with []string }{
	{[]string{"artist"}, []string{"artistsort", "mb_artist"}},
	{[]string{"albumartist"}, []string{"albumartistsort", "mb_albumartist", "compilation"}},
	{[]string{"title"}, []string{"titlesort"}},
	{[]string{"album"}, []string{"albumsort"}},
	{[]string{"title", "artist"}, []string{"mb_recording"}},
	{[]string{"album", "albumartist"}, []string{"mb_releasegroup"}},
	{nil, []string{"mb_release", "mb_releasetrack"}},
}

// fieldsOf are a song's new values, nil for one that is not on the release.
// What the match does not say and is of another song or album is taken away,
// as the page does it (services/library/tagEditing.ts, withoutOld).
func (m *Match) fieldsOf(s *song) map[string][]string {
	match := m.named[s.ID]
	if len(match) == 0 {
		return match
	}
	fields := maps.Clone(match)
	for _, field := range append(OfOldEdition(s.Fields, match), Stale(s.Fields, match, match)...) {
		fields[field] = []string{}
	}
	return fields
}

// Stale are the fields a song has beside names that change, and that match
// has nothing for: the sort name of the old album, the ids of the old artist.
func Stale(has, changes, match map[string][]string) []string {
	var out []string
	for _, o := range ofNames {
		same := func(name string) bool {
			return len(changes[name]) == 0 || sameName(one(has, name), one(changes, name))
		}
		if len(o.names) > 0 && !slices.ContainsFunc(o.names, func(name string) bool { return !same(name) }) {
			continue
		}
		for _, field := range o.with {
			if len(match[field]) == 0 && len(has[field]) > 0 {
				out = append(out, field)
			}
		}
	}
	return out
}

// sameName: "JAY Z" is "Jay-Z".
func sameName(a, b string) bool {
	bare := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, norm.NFKD.String(s))
	}
	if x, y := bare(a), bare(b); x != "" || y != "" {
		return x == y
	}
	return a == b
}

// fitted are a match's fields as far as the song's format holds them.
func fitted(s *song, fields map[string][]string) map[string][]string {
	out, _ := tagedit.Fit(s.abs, s.raw, fields, slices.Collect(maps.Keys(fields)))
	return out
}

// Connect is a Matcher that asks connect (connect/routes/library_import.py).
type Connect struct {
	URL, Token string
	Client     *http.Client
}

// The routes connect answers with.
const (
	MatchPath   = "/library-import/match"
	ListenPath  = "/library-import/listen"
	JudgePath   = "/library-import/judge"
	LengthsPath = "/library-import/lengths"
	// VersionsPath names songs likely to be another version.
	VersionsPath = "/library-import/versions"
	CoverPath    = "/library-import/cover"
	// HasCoverPath only says whether there is one.
	HasCoverPath = "/library-import/has-cover"
)

// NewConnect is a Matcher for connect at address.
func NewConnect(address, token string) *Connect {
	return &Connect{URL: strings.TrimRight(address, "/"), Token: token,
		// MusicBrainz lets connect ask once a second, everybody together, and
		// is asked again while it is busy.
		Client: &http.Client{Timeout: 3 * time.Minute}}
}

var (
	// ErrNone: what was asked about is not there.
	ErrNone = errors.New("not found")
	// ErrFailed: asking the same again would not help, unlike with
	// MusicBrainz or connect away.
	ErrFailed  = errors.New("no usable answer")
	errRefused = errors.New("refused")
)

func (c *Connect) Match(ctx context.Context, r MatchRequest) (*Match, error) {
	body, err := c.post(ctx, MatchPath, r, 32<<20)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Match     *Match `json:"match"`
		ShopsAway bool   `json:"shopsAway"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, err
	}
	if answer.ShopsAway {
		return answer.Match, ErrShopsAway
	}
	return answer.Match, nil
}

func (c *Connect) Listen(ctx context.Context, songs []SongSound) (map[string]Sound, error) {
	body, err := c.post(ctx, ListenPath, map[string]any{"songs": songs}, 32<<20)
	if errors.Is(err, errRefused) {
		return nil, ErrSoundKey
	}
	if err != nil {
		return nil, err
	}
	var answer struct {
		Sounds map[string]Sound `json:"sounds"`
	}
	return answer.Sounds, json.Unmarshal(body, &answer)
}

func (c *Connect) Judge(ctx context.Context, songs []HeardSong) (map[string]string, error) {
	var answer struct {
		Tagged map[string]string `json:"tagged"`
	}
	err := c.Ask(ctx, JudgePath, map[string]any{"songs": songs}, &answer)
	return answer.Tagged, err
}

func (c *Connect) Lengths(ctx context.Context, songs []TaggedTrack) (map[string]float64, error) {
	var answer struct {
		Lengths map[string]float64 `json:"lengths"`
	}
	err := c.Ask(ctx, LengthsPath, map[string]any{"songs": songs}, &answer)
	return answer.Lengths, err
}

func (c *Connect) Versions(ctx context.Context, songs []RivalSong) ([]string, error) {
	var answer struct {
		Songs []string `json:"songs"`
	}
	err := c.Ask(ctx, VersionsPath, map[string]any{"songs": songs}, &answer)
	return answer.Songs, err
}

func (c *Connect) Cover(ctx context.Context, id, releaseGroup, artist, album string) ([]byte, error) {
	body, err := c.post(ctx, CoverPath, map[string]string{"release": id, "releaseGroup": releaseGroup, "artist": artist, "album": album},
		tagging.MaxCover)
	if errors.Is(err, ErrNone) {
		return nil, nil
	}
	return body, err
}

func (c *Connect) HasCover(ctx context.Context, releaseGroup, artist, album string) (bool, error) {
	var answer struct {
		Cover bool `json:"cover"`
	}
	err := c.Ask(ctx, HasCoverPath, map[string]string{"releaseGroup": releaseGroup, "artist": artist, "album": album}, &answer)
	return answer.Cover, err
}

// Ask posts what to a route of connect and reads its answer into out, unless
// that is nil.
func (c *Connect) Ask(ctx context.Context, route string, what, out any) error {
	body, err := c.post(ctx, route, what, 64<<20)
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("connect: %w: %w", ErrFailed, err)
	}
	return nil
}

func (c *Connect) post(ctx context.Context, route string, what any, most int64) ([]byte, error) {
	sent, err := json.Marshal(what)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+route, bytes.NewReader(sent))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(playreport.TokenHeader, c.Token)
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("connect: %w", ErrNone)
	case resp.StatusCode == http.StatusConflict:
		return nil, fmt.Errorf("connect: %w", errRefused)
	case resp.StatusCode == http.StatusBadRequest, resp.StatusCode == http.StatusUnprocessableEntity,
		resp.StatusCode == http.StatusInternalServerError:
		return nil, fmt.Errorf("connect answered %s: %w", resp.Status, ErrFailed)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("connect answered %s", resp.Status)
	case err != nil:
		return nil, err
	case int64(len(body)) > most:
		return nil, fmt.Errorf("connect answered with too much: %w", ErrFailed)
	}
	return body, nil
}
