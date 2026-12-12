package tagwrite

import (
	"encoding/binary"
	"fmt"
	"io"
)

// A DSF file starts with its DSD chunk: "DSD ", the chunk's size (28),
// the file's size, and where its ID3v2 tag starts (0 for none), all
// 64-bit little-endian. The tag runs to the end of the file.
const (
	dsfHeaderLen  = 28
	dsfSizeOffset = 12
	dsfMetaOffset = 20
)

// dsfTail plans a DSF file's new ID3v2 tag, at the end, and the header's
// sizes that point to it.
func dsfTail(r *io.SectionReader, fields []Field, overwrite bool) (plan, error) {
	h := make([]byte, dsfHeaderLen)
	if _, err := r.ReadAt(h, 0); err != nil || string(h[:4]) != "DSD " || binary.LittleEndian.Uint64(h[4:]) != dsfHeaderLen {
		return plan{}, fmt.Errorf("%w: not a DSF file", ErrUnsupported)
	}
	if int64(binary.LittleEndian.Uint64(h[dsfSizeOffset:])) != r.Size() {
		return plan{}, fmt.Errorf("%w: a DSF file of another size than it says", ErrUnsupported)
	}
	meta := int64(binary.LittleEndian.Uint64(h[dsfMetaOffset:]))
	if meta == 0 {
		meta = r.Size()
	}
	if meta < dsfHeaderLen || meta > r.Size() {
		return plan{}, fmt.Errorf("%w: a broken DSF header", ErrUnsupported)
	}
	tp, err := id3Head(io.NewSectionReader(r, meta, r.Size()-meta), fields, overwrite)
	if err != nil {
		return plan{}, err
	}
	if len(tp.edits) == 0 {
		return tp, nil
	}
	e := tp.edits[0]
	header := binary.LittleEndian.AppendUint64(nil, uint64(r.Size()+int64(len(e.data)-e.oldLen)))
	header = binary.LittleEndian.AppendUint64(header, uint64(meta))
	return plan{kept: tp.kept, edits: []edit{
		{off: dsfSizeOffset, oldLen: 16, data: header},
		{off: meta, oldLen: e.oldLen, data: e.data},
	}}, nil
}
