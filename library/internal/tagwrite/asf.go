package tagwrite

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
)

// asfGUID is a GUID as ASF stores it: the first three groups
// little-endian.
func asfGUID(s string) string {
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != 16 {
		panic("a broken GUID: " + s)
	}
	b[0], b[1], b[2], b[3] = b[3], b[2], b[1], b[0]
	b[4], b[5] = b[5], b[4]
	b[6], b[7] = b[7], b[6]
	return string(b)
}

var (
	asfHeader          = asfGUID("75B22630-668E-11CF-A6D9-00AA0062CE6C")
	asfFileProperties  = asfGUID("8CABDCA1-A947-11CF-8EE4-00C00C205365")
	asfExtendedContent = asfGUID("D2D0A440-E307-11D2-97F0-00A0C95EA850")
	asfHeaderExtension = asfGUID("5FBF03B5-A92E-11CF-8EE3-00C00C205365")
	asfMetadata        = asfGUID("C5F8CBEA-5BAF-4877-8467-AA8C44FA4CCA")
	asfMetadataLibrary = asfGUID("44231C94-9498-49D1-A141-1D134E457054")
	asfPadding         = asfGUID("1806D474-CADF-4509-A4BA-9AABCB96AAE8")
)

const (
	asfObjectLen     = 24 // GUID and size
	asfHeaderLen     = 30 // and the count of objects, two reserved bytes
	asfFileSizeAt    = asfObjectLen + 16
	asfUnicode       = 0
	maxASFHeader     = 64 << 20
	asfBPM           = "WM/BeatsPerMinute"
	asfHeaderExtSkip = 16 + 2 + 4 // reserved GUID and field, the data's size
)

type asfObject struct {
	guid string
	data []byte // after GUID and size
}

func (o asfObject) bytes() []byte {
	b := []byte(o.guid)
	b = binary.LittleEndian.AppendUint64(b, uint64(asfObjectLen+len(o.data)))
	return append(b, o.data...)
}

func parseASFObjects(b []byte, count int) ([]asfObject, error) {
	var out []asfObject
	for count < 0 && len(b) > 0 || len(out) < count {
		if len(b) < asfObjectLen {
			return nil, fmt.Errorf("%w: a broken ASF header", ErrUnsupported)
		}
		n := binary.LittleEndian.Uint64(b[16:])
		if n < asfObjectLen || n > uint64(len(b)) {
			return nil, fmt.Errorf("%w: a broken ASF header", ErrUnsupported)
		}
		out = append(out, asfObject{guid: string(b[:16]), data: b[asfObjectLen:n]})
		b = b[n:]
	}
	return out, nil
}

type asfDescriptor struct {
	name  string
	kind  uint16
	value []byte
}

func asfName(key string) string {
	if key == BPM {
		return asfBPM
	}
	// foobar2000's spelling, which the players that read ReplayGain in
	// WMA read; TagLib reads none.
	return strings.ToLower(key)
}

// readASFHeader is the header object and its children.
func readASFHeader(r io.ReaderAt) (int, []asfObject, error) {
	h := make([]byte, asfHeaderLen)
	if _, err := r.ReadAt(h, 0); err != nil || string(h[:16]) != asfHeader {
		return 0, nil, fmt.Errorf("%w: not an ASF file", ErrUnsupported)
	}
	n := binary.LittleEndian.Uint64(h[16:])
	if n < asfHeaderLen || n > maxASFHeader {
		return 0, nil, fmt.Errorf("%w: a broken ASF header", ErrUnsupported)
	}
	b := make([]byte, n)
	if _, err := r.ReadAt(b, 0); err != nil {
		return 0, nil, fmt.Errorf("%w: a broken ASF header", ErrUnsupported)
	}
	objects, err := parseASFObjects(b[asfHeaderLen:], int(binary.LittleEndian.Uint32(h[24:])))
	return int(n), objects, err
}

