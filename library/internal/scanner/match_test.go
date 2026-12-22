package scanner

import (
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
)

// Several files moved at once, each known again by something else: one
// found by its MusicBrainz id must not end the search for the others,
// which would lose their favourites and plays.
func TestFilesMovedTogetherAreEachFoundTheirOwnWay(t *testing.T) {
	gone := []*store.KnownFile{
		{Path: "a/1.mp3", ReleaseTrackID: "track-1", Title: "One", Artist: "A", Album: "X", Duration: 100},
		{Path: "a/2.mp3", Title: "Two", Artist: "A", Album: "X", Duration: 200},
		{Path: "a/3.mp3", Title: "Old title", Artist: "A", Album: "X", Duration: 300},
	}
	file := func(path, title, trackID string, duration float64) *readFile {
		r := &readFile{}
		r.write.Path = path
		r.write.Track.Title, r.write.Track.DisplayArtist, r.write.Track.Album = title, "A", "X"
		r.write.Track.MBReleaseTrackID = trackID
		r.write.Props.Duration = duration
		return r
	}
	got := match([]*readFile{
		file("a/3.flac", "New title", "", 300),
		file("b/2.mp3", "Two", "", 200),
		file("b/1.mp3", "One, renamed", "track-1", 100),
	}, gone)
	for ni, gi := range map[int]int{0: 2, 1: 1, 2: 0} {
		if g, ok := got[ni]; !ok || g != gi {
			t.Errorf("file %d matched to %d (%v), want %d", ni, g, ok, gi)
		}
	}
}
