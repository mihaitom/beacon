package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
)

// The environment's account and library are made at the first start only.
// What the settings did with them since, renaming, reassigning, deleting,
// survives every start after it.
func TestTheEnvironmentSetsUpTheFirstStartOnly(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config{username: "owner", password: "from-env", libraryName: "Music", musicFolder: "/music"}

	if err := setUpFromEnvironment(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	owner, err := st.UserByName(ctx, "owner")
	if err != nil || !owner.IsAdmin {
		t.Fatalf("%+v %v", owner, err)
	}
	libs, _ := st.Libraries(ctx)
	if len(libs) != 1 || libs[0].Path != "/music" {
		t.Fatalf("%+v", libs)
	}

	// The settings: another administrator, the library renamed and taken
	// from the owner, then the owner deleted.
	other, _ := st.CreateUser(ctx, "other", "pw", true)
	name := "Renamed"
	st.ChangeLibrary(ctx, libs[0].ID, store.LibraryChange{Name: &name, Users: []string{other.ID}, SetUsers: true})
	if err := st.DeleteUser(ctx, owner.ID); err != nil {
		t.Fatal(err)
	}

	if err := setUpFromEnvironment(ctx, st, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UserByName(ctx, "owner"); err == nil {
		t.Error("the deleted account came back")
	}
	infos, _ := st.LibraryInfos(ctx)
	if len(infos) != 1 || infos[0].Name != "Renamed" || len(infos[0].Users) != 1 || infos[0].Users[0] != other.ID {
		t.Errorf("the library was reset: %+v", infos)
	}
}
