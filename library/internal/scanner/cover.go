package scanner

import (
	"fmt"
	"hash/fnv"
	"path"
	"strings"

	"github.com/mihaitom/beacon/library/internal/store"
)

// coverNames are the image files taken as an album's cover, best first:
// Navidrome's default order, so both pick the same picture.
var coverNames = []string{"cover", "folder", "front", "album"}

// coverFinder picks an album's cover from the images the walk saw. The
// version is a hash of where it comes from and that file's state, so a
// replaced picture gets a new cover id without anyone having to remember
// the old one.
func coverFinder(images map[string][]imageFile) store.CoverFinder {
	return func(dirs []string, withPicture []store.CoverSong) store.Cover {
		for _, name := range coverNames {
			for _, dir := range dirs {
				for _, img := range images[dir] {
					base := strings.ToLower(strings.TrimSuffix(img.name, path.Ext(img.name)))
					if base != name {
						continue
					}
					p := path.Join(dir, img.name)
					return store.Cover{Path: p, Version: version(p, img.mtime, img.size)}
				}
			}
		}
		if len(withPicture) > 0 {
			s := withPicture[0]
			return store.Cover{SongID: s.ID, Version: version(s.ID, s.Mtime, 0)}
		}
		return store.Cover{}
	}
}

func version(source string, mtime, size int64) string {
	h := fnv.New32a()
	fmt.Fprintf(h, "%s|%d|%d", source, mtime, size)
	return fmt.Sprintf("%08x", h.Sum32())
}
