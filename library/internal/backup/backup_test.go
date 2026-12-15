package backup

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

func newBackups(t *testing.T) (*Backups, string) {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(data, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	keyFile := filepath.Join(data, "library-secret.key")
	key, err := store.LoadKey(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	st.UseKey(key)
	return &Backups{Dir: filepath.Join(data, store.BackupDir), KeyFile: keyFile, Store: st,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, data
}

// A backup is a database that opens with everything in it, and with the
// key beside it the generated passwords still sign in.
func TestABackupRestoresAccountsAndTheirPasswords(t *testing.T) {
	ctx := context.Background()
	b, _ := newBackups(t)
	u, _ := b.Store.CreateUser(ctx, "someone", "pw", true)
	_, secret, err := b.Store.CreateAppPassword(ctx, u.ID, store.KindApp, "phone")
	if err != nil {
		t.Fatal(err)
	}

	path, err := b.Once(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Error("the temporary file stayed")
	}

	restored, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	key, err := os.ReadFile(filepath.Join(b.Dir, "library-secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	restored.UseKey(key)
	again, err := restored.UserByName(ctx, "someone")
	if err != nil || !again.CheckPassword("pw") {
		t.Fatalf("%+v %v", again, err)
	}
	if p, err := restored.MatchAppPassword(ctx, again.ID, func(s string) bool { return s == secret }); err != nil || p == nil {
		t.Errorf("the app password does not sign in from the backup: %v", err)
	}
}

func TestAWeekOfBackupsIsKept(t *testing.T) {
	ctx := context.Background()
	b, _ := newBackups(t)
	os.MkdirAll(b.Dir, 0o700)
	schema := filepath.Join(b.Dir, "library-schema-3.db")
	os.WriteFile(schema, nil, 0o600)
	start := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	for day := range 10 {
		if _, err := b.Once(ctx, start.AddDate(0, 0, day)); err != nil {
			t.Fatal(err)
		}
	}
	list := b.list()
	if len(list) != Keep || list[0] != "library-2026-12-04T030000.db" {
		t.Errorf("%v", list)
	}
	if _, err := os.Stat(schema); err != nil {
		t.Error("the copy from before a schema change was dropped")
	}
}

func TestRunBacksUpAtOnceOnlyWhenTheLastIsOld(t *testing.T) {
	b, _ := newBackups(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for len(b.list()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no backup at the start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	// A fresh one is there: the next start waits for its day.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	go b.Run(ctx2)
	time.Sleep(200 * time.Millisecond)
	if n := len(b.list()); n != 1 {
		t.Errorf("%d backups", n)
	}
}

func TestTheKeyIsCopiedOnlyWhenItChanged(t *testing.T) {
	ctx := context.Background()
	b, _ := newBackups(t)
	b.Once(ctx, time.Now())
	copyPath := filepath.Join(b.Dir, "library-secret.key")
	os.Chtimes(copyPath, time.Unix(1, 0), time.Unix(1, 0))
	b.Once(ctx, time.Now().Add(time.Hour))
	if again, _ := os.Stat(copyPath); !again.ModTime().Equal(time.Unix(1, 0)) {
		t.Error("an unchanged key was written again")
	}
	os.WriteFile(b.KeyFile, bytes.Repeat([]byte{7}, 32), 0o600)
	b.Once(ctx, time.Now().Add(2*time.Hour))
	if got, _ := os.ReadFile(copyPath); !bytes.Equal(got, bytes.Repeat([]byte{7}, 32)) {
		t.Error("a new key was not copied")
	}
}

// A data folder restored without its key gets a new one at the start: the
// key the backups were sealed with stays beside them all the same.
func TestTheKeyOfEarlierBackupsIsNeverOverwritten(t *testing.T) {
	b, _ := newBackups(t)
	ctx := context.Background()
	if _, err := b.Once(ctx, time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	old, _ := os.ReadFile(b.KeyFile)
	os.Remove(b.KeyFile)
	if _, err := store.LoadKey(b.KeyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Once(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	keys, _ := filepath.Glob(filepath.Join(b.Dir, "library-secret*.key"))
	found := false
	for _, k := range keys {
		if data, _ := os.ReadFile(k); bytes.Equal(data, old) {
			found = true
		}
	}
	if !found {
		t.Errorf("the old key is gone; %v", keys)
	}
	now, _ := os.ReadFile(b.KeyFile)
	if beside, _ := os.ReadFile(filepath.Join(b.Dir, filepath.Base(b.KeyFile))); !bytes.Equal(beside, now) {
		t.Error("the key in use is not beside the backups")
	}
	if len(b.list()) != 2 {
		t.Errorf("backups %v", b.list())
	}
}
