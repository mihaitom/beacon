package tagedit

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// dsfFile is a second of silence as DSD, with an ID3 tag: ffmpeg reads the
// format but does not write it.
func dsfFile(t *testing.T) string {
	t.Helper()
	testmusic.Require(t)
	const blocks, blockLen = 4, 4096
	le := binary.LittleEndian
	b := append([]byte("DSD "), make([]byte, 24)...)
	le.PutUint64(b[4:], 28)
	b = append(b, "fmt "...)
	b = le.AppendUint64(b, 52)
	for _, v := range []uint32{1, 0, 2, 2, 2822400, 1} {
		b = le.AppendUint32(b, v)
	}
	b = le.AppendUint64(b, blocks*blockLen*8)
	b = le.AppendUint32(b, blockLen)
	b = le.AppendUint32(b, 0)
	b = append(b, "data"...)
	b = le.AppendUint64(b, 12+2*blocks*blockLen)
	for i := range 2 * blocks * blockLen {
		b = append(b, byte(i*7))
	}
	le.PutUint64(b[20:], uint64(len(b)))
	b = append(b, id3Tag(4, frame4("TIT2", "\x03Tone"), frame4("TPE1", "\x03Someone"))...)
	le.PutUint64(b[12:], uint64(len(b)))
	p := filepath.Join(t.TempDir(), "a.dsf")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func apeItem(key, value string, flags uint32) string {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(value)))
	return string(binary.LittleEndian.AppendUint32(b, flags)) + key + "\x00" + value
}

func apeText(key, value string) string { return apeItem(key, value, 0) }

func apeTag(items ...string) string {
	all := strings.Join(items, "")
	footer := binary.LittleEndian.AppendUint32([]byte("APETAGEX"), 2000)
	footer = binary.LittleEndian.AppendUint32(footer, uint32(len(all)+32))
	footer = binary.LittleEndian.AppendUint32(footer, uint32(len(items)))
	return all + string(append(footer, make([]byte, 12)...))
}

func syncsafeBytes(n int) []byte {
	return []byte{byte(n >> 21 & 0x7F), byte(n >> 14 & 0x7F), byte(n >> 7 & 0x7F), byte(n & 0x7F)}
}

func id3Tag(major byte, frames ...string) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f...)
	}
	return append(append([]byte{'I', 'D', '3', major, 0, 0}, syncsafeBytes(len(body))...), body...)
}

func frame4(id, content string) string {
	return id + string(syncsafeBytes(len(content))) + "\x00\x00" + content
}

func frame3(id, content string) string {
	return id + string(binary.BigEndian.AppendUint32(nil, uint32(len(content)))) + "\x00\x00" + content
}
