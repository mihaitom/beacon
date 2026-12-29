package sorting

import (
	"context"
	"encoding/json"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Sorter says where songs belong (connect/routes/library_sort.py).
type Sorter interface {
	// LookUp has connect keep what a few songs came out on.
	LookUp(ctx context.Context, songs []Asked) error
	Places(ctx context.Context, r PlacesRequest) (*Places, error)
	// Fields are a release's tags for songs, by the track chosen for each.
	// ErrGone: MusicBrainz has the release no more. ErrFailed, as of all
	// here: asking again would not help.
	Fields(ctx context.Context, release string, songs map[string]Chosen) (*Fields, error)
	// Cover is nil when nobody has one.
	Cover(ctx context.Context, id, releaseGroup, artist, album string) ([]byte, error)
}

// Asked is a song as connect wants it.
type Asked struct {
	ID        string  `json:"id"`
	Release   string  `json:"release"`
	Recording string  `json:"recording"`
	Duration  float64 `json:"duration"`
	Sound     *sound  `json:"sound,omitempty"`
}

type sound struct {
	ID    string          `json:"id"`
	Sure  bool            `json:"sure"`
	Songs json.RawMessage `json:"songs"`
}

func asked(s store.SortSong) Asked {
	out := Asked{ID: s.ID, Release: s.Release, Recording: s.Recording, Duration: s.Duration}
	if s.Sound != nil && len(s.Sound.Songs) > 0 {
		out.Sound = &sound{ID: s.Sound.ID, Sure: s.Sound.Sure, Songs: s.Sound.Songs}
	}
	return out
}

type PlacesRequest struct {
	Songs []Asked `json:"songs"`
	There []There `json:"there"`
	// Groups are the release groups of those releases, where files say.
	Groups         map[string]string `json:"groups"`
	TagPreferences json.RawMessage   `json:"tagPreferences"`
	Compilations   string            `json:"compilations"`
	Whole          bool              `json:"whole"`
	Alone          bool              `json:"alone"`
	Fresh          bool              `json:"fresh"`
	Join           bool              `json:"join"`
}

// There is a song the library has on a release: a list of five in JSON, as
// there can be 100,000.
type There store.ReleaseTrack

func (t There) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{t.Release, t.Track, t.Song, t.Disc, t.Number})
}

// Places is where each song belongs, by its id.
type Places struct {
	// Compilations is what was done with them.
	Compilations string           `json:"compilations"`
	Places       map[string]Place `json:"places"`
}

type Place struct {
	// Why is one of the Whys of connect/core/song_sort.py.
	Why string `json:"why"`
	// To is where to, or the better album that has the song already.
	To *Target `json:"to,omitempty"`
	// There is the song that has its place there.
	There string `json:"there,omitempty"`
	// Maybe is an album of its artist's with another version of it.
	Maybe *Target `json:"maybe,omitempty"`
	// Now is its track on the release it is on, and Fits whether it is right
	// there: one of the Fits of connect/core/song_sort.py, "" from a connect
	// that does not say.
	Now  *Target `json:"now,omitempty"`
	Fits string  `json:"fits,omitempty"`
	// By is whose song it is, of one that is set aside.
	By *Artist `json:"by,omitempty"`
}

// Target is a track of a release.
type Target struct {
	Release     string   `json:"release"`
	Track       string   `json:"track"`
	Title       string   `json:"title"`
	Artist      string   `json:"artist"`
	Length      float64  `json:"length"`
	Album       string   `json:"album"`
	AlbumArtist string   `json:"albumArtist"`
	Date        string   `json:"date"`
	Types       []string `json:"types"`
	Various     bool     `json:"various"`
	Of          int      `json:"of"` // its tracks
	// At is its disc and how many tracks come before it there, if known.
	At []*int `json:"at"`
	// Have is how many of them are there without the songs that move.
	Have int `json:"have"`
	// Others is how many are there without any song of the run.
	Others int `json:"others"`
	// OtherSound: AcoustID hears another version in the file.
	OtherSound bool `json:"otherSound,omitempty"`
}

// held says whether that song has this very track.
func (t *Target) held(by store.ReleaseTrack) bool {
	if by.Track != "" {
		return by.Track == t.Track
	}
	return len(t.At) == 2 && t.At[0] != nil && t.At[1] != nil &&
		max(by.Disc, 1) == *t.At[0] && by.Number == *t.At[1]+1
}

type Artist struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Sort string `json:"sort"`
}

type Chosen struct {
	Track    string
	Title    string
	Duration float64
}

type Fields struct {
	Release struct {
		ID           string `json:"id"`
		Title        string `json:"title"`
		Artist       string `json:"artist"`
		ReleaseGroup string `json:"releaseGroup"`
	} `json:"release"`
	// Fields are by the song's id, without those whose track is gone.
	Fields map[string]map[string][]string `json:"fields"`
}

// ErrGone: MusicBrainz has it no more.
var ErrGone = importing.ErrNone

// ErrFailed: there was an answer, but none to wait for a better one.
var ErrFailed = importing.ErrFailed

// Connect is a Sorter that asks connect.
type Connect struct{ *importing.Connect }

func (c Connect) LookUp(ctx context.Context, songs []Asked) error {
	return c.Ask(ctx, "/library-sort/look-up", map[string]any{"songs": songs}, nil)
}

func (c Connect) Places(ctx context.Context, r PlacesRequest) (*Places, error) {
	var out Places
	return &out, c.Ask(ctx, "/library-sort/places", r, &out)
}

func (c Connect) Fields(ctx context.Context, release string, songs map[string]Chosen) (*Fields, error) {
	files, chosen := []map[string]any{}, map[string]string{}
	for id, s := range songs {
		files = append(files, map[string]any{"id": id, "title": s.Title, "duration": s.Duration})
		chosen[id] = s.Track
	}
	var out Fields
	return &out, c.Ask(ctx, "/library-sort/fields", map[string]any{"release": release, "files": files, "chosen": chosen}, &out)
}
