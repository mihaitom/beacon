package tagwrite

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// maxMoov is the largest movie box read: covers and sample tables of an
// album-long file stay far below.
const maxMoov = 256 << 20

type mp4Atom struct {
	typ  string
	data []byte // the content, after the header
}

func (a mp4Atom) bytes() []byte {
	n := 8 + len(a.data)
	var b []byte
	if n > math.MaxUint32 {
		b = binary.BigEndian.AppendUint32(nil, 1)
		b = append(b, a.typ...)
		b = binary.BigEndian.AppendUint64(b, uint64(n+8))
	} else {
		b = binary.BigEndian.AppendUint32(nil, uint32(n))
		b = append(b, a.typ...)
	}
	return append(b, a.data...)
}

func parseAtoms(b []byte) ([]mp4Atom, error) {
	var out []mp4Atom
	for len(b) > 0 {
		if len(b) < 8 {
			return nil, fmt.Errorf("%w: a broken MP4 box", ErrUnsupported)
		}
		size, hdr := uint64(binary.BigEndian.Uint32(b)), 8
		switch size {
		case 0:
			size = uint64(len(b))
		case 1:
			if len(b) < 16 {
				return nil, fmt.Errorf("%w: a broken MP4 box", ErrUnsupported)
			}
			size, hdr = binary.BigEndian.Uint64(b[8:]), 16
		}
		if size < uint64(hdr) || size > uint64(len(b)) {
			return nil, fmt.Errorf("%w: a broken MP4 box", ErrUnsupported)
		}
		out = append(out, mp4Atom{typ: string(b[4:8]), data: b[hdr:size]})
		b = b[size:]
	}
	return out, nil
}

func joinAtoms(atoms []mp4Atom) []byte {
	var b []byte
	for _, a := range atoms {
		b = append(b, a.bytes()...)
	}
	return b
}

func findAtom(atoms []mp4Atom, typ string) int {
	for i, a := range atoms {
		if a.typ == typ {
			return i
		}
	}
	return -1
}

// topAtom is a box at the file's top level.
type topAtom struct {
	typ      string
	off, end int64
	hdr      int
}

