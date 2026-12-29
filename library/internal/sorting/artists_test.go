package sorting

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// edition writes songs of an album by an artist, as one of its editions.
func (e *env) edition(artist, album, release string, titles ...string) {
	e.t.Helper()
	for i, title := range titles {
		testmusic.Write(e.t, e.root, cmp.Or(release, album)+"/"+strconv.Itoa(i+1)+".flac", map[string][]string{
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
	if len(open) != 1 || open[0].Name != "Bert" || len(open[0].Doubles) != 1 || open[0].Songs != 3 {
		t.Errorf("open %+v", open)
	}
}

// steps are the names of the artists still open, and how many are settled as
// sorted and as having nothing more to find.
func (e *env) steps() (open []string, right, nothing int) {
	e.t.Helper()
	doubles, err := e.tags.Doubles(e.ctx)
	e.ok(err)
	n, all, err := e.store.TidyArtistsCount(e.ctx, 0, doubles)
	e.ok(err)
	for _, a := range all {
		open = append(open, a.Name)
	}
	slices.Sort(open)
	return open, n.Right, n.NothingMore
}

func (e *env) wantSteps(when string, right, nothing int, open ...string) {
	e.t.Helper()
	if o, r, n := e.steps(); !slices.Equal(o, open) || r != right || n != nothing {
		e.t.Errorf("%s: open %v, %d right, %d nothing more", when, o, r, n)
	}
}

// Joining does nothing for songs that are on an album each.
func TestJoiningLeavesScatteredArtistsOpen(t *testing.T) {
	e, of := twoArtists(t)
	for i := range 12 {
		n := strconv.Itoa(i)
		e.edition("Dora", "Album "+n, "dora-"+n, "D"+n)
		e.edition("Anna", "Single "+n, "anna-"+n, "S"+n)
	}
	e.scan()
	of = append(of, Of{e.artist("Dora"), "Dora"})
	e.ok(e.job.Start(e.ctx, of[2:], Options{Join: true}))
	e.work()
	e.ok(e.job.Discard(e.ctx))
	e.wantSteps("nothing to join", 0, 0, "Anna", "Bert", "Dora")
	e.ok(e.job.Start(e.ctx, of, Options{Join: true}))
	e.work()
	e.ok(e.job.Write(e.ctx, false))
	e.work()
	e.wantSteps("joined", 0, 1, "Anna", "Dora")
	delete(e.mb.places, "A3")
	e.ok(e.job.Discard(e.ctx))
	e.ok(e.job.Start(e.ctx, of, Options{}))
	e.work()
	e.ok(e.job.Discard(e.ctx))
	e.wantSteps("sorted", 0, 3)
	// Dora has nothing to join, and that changes nothing about her.
	doubles, err := e.tags.Doubles(e.ctx)
	e.ok(err)
	e.ok(e.store.ArtistsSorted(e.ctx, []string{of[2].ID}, store.Settling{Doubles: doubles}))
	e.ok(e.job.Start(e.ctx, of[2:], Options{Join: true}))
	e.work()
	e.ok(e.job.Discard(e.ctx))
	e.wantSteps("sorted, then joined", 1, 2)
}

// To turn a place down, or not to decide, is not to have found nothing.
func TestAnArtistWhosePlacesWereTurnedDownStaysOpen(t *testing.T) {
	e, of := twoArtists(t)
	e.wantSteps("before", 0, 0, "Anna", "Bert")
	e.mb.places["B3"] = to("bert-long", "t9", "Meadow")
	e.ok(e.job.Start(e.ctx, of, Options{Join: true}))
	run := e.work()
	e.ok(e.job.Choose(e.ctx, []string{run.song("B3").ID}, Skip))
	e.ok(e.job.Write(e.ctx, false))
	e.work()
	e.wantSteps("written without it", 1, 0, "Bert")
	e.ok(e.job.Discard(e.ctx))

	e.mb.places["B3"] = Place{Why: "best", Maybe: to("bert-live", "t9", "Meadow").To}
	e.ok(e.job.Start(e.ctx, of[1:], Options{}))
	e.work()
	e.ok(e.job.Discard(e.ctx))
	e.wantSteps("with a doubt", 1, 0, "Bert")
}

func TestAnArtistIsNotDoneWhileOneOfTheirSongsFailed(t *testing.T) {
	e, of := twoArtists(t)
	e.mb.places["A2"] = to("anna-other", "t9", "Harbour") // connect names no tags for it
	e.ok(e.job.Start(e.ctx, of[:1], Options{Join: true}))
	e.work()
	e.ok(e.job.Write(e.ctx, false))
	if run := e.work(); run.song("A3").State != Written || run.song("A2").State != Failed {
		t.Fatalf("%+v", run.Songs)
	}
	var state string
	e.ok(e.store.DB().QueryRow(`SELECT coalesce((SELECT state FROM tidy_item WHERE step = 'artists' AND item_id = ?), '')`, of[0].ID).Scan(&state))
	if state != "" {
		t.Errorf("settled as %q", state)
	}
}

// What changed since was not looked at.
func TestAnArtistWithAChangedSongIsNotSettled(t *testing.T) {
	e, of := twoArtists(t)
	e.wantSteps("before", 0, 0, "Anna", "Bert")
	e.ok(e.job.Start(e.ctx, of, Options{Join: true}))
	e.work()
	e.retag("bert-short/1.flac", map[string][]string{"TITLE": {"B3 (live)"}})
	e.scan()
	if run := e.status(); run.song("B3 (live)").Why != Changed {
		t.Fatalf("%+v", run.Songs)
	}
	e.ok(e.job.Write(e.ctx, false))
	e.work()
	e.wantSteps("written", 1, 0, "Bert")
}

func TestEveryArtistOfAnAlbumIsSettled(t *testing.T) {
	e := newEnv(t)
	for i := range 12 {
		n := strconv.Itoa(i)
		testmusic.Write(t, e.root, "both-"+n+"/1.flac", map[string][]string{"TITLE": {"T" + n}, "ARTIST": {"Anna"},
			"ALBUM": {"Both " + n}, "ALBUMARTIST": {"Anna & Zed"}, "ALBUMARTISTS": {"Anna", "Zed"}, "TRACKNUMBER": {"1"},
			"MUSICBRAINZ_ALBUMID": {"both-" + n}, "MUSICBRAINZ_TRACKID": {"rec-" + n}})
	}
	e.scan()
	e.wantSteps("before", 0, 0, "Anna", "Zed")
	e.ok(e.job.Start(e.ctx, []Of{{e.artist("Anna"), "Anna"}, {e.artist("Zed"), "Zed"}}, Options{}))
	e.work()
	e.ok(e.job.Discard(e.ctx))
	e.wantSteps("after", 0, 2)
}

// An album is never in two libraries: each is sorted for itself.
func TestLibrariesAreSortedApart(t *testing.T) {
	e, of := twoArtists(t)
	first := e.root
	e.root = t.TempDir()
	_, err := e.store.EnsureLibrary(e.ctx, "Second", e.root)
	e.ok(err)
	e.edition("Anna", "Harbour", "anna-long", "A4")
	e.retag("anna-long/1.flac", map[string][]string{"MUSICBRAINZ_RELEASETRACKID": {"t3"}})
	e.root = first
	e.scan()
	e.ok(e.job.Start(e.ctx, of[:1], Options{Join: true}))
	run := e.work()
	if len(e.mb.asked) != 2 {
		t.Fatalf("asked %d times", len(e.mb.asked))
	}
	in := map[string]int{}
	for i, r := range e.mb.asked {
		for _, s := range r.Songs {
			in[e.mb.titles[s.ID]] = i
		}
		for _, there := range r.There {
			if (e.mb.titles[there.Song] == "A4") != (len(r.Songs) == 1) {
				t.Errorf("question %d knows of %s", i, e.mb.titles[there.Song])
			}
		}
	}
	if len(in) != 4 || in["A1"] != in["A3"] || in["A1"] == in["A4"] {
		t.Errorf("asked about %v", in)
	}
	if to := run.song("A3").To; to.Have != 2 {
		t.Errorf("%d songs there, with those of the other library", to.Have)
	}
	// The song on that track is in the other library too.
	e.ok(e.job.Write(e.ctx, false))
	if s := e.work().song("A3"); s.State != Written {
		t.Errorf("%+v", s)
	}
}

// As the other, a library whose files name no release is asked about: with an
// empty list, not with null.
func TestALibraryWithoutReleasesDoesNotStopTheOther(t *testing.T) {
	e, of := twoArtists(t)
	first := e.root
	e.root = t.TempDir()
	_, err := e.store.EnsureLibrary(e.ctx, "Second", e.root)
	e.ok(err)
	e.edition("Anna", "Tapes", "", "A5", "A6")
	e.root = first
	e.scan()
	doubt := Place{Why: "best", Maybe: to("anna-live", "t8", "Pier").To}
	e.mb.places["A1"], e.mb.places["A2"], e.mb.places["A5"] = doubt, doubt, doubt
	e.ok(e.job.Start(e.ctx, of[:1], Options{}))
	run := e.work()
	if run.State != Ready || run.song("A3").Why != moves || run.song("A5").Why != "best" {
		t.Fatalf("%s %+v", run.State, run.Songs)
	}
	// One track in each library: only within one do they compete for it.
	for _, title := range []string{"A1", "A5", "A2"} {
		e.ok(e.job.Choose(e.ctx, []string{run.song(title).ID}, Take))
	}
	run = e.status()
	if run.song("A1").Choice != "" || run.song("A2").Choice != Take || run.song("A5").Choice != Take {
		t.Errorf("chosen: A1 %q, A2 %q, A5 %q", run.song("A1").Choice, run.song("A2").Choice, run.song("A5").Choice)
	}
}

// Counting takes a second, and somebody may choose another way meanwhile.
func TestARunThatGoesOnIsNotDiscarded(t *testing.T) {
	e, of := twoArtists(t)
	e.ok(e.job.Start(e.ctx, of[1:], Options{Join: true}))
	e.work()
	id, artists := e.job.foundNothing()
	if len(artists) != 1 {
		t.Fatalf("nothing found for %v", artists)
	}
	e.ok(e.job.SetOptions(e.ctx, Options{Fresh: true}))
	if err := e.job.discard(e.ctx, id, artists, nil); err != ErrBusy {
		t.Errorf("%v", err)
	}
	if e.status() == nil {
		t.Error("the run is gone")
	}
	e.wantSteps("after", 0, 0, "Anna", "Bert")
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
