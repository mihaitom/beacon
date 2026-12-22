package tagwrite

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"unicode/utf8"
)

// riffChunk is a chunk of a WAV (RIFF, little-endian sizes) or AIFF
// (FORM, big-endian) file: its id and where its data lies.
type riffChunk struct {
	id        string
	off       int64 // the chunk header
	dataLen   int64
	paddedEnd int64
}

// riffHead plans a WAV or AIFF file's new ID3 chunk, where TagLib reads
// those formats' tags: the one there, or a new one at the end of the
// file's chunks.
func riffHead(r *io.SectionReader, fields []Field, overwrite bool) (plan, error) {
	h := make([]byte, 12)
	if _, err := r.ReadAt(h, 0); err != nil {
		return plan{}, fmt.Errorf("%w: a broken file", ErrUnsupported)
	}
	var order interface {
		binary.ByteOrder
		binary.AppendByteOrder
	}
	switch {
	case string(h[:4]) == "RIFF" && string(h[8:12]) == "WAVE":
		order = binary.LittleEndian
	case string(h[:4]) == "FORM" && (string(h[8:12]) == "AIFF" || string(h[8:12]) == "AIFC"):
		order = binary.BigEndian
	default:
		return plan{}, fmt.Errorf("%w: neither WAV nor AIFF (RF64 included)", ErrUnsupported)
	}
	formEnd := 8 + int64(order.Uint32(h[4:]))
	if formEnd > r.Size() {
		return plan{}, fmt.Errorf("%w: a file shorter than it says", ErrUnsupported)
	}

	var chunks []riffChunk
	off := int64(12)
	for off+8 <= formEnd {
		ch := make([]byte, 8)
		if _, err := r.ReadAt(ch, off); err != nil {
			return plan{}, err
		}
		n := int64(order.Uint32(ch[4:]))
		end := off + 8 + n + n&1
		if off+8+n > formEnd {
			return plan{}, fmt.Errorf("%w: a chunk past the end of the file", ErrUnsupported)
		}
		if n&1 == 1 && unpaddedID3(r, end-1, formEnd) {
			end--
		}
		chunks = append(chunks, riffChunk{id: string(ch[:4]), off: off, dataLen: n, paddedEnd: min(end, formEnd)})
		off = end
	}

	// A recording cut short says it holds nothing: what is put at the end
	// it names would land in the middle of it.
	if !slices.ContainsFunc(chunks, func(c riffChunk) bool { return c.id == "data" || c.id == "SSND" }) {
		return plan{}, fmt.Errorf("%w: no audio within the length the file says", ErrUnsupported)
	}

	var tag *riffChunk
	for i, c := range chunks {
		if c.id == "ID3 " || c.id == "id3 " {
			if tag != nil {
				return plan{}, fmt.Errorf("%w: two ID3 chunks", ErrUnsupported)
			}
			tag = &chunks[i]
		}
	}

	if tag == nil && off < formEnd {
		// A chunk after them would start where no reader looks.
		return plan{}, fmt.Errorf("%w: stray bytes after the last chunk", ErrUnsupported)
	}

	id, data, oldEnd := "ID3 ", []byte(nil), formEnd
	at := formEnd
	extra := fields
	if tag != nil {
		id, at, oldEnd = tag.id, tag.off, tag.paddedEnd
		data = make([]byte, tag.dataLen)
		if _, err := r.ReadAt(data, tag.off+8); err != nil {
			return plan{}, err
		}
	} else if order == binary.LittleEndian {
		// TagLib reads a WAV's ID3 tag instead of its INFO list, not
		// besides: what the list says goes into the new tag too.
		info, err := infoFields(r, chunks)
		if err != nil {
			return plan{}, err
		}
		extra = append(info, fields...)
	}

	tp, err := id3Head(io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))), extra, overwrite)
	if err != nil {
		return plan{}, err
	}
	kept := withoutFrameKeys(tp.kept)
	if len(tp.edits) == 0 {
		return plan{kept: kept}, nil
	}
	e := tp.edits[0]
	newData := append(append([]byte{}, e.data...), data[e.oldLen:]...)

	var chunk []byte
	if at%2 == 1 {
		// The chunk before is of odd length and has no pad byte.
		chunk = append(chunk, 0)
	}
	chunk = append(chunk, id...)
	chunk = order.AppendUint32(chunk, uint32(len(newData)))
	chunk = append(chunk, newData...)
	if len(newData)%2 == 1 {
		chunk = append(chunk, 0)
	}
	oldLen := int(oldEnd - at)
	newForm := formEnd - 8 + int64(len(chunk)-oldLen)
	if newForm > 0xFFFFFFFF {
		return plan{}, fmt.Errorf("%w: the file would pass 4 GiB", ErrUnsupported)
	}
	return plan{kept: kept, edits: []edit{
		{off: 4, oldLen: 4, data: order.AppendUint32(nil, uint32(newForm))},
		{off: at, oldLen: oldLen, data: chunk},
	}}, nil
}

// unpaddedID3 says whether an ID3 chunk starts at off, right after a chunk
// of odd length: Beacon 2.0.0 wrote it so where that chunk had no pad byte.
func unpaddedID3(r io.ReaderAt, off, formEnd int64) bool {
	if off+8 > formEnd {
		return false
	}
	id := make([]byte, 4)
	_, err := r.ReadAt(id, off)
	return err == nil && string(id) == "ID3 "
}

// infoTargets are the INFO list's fields as TagLib reads them, and the
// ID3 frame each becomes.
var infoTargets = map[string]string{
	"INAM": "TIT2", "IART": "TPE1", "IPRD": "TALB", "ICMT": "COMM",
	"IGNR": "TCON", "ICRD": "TDRC", "IPRT": "TRCK", "ITRK": "TRCK",
	"ICOP": "TCOP", "ISFT": "TSSE", "ITCH": "TENC", "ILNG": "TLAN",
}

// infoFields are a WAV file's INFO fields as ID3 frames. One this cannot
// carry over leaves the file alone: the new tag would hide it.
func infoFields(r *io.SectionReader, chunks []riffChunk) ([]Field, error) {
	var out []Field
	seen := map[string]bool{}
	for _, c := range chunks {
		if c.id != "LIST" || c.dataLen < 4 {
			continue
		}
		data := make([]byte, c.dataLen)
		if _, err := r.ReadAt(data, c.off+8); err != nil {
			return nil, err
		}
		if string(data[:4]) != "INFO" {
			continue
		}
		for b := data[4:]; len(b) >= 8; {
			id, n := string(b[:4]), int(binary.LittleEndian.Uint32(b[4:]))
			if n < 0 || 8+n > len(b) {
				return nil, fmt.Errorf("%w: a broken INFO list", ErrUnsupported)
			}
			value := string(bytes.TrimRight(b[8:8+n], "\x00"))
			b = b[min(len(b), 8+n+n&1):]
			if value == "" {
				continue
			}
			frame, ok := infoTargets[id]
			if !ok || !utf8.ValidString(value) {
				return nil, fmt.Errorf("%w: an INFO field (%s) an ID3 tag would hide", ErrUnsupported, id)
			}
			if seen[frame] {
				continue
			}
			seen[frame] = true
			out = append(out, Field{Key: frameKey + frame, Value: value})
		}
	}
	return out, nil
}

func withoutFrameKeys(kept []string) []string {
	var out []string
	for _, k := range kept {
		if len(k) < len(frameKey) || k[:len(frameKey)] != frameKey {
			out = append(out, k)
		}
	}
	return out
}
