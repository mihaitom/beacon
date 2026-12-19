package logfmt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// connect rotates the file by renaming it: the next line goes to the new
// one, not after the old one's end.
func TestTheSharedFileFollowsConnectsRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "connect.log")
	f, err := OpenShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	f.Write([]byte("library one\n"))
	// connect's own line in between: both append.
	other, _ := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	other.WriteString("connect\n")
	other.Close()
	f.Write([]byte("library two\n"))
	if got, _ := os.ReadFile(path); string(got) != "library one\nconnect\nlibrary two\n" {
		t.Fatalf("%q", got)
	}

	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("after\n"))
	got, _ := os.ReadFile(path)
	old, _ := os.ReadFile(path + ".1")
	if string(got) != "after\n" || strings.Contains(string(old), "after") {
		t.Errorf("new %q, old %q", got, old)
	}
}
