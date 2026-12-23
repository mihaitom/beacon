package scanner

import (
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
)

func TestDiscFolders(t *testing.T) {
	for name, want := range map[string]bool{
		"CD1": true, "Disc 2": true, "disc-02": true, "Side A": true, "CD 1 (Live)": true, "LP_3": true,
		"Disco": false, "Discs": false, "CDs": false, "Sides": false, "Side by Side": false, "LPX": false,
	} {
		if got := discFolder.MatchString(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestACoverAboveTheDiscsIsTheLastResort(t *testing.T) {
	images := map[string][]imageFile{"X/Al": {{name: "cover.jpg"}}}
	find := coverFinder(images)
	discs := []string{"X/Al/CD1", "X/Al/CD2"}
	if c := find(discs, nil); c.Path != "X/Al/cover.jpg" {
		t.Errorf("%+v", c)
	}
	if c := find(discs, []store.CoverSong{{ID: "s"}}); c.SongID != "s" {
		t.Errorf("not the embedded one: %+v", c)
	}
	if c := find([]string{"X/Al/Live"}, nil); c != (store.Cover{}) {
		t.Errorf("above any folder: %+v", c)
	}
}
