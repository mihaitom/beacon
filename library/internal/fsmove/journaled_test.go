package fsmove

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mihaitom/beacon/library/internal/ondisk"
)

// journal holds the planned moves' keys as the database would.
type journal map[string]bool

func (j journal) left() []string { return slices.Sorted(maps.Keys(j)) }

// planned writes files a, b and c into a library and journals their moves
// into its folder put aside.
func planned(t *testing.T) (string, []Move, journal, Journaled) {
	t.Helper()
	root := t.TempDir()
	rows := journal{}
	var moves []Move
	for _, name := range []string{"a", "b", "c"} {
		from := file(t, filepath.Join(root, "music", name), name)
		moves = append(moves, Move{Key: "key " + name, From: from, To: filepath.Join(root, ".aside", name)})
		rows["key "+name] = true
	}
	return root, moves, rows, Journaled{
		Folders: []string{".aside"},
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Forget: func(_ context.Context, keys []string) error {
			for _, k := range keys {
				delete(rows, k)
			}
			return nil
		},
	}
}

func TestMovesMadeStayInTheJournalUntilTheChangeIsRecorded(t *testing.T) {
	_, moves, rows, j := planned(t)
	if err := j.Make(context.Background(), moves); err != nil {
		t.Fatal(err)
	}
	for _, m := range moves {
		if got := content(t, m.To); got != filepath.Base(m.From) {
			t.Errorf("%s holds %q", m.To, got)
		}
	}
	if got := rows.left(); len(got) != 3 {
		t.Errorf("journal: %v", got)
	}
}

func TestAFailedMoveTakesTheOnesBeforeItBack(t *testing.T) {
	_, moves, rows, j := planned(t)
	file(t, moves[2].To, "taken")
	if err := j.Make(context.Background(), moves); !errors.Is(err, os.ErrExist) {
		t.Fatalf("got %v", err)
	}
	for _, m := range moves {
		if got := content(t, m.From); got != filepath.Base(m.From) {
			t.Errorf("%s holds %q", m.From, got)
		}
	}
	if got := content(t, moves[2].To); got != "taken" {
		t.Errorf("the file in the way was overwritten: %q", got)
	}
	if got := rows.left(); len(got) != 0 {
		t.Errorf("journal: %v", got)
	}
}

func TestAFileThatDoesNotGoBackKeepsItsRow(t *testing.T) {
	_, moves, rows, j := planned(t)
	// Once b is moved, something new takes a's place; then c fails.
	file(t, moves[2].To, "taken")
	made := 0
	j.After = func() {
		if made++; made == 2 {
			file(t, moves[0].From, "new")
		}
	}
	if err := j.Make(context.Background(), moves); err == nil {
		t.Fatal("no error")
	}
	if got := content(t, moves[0].From); got != "new" {
		t.Errorf("the new file was overwritten: %q", got)
	}
	if got := content(t, moves[0].To); got != "a" {
		t.Errorf("the moved file: %q", got)
	}
	if got := rows.left(); !slices.Equal(got, []string{"key a"}) {
		t.Errorf("journal: %v", got)
	}
}

func TestRecoverSettlesEachMoveByWhereItsFileIs(t *testing.T) {
	_, moves, rows, j := planned(t)
	// a was moved, b was not, c was and has a new file in its place.
	for _, m := range []Move{moves[0], moves[2]} {
		if err := NoReplace(m.From, m.To); err != nil {
			t.Fatal(err)
		}
	}
	file(t, moves[2].From, "new")
	if err := j.Recover(context.Background(), moves); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		moves[0].From: "a", moves[1].From: "b", moves[2].From: "new", moves[2].To: "c",
	} {
		if got := content(t, path); got != want {
			t.Errorf("%s holds %q, want %q", path, got, want)
		}
	}
	if got := rows.left(); len(got) != 0 {
		t.Errorf("journal: %v", got)
	}
}

func TestRecoverForgetsAFileGoneOnlyWithItsLibraryInReach(t *testing.T) {
	root, moves, rows, j := planned(t)
	// The share is not mounted: its mount point is there, and empty.
	away := root + " away"
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	back := Move{Key: moves[0].Key, From: moves[0].To, To: moves[0].From} // out of the folder
	for _, m := range []Move{moves[0], back} {
		if err := j.Recover(context.Background(), []Move{m}); !errors.Is(err, ondisk.ErrOutOfReach) {
			t.Errorf("%s: got %v", m.From, err)
		}
	}
	if got := rows.left(); len(got) != 3 {
		t.Errorf("journal: %v", got)
	}
	// In reach, and the file in neither place.
	file(t, filepath.Join(root, "other"), "x")
	if err := j.Recover(context.Background(), moves[:1]); err != nil {
		t.Fatal(err)
	}
	if got := rows.left(); !slices.Equal(got, []string{"key b", "key c"}) {
		t.Errorf("journal: %v", got)
	}
}
