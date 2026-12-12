package tagwrite

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
)

// id3Head plans an MP3's new ID3v2 tag. Only the tag at the start is
// looked at; an ID3v1 or APE tag at the end is left as it is.
func id3Head(r *io.SectionReader, fields []Field, overwrite bool) (plan, error) {
	hdr := make([]byte, 10)
	if r.Size() >= 10 {
		if _, err := r.ReadAt(hdr, 0); err != nil {
			return plan{}, err
		}
	}
	if string(hdr[:3]) != "ID3" {
		// No tag yet: a new one in front of the audio.
		newHdr := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0}
		tag, kept, err := buildID3(newHdr, 4, nil, applyID3(nil, fields, overwrite, 4), 0)
		if err != nil {
			return plan{}, err
		}
		return headPlan(0, tag, kept), nil
	}
	major, flags := hdr[3], hdr[5]
	if major != 3 && major != 4 {
		return plan{}, fmt.Errorf("%w: ID3v2.%d", ErrUnsupported, major)
	}
	if flags&0x80 != 0 {
		return plan{}, fmt.Errorf("%w: an unsynchronised ID3 tag", ErrUnsupported)
	}
	if major == 4 && flags&0x10 != 0 {
		return plan{}, fmt.Errorf("%w: an ID3 tag with a footer", ErrUnsupported)
	}
	size, ok := syncsafe(hdr[6:10])
	if !ok {
		return plan{}, fmt.Errorf("%w: a broken ID3 header", ErrUnsupported)
	}
	body := make([]byte, size)
	if _, err := r.ReadAt(body, 10); err != nil {
		return plan{}, fmt.Errorf("%w: the ID3 tag is longer than the file", ErrUnsupported)
	}

	var ext []byte
	if flags&0x40 != 0 {
		n, err := extHeaderLen(body, major)
		if err != nil {
			return plan{}, err
		}
		ext = body[:n]
	}
	frames, err := parseFrames(body[len(ext):], major)
	if err != nil {
		return plan{}, err
	}
	tag, kept, err := buildID3(hdr, major, ext, applyID3(frames, fields, overwrite, major), size)
	if err != nil {
		return plan{}, err
	}
	if len(kept) == len(fields) {
		tag = nil
	}
	return headPlan(10+size, tag, kept), nil
}

// extHeaderLen is the length of a v2.4 extended header, which is copied
// as it is. v2.3's is left alone: TagLib, which the library reads tags
// with, takes its size by v2.4's rule and then reads no tags at all, so a
// value written there would never be seen.
func extHeaderLen(body []byte, major byte) (int, error) {
	if major == 3 {
		return 0, fmt.Errorf("%w: an ID3v2.3 tag with an extended header", ErrUnsupported)
	}
	if len(body) < 6 {
		return 0, fmt.Errorf("%w: a broken extended ID3 header", ErrUnsupported)
	}
	n, ok := syncsafe(body[:4])
	if !ok || n < 6 || n > len(body) {
		return 0, fmt.Errorf("%w: a broken extended ID3 header", ErrUnsupported)
	}
	// A CRC over the frames would change with them.
	if body[5]&0x20 != 0 {
		return 0, fmt.Errorf("%w: an ID3 tag with a CRC", ErrUnsupported)
	}
	return n, nil
}

type id3Frame struct {
	id  string
	raw []byte // header and content, as found or as built
	// For TXXX, its description; for a text frame, whether it has text.
	desc    string
	hasText bool
	style   textStyle
	// Set on a frame this write adds or replaces, to tell a kept value.
	key string
}

