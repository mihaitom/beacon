package store

import (
	"context"
	"errors"
	"testing"
)

// Two setups sent at the same moment make one administrator: the second
// finds the first's account in its own transaction. The same holds for the
// environment's account at every start after the first: what the settings
// changed or deleted since stays so.
func TestTheFirstSetupHappensOnce(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	if _, err := st.SetUpFirst(ctx, "a", "pw", []NewLibrary{{Name: "Music", Path: "/music"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetUpFirst(ctx, "b", "pw", []NewLibrary{{Name: "Other", Path: "/music/other"}}); !errors.Is(err, ErrUserExists) {
		t.Fatalf("a second setup: %v", err)
	}
	if libs, _ := st.Libraries(ctx); len(libs) != 1 {
		t.Errorf("the refused setup left a library: %+v", libs)
	}
}

func TestAResetCodeRunsOut(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t, nil)
	code, _ := st.NewSetupCode(ctx, SetupReset)
	if ok, _ := st.CheckSetupCode(ctx, SetupReset, code); !ok {
		t.Fatal("a fresh code is refused")
	}
	st.DB().Exec(`UPDATE setup_code SET expires_at = 1`)
	if state, _ := st.SetupState(ctx); state != "" {
		t.Errorf("state %q", state)
	}
	if ok, _ := st.CheckSetupCode(ctx, SetupReset, code); ok {
		t.Error("an old code works")
	}
	// The first start's code does not run out: it is new at every start.
	first, _ := st.NewSetupCode(ctx, SetupFirst)
	if ok, _ := st.CheckSetupCode(ctx, SetupFirst, first); !ok {
		t.Error("the first start's code is refused")
	}
}
