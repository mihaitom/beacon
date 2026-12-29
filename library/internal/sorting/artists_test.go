package sorting

import (
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// edition writes songs of an album by an artist, as one of its editions.
func (e *env) edition(artist, album, release string, titles ...string) {
	e.t.Helper()
	for i, title := range titles {
		testmusic.Write(e.t, e.root, release+"/"+strconv.Itoa(i+1)+".flac", map[string][]string{
			"TITLE": {title}, "ARTIST": {artist}, "ALBUM": {album}, "ALBUMARTIST": {artist}, "DATE": {"2014"},
			"TRACKNUMBER": {strconv.Itoa(i + 1)}, "MUSICBRAINZ_ALBUMID": {release}, "MUSICBRAINZ_TRACKID": {"rec-" + title}})
	}
}

// twoArtists have an album each that is there twice. Only Anna's can be joined.
func twoArtists(t *testing.T) (*env, []Of) {
	e := newEnv(t)
	e.edition("Anna", "Harbour", "anna-long", "A1", "A2")
	e.edition("Anna", "Harbour", "anna-short", "A3")
	e.edition("Bert", "Meadow", "bert-long", "B1", "B2")
	e.edition("Bert", "Meadow", "bert-short", "B3")
	e.sampler("Hits", "hits", [2]string{"Hit", "Bert"}, [2]string{"Other", "Carl"})
	e.scan()
	e.mb.places["A3"] = to("anna-long", "t3", "Harbour")
	e.mb.fields["t3"] = map[string][]string{"title": {"A3"}, "artist": {"Anna"}, "album": {"Harbour"},
		"albumartist": {"Anna"}, "track": {"3"}, "mb_release": {"anna-long"}, "date": {"2014"}}
	return e, []Of{{e.artist("Anna"), "Anna"}, {e.artist("Bert"), "Bert"}}
}

func TestARunSortsSeveralArtistsTogether(t *testing.T) {
	e, of := twoArtists(t)
	e.ok(e.job.Start(e.ctx, of, Options{Join: true}))
	run := e.work()
	if run.State != Ready || run.Total != 7 || run.ArtistID != "" || run.Artist != "Anna +1" || !slices.Equal(run.Artists, of) {
		t.Fatalf("%+v", run)
	}
	if len(e.mb.asked) != 1 || !e.mb.asked[0].Join || len(e.mb.asked[0].Songs) != 7 {
		t.Errorf("asked %+v", e.mb.asked)
	}
	sortedFor := map[string]string{}
	for _, s := range run.Songs {
		sortedFor[s.Title] = s.For
	}
	anna, bert := of[0].ID, of[1].ID
	if want := map[string]string{"A1": anna, "A2": anna, "A3": anna, "B1": bert, "B2": bert, "B3": bert, "Hit": bert}; !maps.Equal(sortedFor, want) {
		t.Errorf("sorted for %v, want %v", sortedFor, want)
	}
	// It outlives a restart as it is.
	e.restart()
	if again := e.status(); !slices.Equal(again.Artists, of) || again.song("Hit").For != bert {
		t.Errorf("after a restart %+v", again)
	}
}

// A sampler's songs are its own artist's, if that one is in the run too.
func TestASongIsSortedForTheArtistOfItsAlbumFirst(t *testing.T) {
	e, of := twoArtists(t)
	va := Of{e.artist("Various Artists"), "Various Artists"}
	e.ok(e.job.Start(e.ctx, append(of, va), Options{}))
	run := e.work()
	if len(run.Songs) != 8 || run.song("Hit").For != va.ID || run.song("B1").For != of[1].ID {
		t.Errorf("%d songs, Hit for %q", len(run.Songs), run.song("Hit").For)
	}
}

func TestTheStepIsDoneWithEveryArtistOfTheRun(t *testing.T) {
	e, of := twoArtists(t)
	count := func() [4]int {
		t.Helper()
		doubles, err := e.tags.Doubles(e.ctx)
		e.ok(err)
		n, _, err := e.store.TidyArtistsCount(e.ctx, 0, doubles)
		e.ok(err)
		return [4]int{n.Open, n.Right, n.NothingMore, n.Left}
	}
	if got := count(); got != [4]int{2, 0, 0, 0} {
		t.Fatalf("open, right, nothing more, left: %v", got)
	}
	e.ok(e.job.Start(e.ctx, of, Options{Join: true}))
	e.work()
	e.ok(e.job.Write(e.ctx, false))
	if run := e.work(); run.song("A3").State != Written {
		t.Fatalf("%+v", run.song("A3"))
	}
	// Bert's album is still there twice, but no edition has room for all.
	if got := count(); got != [4]int{0, 1, 1, 0} {
		t.Errorf("after the run %v", got)
	}
	// One more of Bert's is a new matter.
	e.edition("Bert", "Orchard", "orchard-1", "C1", "C2")
	e.edition("Bert", "Orchard", "orchard-2", "C3")
	e.scan()
	if got := count(); got != [4]int{1, 1, 0, 0} {
		t.Errorf("with another double %v", got)
	}
}

// Bert has a song that could still move: nothing is settled for him.
func TestAnArtistWithSongsThatFailedIsNotDone(t *testing.T) {
	e, of := twoArtists(t)
	e.mb.places["B3"] = to("bert-long", "t9", "Meadow") // connect names no tags for it
	e.ok(e.job.Start(e.ctx, of, Options{Join: true}))
	e.work()
	e.ok(e.job.Write(e.ctx, false))
	e.work()
	doubles, err := e.tags.Doubles(e.ctx)
	e.ok(err)
	_, open, err := e.store.TidyArtistsCount(e.ctx, 0, doubles)
	e.ok(err)
	if len(open) != 1 || open[0].Name != "Bert" || open[0].Double != 1 || open[0].Songs != 3 {
		t.Errorf("open %+v", open)
	}
}

// Nobody has to leave an artist as they are by hand whom nothing helps.
func TestARunThatFoundNothingSettlesItsArtists(t *testing.T) {
	e, of := twoArtists(t)
	open := func() int {
		t.Helper()
		doubles, err := e.tags.Doubles(e.ctx)
		e.ok(err)
		n, _, err := e.store.TidyArtistsCount(e.ctx, 0, doubles)
		e.ok(err)
		return n.Open
	}
	// Anna's album could be joined: thrown away, that is still to do.
	e.ok(e.job.Start(e.ctx, of, Options{Join: true}))
	e.work()
	e.ok(e.job.Discard(e.ctx))
	if open() != 2 {
		t.Fatalf("%d open after a result was thrown away", open())
	}
	// Not looked at to the end.
	e.ok(e.job.Start(e.ctx, of[1:], Options{Join: true}))
	e.ok(e.job.Discard(e.ctx))
	if open() != 2 {
		t.Fatalf("%d open though nobody looked", open())
	}
	e.ok(e.job.Start(e.ctx, of[1:], Options{Join: true}))
	e.work()
	e.ok(e.job.Discard(e.ctx))
	if open() != 1 || e.status() != nil {
		t.Errorf("%d open after nothing was found", open())
	}
}

// A run left open by a Beacon that knew one artist per run.
func TestARunFromBeforeHasItsOneArtist(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	va := e.artist("Various Artists")
	for _, q := range []string{
		`UPDATE artist_sort SET shown = json_remove(shown, '$.artists')`,
		`UPDATE artist_sort_song SET shown = json_remove(shown, '$.for')`,
	} {
		_, err := e.store.DB().Exec(q)
		e.ok(err)
	}
	e.restart()
	run := e.status()
	if !slices.Equal(run.Artists, []Of{{va, "Various Artists"}}) || run.ArtistID != va || run.song("Crazy").For != va {
		t.Errorf("%+v, %+v", run, run.song("Crazy"))
	}
}
