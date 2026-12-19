package tagwrite

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

const (
	flacStreamInfo = 0
	flacPadding    = 1
	flacComment    = 4
)

type flacBlock struct {
	typ  byte
	data []byte
}

// flacHead plans a FLAC file's new metadata blocks. The new Vorbis
// comment takes room from a padding block when there is one, so the
// metadata keeps its length and the audio frames stay where they are.
func flacHead(r *io.SectionReader, fields []Field, overwrite bool) (plan, error) {
	start, err := flacStart(r)
	if err != nil {
		return plan{}, err
	}
	prefix := make([]byte, start+4)
	if _, err := r.ReadAt(prefix, 0); err != nil {
		return plan{}, err
	}
	if string(prefix[start:]) != "fLaC" {
		return plan{}, fmt.Errorf("%w: not a FLAC stream", ErrUnsupported)
	}

	var blocks []flacBlock
	pos := int64(start + 4)
	for {
		h := make([]byte, 4)
		if _, err := r.ReadAt(h, pos); err != nil {
			return plan{}, fmt.Errorf("%w: broken FLAC metadata", ErrUnsupported)
		}
		n := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		data := make([]byte, n)
		if _, err := r.ReadAt(data, pos+4); err != nil {
			return plan{}, fmt.Errorf("%w: broken FLAC metadata", ErrUnsupported)
		}
		blocks = append(blocks, flacBlock{typ: h[0] & 0x7F, data: data})
		pos += 4 + int64(n)
		if h[0]&0x80 != 0 {
			break
		}
		if len(blocks) > 1024 {
			return plan{}, fmt.Errorf("%w: broken FLAC metadata", ErrUnsupported)
		}
	}
	if blocks[0].typ != flacStreamInfo {
		return plan{}, fmt.Errorf("%w: broken FLAC metadata", ErrUnsupported)
	}
	oldLen := int(pos)

	ci := -1
	var comment []byte
	for i, b := range blocks {
		if b.typ == flacComment {
			ci, comment = i, b.data
			break
		}
	}
	newComment, kept, changed, err := applyVorbis(comment, fields, overwrite)
	if err != nil {
		return plan{}, err
	}
	if !changed {
		return headPlan(oldLen, nil, kept), nil
	}
	if len(newComment) > 0xFFFFFF {
		return plan{}, fmt.Errorf("%w: the comment would be too large", ErrUnsupported)
	}

	old := serializeFlac(prefix, blocks)
	var best []byte
	for _, layout := range flacLayouts(blocks, ci, newComment) {
		head := serializeFlac(prefix, layout)
		if len(head) != len(old) {
			continue
		}
		if best == nil || changedBytes(old, head) < changedBytes(old, best) {
			best = head
		}
	}
	if best == nil {
		best = serializeFlac(prefix, grownFlac(blocks, ci, newComment))
	}
	return headPlan(oldLen, best, kept), nil
}

// flacStart skips an ID3v2 tag some taggers put in front of a FLAC file.
func flacStart(r io.ReaderAt) (int, error) {
	h := make([]byte, 10)
	if _, err := r.ReadAt(h, 0); err != nil {
		return 0, fmt.Errorf("%w: not a FLAC stream", ErrUnsupported)
	}
	if string(h[:3]) != "ID3" {
		return 0, nil
	}
	size, ok := syncsafe(h[6:10])
	if !ok {
		return 0, fmt.Errorf("%w: a broken ID3 header", ErrUnsupported)
	}
	n := 10 + size
	if h[5]&0x10 != 0 {
		n += 10
	}
	return n, nil
}

// flacLayouts are the ways the new comment fits the old metadata's
// length: in the comment's own room, by shrinking a padding block, or by
// turning the old comment into padding and writing the new one where the
// padding was (a few kilobytes changed instead of every block in between,
// covers included).
func flacLayouts(blocks []flacBlock, ci int, comment []byte) [][]flacBlock {
	var out [][]flacBlock
	delta := len(comment)
	if ci >= 0 {
		delta -= len(blocks[ci].data)
	} else {
		delta += 4
	}
	for pi, p := range blocks {
		if p.typ != flacPadding {
			continue
		}
		// Shrink (or grow) the padding.
		if rest := len(p.data) - delta; rest >= 0 {
			l := clone(blocks)
			l[pi] = flacBlock{typ: flacPadding, data: make([]byte, rest)}
			if ci >= 0 {
				l[ci] = flacBlock{typ: flacComment, data: comment}
			} else {
				l = insert(l, 1, flacBlock{typ: flacComment, data: comment})
			}
			out = append(out, l)
		}
		// Move the comment into the padding's place.
		if ci >= 0 {
			if rest := len(p.data) - 4 - len(comment); rest >= 0 {
				l := clone(blocks)
				l[ci] = flacBlock{typ: flacPadding, data: make([]byte, len(blocks[ci].data))}
				l[pi] = flacBlock{typ: flacComment, data: comment}
				l = insert(l, pi+1, flacBlock{typ: flacPadding, data: make([]byte, rest)})
				out = append(out, l)
			}
		}
	}
	if ci >= 0 && delta == 0 {
		l := clone(blocks)
		l[ci] = flacBlock{typ: flacComment, data: comment}
		out = append(out, l)
	}
	return out
}