// parseFrames reads frames up to the padding. A frame it cannot follow
// ends the write: a size that runs past the tag (as some writers' v2.4
// tags with v2.3 sizes do) would otherwise be copied wrongly.
func parseFrames(b []byte, major byte) ([]id3Frame, error) {
	var out []id3Frame
	for pos := 0; pos+10 <= len(b); {
		if b[pos] == 0 {
			break // padding
		}
		id := string(b[pos : pos+4])
		if !validFrameID(id) {
			return nil, fmt.Errorf("%w: an unreadable ID3 frame", ErrUnsupported)
		}
		var size int
		if major == 4 {
			s, ok := syncsafe(b[pos+4 : pos+8])
			if !ok {
				return nil, fmt.Errorf("%w: an unreadable ID3 frame", ErrUnsupported)
			}
			size = s
		} else {
			size = int(binary.BigEndian.Uint32(b[pos+4:]))
		}
		end := pos + 10 + size
		if size < 0 || end > len(b) {
			return nil, fmt.Errorf("%w: an ID3 frame longer than its tag", ErrUnsupported)
		}
		f := id3Frame{id: id, raw: b[pos:end]}
		if id == "TXXX" || id == "TBPM" {
			content, ok := plainContent(b[pos+8:pos+10], b[pos+10:end], major)
			if !ok {
				return nil, fmt.Errorf("%w: a compressed or encrypted %s frame", ErrUnsupported, id)
			}
			if id == "TXXX" {
				desc, value := splitTXXX(content)
				f.desc, f.hasText = desc, strings.TrimSpace(value) != ""
			} else {
				_, value := decodeText(content)
				f.hasText = strings.TrimSpace(value) != ""
			}
			f.style = styleOf(content, major)
		}
		out = append(out, f)
		pos = end
	}
	return out, nil
}

// plainContent is a frame's content when no flag changes how it is
// stored (compression, encryption, v2.4's own unsynchronisation).
func plainContent(flags, content []byte, major byte) ([]byte, bool) {
	if major == 3 {
		return content, flags[1]&0xC0 == 0
	}
	if flags[1]&0x0E != 0 {
		return nil, false
	}
	if flags[1]&0x01 != 0 { // a data length indicator in front
		if len(content) < 4 {
			return nil, false
		}
		content = content[4:]
	}
	return content, true
}