func topAtoms(r *io.SectionReader) ([]topAtom, error) {
	var out []topAtom
	var off int64
	for off < r.Size() {
		h := make([]byte, 16)
		n, _ := r.ReadAt(h, off)
		if n < 8 {
			return nil, fmt.Errorf("%w: a broken MP4 file", ErrUnsupported)
		}
		size, hdr := int64(binary.BigEndian.Uint32(h)), 8
		switch size {
		case 0:
			size = r.Size() - off
		case 1:
			if n < 16 {
				return nil, fmt.Errorf("%w: a broken MP4 file", ErrUnsupported)
			}
			size, hdr = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		if size < int64(hdr) || size > r.Size()-off {
			return nil, fmt.Errorf("%w: a broken MP4 file", ErrUnsupported)
		}
		out = append(out, topAtom{typ: string(h[4:8]), off: off, end: off + size, hdr: hdr})
		off += size
	}
	return out, nil
}

// mp4Head plans an MP4 file's (M4A, ALAC) new iTunes metadata, in
// moov/udta/meta/ilst, where TagLib reads it. A movie box that changes
// length takes the room from a free box in meta or right after it; failing
// that, and with the audio after it, every chunk offset moves along.
func mp4Head(r *io.SectionReader, fields []Field, overwrite bool) (plan, error) {
	top, err := topAtoms(r)
	if err != nil {
		return plan{}, err
	}
	mi := -1
	for i, a := range top {
		if a.typ == "moov" {
			mi = i
		}
		if a.typ == "moof" {
			return plan{}, fmt.Errorf("%w: a fragmented MP4 file", ErrUnsupported)
		}
	}
	if len(top) == 0 || top[0].typ != "ftyp" || mi < 0 {
		return plan{}, fmt.Errorf("%w: not an MP4 file", ErrUnsupported)
	}
	moov := top[mi]
	if moov.end-moov.off > maxMoov {
		return plan{}, fmt.Errorf("%w: the MP4 movie box is too large", ErrUnsupported)
	}
	raw := make([]byte, moov.end-moov.off)
	if _, err := r.ReadAt(raw, moov.off); err != nil {
		return plan{}, err
	}
	children, err := parseAtoms(raw[moov.hdr:])
	if err != nil {
		return plan{}, err
	}

	tree, err := openIlst(children)
	if err != nil {
		return plan{}, err
	}
	items, kept, changed, err := applyIlst(tree.ilst, fields, overwrite)
	if err != nil {
		return plan{}, err
	}
	if !changed {
		return plan{kept: kept}, nil
	}
	tree.ilst = items

	// The room: a free box in meta, else one right after moov. A free box
	// gives all it has or leaves at least its own header.
	fits := func(free, delta int) bool { return free-delta >= 8 || free == delta }
	build := func() []byte { return mp4Atom{typ: "moov", data: joinAtoms(tree.close())}.bytes() }
	region := edit{off: moov.off, oldLen: int(moov.end - moov.off)}
	newMoov := build()
	delta := len(newMoov) - region.oldLen
	if free := tree.freeLen(); delta != 0 && free > 0 && fits(free, delta) {
		tree.setFree(free - delta)
		newMoov, delta = build(), 0
	}
	if mi+1 < len(top) && (top[mi+1].typ == "free" || top[mi+1].typ == "skip") && delta != 0 {
		if free := int(top[mi+1].end - top[mi+1].off); fits(free, delta) {
			region.oldLen += free
			if free > delta {
				newMoov = append(newMoov, freeBox(free-delta)...)
			}
			delta = 0
		}
	}
	if delta > 0 {
		// Growing anyway: room for the next values too.
		tree.setFree(tree.freeLen() + newPadding)
		newMoov = build()
		delta = len(newMoov) - region.oldLen
	}
	if delta != 0 {
		audioAfter := false
		for _, a := range top[mi+1:] {
			audioAfter = audioAfter || a.typ == "mdat"
		}
		if audioAfter {
			if newMoov, err = shiftChunkOffsets(newMoov, moov.end, int64(delta)); err != nil {
				return plan{}, err
			}
		}
	}
	region.data = newMoov
	return plan{kept: kept, edits: []edit{region}}, nil
}

func freeBox(size int) []byte {
	return mp4Atom{typ: "free", data: make([]byte, size-8)}.bytes()
}

// ilstTree is the way down from moov to ilst, opened up, to be closed
// again with the new items.
type ilstTree struct {
	moov, udta, meta []mp4Atom
	metaVersion      []byte // a full box's 4 bytes; nil in QuickTime's form
	ilst             []mp4Atom
}

func openIlst(moov []mp4Atom) (*ilstTree, error) {
	t := &ilstTree{moov: moov}
	if i := findAtom(moov, "udta"); i >= 0 {
		var err error
		if t.udta, err = parseAtoms(moov[i].data); err != nil {
			return nil, err
		}
	}
	t.metaVersion = []byte{0, 0, 0, 0}
	if i := findAtom(t.udta, "meta"); i >= 0 {
		data := t.udta[i].data
		// iTunes' meta is a full box; QuickTime's has no version, its
		// first child right away.
		if len(data) >= 8 && string(data[4:8]) == "hdlr" {
			t.metaVersion = nil
		} else if len(data) < 4 {
			return nil, fmt.Errorf("%w: a broken MP4 meta box", ErrUnsupported)
		} else {
			t.metaVersion, data = data[:4], data[4:]
		}
		var err error
		if t.meta, err = parseAtoms(data); err != nil {
			return nil, err
		}
	} else {
		hdlr := make([]byte, 0, 25)
		hdlr = append(hdlr, 0, 0, 0, 0, 0, 0, 0, 0)
		hdlr = append(hdlr, "mdirappl"...)
		hdlr = append(hdlr, make([]byte, 9)...)
		t.meta = []mp4Atom{{typ: "hdlr", data: hdlr}}
	}
	if i := findAtom(t.meta, "ilst"); i >= 0 {
		var err error
		if t.ilst, err = parseAtoms(t.meta[i].data); err != nil {
			return nil, err
		}
	}
	return t, nil
}

func (t *ilstTree) freeLen() int {
	if i := findAtom(t.meta, "free"); i >= 0 {
		return 8 + len(t.meta[i].data)
	}
	return 0
}

// setFree gives meta's free box a size (0 removes it, a new one follows
// ilst).
func (t *ilstTree) setFree(size int) {
	i := findAtom(t.meta, "free")
	switch {
	case size == 0 && i >= 0:
		t.meta = append(t.meta[:i:i], t.meta[i+1:]...)
	case size == 0:
	case i >= 0:
		t.meta[i].data = make([]byte, size-8)
	default:
		t.meta = append(t.meta, mp4Atom{typ: "free", data: make([]byte, size-8)})
	}
}

// close puts the new ilst back into meta, udta and moov, each where it
// was, and returns moov's children.
func (t *ilstTree) close() []mp4Atom {
	meta := replaceAtom(t.meta, mp4Atom{typ: "ilst", data: joinAtoms(t.ilst)}, "hdlr")
	metaData := append(append([]byte{}, t.metaVersion...), joinAtoms(meta)...)
	udta := replaceAtom(t.udta, mp4Atom{typ: "meta", data: metaData}, "")
	return replaceAtom(t.moov, mp4Atom{typ: "udta", data: joinAtoms(udta)}, "")
}

// replaceAtom puts a in the place of the box of its type, or after the box
// of type after (at the end when there is none).
func replaceAtom(atoms []mp4Atom, a mp4Atom, after string) []mp4Atom {
	out := append([]mp4Atom{}, atoms...)
	if i := findAtom(out, a.typ); i >= 0 {
		out[i] = a
		return out
	}
	at := len(out)
	if j := findAtom(out, after); after != "" && j >= 0 {
		at = j + 1
	}
	out = append(out[:at], append([]mp4Atom{a}, out[at:]...)...)
	return out
}

const (
	itunesMean    = "com.apple.iTunes"
	dataUTF8      = 1
	dataSignedInt = 21
)

// ilstName is where a field goes: tmpo for the tempo, a freeform item
// (----, mean com.apple.iTunes) named in lowercase for the rest, as TagLib
// and foobar2000 write them.
func ilstName(key string) (atom, name string) {
	if key == BPM {
		return "tmpo", ""
	}
	return "----", strings.ToLower(key)
}

func applyIlst(items []mp4Atom, fields []Field, overwrite bool) ([]mp4Atom, []string, bool, error) {
	items = append([]mp4Atom{}, items...)
	var kept []string
	changed := false
	for _, f := range fields {
		typ, name := ilstName(f.Key)
		var item mp4Atom
		if typ == "tmpo" {
			n, err := strconv.Atoi(f.Value)
			if err != nil || n < 0 || n > math.MaxInt16 {
				return nil, nil, false, fmt.Errorf("a tempo of %q", f.Value)
			}
			item = mp4Atom{typ: "tmpo", data: dataAtom(dataSignedInt, binary.BigEndian.AppendUint16(nil, uint16(n)))}
		} else {
			item = freeform(name, f.Value)
		}
		at := -1
		for i, it := range items {
			if it.typ == typ && (typ != "----" || strings.EqualFold(freeformName(it), name)) {
				at = i
				break
			}
		}
		if at >= 0 && !overwrite && itemHasValue(items[at]) {
			kept = append(kept, f.Key)
			continue
		}
		changed = true
		if at >= 0 {
			if typ == "----" {
				// The name's spelling as it was, the value new.
				item = freeformWith(items[at], f.Value)
			}
			items[at] = item
		} else {
			items = append(items, item)
		}
	}
	return items, kept, changed, nil
}

func dataAtom(kind uint32, value []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, kind)
	b = append(b, 0, 0, 0, 0) // locale
	return mp4Atom{typ: "data", data: append(b, value...)}.bytes()
}

