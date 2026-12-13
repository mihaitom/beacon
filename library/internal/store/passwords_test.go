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
	no, yes := false, true
	if err := st.ChangeUser(ctx, a.ID, UserChange{Admin: &no}); err != nil {
		t.Fatal(err)
	}
	if err := st.ChangeUser(ctx, b.ID, UserChange{Admin: &no}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("stepped down: %v", err)
	}
	if err := st.DeleteUser(ctx, b.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("deleted: %v", err)
	}
	if err := st.DeleteUser(ctx, a.ID); err != nil {
		t.Errorf("a member: %v", err)
	}
	if err := st.ChangeUser(ctx, b.ID, UserChange{Admin: &yes}); err != nil {
		t.Errorf("an administrator made one again: %v", err)
	}
	if err := st.ChangeUser(ctx, "nobody", UserChange{Admin: &yes}); !errors.Is(err, ErrNotFound) {
		t.Errorf("changed nobody: %v", err)
	}
}

// A refused field leaves the others as they were.
func TestAnAccountChangesAllAtOnceOrNotAtAll(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	a, _ := st.CreateUser(ctx, "a", "old", true)
	st.CreateUser(ctx, "b", "pw", false)
	name, taken, password, no := "renamed", "B", "new", false

	if err := st.ChangeUser(ctx, a.ID, UserChange{Username: &name, Password: &password, Admin: &no}); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("%v", err)
	}
	if err := st.ChangeUser(ctx, a.ID, UserChange{Password: &password, Username: &taken}); !errors.Is(err, ErrUserExists) {
		t.Fatalf("%v", err)
	}
	u, _ := st.UserByID(ctx, a.ID)
	if u.Username != "a" || !u.IsAdmin || !u.CheckPassword("old") {
		t.Errorf("changed halfway: %+v, old password %v", u, u.CheckPassword("old"))
	}
	if err := st.ChangeUser(ctx, a.ID, UserChange{Username: &name, Password: &password}); err != nil {
		t.Fatal(err)
	}
	if u, _ := st.UserByID(ctx, a.ID); u.Username != "renamed" || !u.CheckPassword("new") {
		t.Errorf("%+v", u)
	}
}

// The environment's account is made once; what Beacon's settings change
// about it stays over a restart.
func TestARestartLeavesTheAccountAsItWasChanged(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	u, err := st.EnsureUser(ctx, "owner", "from-env", true)
	if err != nil {
		t.Fatal(err)
	}
	st.CreateUser(ctx, "other", "pw", true)
	changed, no := "changed", false
	if err := st.ChangeUser(ctx, u.ID, UserChange{Password: &changed, Admin: &no}); err != nil {
		t.Fatal(err)
	}

	again, err := st.EnsureUser(ctx, "owner", "from-env", true)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != u.ID || again.IsAdmin || !again.CheckPassword("changed") {
		t.Errorf("the restart reset it: %+v, changed password %v", again, again.CheckPassword("changed"))
	}
}

func TestAnAccountKeepsItsLatestSignInsOnly(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, bytes.Repeat([]byte{1}, 32))
	u, _ := st.CreateUser(ctx, "someone", "pw", false)
	app, _, _ := st.CreateAppPassword(ctx, u.ID, KindApp, "phone")
	first, _, _ := st.CreateAppPassword(ctx, u.ID, KindSignIn, "first")
	// The first one is still used; the second never was after its sign-in.
	st.DB().Exec(`UPDATE app_password SET created_at = 1, last_used_at = 9999999999 WHERE id = ?`, first.ID)
	second, _, _ := st.CreateAppPassword(ctx, u.ID, KindSignIn, "second")
	st.DB().Exec(`UPDATE app_password SET created_at = 2 WHERE id = ?`, second.ID)
	for range MaxSignIns - 1 {
		st.CreateAppPassword(ctx, u.ID, KindSignIn, "more")
	}

	list, _ := st.AppPasswords(ctx, u.ID)
	ids := map[string]bool{}
	signIns := 0
	for _, p := range list {
		ids[p.ID] = true
		if p.Kind == KindSignIn {
			signIns++
		}
	}
	if signIns != MaxSignIns || !ids[first.ID] || ids[second.ID] || !ids[app.ID] {
		t.Errorf("%d sign-ins; still used %v, unused %v, app %v", signIns, ids[first.ID], ids[second.ID], ids[app.ID])
	}
}

func TestPasswordsSealedWithAnotherKeyAreCounted(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, bytes.Repeat([]byte{1}, 32))
	u, _ := st.CreateUser(ctx, "someone", "pw", false)
	st.CreateAppPassword(ctx, u.ID, KindApp, "a")
	st.CreateAppPassword(ctx, u.ID, KindApp, "b")
	if n, err := st.SealedElsewhere(ctx); n != 0 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	st.UseKey(bytes.Repeat([]byte{2}, 32))
	if n, _ := st.SealedElsewhere(ctx); n != 2 {
		t.Errorf("%d", n)
	}
}
