package store

import (
	"testing"
)

func TestAlbumsAsTheyAreComparedWithOthers(t *testing.T) {
	e := newRegroupEnv(t)
	own := release(track("A", "Ada", "Bea"), "R1")
	own.DisplayAlbumArtist, own.MBReleaseGroupID = "Ada & Bea", "G1"
	some := release(track("B", "Ada"), "r2")
	e.add(e.lib, 2, own)
	ids := e.add(e.lib, 2, some)
	some.MBReleaseGroupID = "g2"
	e.retag(some, ids[0])
	two := track("C", "Ada")
	two.MBReleaseGroupID = "g3"
	split := e.add(e.lib, 2, two)
	two.MBReleaseGroupID = "g4"
	e.retag(two, split[0])
	hits := by(track("Hits", "Ada"), "Various Artists")
	e.add(e.lib, 1, hits)
	e.add(e.lib, 1, track("", "Ada"))
	e.lose(e.add(e.lib, 1, track("Away", "Ada"))...)
	e.regroup(e.lib)

	all, err := e.st.AlbumParts(e.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 5 {
		t.Errorf("%d albums", len(all))
	}
	by := map[string]*AlbumPart{}
	for _, p := range all {
		by[p.Title] = p
	}
	a := by["A"]
	if a.Artist != "Ada" || a.Credit != "Ada & Bea" || a.Release != "r1" || !a.OwnRelease || a.Group != "g1" ||
		len(a.Songs) != 2 || len(a.SongIDs) != 2 || a.LibraryID != e.lib || a.Various {
		t.Errorf("%+v", a)
	}
	// One of its songs says it, and none says otherwise.
	if b := by["B"]; b.Group != "g2" {
		t.Errorf("%+v", b)
	}
	if c := by["C"]; c.Group != "" {
		t.Errorf("%+v", c)
	}
	if !by["Hits"].Various {
		t.Errorf("%+v", by["Hits"])
	}
	if none := by[unknownAlbum]; none.Name != "" {
		t.Errorf("%+v", none)
	}
	few, err := e.st.AlbumParts(e.ctx, []string{a.ID, "gone"})
	if err != nil || len(few) != 1 || len(few[a.ID].Songs) != 2 {
		t.Errorf("%+v %v", few, err)
	}
	if none, err := e.st.AlbumParts(e.ctx, []string{}); err != nil || len(none) != 0 {
		t.Errorf("%+v %v", none, err)
	}
}
