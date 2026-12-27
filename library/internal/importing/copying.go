package importing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// copyWhole has a file written under another name first, so that one that is
// not whole is never taken for a song.
func copyWhole(to string, write func(part string) error) error {
	part := to + ".part"
	err := write(part)
	if err == nil {
		err = os.Rename(part, to)
	}
	if err != nil {
		_ = os.Remove(part)
	}
	return err
}

// copyChecked copies an original and reads the copy back.
func copyChecked(ctx context.Context, f *file, to string) error {
	in, err := os.Open(f.abs)
	if err != nil {
		return err
	}
	defer in.Close()
	unchanged := func() error {
		fi, err := os.Lstat(f.abs)
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() || !f.same(fi) {
			return tagwrite.ErrChanged
		}
		return nil
	}
	if err := unchanged(); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, sum), &stoppable{ctx, in})
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	if n != f.size {
		return tagwrite.ErrChanged
	}
	if err := unchanged(); err != nil {
		return err
	}
	have, _, err := sumOf(to)
	if err == nil && have != hex.EncodeToString(sum.Sum(nil)) {
		err = tagedit.ErrCheck
	}
	return err
}

type stoppable struct {
	ctx context.Context
	r   io.Reader
}

func (s *stoppable) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(p)
}

func sumOf(abs string) (string, int64, error) {
	f, err := os.Open(abs)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, f)
	return hex.EncodeToString(sum.Sum(nil)), n, err
}

// sameFile: the library has these very bytes there, a cover most likely.
func sameFile(f *file, at string) bool {
	fi, err := os.Lstat(at)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != f.size {
		return false
	}
	have, _, err := sumOf(at)
	if err != nil {
		return false
	}
	mine, _, err := sumOf(f.abs)
	return err == nil && mine == have
}

func writeWhole(to string, data []byte) error {
	f, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}
