package tagging

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// MaxCover is the largest picture taken.
const MaxCover = 20 << 20

var (
	// ErrCover: not a picture this writes (JPEG or PNG), or too large.
	ErrCover = errors.New("not a JPEG or PNG picture, or too large")
	// ErrNoCover: the picture is not kept, or no longer.
	ErrNoCover = errors.New("the picture is not kept any more")
)

var coverID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// covers keeps pictures by their SHA-256: those about to be written, and
// those a change replaced. One picture shared by an album is kept once.
type covers struct{ dir string }

func idOf(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// keep stores a picture whatever its format, as one replaced may be any.
// Written beside and renamed, so a file named by its hash is whole.
func (c covers) keep(data []byte) (string, error) {
	id := idOf(data)
	if id == "" {
		return "", nil
	}
	path := filepath.Join(c.dir, id)
	if fi, err := os.Stat(path); err == nil && fi.Size() == int64(len(data)) {
		// Asked for again: young again for the clearing up.
		now := time.Now()
		return id, os.Chtimes(path, now, now)
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(c.dir, ".new-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := errors.Join(tmp.Sync(), tmp.Close()); err != nil {
		return "", err
	}
	return id, os.Rename(tmp.Name(), path)
}

func (c covers) load(id string) ([]byte, error) {
	if id == "" {
		return nil, nil
	}
	if !coverID.MatchString(id) {
		return nil, ErrNoCover
	}
	data, err := os.ReadFile(filepath.Join(c.dir, id))
	if errors.Is(err, os.ErrNotExist) || (err == nil && idOf(data) != id) {
		return nil, ErrNoCover
	}
	return data, err
}

// clear removes the pictures no change needs, except those of the last
// day: one fetched for a dialog still open is not in any change yet.
func (c covers) clear(needed map[string]bool, now time.Time) error {
	entries, err := os.ReadDir(c.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil || needed[e.Name()] || now.Sub(fi.ModTime()) < 24*time.Hour {
			continue
		}
		errs = append(errs, os.Remove(filepath.Join(c.dir, e.Name())))
	}
	return errors.Join(errs...)
}

// KeepCover takes a picture to write into files and answers its id.
func (j *Job) KeepCover(data []byte) (string, error) {
	if len(data) == 0 || len(data) > MaxCover {
		return "", ErrCover
	}
	if t := http.DetectContentType(data); t != "image/jpeg" && t != "image/png" {
		return "", fmt.Errorf("%w: %s", ErrCover, t)
	}
	return j.covers.keep(data)
}

// Cover is a picture KeepCover took, or ErrNoCover.
func (j *Job) Cover(id string) ([]byte, error) {
	data, err := j.covers.load(id)
	if err == nil && data == nil {
		err = ErrNoCover
	}
	return data, err
}

// picture is an album folder's image to replace.
type picture struct {
	library store.Library
	path    string
	abs     string
	expect  tagwrite.Expect
	links   uint64
	cover   tagedit.Cover
}

// folderImages are the images that would win over the new embedded cover.
// One in a folder other albums' songs are in too stays: it is theirs as
// well.
func (j *Job) folderImages(ctx context.Context, req Request) ([]picture, error) {
	data, err := j.covers.load(req.Cover)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(req.Changes))
	for i, c := range req.Changes {
		ids[i] = c.ID
	}
	songs, err := j.store.TagSongs(ctx, ids, nil)
	if err != nil {
		return nil, err
	}
	dirs := map[int64][]string{}
	for _, s := range songs {
		if d := path.Dir(s.Path); !slices.Contains(dirs[s.LibraryID], d) {
			dirs[s.LibraryID] = append(dirs[s.LibraryID], d)
		}
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var out []picture
	for _, lib := range libs {
		shared, err := j.store.SongFoldersShared(ctx, lib.ID, dirs[lib.ID], ids)
		if err != nil {
			return nil, err
		}
		for _, dir := range dirs[lib.ID] {
			if shared[dir] {
				continue
			}
			rel, err := scanner.CoverFile(lib.Path, []string{dir})
			if err != nil {
				return nil, err
			}
			if rel == "" {
				continue
			}
			img, same, err := imageAt(lib, rel, idOf(data))
			if err != nil {
				return nil, &FileError{rel, err}
			}
			if !same {
				if img.links > 1 && !req.Hardlinks {
					return nil, &FileError{rel, tagwrite.ErrHardlinked}
				}
				img.cover.Data = data
				out = append(out, img)
			}
		}
	}
	return out, nil
}

// imageAt is an image file as it is, and whether it is the picture id.
func imageAt(lib store.Library, rel, id string) (picture, bool, error) {
	img := picture{library: lib, path: rel, abs: ondisk.Path(lib.Path, rel)}
	fi, err := os.Lstat(img.abs)
	if err != nil {
		return img, false, err
	}
	img.expect = tagwrite.Expect{ModTime: fi.ModTime(), Size: fi.Size()}
	img.links = tagwrite.Links(fi)
	now, err := os.ReadFile(img.abs)
	return img, idOf(now) == id, err
}
