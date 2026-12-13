package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// A newer version keeps the database as it was before changing its schema,
// so the older image can be gone back to.
func TestTheSchemaIsBackedUpBeforeItChanges(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	var latest int
	st.DB().QueryRow(`PRAGMA user_version`).Scan(&latest)
	st.CreateUser(ctx, "someone", "pw", false)
	st.Close()
	backup := filepath.Join(filepath.Dir(path), BackupDir, "library-schema-"+itoa(latest-1)+".db")

	// Reopened as is: nothing to migrate, no copy.
	st, _ = Open(ctx, path)
	st.DB().Exec(`PRAGMA user_version = ` + itoa(latest-1))
	st.Close()
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("a copy without a schema change")
	}

	// As if made by the version before: the last migration is to come. It
	// may fail on what it finds already there; the copy is made first.
	if again, err := Open(ctx, path); err == nil {
		again.Close()
	}
	// Read as it is: opened with Open it would be migrated too.
	old, err := sql.Open("sqlite", backup)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	var version, users int
	old.QueryRow(`PRAGMA user_version`).Scan(&version)
	old.QueryRow(`SELECT count(*) FROM user WHERE username = 'someone'`).Scan(&users)
	if version != latest-1 || users != 1 {
		t.Errorf("no copy of the database before the change: schema %d, %d accounts", version, users)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
