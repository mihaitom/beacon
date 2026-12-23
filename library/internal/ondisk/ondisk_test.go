package ondisk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestADecomposedNameIsFoundByItsComposedForm(t *testing.T) {
	root := t.TempDir()
	onDisk := filepath.Join(root, "Björk", "Hömogenic", "01.lrc")
	os.MkdirAll(filepath.Dir(onDisk), 0o755)
	os.WriteFile(onDisk, []byte("x"), 0o644)
	if got := Path(root, "Björk/Hömogenic/01.lrc"); got != onDisk {
		t.Fatalf("got %q", got)
	}
}

// A new file goes into the folder there is, not into a second one beside it
// that looks the same.
func TestANewPathGoesOnFromTheFolderThatExists(t *testing.T) {
	root := t.TempDir()
	artist := filepath.Join(root, "Bjo\u0308rk")
	os.Mkdir(artist, 0o755)
	if got := Path(root, "Björk/New/01.mp3"); got != filepath.Join(artist, "New", "01.mp3") {
		t.Fatalf("got %q", got)
	}
}

func TestAMatchingPathIsTakenAsItIs(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.mp3"), nil, 0o644)
	if got := Path(root, "a.mp3"); got != filepath.Join(root, "a.mp3") {
		t.Fatalf("got %q", got)
	}
	if got := Path(root, "gone/b.mp3"); got != filepath.Join(root, "gone", "b.mp3") {
		t.Fatalf("a missing path: %q", got)
	}
}

// A mount point with nothing mounted is empty, or not there at all.
func TestAnEmptyOrMissingFolderIsOutOfReach(t *testing.T) {
	root := t.TempDir()
	if Reachable(root) {
		t.Error("an empty folder is reachable")
	}
	if Reachable(filepath.Join(root, "gone")) {
		t.Error("a missing folder is reachable")
	}
	os.WriteFile(filepath.Join(root, "a.mp3"), nil, 0o644)
	if !Reachable(root) {
		t.Error("a folder with a file is out of reach")
	}
}
