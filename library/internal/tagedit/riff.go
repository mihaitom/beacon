package tagedit

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// detachRest takes from the copy of a WAV or AIFF file what lies behind the
// length it says it has, and answers what puts it back. Other taggers leave
// old tags there, and TagLib would make them part of the file.
func detachRest(copied, original string) (attach func() error, err error) {
	attach = func() error { return nil }
	from, err := os.Open(original)
	if err != nil {
		return nil, err
	}
	defer from.Close()
	fi, err := from.Stat()
	if err != nil {
		return nil, err
	}
	h := make([]byte, 8)
	if _, err := from.ReadAt(h, 0); err != nil {
		return nil, err
	}
	var end int64
	switch string(h[:4]) {
	case "RIFF":
		end = 8 + int64(binary.LittleEndian.Uint32(h[4:]))
	case "FORM":
		end = 8 + int64(binary.BigEndian.Uint32(h[4:]))
	default:
		return attach, nil
	}
	if end >= fi.Size() {
		return attach, nil
	}
	return func() error { return appendFrom(copied, original, end) }, os.Truncate(copied, end)
}

func appendFrom(path, source string, at int64) error {
	from, err := os.Open(source)
	if err != nil {
		return err
	}
	defer from.Close()
	if _, err := from.Seek(at, io.SeekStart); err != nil {
		return err
	}
	to, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, from)
	return errors.Join(err, to.Close())
}
