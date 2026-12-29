package smart_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/smart"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Every field with every operator its kind takes, and as a sort, run as
// a smart playlist on the real schema: a column misnamed in fields.go is
// an SQL error here. What each field matches is tested in
// store/smart_test.go.
func TestEveryFieldRunsWithEveryOperator(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	lib, err := st.EnsureLibrary(ctx, "Music", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, "me", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO user_library (user_id, library_id) VALUES (?, ?)`, u.ID, lib.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, created_at, updated_at)
		VALUES ('s', ?, 's.flac', 0, 1, 't', 't', 0, 0)`, lib.ID); err != nil {
		t.Fatal(err)
	}
	ops := map[string]map[string]any{
		"text": {"is": "a", "isNot": "a", "contains": "a", "notContains": "a", "startsWith": "a",
			"endsWith": "a", "gt": "a", "lt": "a"},
		"number":  {"is": 1, "isNot": 1, "gt": 1, "lt": 1, "inTheRange": []int{1, 2}, "contains": "1"},
		"boolean": {"is": true, "isNot": true},
		"timestamp": {"is": "2024-01-01", "isNot": "2024-01-01", "gt": "2024", "lt": "2024", "before": "2024-05",
			"after": "2024-05-01 10:00:00", "inTheRange": []string{"2024", "2025"}, "inTheLast": 3, "notInTheLast": 3},
		"date": {"is": "1969", "isNot": 1969, "gt": "1969", "lt": "1969-09", "before": "1969-09-26", "after": "1969",
			"contains": "-09-", "notContains": "-09-", "startsWith": "1969", "endsWith": "26",
			"inTheRange": []string{"1969", "1970"}, "inTheLast": 3, "notInTheLast": 3},
		"multi": {"is": "a", "isNot": "a", "contains": "a", "notContains": "a", "startsWith": "a", "endsWith": "a",
			"gt": "a", "lt": "a", "inTheRange": []string{"a", "b"}},
	}
	run := func(t *testing.T, rules map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(rules)
		if _, err := smart.Parse(raw); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if _, err := st.CreateSmartPlaylist(ctx, u.ID, "x", "", false, raw); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
	for name, f := range smart.Fields() {
		t.Run(name, func(t *testing.T) {
			for op, value := range ops[f.Kind] {
				run(t, map[string]any{"all": []any{map[string]any{op: map[string]any{name: value}}}})
			}
			if f.Presence {
				run(t, map[string]any{"all": []any{map[string]any{"isMissing": map[string]any{name: true}}}})
				run(t, map[string]any{"all": []any{map[string]any{"isPresent": map[string]any{name: false}}}})
			}
			run(t, map[string]any{"all": []any{map[string]any{"all": []any{}}}, "sort": "-" + name})
		})
	}
}

// A field read per song from every account's marks goes through an index,
// not the whole annotation table once for each song.
func TestTheAverageRatingIsReadThroughAnIndex(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	rows, err := st.DB().Query(`EXPLAIN QUERY PLAN SELECT ` + smart.Expr("averagerating") + ` FROM song s`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		rows.Scan(&id, &parent, &unused, &detail)
		plan = append(plan, detail)
	}
	if got := strings.Join(plan, "\n"); !strings.Contains(got, "annotation_by_item") {
		t.Errorf("plan:\n%s", got)
	}
}
