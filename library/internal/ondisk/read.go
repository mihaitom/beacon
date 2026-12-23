package ondisk

import (
	"context"
	"fmt"
	"io"
	"os"
)

// ReadWhole reads a file to its end and throws it away. A share that drops
// out looks to a decoder like a damaged file; this tells the two apart.
func ReadWhole(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	buf, n := make([]byte, 1<<20), int64(0)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		m, err := f.Read(buf)
		n += int64(m)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if n != fi.Size() {
		return fmt.Errorf("%s: %d of %d bytes read", path, n, fi.Size())
	}
	return nil
}