// grownFlac is the metadata when nothing fits: the comment replaced, the
// padding dropped and new padding at the end.
func grownFlac(blocks []flacBlock, ci int, comment []byte) []flacBlock {
	var out []flacBlock
	for i, b := range blocks {
		switch {
		case i == ci:
			out = append(out, flacBlock{typ: flacComment, data: comment})
		case b.typ == flacPadding:
		default:
			out = append(out, b)
		}
		if i == 0 && ci < 0 {
			out = append(out, flacBlock{typ: flacComment, data: comment})
		}
	}
	return append(out, flacBlock{typ: flacPadding, data: make([]byte, newPadding)})
}

func serializeFlac(prefix []byte, blocks []flacBlock) []byte {
	out := append([]byte(nil), prefix...)
	for i, b := range blocks {
		h := []byte{b.typ, byte(len(b.data) >> 16), byte(len(b.data) >> 8), byte(len(b.data))}
		if i == len(blocks)-1 {
			h[0] |= 0x80
		}
		out = append(out, h...)
		out = append(out, b.data...)
	}
	return out
}

// applyVorbis puts the fields into a Vorbis comment (nil for none yet).
// changed is false when every field was kept.
func applyVorbis(comment []byte, fields []Field, overwrite bool) (out []byte, kept []string, changed bool, err error) {
	vendor := []byte("Beacon")
	var entries []string
	var rest []byte
	if comment != nil {
		vendor, entries, rest, err = parseVorbis(comment)
		if err != nil {
			return nil, nil, false, err
		}
	}
	for _, f := range fields {
		prefix := strings.ToUpper(f.Key) + "="
		has := func(e string) bool { return len(e) >= len(prefix) && strings.EqualFold(e[:len(prefix)], prefix) }
		found, hasValue := false, false
		for _, e := range entries {
			if has(e) {
				found = true
				hasValue = hasValue || strings.TrimSpace(e[len(prefix):]) != ""
			}
		}
		if hasValue && !overwrite {
			kept = append(kept, f.Key)
			continue
		}
		changed = true
		entry := f.Key + "=" + f.Value
		next := entries[:0:0]
		placed := false
		for _, e := range entries {
			if has(e) {
				if !placed {
					next = append(next, entry)
					placed = true
				}
				continue
			}
			next = append(next, e)
		}
		if !found {
			next = append(next, entry)
		}
		entries = next
	}
	if !changed {
		return comment, kept, false, nil
	}
	out = binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	out = append(out, vendor...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(entries)))
	for _, e := range entries {
		out = binary.LittleEndian.AppendUint32(out, uint32(len(e)))
		out = append(out, e...)
	}
	return append(out, rest...), kept, true, nil
}

// parseVorbis reads a Vorbis comment; rest is what follows its entries
// (Ogg Vorbis' framing bit, Opus' padding), kept as it is.
func parseVorbis(b []byte) (vendor []byte, entries []string, rest []byte, err error) {
	bad := fmt.Errorf("%w: a broken Vorbis comment", ErrUnsupported)
	read := func() ([]byte, bool) {
		if len(b) < 4 {
			return nil, false
		}
		n := int(binary.LittleEndian.Uint32(b))
		if n < 0 || n > len(b)-4 {
			return nil, false
		}
		v := b[4 : 4+n]
		b = b[4+n:]
		return v, true
	}
	vendor, ok := read()
	if !ok || len(b) < 4 {
		return nil, nil, nil, bad
	}
	count := int(binary.LittleEndian.Uint32(b))
	b = b[4:]
	for range count {
		e, ok := read()
		if !ok {
			return nil, nil, nil, bad
		}
		entries = append(entries, string(e))
	}
	return vendor, entries, b, nil
}

func clone(b []flacBlock) []flacBlock { return append([]flacBlock(nil), b...) }

func insert(b []flacBlock, at int, x flacBlock) []flacBlock {
	out := append([]flacBlock(nil), b[:at]...)
	out = append(out, x)
	return append(out, b[at:]...)
}
