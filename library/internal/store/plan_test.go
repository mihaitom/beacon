package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// queryPlan is SQLite's plan for a query, one step a line.
func queryPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var steps []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, detail)
	}
	return strings.Join(steps, "\n")
}

// Every answer that lists songs, albums or artists reads their marks: it
// must not go through the whole annotation table, which grows with every
// account and play.
func TestAnItemsMarksAreReadThroughAnIndex(t *testing.T) {
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	plan := queryPlan(t, s, annotationsQuery(2), "u", "u", "u", "u", ItemSong, "a", "b")
	if !strings.Contains(plan, "annotation_by_item") || strings.Contains(plan, "SCAN annotation") {
		t.Errorf("plan:\n%s", plan)
	}
}
