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