func validFrameID(id string) bool {
	for _, c := range []byte(id) {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// applyID3 puts the fields into the frames: a field already there is
// kept, unless overwriting; a replaced one takes the first frame's place
// and its duplicates go.
func applyID3(frames []id3Frame, fields []Field, overwrite bool, major byte) []id3Frame {
	out := frames
	for _, f := range fields {
		id, desc := id3Target(f.Key)
		match := func(fr id3Frame) bool {
			return fr.key == "" && fr.id == id && (id != "TXXX" || strings.EqualFold(fr.desc, desc))
		}
		first := -1
		for i, fr := range out {
			if match(fr) {
				first = i
				break
			}
		}
		if first >= 0 && out[first].hasText && !overwrite {
			out = append([]id3Frame(nil), out...)
			out[first].key = keptMarker + f.Key
			continue
		}
		style := textStyle{}
		if first >= 0 {
			style = out[first].style
		} else if strings.HasPrefix(f.Key, frameKey) && major == 4 {
			// Carried over from elsewhere, so not only ASCII.
			style = textStyle{enc: 3}
		}
		built := id3Frame{id: id, raw: textFrame(id, desc, f.Value, major, style), key: f.Key}
		next := make([]id3Frame, 0, len(out)+1)
		placed := false
		for _, fr := range out {
			if match(fr) {
				if !placed {
					next = append(next, built)
					placed = true
				}
				continue
			}
			next = append(next, fr)
		}
		if !placed {
			next = append(next, built)
		}
		out = next
	}
	return out
}

const keptMarker = "\x00kept:"

// frameKey before a frame id makes a field that frame (a WAV's INFO
// fields, carried over).
const frameKey = "\x00frame:"

func id3Target(key string) (id, desc string) {
	if frame, ok := strings.CutPrefix(key, frameKey); ok {
		return frame, ""
	}
	if key == BPM {
		return "TBPM", ""
	}
	return "TXXX", key
}

// textStyle is how a text frame is written: its encoding, and whether
// its text ends in a terminator. A replaced frame takes the old one's, so
// a value of the same length keeps the frame's length, and nothing after
// it moves (a cover of megabytes, often).
type textStyle struct {
	enc        byte
	terminated bool
}

func styleOf(content []byte, major byte) textStyle {
	if len(content) == 0 {
		return textStyle{}
	}
	st := textStyle{enc: content[0]}
	if st.enc > 3 || (st.enc == 3 && major == 3) {
		return textStyle{}
	}
	term := []byte{0}
	if st.enc == 1 || st.enc == 2 {
		term = []byte{0, 0}
	}
	st.terminated = len(content) > len(term) && bytes.HasSuffix(content[1:], term)
	return st
}

// textFrame builds a text frame (or a comment). A measured value is
// ASCII, which each encoding holds; one carried over gets UTF-8.
func textFrame(id, desc, value string, major byte, st textStyle) []byte {
	content := []byte{st.enc}
	switch id {
	case "TXXX":
		content = append(content, encodeString(st.enc, desc, true)...)
	case "COMM":
		content = append(content, "eng"...)
		content = append(content, encodeString(st.enc, "", true)...)
	}
	content = append(content, encodeString(st.enc, value, st.terminated)...)
	h := make([]byte, 10)
	copy(h, id)
	if major == 4 {
		putSyncsafe(h[4:8], len(content))
	} else {
		binary.BigEndian.PutUint32(h[4:8], uint32(len(content)))
	}
	return append(h, content...)
}

func encodeString(enc byte, s string, terminated bool) []byte {
	var out []byte
	switch enc {
	case 1, 2:
		if enc == 1 {
			out = append(out, 0xFF, 0xFE) // little-endian, as most writers do
		}
		for _, u := range utf16.Encode([]rune(s)) {
			if enc == 1 {
				out = append(out, byte(u), byte(u>>8))
			} else {
				out = append(out, byte(u>>8), byte(u))
			}
		}
		if terminated {
			out = append(out, 0, 0)
		}
	default:
		out = append(out, s...)
		if terminated {
			out = append(out, 0)
		}
	}
	return out
}

// buildID3 lays the frames out in a tag of the old size when they fit,
// the rest padding; otherwise in a new one with room to spare.
func buildID3(hdr []byte, major byte, ext []byte, frames []id3Frame, oldSize int) ([]byte, []string, error) {
	var body bytes.Buffer
	var kept []string
	for _, f := range frames {
		if strings.HasPrefix(f.key, keptMarker) {
			kept = append(kept, strings.TrimPrefix(f.key, keptMarker))
		}
		body.Write(f.raw)
	}
	need := len(ext) + body.Len()
	size := oldSize
	if need > oldSize {
		size = need + newPadding
	}
	if size > 0x0FFFFFFF {
		return nil, nil, fmt.Errorf("%w: the ID3 tag would be too large", ErrUnsupported)
	}
	out := make([]byte, 10+size)
	copy(out, hdr)
	putSyncsafe(out[6:10], size)
	copy(out[10:], ext)
	copy(out[10+len(ext):], body.Bytes())
	return out, kept, nil
}

func syncsafe(b []byte) (int, bool) {
	n := 0
	for _, c := range b[:4] {
		if c&0x80 != 0 {
			return 0, false
		}
		n = n<<7 | int(c)
	}
	return n, true
}

func putSyncsafe(b []byte, n int) {
	for i := 3; i >= 0; i-- {
		b[i] = byte(n & 0x7F)
		n >>= 7
	}
}

func splitTXXX(content []byte) (desc, value string) {
	if len(content) == 0 {
		return "", ""
	}
	enc := content[0]
	rest := content[1:]
	term := []byte{0}
	if enc == 1 || enc == 2 {
		term = []byte{0, 0}
	}
	i := 0
	for ; i+len(term) <= len(rest); i += len(term) {
		if bytes.Equal(rest[i:i+len(term)], term) {
			break
		}
	}
	if i+len(term) > len(rest) {
		return decodeString(enc, rest), ""
	}
	return decodeString(enc, rest[:i]), decodeString(enc, rest[i+len(term):])
}

func decodeText(content []byte) (byte, string) {
	if len(content) == 0 {
		return 0, ""
	}
	return content[0], decodeString(content[0], content[1:])
}

func decodeString(enc byte, b []byte) string {
	switch enc {
	case 1, 2:
		bigEndian := enc == 2
		if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
			bigEndian, b = false, b[2:]
		} else if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
			bigEndian, b = true, b[2:]
		}
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			if bigEndian {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			} else {
				u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
			}
		}
		return strings.TrimRight(string(utf16.Decode(u)), "\x00")
	case 3:
		return strings.TrimRight(string(b), "\x00")
	default:
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return strings.TrimRight(string(r), "\x00")
	}
}