func freeform(name, value string) mp4Atom {
	var b []byte
	b = append(b, mp4Atom{typ: "mean", data: append([]byte{0, 0, 0, 0}, itunesMean...)}.bytes()...)
	b = append(b, mp4Atom{typ: "name", data: append([]byte{0, 0, 0, 0}, name...)}.bytes()...)
	b = append(b, dataAtom(dataUTF8, []byte(value))...)
	return mp4Atom{typ: "----", data: b}
}

// freeformWith is an existing freeform item with its data replaced.
func freeformWith(item mp4Atom, value string) mp4Atom {
	parts, err := parseAtoms(item.data)
	if err != nil {
		return freeform(freeformName(item), value)
	}
	var out []mp4Atom
	placed := false
	for _, p := range parts {
		if p.typ == "data" {
			if !placed {
				d := dataAtom(dataUTF8, []byte(value))
				out = append(out, mp4Atom{typ: "data", data: d[8:]})
				placed = true
			}
			continue
		}
		out = append(out, p)
	}
	if !placed {
		d := dataAtom(dataUTF8, []byte(value))
		out = append(out, mp4Atom{typ: "data", data: d[8:]})
	}
	return mp4Atom{typ: "----", data: joinAtoms(out)}
}

// freeformName is a freeform item's name, when its mean is iTunes'.
func freeformName(item mp4Atom) string {
	parts, err := parseAtoms(item.data)
	if err != nil {
		return ""
	}
	var mean, name string
	for _, p := range parts {
		if len(p.data) < 4 {
			continue
		}
		switch p.typ {
		case "mean":
			mean = string(p.data[4:])
		case "name":
			name = string(p.data[4:])
		}
	}
	if mean != itunesMean {
		return ""
	}
	return name
}

