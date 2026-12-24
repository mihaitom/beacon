package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestTheHistoryShowsARunAsOneEntry(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	at := int64(0)
	add := func(id, kind, batch, target, state string) {
		t.Helper()
		at += 10
		if err := st.BeginTagChange(ctx, TagChange{ID: id, Kind: kind, Name: id, Batch: batch, TargetID: target, CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
		if state == TagRunning {
			return
		}
		if err := st.EndTagChange(ctx, id, state, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	history := func(offset, limit, wantTotal int) []TagHistoryEntry {
		t.Helper()
		out, total, err := st.TagHistory(ctx, offset, limit)
		if err != nil || total != wantTotal {
			t.Fatalf("%d entries, %v", total, err)
		}
		return out
	}
	add("a", TagSave, "run", "", TagDone)
	add("hand", TagSave, "", "", TagDone)
	add("b", TagSave, "run", "", TagFailed)
	add("c", TagSave, "run", "", TagPartial)
	add("other", TagSave, "", "", TagDone)
	h := history(0, 10, 3)
	if h[0].ID != "other" || h[1].Batch != "run" || h[2].ID != "hand" || h[2].Since != 0 {
		t.Fatalf("%+v", h)
	}
	if e := h[1]; e.Albums != 2 || e.Failed != 2 || e.Since != 10 || e.CreatedAt != 40 || e.State != TagPartial || e.Undone {
		t.Errorf("%+v", e)
	}
	if page := history(1, 1, 3); len(page) != 1 || page[0].Batch != "run" {
		t.Errorf("%+v", page)
	}

	// Taken back: an entry of its own, and the first says so once all are.
	add("ua", TagUndo, "run", "a", TagDone)
	if h := history(0, 10, 4); h[0].ID != "ua" || h[0].Kind != TagUndo || h[0].Since != 0 || h[2].Undone {
		t.Errorf("one of a kind is shown as itself: %+v", h)
	}
	add("uc", TagUndo, "run", "c", TagRunning)
	h = history(0, 10, 4)
	if h[0].Kind != TagUndo || h[0].Since != 60 || h[0].State != TagRunning || h[0].Albums != 1 {
		t.Errorf("%+v", h[0])
	}
	if err := st.EndTagChange(ctx, "uc", TagDone, "", ""); err != nil {
		t.Fatal(err)
	}
	if h := history(0, 10, 4); !h[2].Undone {
		t.Errorf("%+v", h[2])
	}

	of, n, err := st.TagChanges(ctx, TagChangeFilter{Batch: "run", Kind: TagSave, Limit: 2})
	if err != nil || n != 3 || len(of) != 2 || of[0].ID != "c" || of[1].ID != "b" {
		t.Errorf("%d %+v %v", n, of, err)
	}
	of, n, err = st.TagChanges(ctx, TagChangeFilter{Batch: "run", Kind: TagSave, Failed: true, Limit: 9})
	if err != nil || n != 2 || of[0].ID != "c" || of[1].ID != "b" {
		t.Errorf("failed: %d %+v %v", n, of, err)
	}
}

func TestTheRunsFailedAttemptsBecomePartOfIt(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	if err := st.ReplaceBulkRun(ctx, BulkRun{ID: "run", CreatedAt: 100}, []BulkAlbum{
		{AlbumID: "x", Shown: []byte(`{"id": "x", "name": "Low Tide"}`)}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id, name, state string
		at              int64
	}{{"of it", "Low Tide", TagFailed, 100}, {"before it", "Low Tide", TagFailed, 99}, {"another album", "Other", TagFailed, 200}, {"written", "Low Tide", TagDone, 200}} {
		if err := errors.Join(st.BeginTagChange(ctx, TagChange{ID: c.id, Kind: TagSave, Name: c.name, CreatedAt: c.at}),
			st.EndTagChange(ctx, c.id, c.state, "", "")); err != nil {
			t.Fatal(err)
		}
	}
	sql, err := os.ReadFile("migrations/0044_tag_change_batch_failed.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(string(sql)); err != nil {
		t.Fatal(err)
	}
	of, n, err := st.TagChanges(ctx, TagChangeFilter{Batch: "run", Kind: TagSave, Limit: 9})
	if err != nil || n != 1 || of[0].ID != "of it" {
		t.Errorf("%d %+v %v", n, of, err)
	}
}

// What a run wrote before there were batches is put together as well.
func TestTheChangesOfTheRunThereIsBecomeItsBatch(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	for _, id := range []string{"first", "again", "hand"} {
		if err := st.BeginTagChange(ctx, TagChange{ID: id, Kind: TagSave}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.ReplaceBulkRun(ctx, BulkRun{ID: "run"}, []BulkAlbum{
		{AlbumID: "x", Shown: []byte(`{"id": "x", "changeId": "again", "earlier": ["first"]}`)},
		{AlbumID: "y", Shown: []byte(`{"id": "y", "changeId": ""}`)}}); err != nil {
		t.Fatal(err)
	}
	sql, err := os.ReadFile("migrations/0043_tag_change_batch.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(string(sql)[strings.Index(string(sql), "UPDATE"):]); err != nil {
		t.Fatal(err)
	}
	if h, n, err := st.TagHistory(ctx, 0, 10); err != nil || n != 2 || h[0].ID != "hand" && h[1].ID != "hand" {
		t.Errorf("%d %+v %v", n, h, err)
	}
}
