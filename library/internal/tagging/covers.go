package tagging

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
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