func parseDescriptors(b []byte) ([]asfDescriptor, error) {
	bad := fmt.Errorf("%w: a broken ASF content description", ErrUnsupported)
	if len(b) < 2 {
		return nil, bad
	}
	count := int(binary.LittleEndian.Uint16(b))
	b = b[2:]
	var out []asfDescriptor
	for range count {
		if len(b) < 2 {
			return nil, bad
		}
		nameLen := int(binary.LittleEndian.Uint16(b))
		if len(b) < 2+nameLen+4 {
			return nil, bad
		}
		name := decodeUTF16LE(b[2 : 2+nameLen])
		b = b[2+nameLen:]
		kind, valueLen := binary.LittleEndian.Uint16(b), int(binary.LittleEndian.Uint16(b[2:]))
		if len(b) < 4+valueLen {
			return nil, bad
		}
		out = append(out, asfDescriptor{name: name, kind: kind, value: b[4 : 4+valueLen]})
		b = b[4+valueLen:]
	}
	return out, nil
}

func buildDescriptors(ds []asfDescriptor) ([]byte, error) {
	b := binary.LittleEndian.AppendUint16(nil, uint16(len(ds)))
	for _, d := range ds {
		name := encodeUTF16LE(d.name)
		if len(name) > 0xFFFF || len(d.value) > 0xFFFF {
			return nil, fmt.Errorf("%w: an ASF value too long", ErrUnsupported)
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(len(name)))
		b = append(b, name...)
		b = binary.LittleEndian.AppendUint16(b, d.kind)
		b = binary.LittleEndian.AppendUint16(b, uint16(len(d.value)))
		b = append(b, d.value...)
	}
	return b, nil
}

func decodeUTF16LE(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return strings.TrimRight(string(utf16.Decode(u)), "\x00")
}

func encodeUTF16LE(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s + "\x00")) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

// asfHead plans a WMA file's new header: the values in its extended
// content description, the header's own size and the file's size in its
// file properties. A padding object in the header gives way to keep the
// length, so the audio stays where it is.
func asfHead(r *io.SectionReader, fields []Field, overwrite bool) (plan, error) {
	oldLen, objects, err := readASFHeader(r)
	if err != nil {
		return plan{}, err
	}
	names := map[string]bool{}
	for _, f := range fields {
		names[strings.ToLower(asfName(f.Key))] = true
	}
	ci, fp, pad := -1, -1, -1
	for i, o := range objects {
		switch o.guid {
		case asfExtendedContent:
			ci = i
		case asfFileProperties:
			fp = i
		case asfPadding:
			pad = i
		case asfHeaderExtension:
			// A value kept in the metadata objects, which TagLib and
			// others read besides, would contradict a new one.
			if elsewhere(o.data, names) {
				return plan{}, fmt.Errorf("%w: a value in the ASF metadata objects", ErrUnsupported)
			}
		}
	}
	if fp < 0 || len(objects[fp].data) < asfFileSizeAt-asfObjectLen+8 {
		return plan{}, fmt.Errorf("%w: no ASF file properties", ErrUnsupported)
	}
	var ds []asfDescriptor
	if ci >= 0 {
		if ds, err = parseDescriptors(objects[ci].data); err != nil {
			return plan{}, err
		}
	}

	var kept []string
	changed := false
	for _, f := range fields {
		name := asfName(f.Key)
		at := -1
		for i, d := range ds {
			if strings.EqualFold(d.name, name) {
				at = i
				break
			}
		}
		if at >= 0 && !overwrite && len(bytes.Trim(ds[at].value, "\x00 ")) > 0 {
			kept = append(kept, f.Key)
			continue
		}
		changed = true
		d := asfDescriptor{name: name, kind: asfUnicode, value: encodeUTF16LE(f.Value)}
		if at >= 0 {
			d.name = ds[at].name
			ds[at] = d
		} else {
			ds = append(ds, d)
		}
	}
	if !changed {
		return plan{kept: kept}, nil
	}
	content, err := buildDescriptors(ds)
	if err != nil {
		return plan{}, err
	}
	objects = append([]asfObject{}, objects...)
	if ci >= 0 {
		objects[ci].data = content
	} else {
		objects = append(objects, asfObject{guid: asfExtendedContent, data: content})
	}

	header := buildASFHeader(objects)
	if delta := len(header) - oldLen; delta != 0 {
		padLen := 0
		if pad >= 0 {
			padLen = asfObjectLen + len(objects[pad].data)
		}
		switch size := padLen - delta; {
		case pad >= 0 && size >= asfObjectLen:
			objects[pad].data = make([]byte, size-asfObjectLen)
		case pad >= 0 && size == 0:
			objects = append(objects[:pad:pad], objects[pad+1:]...)
		case delta > 0:
			// Growing anyway: room for the next values too.
			if pad >= 0 {
				objects[pad].data = make([]byte, len(objects[pad].data)+newPadding)
			} else {
				objects = append(objects, asfObject{guid: asfPadding, data: make([]byte, newPadding)})
			}
		}
		header = buildASFHeader(objects)
	}

	// The file's size, in the file properties, after the new header.
	size := uint64(r.Size() + int64(len(header)-oldLen))
	at := asfHeaderLen
	for _, o := range objects {
		if o.guid == asfFileProperties {
			binary.LittleEndian.PutUint64(header[at+asfFileSizeAt:], size)
		}
		at += asfObjectLen + len(o.data)
	}
	return plan{kept: kept, edits: []edit{{off: 0, oldLen: oldLen, data: header}}}, nil
}

