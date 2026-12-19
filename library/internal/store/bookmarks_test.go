package store

import (
	"context"
	"fmt"
	"testing"
)

func TestABookmarkInAMissingSongIsHiddenAndKept(t *testing.T) {
	e := newSmartEnv(t) // blue, sowhat and paranoid there, gone missing
	st, ctx := e.st, context.Background()
	libs, _ := st.UserLibraries(ctx, e.me)
	for _, id := range []string{"blue", "sowhat"} {
		if err := st.SetBookmark(ctx, e.me, id, 1000, "", "test", libs); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`INSERT INTO bookmark (user_id, song_id, position, created_at, updated_at) VALUES (?, 'gone', 5, 0, 3)`, e.me); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE bookmark SET updated_at = CASE song_id WHEN 'blue' THEN 1 WHEN 'sowhat' THEN 2 ELSE updated_at END`); err != nil {
		t.Fatal(err)
	}
	marks, err := st.Bookmarks(ctx, e.me, libs)
	if err != nil {
		t.Fatal(err)
	}
	if len(marks) != 2 || marks[0].Song.ID != "sowhat" || marks[1].Song.ID != "blue" {
		t.Errorf("latest changed first, the missing one left out: %+v", marks)
	}
	var kept int
	st.db.QueryRow(`SELECT count(*) FROM bookmark WHERE song_id = 'gone'`).Scan(&kept)
	if kept != 1 {
		t.Error("the missing song's bookmark went")
	}
	if err := st.SetBookmark(ctx, e.me, "gone", 1, "", "test", libs); err == nil {
		t.Error("a bookmark set in a missing song")
	}
}

func TestBookmarkPositionsAnswerPastAPage(t *testing.T) {
	e := newSmartEnv(t)
	ids := make([]string, 1200)
	for i := range ids {
		ids[i] = fmt.Sprint("x", i)
	}
	ids[1100] = "blue"
	if _, err := e.st.db.Exec(`INSERT INTO bookmark (user_id, song_id, position, created_at, updated_at) VALUES (?, 'blue', 42, 0, 0)`, e.me); err != nil {
		t.Fatal(err)
	}
	got, err := e.st.BookmarkPositions(context.Background(), e.me, ids)
	if err != nil || got["blue"] != 42 || len(got) != 1 {
		t.Errorf("%v %v", got, err)
	}
}
