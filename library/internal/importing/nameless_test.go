package importing

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// haveWAV puts a WAV file without tags into the library, damaged as another
// tagger does it: a picture lies where the next chunk should start.
func (e *env) haveWAV(rel string, broken bool) {
	e.t.Helper()
	const size = 2 * 44100 * 2 // as long as testmusic's songs
	b := binary.LittleEndian.AppendUint32([]byte("RIFF"), 0)
	b = append(b, "WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x44\xac\x00\x00\x88\x58\x01\x00\x02\x00\x10\x00data"...)
	b = binary.LittleEndian.AppendUint32(b, size)
	b = append(b, make([]byte, size)...)
	if broken {
		b = append(b, strings.Repeat("\xc4\x93\xcd\x75\x7e", 60)...)
	}
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	write(e.t, e.root, rel, string(b))
	if got := tagwrite.Broken(filepath.Join(e.root, rel)); got != broken {
		e.t.Fatalf("broken: %v", got)
	}
	e.scan()
	e.job.shelved = time.Time{}
}

func TestADamagedSongWithoutTagsIsKnownByItsName(t *testing.T) {
	const long = "Shadow of the Monolith and of all the Others (Release Date Reveal Trailer)"
	song := func(title string, track int) map[string][]string {
		return tagged(title, "The Piers", "Low Tide (Original Soundtrack) [Bonus Edition]", track, "")
	}
	for name, c := range map[string]struct {
		path  string
		whole bool
		title string
		track int
		there bool
	}{
		"number, artist and title":    {path: "The Piers/Low Tide (Bonus Edition)/02 The Piers - Harbour.wav", title: "Harbour", track: 2, there: true},
		"signs a name cannot have":    {path: "The Piers/Low Tide/1-02 Harbour - Night_ Part 2.wav", title: "Harbour – Night: Part 2", track: 2, there: true},
		"artist and album in one":     {path: "The Piers - Low Tide (1999)/Harbour.wav", title: "Harbour", track: 2, there: true},
		"in a disc folder":            {path: "The Piers/Low Tide/CD1/02 Harbour.wav", title: "Harbour", track: 2, there: true},
		"a name cut off":              {path: "The Piers/Low Tide/02 The Piers - Shadow of the Monolith and of all the Others (Rele.wav", title: long, track: 2, there: true},
		"a short name is not cut off": {path: "The Piers/Low Tide/02 The Piers - Shadow of the.wav", title: long, track: 2},
		"not damaged":                 {path: "The Piers/Low Tide/02 Harbour.wav", whole: true, title: "Harbour", track: 2},
		"another number":              {path: "The Piers/Low Tide/03 Harbour.wav", title: "Harbour", track: 2},
		"another title":               {path: "The Piers/Low Tide/02 Harbour (Live).wav", title: "Harbour", track: 2},
		"another album":               {path: "The Piers/High Tide/02 Harbour.wav", title: "Harbour", track: 2},
		"another artist":              {path: "Somebody/Low Tide/02 Harbour.wav", title: "Harbour", track: 2},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.haveWAV(c.path, !c.whole)
			testmusic.Write(t, e.in, "drop/a.flac", song(c.title, c.track))
			got, there := e.there(false)["drop/a.flac"]
			if there != c.there || there && (got.Path != c.path || !got.better()) {
				t.Errorf("%v %+v", there, got)
			}
			if _, err := e.store.DB().Exec(`UPDATE song SET duration = 90`); err != nil {
				t.Fatal(err)
			}
			e.job.shelved = time.Time{}
			if len(e.there(false)) > 0 {
				t.Error("of another length")
			}
		})
	}
}

func TestADamagedSongWithoutTagsIsReplaced(t *testing.T) {
	e := newEnv(t)
	e.haveWAV("The Piers/Low Tide/02 The Piers - Harbour.wav", true)
	old := e.songs()["The Piers/Low Tide/02 The Piers - Harbour.wav"]
	testmusic.Write(t, e.in, "drop/a.flac", tagged("Harbour", "The Piers", "Low Tide", 2, ""))
	e.replace()
	e.scan()
	e.job.settleOpen(e.ctx)
	songs := e.songs()
	if at := songs["The Piers/Low Tide/02 The Piers - Harbour.flac"]; at == "" || at == old || len(songs) != 1 {
		t.Errorf("%v", songs)
	}
	if _, err := os.Stat(filepath.Join(e.root, ".beacon-duplicates/The Piers/Low Tide/02 The Piers - Harbour.wav")); err != nil {
		t.Error(err)
	}
}

// ── the edition the library has ─────────────────────────────────────────────

func (e *env) haveEdition(id, group string) {
	tags := tagged("Three", "A", "Low Tide", 3, "1999")
	tags["MUSICBRAINZ_ALBUMID"], tags["MUSICBRAINZ_RELEASEGROUPID"] = []string{id}, []string{group}
	e.have("A/Low Tide/03 Three.flac", tags)
}

