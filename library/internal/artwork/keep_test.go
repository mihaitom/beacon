package artwork

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// keeping is a library of n artists with a picture at Deezer each.
func keeping(t *testing.T, n int) (*Service, *store.Store) {
	t.Helper()
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	lib, err := st.EnsureLibrary(ctx, "Music", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		if _, err := st.DB().Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		id := fmt.Sprintf("a%02d", i)
		exec(`INSERT INTO artist (id, key, name, order_name, created_at, updated_at) VALUES (?, ?, ?, ?, 0, 0)`, id, id, id, id)
		exec(`INSERT INTO album (id, library_id, key, name, order_name, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 0, 0)`, "al"+id, lib.ID, id, id, id)
		exec(`INSERT INTO album_artist (album_id, artist_id, position) VALUES (?, ?, 0)`, "al"+id, id)
		if err := st.SaveArtistInfo(ctx, store.ArtistInfo{ArtistID: id, ImageURL: "https://x.dzcdn.net/" + id, FetchedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	return New(st, t.TempDir()), st
}

func TestDeezersPicturesAreKeptBeforeAnybodyLooks(t *testing.T) {
	s, _ := keeping(t, 3)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	asked := 0
	picture := withOrientation(t, 1)
	s.Fetch = func(context.Context, string) ([]byte, error) { asked++; return picture, nil }
	if kept := s.keepRound(t.Context(), log, map[string]time.Time{}, 0); kept != 3 {
		t.Fatalf("kept %d", kept)
	}
	if s.keepRound(t.Context(), log, map[string]time.Time{}, 0); asked != 3 {
		t.Errorf("asked again: %d", asked)
	}
	// Deezer gone: still there.
	s.Fetch = func(context.Context, string) ([]byte, error) { return nil, errors.New("gone") }
	if data, err := s.fetchPicture(t.Context(), "https://x.dzcdn.net/a01"); err != nil || len(data) == 0 {
		t.Errorf("not from disk: %v", err)
	}
}

func TestADeezerThatIsAwayIsNotAskedForEveryPicture(t *testing.T) {
	s, st := keeping(t, 20)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	asked := 0
	s.Fetch = func(context.Context, string) ([]byte, error) { asked++; return nil, errors.New("away") }
	s.keepRound(t.Context(), log, map[string]time.Time{}, 0)
	if asked != keepGivesUp {
		t.Errorf("asked %d times", asked)
	}
	asked = 0
	st.SetSetting(t.Context(), store.SettingExternalInfo, "off")
	if s.keepRound(t.Context(), log, map[string]time.Time{}, 0); asked != 0 {
		t.Errorf("asked while switched off")
	}
}

func TestAPictureThatCannotBeHadDoesNotHoldUpTheOthers(t *testing.T) {
	s, _ := keeping(t, 3)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	asked := map[string]int{}
	picture := withOrientation(t, 1)
	s.Fetch = func(_ context.Context, url string) ([]byte, error) {
		asked[url]++
		if url == "https://x.dzcdn.net/a00" {
			return nil, errors.New("404")
		}
		return picture, nil
	}
	failed := map[string]time.Time{}
	if kept := s.keepRound(t.Context(), log, failed, 0); kept != 2 {
		t.Errorf("kept %d", kept)
	}
	if s.keepRound(t.Context(), log, failed, 0); asked["https://x.dzcdn.net/a00"] != 1 {
		t.Errorf("asked again at once: %v", asked)
	}
}
