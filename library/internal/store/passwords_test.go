package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheKeyIsMadeOnceAndKeptPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library-secret.key")
	first, err := LoadKey(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadKey(path)
	if err != nil || !bytes.Equal(first, again) {
		t.Fatalf("a second start got another key: %v", err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
	os.WriteFile(path, []byte("short"), 0o600)
	if _, err := LoadKey(path); err == nil {
		t.Error("a broken key file was taken")
	}
}

func openTestStore(t *testing.T, key []byte) *Store {
	t.Helper()
	st, err := Open(context.Background(), filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if key != nil {
		if err := st.UseKey(key); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func TestAPasswordOpensOnlyWithItsKeyAndOnItsRow(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, bytes.Repeat([]byte{1}, 32))
	u, err := st.CreateUser(ctx, "someone", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	a, secretA, _ := st.CreateAppPassword(ctx, u.ID, KindApp, "a")
	b, secretB, _ := st.CreateAppPassword(ctx, u.ID, KindApp, "b")
	if secretA == secretB || len(secretA) != 23 || strings.Count(secretA, "-") != 3 {
		t.Fatalf("%q %q", secretA, secretB)
	}
	var sealed string
	st.DB().QueryRow(`SELECT sealed FROM app_password WHERE id = ?`, a.ID).Scan(&sealed)
	if strings.Contains(sealed, secretA) {
		t.Fatal("stored in the clear")
	}
	is := func(secret string) func(string) bool { return func(s string) bool { return s == secret } }
	if p, err := st.MatchAppPassword(ctx, u.ID, is(secretB)); err != nil || p.ID != b.ID {
		t.Fatalf("%v %v", p, err)
	}

	// A's sealed password moved onto B's row opens on neither.
	st.DB().Exec(`UPDATE app_password SET sealed = ? WHERE id = ?`, sealed, b.ID)
	if _, err := st.MatchAppPassword(ctx, u.ID, is(secretA)); err != nil {
		t.Errorf("A itself: %v", err)
	}
	st.DB().Exec(`DELETE FROM app_password WHERE id = ?`, a.ID)
	if _, err := st.MatchAppPassword(ctx, u.ID, is(secretA)); !errors.Is(err, ErrNotFound) {
		t.Errorf("a password copied onto another row opened: %v", err)
	}

	other := openTestStore(t, bytes.Repeat([]byte{2}, 32))
	other.db = st.db
	if _, err := other.MatchAppPassword(ctx, u.ID, func(string) bool { return true }); !errors.Is(err, ErrNotFound) {
		t.Errorf("opened with another key: %v", err)
	}
	if _, _, err := openTestStore(t, nil).CreateAppPassword(ctx, u.ID, KindApp, "x"); !errors.Is(err, ErrNoKey) {
		t.Errorf("without a key: %v", err)
	}
}

func TestTheLastAdministratorStays(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	a, _ := st.CreateUser(ctx, "a", "pw", true)
	b, _ := st.CreateUser(ctx, "b", "pw", true)
	if err := st.SetAdmin(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAdmin(ctx, b.ID, false); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("stepped down: %v", err)
	}
	if err := st.DeleteUser(ctx, b.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("deleted: %v", err)
	}
	if err := st.DeleteUser(ctx, a.ID); err != nil {
		t.Errorf("a member: %v", err)
	}
	if err := st.SetAdmin(ctx, b.ID, true); err != nil {
		t.Errorf("an administrator made one again: %v", err)
	}
	if err := st.RenameUser(ctx, "nobody", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("renamed nobody: %v", err)
	}
	if err := st.RenameUser(ctx, b.ID, "B"); err != nil {
		t.Errorf("a different case of its own name: %v", err)
	}
}
