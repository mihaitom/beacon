package tagwrite

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"golang.org/x/sys/unix"
)

// rename moves a file to a free name and refuses a taken one. A test puts
// a stand-in for a file system that behaves differently here.
var rename = fsmove.Rename

// closeCopy closes the finished copy. A test puts a stand-in for a file
// system that loses part of it.
var closeCopy = (*os.File).Close

// removeFile removes a file. A test puts a stand-in for a file system that
// refuses while the file is in use.
var removeFile = os.Remove

func checkLength(path string, want int64) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Size() != want {
		return fmt.Errorf("%w: %d bytes, %d planned", ErrShortCopy, fi.Size(), want)
	}
	return nil
}

// backupOf is where the original waits while its copy takes its name:
// beside the copy, so the journal's entry names both.
func backupOf(temp string) string {
	return strings.TrimSuffix(temp, ".tmp") + ".old"
}

// Copy is a file's next version, written beside it and in the journal from
// its first moment, so a crash leaves neither it nor its original behind.
type Copy struct {
	j          Journal
	id         int64
	path, temp string
	// settled: Swap has done what can be done here. What is left on disk
	// is the original's, for the journal entry to sort out.
	settled bool
}

// NewCopy makes an empty copy beside path, open for writing. suffix, ".mp3"
// say, ends its name for a writer that tells the format by it; the leading
// dot hides it from the scanner either way.
func NewCopy(ctx context.Context, j Journal, path, suffix string) (*Copy, *os.File, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".beacon-write-*.tmp"+suffix)
	if err != nil {
		if errors.Is(err, syscall.EROFS) {
			return nil, nil, ErrReadOnly
		}
		return nil, nil, err
	}
	c := &Copy{j: j, path: path, temp: tmp.Name()}
	if c.id, err = j.Begin(ctx, JournalEntry{Path: path, Temp: c.temp}); err != nil {
		tmp.Close()
		os.Remove(c.temp)
		return nil, nil, err
	}
	return c, tmp, nil
}

// Name is the copy's path.
func (c *Copy) Name() string { return c.temp }

// Finish gives the copy the original's (fi) attributes, puts it on the disk,
// closes it and checks it has the length planned.
func (c *Copy) Finish(tmp *os.File, fi os.FileInfo, length int64) error {
	if err := keepAttributes(tmp, c.path, fi); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := closeCopy(tmp); err != nil {
		return err
	}
	// Asked of the file system rather than counted here: on a share the
	// server's answer is what the next reader gets, and the original is
	// still whole to fall back on.
	return checkLength(c.temp, length)
}

// Swap puts the finished copy in the original's place. Never by renaming
// onto the original: over SMB a name in use cannot be replaced, and the
// Linux client then deletes the target before trying again, so a failed
// second try lost both files. The original steps aside to a backup name
// first, the copy takes the free name, and the backup goes last; the
// journal puts the original back if anything stops in between. After an
// error the caller drops the copy, which does nothing where Swap has
// cleared up or left the rest to the next start.
func (c *Copy) Swap(ctx context.Context, expect Expect) error {
	dir, backup := filepath.Dir(c.path), backupOf(c.temp)
	now, err := os.Lstat(c.path)
	if err != nil {
		return err
	}
	if err := CheckSame(now, expect); err != nil {
		return err
	}
	if err := rename(c.path, backup); err != nil {
		_, pathErr := os.Lstat(c.path)
		_, backupErr := os.Lstat(backup)
		switch {
		case backupErr == nil && errors.Is(pathErr, os.ErrNotExist):
			// Reported as failed, yet moved (a timeout over SMB): the
			// original waits as the backup, and the swap goes on.
		case errors.Is(backupErr, os.ErrNotExist):
			return err // refused, nothing moved: in use elsewhere, say
		default:
			c.settled = true // cannot tell: the entry stays for the next start
			return err
		}
	}
	c.settled = true
	syncDir(dir)
	if err := rename(c.temp, c.path); err != nil {
		if backErr := rename(backup, c.path); backErr != nil {
			// Both stay, and the entry: the next start sorts them out.
			return errors.Join(err, fmt.Errorf("left for the next start to put back (%s): %w", backup, backErr))
		}
		return errors.Join(err, c.drop(ctx))
	}
	syncDir(dir)
	if err := removeFile(backup); err != nil {
		// Written; the entry stays so that the backup is cleared later.
		return c.j.Settled(ctx, c.id)
	}
	return c.j.Done(ctx, c.id)
}

// drop removes the copy and its entry, with the original in its place. One
// that cannot be removed keeps the entry, so it is cleared later.
func (c *Copy) drop(ctx context.Context) error {
	if err := removeFile(c.temp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.Join(err, c.j.Settled(ctx, c.id))
	}
	return c.j.Done(ctx, c.id)
}

// Discard gives the copy up: safe after Swap, and more than once.
func (c *Copy) Discard(ctx context.Context) error {
	if c.settled {
		return nil
	}
	if err := c.drop(ctx); err != nil {
		return err
	}
	c.settled = true
	return nil
}

// keepAttributes gives the copy the original's owner, permissions and
// extended attributes. One it cannot give ends the write: the file would
// otherwise change hands, or lose a label something else relies on.
func keepAttributes(tmp *os.File, path string, fi os.FileInfo) error {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if err := tmp.Chown(int(st.Uid), int(st.Gid)); err != nil {
			mine, statErr := tmp.Stat()
			if statErr != nil {
				return err
			}
			if m, ok := mine.Sys().(*syscall.Stat_t); !ok || m.Uid != st.Uid || m.Gid != st.Gid {
				return fmt.Errorf("keeping the owner: %w", err)
			}
		}
	}
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
		return err
	}
	return copyXattrs(path, tmp.Name())
}

func copyXattrs(from, to string) error {
	size, err := unix.Llistxattr(from, nil)
	if err != nil {
		if errors.Is(err, unix.ENOTSUP) {
			return nil
		}
		return fmt.Errorf("listing extended attributes: %w", err)
	}
	if size == 0 {
		return nil
	}
	buf := make([]byte, size)
	size, err = unix.Llistxattr(from, buf)
	if err != nil {
		return fmt.Errorf("listing extended attributes: %w", err)
	}
	for _, name := range strings.Split(strings.TrimRight(string(buf[:size]), "\x00"), "\x00") {
		if name == "" {
			continue
		}
		n, err := unix.Lgetxattr(from, name, nil)
		if err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		val := make([]byte, n)
		if n, err = unix.Lgetxattr(from, name, val); err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		if err := unix.Lsetxattr(to, name, val[:n], 0); err != nil {
			return fmt.Errorf("keeping %s: %w", name, err)
		}
	}
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}
