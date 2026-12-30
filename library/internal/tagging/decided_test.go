package tagging

import "testing"

func TestWhatSomebodyChoseIsKeptThoughRegroupingFails(t *testing.T) {
	e := newEnv(t)
	files := e.files()
	if _, err := e.store.DB().Exec(`CREATE TRIGGER no_album BEFORE INSERT ON album WHEN NEW.name = 'Three'
		BEGIN SELECT RAISE(ABORT, 'no'); END`); err != nil {
		t.Fatal(err)
	}
	var changes []Change
	for _, title := range []string{"a", "b"} {
		changes = append(changes, change(files[title], map[string][]string{"album": {"Three"}, "mb_releasetrack": {"T-" + title}}))
	}
	e.save(Request{Name: "Three", Changes: changes, Decided: true, Confirm: []string{WarnMerge, WarnSplit}})
	var regrouped bool
	if err := e.store.DB().QueryRow(`SELECT EXISTS (SELECT 1 FROM album WHERE name = 'Three')`).Scan(&regrouped); err != nil || regrouped {
		t.Fatalf("regrouped all the same: %v", err)
	}
	// Neither was listened to before, and both still are to be.
	var kept string
	if err := e.store.DB().QueryRow(`SELECT group_concat(settled_as ->> 0) FROM (SELECT settled_as FROM sound_check ORDER BY settled_as)`).Scan(&kept); err != nil || kept != "t-a,t-b" {
		t.Errorf("kept: %q, %v", kept, err)
	}
	if songs, err := e.store.SongsToHear(e.ctx); err != nil || len(songs) != len(files) {
		t.Errorf("%d songs to be listened to, %v", len(songs), err)
	}
}
