package tagwrite

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrBroken: a WAV or AIFF file whose chunks run into each other. Seen in
// real files after another tagger wrote a tag and a cover without getting the
// lengths right: the picture then lies over the end of the song and plays as
// loud noise.
var ErrBroken = errors.New("the file is damaged")

// Broken says whether a file is one. Headers that are only unusual are not:
// a recorder's without a length, a form that is a little short, padding.
func Broken(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".wav", ".aif", ".aiff":
	default:
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	return err == nil && brokenChunks(f, fi.Size())
}

// AsBroken names that as the reason where a file was refused.
func AsBroken(path string, err error) error {
	if errors.Is(err, ErrUnsupported) && Broken(path) {
		return fmt.Errorf("%w: %w", ErrBroken, err)
	}
	return err
}

// formSlack is how much shorter than its audio a form may be: some writers
// name the audio's length alone, without the headers.
const formSlack = 128

func brokenChunks(r io.ReaderAt, size int64) bool {
	h := make([]byte, 12)
	if _, err := r.ReadAt(h, 0); err != nil {
		return false
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch {
	case string(h[:4]) == "RIFF" && string(h[8:]) == "WAVE":
	case string(h[:4]) == "FORM" && (string(h[8:]) == "AIFF" || string(h[8:]) == "AIFC"):
		order = binary.BigEndian
	default:
		return false
	}
	end := 8 + int64(order.Uint32(h[4:]))
	if end > size || end <= 12 {
		return false // cut short, or never given its length
	}
	odd := false // the chunk before was, so there may be no pad byte
	for at := int64(12); at+8 <= end; {
		if _, err := r.ReadAt(h[:8], at); err != nil {
			return false
		}
		if !chunkID(h[:4]) && odd {
			at--
			if _, err := r.ReadAt(h[:8], at); err != nil {
				return false
			}
		}
		if !chunkID(h[:4]) {
			return !harmless(r, at, end)
		}
		n := int64(order.Uint32(h[4:]))
		to := at + 8 + n
		if id := string(h[:4]); (id == "data" || id == "SSND") && to > end {
			// Where the file ends or goes on in order after it, only the
			// form is wrong.
			next := to + n%2
			return to > end+formSlack && next < size && !chunkAt(r, next, size) && !harmless(r, next, size)
		}
		odd = n%2 == 1
		at = to + n%2
	}
	return false
}

func chunkAt(r io.ReaderAt, at, size int64) bool {
	id := make([]byte, 4)
	if _, err := r.ReadAt(id, at); err != nil {
		return true // unread is not damaged
	}
	return at+8 <= size && chunkID(id)
}

func chunkID(b []byte) bool {
	for _, c := range b {
		if c < ' ' || c > '~' {
			return false
		}
	}
	return true
}

// harmless is padding, or a tag put there without a chunk around it.
func harmless(r io.ReaderAt, at, end int64) bool {
	rest := io.NewSectionReader(r, at, end-at)
	buf := make([]byte, 64<<10)
	for first := true; ; first = false {
		n, err := io.ReadFull(rest, buf)
		b := buf[:n]
		if first && (bytes.HasPrefix(b, []byte("ID3")) || bytes.HasPrefix(b, []byte("TAG"))) {
			return true
		}
		if len(bytes.Trim(b, "\x00")) > 0 {
			return false
		}
		if err != nil {
			return true
		}
	}
}
