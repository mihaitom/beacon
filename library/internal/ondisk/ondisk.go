// Package ondisk finds a stored path on disk. Paths are stored composed
// (NFC), so a song stays the same song when a share changes how it writes
// names; the disk may hold them decomposed (macOS writes "o" and a
// combining diaeresis for "ö"), which Linux takes for other bytes.
package ondisk

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// Path is where rel, a stored path below root, is on disk. Straight there
// when the names match byte for byte, which is nearly always; otherwise
// each part is looked for among its folder's names, composed. A path that
// is nowhere comes back as far as it exists and joined as it is from
// there: for the caller's not-found, or to be made.
func Path(root, rel string) string {
	direct := filepath.Join(root, filepath.FromSlash(rel))
	if _, err := os.Lstat(direct); err == nil {
		return direct
	}
	at := root
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		next := filepath.Join(at, part)
		if _, err := os.Lstat(next); err != nil {
			// Unreadable or no folder: nothing found.
			entries, _ := os.ReadDir(at)
			found := false
			for _, e := range entries {
				if tags.NFC(e.Name()) == part {
					next, found = filepath.Join(at, e.Name()), true
					break
				}
			}
			if !found {
				return filepath.Join(at, filepath.Join(parts[i:]...))
			}
		}
		at = next
	}
	return at
}

// ErrOutOfReach: a file is missing because its library's folder cannot be
// looked into, not because it is gone. What waits on it is kept for later.
var ErrOutOfReach = errors.New("the library's folder is out of reach")

// Reachable says whether a library's folder can be looked into: there,
// readable, and not empty. A share that is not mounted (yet) leaves its
// mount point empty, and a file missing below it then says nothing.
func Reachable(root string) bool {
	d, err := os.Open(root)
	if err != nil {
		return false
	}
	defer d.Close()
	names, err := d.Readdirnames(1)
	return err == nil && len(names) > 0
}
