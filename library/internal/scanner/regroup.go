package scanner

import (
	"context"
	"os"
	"path"
	"strings"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// RegroupAfter recomputes a library's albums and artists after songs in
// dirs (relative to it) were stored again, without walking the library:
// only these folders are looked into for cover images. Everywhere else an
// album keeps the image the last scan found.
//
// For a caller that keeps scans out meanwhile (WhileIdle).
func (s *Scanner) RegroupAfter(ctx context.Context, lib store.Library, dirs []string) error {
	known, err := s.store.AlbumCovers(ctx, lib.ID)
	if err != nil {
		return err
	}
	images := map[string][]imageFile{}
	touched := map[string]bool{}
	for _, dir := range dirs {
		touched[dir] = true
		found, err := imagesIn(lib.Path, dir)
		if err != nil {
			return err
		}
		images[dir] = found
	}
	versions := map[string]string{}
	for _, c := range known {
		dir := path.Dir(c.Path)
		if touched[dir] {
			continue
		}
		if _, listed := versions[c.Path]; !listed {
			images[dir] = append(images[dir], imageFile{name: path.Base(c.Path)})
		}
		versions[c.Path] = c.Version
	}
	find := coverFinder(images)
	return s.store.Regroup(ctx, lib.ID, func(dirs []string, withPicture []store.CoverSong) store.Cover {
		c := find(dirs, withPicture)
		if v, ok := versions[c.Path]; ok && c.Path != "" {
			c.Version = v
		}
		return c
	})
}

// CoverFile is the image file an album with songs in these folders shows,
// relative to the library, or "".
func CoverFile(root string, dirs []string) (string, error) {
	images := map[string][]imageFile{}
	for _, dir := range dirs {
		found, err := imagesIn(root, dir)
		if err != nil {
			return "", err
		}
		images[dir] = found
	}
	return coverFinder(images)(dirs, nil).Path, nil
}

func imagesIn(root, dir string) ([]imageFile, error) {
	entries, err := os.ReadDir(ondisk.Path(root, dir))
	if err != nil {
		return nil, err
	}
	var out []imageFile
	for _, e := range entries {
		// As walk takes them.
		if strings.HasPrefix(e.Name(), ".") || !e.Type().IsRegular() || !imageSuffixes[suffixOf(e.Name())] {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, imageFile{name: tags.NFC(e.Name()), mtime: fi.ModTime().Unix(), size: fi.Size()})
	}
	return out, nil
}
