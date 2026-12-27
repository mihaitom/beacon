package ondisk

import (
	"errors"

	"golang.org/x/sys/unix"
)

// ErrNoSpace: what is to be written does not fit on the disk.
var ErrNoSpace = errors.New("not enough space")

var errUnknown = errors.New("the file system does not say how large it is")

// Free are the bytes left where root lies, an error where that is not known.
func Free(root string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(root, &st); err != nil {
		return 0, err
	}
	// Some mounts answer with zeros, which is no full disk.
	if st.Blocks == 0 {
		return 0, errUnknown
	}
	return st.Bavail * uint64(st.Bsize), nil
}

// IsFull is an error of a write that found no space, a quota's included.
func IsFull(err error) bool {
	return errors.Is(err, ErrNoSpace) || errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT)
}
