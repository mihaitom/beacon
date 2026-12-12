package tagwrite

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// An APEv2 tag: an optional 32-byte header, the items, a 32-byte footer.
const (
	apeHeaderLen  = 32
	apeVersion    = 2000
	apeHasHeader  = 1 << 31
	apeIsHeader   = 1 << 29
	apeItemBinary = 0x06 // bits 1-2: 0 is UTF-8 text
	id3v1Len      = 128
	maxApeTag     = 16 << 20
)

type apeItem struct {
	key   string
	flags uint32
	value []byte
}

// apeTail plans a WavPack, Monkey's Audio or Musepack file's new APEv2
// tag, at the end before an ID3v1 tag, where those formats keep theirs.
// The tag has no room to spare: a value of a new length is written by
// copy.
func apeTail(r *io.SectionReader, fields []Field, overwrite bool) (plan, error) {
	end := r.Size()
	if end >= id3v1Len {
		b := make([]byte, 3)
		if _, err := r.ReadAt(b, end-id3v1Len); err != nil {
			return plan{}, err
		}
		if string(b) == "TAG" {
			end -= id3v1Len
		}
	}
	start := end
	var items []apeItem
	if end >= apeHeaderLen {
		footer := make([]byte, apeHeaderLen)
		if _, err := r.ReadAt(footer, end-apeHeaderLen); err != nil {
			return plan{}, err
		}
		if string(footer[:8]) == "APETAGEX" {
			version := binary.LittleEndian.Uint32(footer[8:])
			size := int64(binary.LittleEndian.Uint32(footer[12:]))
			count := int(binary.LittleEndian.Uint32(footer[16:]))
			flags := binary.LittleEndian.Uint32(footer[20:])
			if version != apeVersion {
				return plan{}, fmt.Errorf("%w: an APEv1 tag", ErrUnsupported)
			}
			start = end - size
			if flags&apeHasHeader != 0 {
				start -= apeHeaderLen
			}
			if size < apeHeaderLen || size > maxApeTag || start < 0 {
				return plan{}, fmt.Errorf("%w: a broken APE tag", ErrUnsupported)
			}
			body := make([]byte, size-apeHeaderLen)
			if _, err := r.ReadAt(body, end-size); err != nil {
				return plan{}, err
			}
			var err error
			if items, err = parseApeItems(body, count); err != nil {
				return plan{}, err
			}
		}
	}

	items, kept, changed := applyApe(items, fields, overwrite)
	if !changed {
		return plan{kept: kept}, nil
	}
	return plan{kept: kept, edits: []edit{{off: start, oldLen: int(end - start), data: buildApe(items)}}}, nil
}

func parseApeItems(b []byte, count int) ([]apeItem, error) {
	bad := fmt.Errorf("%w: a broken APE tag", ErrUnsupported)
	var items []apeItem
	for range count {
		if len(b) < 9 {
			return nil, bad
		}
		n := int(binary.LittleEndian.Uint32(b))
		flags := binary.LittleEndian.Uint32(b[4:])
		k := bytes.IndexByte(b[8:], 0)
		if k < 0 || n < 0 || 8+k+1+n > len(b) {
			return nil, bad
		}
		items = append(items, apeItem{key: string(b[8 : 8+k]), flags: flags, value: b[8+k+1 : 8+k+1+n]})
		b = b[8+k+1+n:]
	}
	return items, nil
}

// applyApe sets the fields; an item keeps its key's spelling (APE keys
// are case-insensitive) and its place.
func applyApe(items []apeItem, fields []Field, overwrite bool) ([]apeItem, []string, bool) {
	items = append([]apeItem{}, items...)
	var kept []string
	changed := false
	for _, f := range fields {
		at := -1
		for i, it := range items {
			if strings.EqualFold(it.key, f.Key) {
				at = i
				break
			}
		}
		if at >= 0 && !overwrite && items[at].flags&apeItemBinary == 0 && len(bytes.TrimSpace(items[at].value)) > 0 {
			kept = append(kept, f.Key)
			continue
		}
		changed = true
		if at < 0 {
			items = append(items, apeItem{key: f.Key, value: []byte(f.Value)})
			continue
		}
		items[at] = apeItem{key: items[at].key, value: []byte(f.Value)}
	}
	return items, kept, changed
}

func buildApe(items []apeItem) []byte {
	var body []byte
	for _, it := range items {
		body = binary.LittleEndian.AppendUint32(body, uint32(len(it.value)))
		body = binary.LittleEndian.AppendUint32(body, it.flags)
		body = append(body, it.key...)
		body = append(body, 0)
		body = append(body, it.value...)
	}
	frame := func(flags uint32) []byte {
		b := append([]byte{}, "APETAGEX"...)
		b = binary.LittleEndian.AppendUint32(b, apeVersion)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(body)+apeHeaderLen))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(items)))
		b = binary.LittleEndian.AppendUint32(b, flags)
		return append(b, make([]byte, 8)...)
	}
	out := frame(apeHasHeader | apeIsHeader)
	out = append(out, body...)
	return append(out, frame(apeHasHeader)...)
}
