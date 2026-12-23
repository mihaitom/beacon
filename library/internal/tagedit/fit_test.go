package tagedit

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mihaitom/beacon/library/internal/testmusic"
	"go.senan.xyz/taglib"
)

func TestWhatNobodyTypedIsMadeToFit(t *testing.T) {
	all := func(fields map[string][]string) []string {
		var out []string
		for k := range fields {
			out = append(out, k)
		}
		return out
	}
	wma := map[string][]string{"title": {"T"}, "genre": {"Rock", "Pop"}, "releasetype": {"album", "live"},
		"artist": {"A & B"}, "artists": {"A", "B"}, "mb_artist": {"1", "2"}, "albumversion": {"Deluxe"}, "compilation": {"1"}}
	fit, changed := Fit("x.wma", nil, wma, all(wma))
	if _, err := Result("x.wma", nil, Edit{Fields: fit}); err != nil {
		t.Fatalf("still refused: %v", err)
	}
	if !slices.Equal(fit["genre"], []string{"Rock"}) || !slices.Equal(fit["releasetype"], []string{"album"}) || fit["title"][0] != "T" {
		t.Errorf("%v", fit)
	}
	// Half a credit is worse than none.
	for _, field := range []string{"artists", "mb_artist"} {
		if v, there := fit[field]; !there || len(v) != 0 {
			t.Errorf("%s: %v", field, v)
		}
	}
	if len(changed) != 6 {
		t.Errorf("changed: %v", changed)
	}
	if len(wma["genre"]) != 2 {
		t.Error("the caller's fields were changed")
	}

	if fit, changed := Fit("x.m4a", nil, map[string][]string{"track": {"0"}, "tracktotal": {"9"}}, []string{"track", "tracktotal"}); len(changed) != 1 || fit["track"] != nil || fit["tracktotal"] == nil {
		t.Errorf("a hidden track: %v %v", fit, changed)
	}
	if fit, changed := Fit("x.flac", nil, wma, all(wma)); len(changed) != 0 || len(fit["genre"]) != 2 {
		t.Errorf("FLAC holds all of it: %v", changed)
	}
	// A typed value is refused, not bent.
	if fit, changed := Fit("x.wma", nil, wma, []string{"title"}); len(changed) != 0 || len(fit["genre"]) != 2 {
		t.Errorf("typed: %v %v", fit, changed)
	}
}

// What an undo puts back need not be a picture Go knows.
func TestAnUnknownPictureComesBack(t *testing.T) {
	testmusic.Require(t)
	tiff := append([]byte("II*\x00\x08\x00\x00\x00"), make([]byte, 60)...)
	for _, name := range []string{"a.mp3", "a.flac", "a.ogg", "a.opus", "a.m4a"} {
		t.Run(name, func(t *testing.T) {
			ctx, dir := context.Background(), t.TempDir()
			testmusic.Write(t, dir, name, testmusic.Song("T", "A", "B", 1))
			path := filepath.Join(dir, name)
			if err := taglib.WriteImage(path, tiff); err != nil {
				t.Skip("not written to begin with:", err)
			}
			for _, c := range []Cover{{Data: picJPEG(t, 10)}, {Data: tiff, Undo: true}} {
				p, err := Prepare(ctx, newJournal(), path, expectOf(t, path), Edit{Cover: &c}, Options{})
				if err != nil {
					t.Fatalf("undo %v: %v", c.Undo, err)
				}
				if _, err := p.Commit(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if got, _ := FrontCover(path); !slices.Equal(got, tiff) {
				t.Error("another picture")
			}
		})
	}
	path := filepath.Join(t.TempDir(), "cover.jpg")
	os.WriteFile(path, picJPEG(t, 10), 0o644)
	p, err := PrepareImage(context.Background(), newJournal(), path, expectOf(t, path), Cover{Data: tiff, Undo: true}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Commit(context.Background()); err != nil {
		t.Error(err)
	}
}