func buildASFHeader(objects []asfObject) []byte {
	var body []byte
	for _, o := range objects {
		body = append(body, o.bytes()...)
	}
	h := []byte(asfHeader)
	h = binary.LittleEndian.AppendUint64(h, uint64(asfHeaderLen+len(body)))
	h = binary.LittleEndian.AppendUint32(h, uint32(len(objects)))
	h = append(h, 1, 2) // reserved, as the specification has them
	return append(h, body...)
}

// elsewhere says whether a header extension's metadata objects hold one
// of the names.
func elsewhere(ext []byte, names map[string]bool) bool {
	if len(ext) < asfHeaderExtSkip {
		return false
	}
	objects, err := parseASFObjects(ext[asfHeaderExtSkip:], -1)
	if err != nil {
		return true
	}
	for _, o := range objects {
		if o.guid != asfMetadata && o.guid != asfMetadataLibrary {
			continue
		}
		for _, name := range metadataNames(o.data) {
			if names[strings.ToLower(name)] {
				return true
			}
		}
	}
	return false
}

// metadataNames are the names in a metadata or metadata library object:
// a count, then records of language, stream, name length, type, data
// length, name, data.
func metadataNames(b []byte) []string {
	if len(b) < 2 {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(b))
	b = b[2:]
	var out []string
	for range count {
		if len(b) < 12 {
			return out
		}
		nameLen := int(binary.LittleEndian.Uint16(b[4:]))
		dataLen := int(binary.LittleEndian.Uint32(b[8:]))
		if len(b) < 12+nameLen+dataLen || dataLen < 0 {
			return out
		}
		out = append(out, decodeUTF16LE(b[12:12+nameLen]))
		b = b[12+nameLen+dataLen:]
	}
	return out
}

// ReadASFReplayGain reads the ReplayGain values in a WMA file's extended
// content description, by the keys the scanner knows (REPLAYGAIN_...):
// TagLib, which reads every other tag, does not read these.
func ReadASFReplayGain(r io.ReaderAt) map[string][]string {
	_, objects, err := readASFHeader(r)
	if err != nil {
		return nil
	}
	out := map[string][]string{}
	for _, o := range objects {
		if o.guid != asfExtendedContent {
			continue
		}
		ds, err := parseDescriptors(o.data)
		if err != nil {
			return nil
		}
		for _, d := range ds {
			key := strings.ToUpper(d.name)
			if !strings.HasPrefix(key, "REPLAYGAIN_") || d.kind != asfUnicode {
				continue
			}
			out[key] = append(out[key], decodeUTF16LE(d.value))
		}
	}
	return out
}
