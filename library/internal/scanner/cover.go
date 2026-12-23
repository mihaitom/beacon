package scanner

import (
	"fmt"
	"hash/fnv"
	"path"
	"regexp"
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
	in := func(dirs []string) (store.Cover, bool) {
		for _, name := range coverNames {
			for _, dir := range dirs {
				for _, img := range images[dir] {
					base := strings.ToLower(strings.TrimSuffix(img.name, path.Ext(img.name)))
					if base != name {
						continue
					}
					p := path.Join(dir, img.name)
					return store.Cover{Path: p, Version: version(p, img.mtime, img.size)}, true
				}
			}
		}
		return store.Cover{}, false
	}
	return func(dirs []string, withPicture []store.CoverSong) store.Cover {
		if c, found := in(dirs); found {
			return c
		}
		if len(withPicture) > 0 {
			s := withPicture[0]
			return store.Cover{SongID: s.ID, Version: version(s.ID, s.Mtime, 0)}
		}
		// Last, as what lies above "CD1" may be an artist's picture.
		var above []string
		for _, dir := range dirs {
			above = append(above, AlbumFolders(dir)[1:]...)
		}
		c, _ := in(above)
		return c
	}
}

// discFolder is the folder of one disc of an album: "CD1", "Disc 2",
// "Side A", but not an album called "Disco".
var discFolder = regexp.MustCompile(`(?i)^(cd|disc|disk|dvd|vinyl|lp|side)([ ._-]*[0-9]{1,2}|[ ._-]+[a-z])\b`)

// IsDiscFolder says so of a folder's name.
func IsDiscFolder(name string) bool { return discFolder.MatchString(name) }

// AlbumFolders are a folder with songs and, for a disc's, the album's above
// it, never the library's own.
func AlbumFolders(dir string) []string {
	if up := path.Dir(dir); up != "." && discFolder.MatchString(path.Base(dir)) {
		return []string{dir, up}
	}
	return []string{dir}
}

func version(source string, mtime, size int64) string {
	h := fnv.New32a()
	fmt.Fprintf(h, "%s|%d|%d", source, mtime, size)
	return fmt.Sprintf("%08x", h.Sum32())
}