func TestNewSongsGetTheEditionOfThoseThere(t *testing.T) {
	const there, group = "7e1ea5e0-0000-4000-8000-000000000001", "97000000-0000-4000-8000-000000000002"
	for name, c := range map[string]struct {
		found    string // the release MusicBrainz' search leads to
		clear    bool
		fits     bool
		asked    int
		released string
	}{
		"as sure":            {`{"id": "r1", "releaseGroup": "` + group + `"}`, false, true, 2, there},
		"does not fit it":    {`{"id": "r1", "releaseGroup": "` + group + `"}`, true, false, 2, "r1"},
		"is it already":      {`{"id": "` + there + `", "releaseGroup": "` + group + `"}`, true, true, 1, there},
		"another album":      {`{"id": "r1", "releaseGroup": "g"}`, true, true, 1, "r1"},
		"named by the files": {`{"id": "r1", "releaseGroup": "` + group + `", "own": true}`, true, true, 1, "r1"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.haveEdition(there, group)
			e.album()
			e.matcher.match = func(r MatchRequest) (*Match, error) {
				m := matchOf(r, map[string][]string{"album": {"Low Tide"}})
				m.Release, m.Clear, m.Incomplete = json.RawMessage(c.found), c.clear, !c.clear
				if len(r.Editions) == 0 {
					return m, nil
				}
				if len(r.Editions) != 1 || r.Editions[0] != there || r.Complete != c.clear {
					t.Errorf("asked %+v", r)
				}
				if !c.fits {
					return nil, nil
				}
				m.Release = json.RawMessage(`{"id": "` + there + `"}`)
				return m, nil
			}
			a := e.only()
			if got := a.In(e.lib.ID).Match.ReleaseID(); got != c.released || len(e.matcher.asked) != c.asked {
				t.Errorf("%s, asked %d times", got, len(e.matcher.asked))
			}
		})
	}
}

// Which library the songs go to is said only when they are taken in, and each
// may have the album in another edition.
func TestTheEditionIsThatOfTheLibraryTheSongsGoTo(t *testing.T) {
	const there, group = "7e1ea5e0-0000-4000-8000-000000000001", "97000000-0000-4000-8000-000000000002"
	e := newEnv(t)
	e.haveEdition(there, group)
	other, err := e.store.EnsureLibrary(e.ctx, "Kids", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e.album()
	e.matcher.match = func(r MatchRequest) (*Match, error) {
		id, album := "r1", "Low Tide (Deluxe)"
		if len(r.Editions) > 0 {
			id, album = there, "Low Tide"
		}
		m := matchOf(r, map[string][]string{"album": {album}, "mb_release": {id}, "mb_releasegroup": {group}})
		m.Clear, m.Release = true, json.RawMessage(`{"id": "`+id+`", "releaseGroup": "`+group+`"}`)
		return m, nil
	}
	e.only()
	e.restart() // what was found is kept with it
	asked := len(e.matcher.asked)
	a := e.only()
	if len(e.matcher.asked) != asked {
		t.Errorf("asked again after a restart")
	}
	here, elsewhere := a.In(e.lib.ID), a.In(other.ID)
	if here.Match.ReleaseID() != there || elsewhere.Match.ReleaseID() != "r1" || here.Revision == elsewhere.Revision {
		t.Fatalf("%s and %s", here.Match.ReleaseID(), elsewhere.Match.ReleaseID())
	}
	into, err := e.job.Into(e.ctx, []Album{a}, nil)
	if err != nil || into[e.lib.ID][a.ID].Matched.Name != "Low Tide" || into[other.ID][a.ID].Matched.Name != "" {
		t.Errorf("would join %+v %v", into, err)
	}
	// What was shown for one library does not go into another.
	if err := e.ask(Take{ID: a.ID, Revision: here.Revision, Matched: true, Library: other}); !errors.Is(err, tagwrite.ErrChanged) {
		t.Errorf("the other library's: %v", err)
	}
	e.take(Take{ID: a.ID, Revision: elsewhere.Revision, Matched: true, Library: other})
	taken := e.job.Status().Taken
	if len(taken) != 1 || taken[0].Name != "Low Tide (Deluxe)" {
		t.Errorf("into the other: %+v", taken)
	}
	e.album()
	a = e.only()
	e.take(Take{ID: a.ID, Revision: a.In(e.lib.ID).Revision, Matched: true})
	if taken = e.job.Status().Taken; taken[0].Name != "Low Tide" {
		t.Errorf("into the first: %+v", taken)
	}
	if !slices.Equal(e.matcher.covers, []string{"r1", there}) {
		t.Errorf("covers of %v", e.matcher.covers)
	}
}