func itemHasValue(item mp4Atom) bool {
	data := item.data
	if item.typ == "----" {
		parts, err := parseAtoms(item.data)
		if err != nil {
			return true
		}
		data = nil
		for _, p := range parts {
			if p.typ == "data" {
				data = p.bytes()
			}
		}
	}
	parts, err := parseAtoms(data)
	if err != nil {
		return true
	}
	for _, p := range parts {
		if p.typ == "data" && len(bytes.TrimSpace(p.data[min(8, len(p.data)):])) > 0 {
			return true
		}
	}
	return false
}

// mp4Containers are the boxes on the way from moov to the chunk offsets.
var mp4Containers = map[string]bool{"trak": true, "mdia": true, "minf": true, "stbl": true}

// shiftChunkOffsets moves every chunk offset at or past from by delta: the
// audio after a movie box that changed length.
func shiftChunkOffsets(moov []byte, from, delta int64) ([]byte, error) {
	out := append([]byte{}, moov...)
	var walk func(b []byte, path string) error
	walk = func(b []byte, path string) error {
		for len(b) >= 8 {
			size, hdr := int(binary.BigEndian.Uint32(b)), 8
			if size == 1 {
				if len(b) < 16 {
					return fmt.Errorf("%w: a broken MP4 box", ErrUnsupported)
				}
				size, hdr = int(binary.BigEndian.Uint64(b[8:])), 16
			} else if size == 0 {
				size = len(b)
			}
			if size < hdr || size > len(b) {
				return fmt.Errorf("%w: a broken MP4 box", ErrUnsupported)
			}
			typ, content := string(b[4:8]), b[hdr:size]
			switch {
			case typ == "mvex":
				return fmt.Errorf("%w: a fragmented MP4 file", ErrUnsupported)
			case typ == "stco" || typ == "co64":
				if err := shiftTable(content, typ == "co64", from, delta); err != nil {
					return err
				}
			case typ == "moov" || path != "" && mp4Containers[typ]:
				if err := walk(content, path+"/"+typ); err != nil {
					return err
				}
			}
			b = b[size:]
		}
		return nil
	}
	return out, walk(out, "")
}

func shiftTable(b []byte, wide bool, from, delta int64) error {
	if len(b) < 8 {
		return fmt.Errorf("%w: a broken chunk offset table", ErrUnsupported)
	}
	n := int(binary.BigEndian.Uint32(b[4:]))
	width := 4
	if wide {
		width = 8
	}
	if n < 0 || 8+n*width > len(b) {
		return fmt.Errorf("%w: a broken chunk offset table", ErrUnsupported)
	}
	for i := range n {
		at := b[8+i*width:]
		if wide {
			if v := int64(binary.BigEndian.Uint64(at)); v >= from {
				binary.BigEndian.PutUint64(at, uint64(v+delta))
			}
			continue
		}
		v := int64(binary.BigEndian.Uint32(at))
		if v < from {
			continue
		}
		if v+delta > math.MaxUint32 || v+delta < 0 {
			return fmt.Errorf("%w: a chunk offset past 4 GiB", ErrUnsupported)
		}
		binary.BigEndian.PutUint32(at, uint32(v+delta))
	}
	return nil
}
