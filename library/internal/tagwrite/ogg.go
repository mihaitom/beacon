package tagwrite

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// An Ogg page: "OggS", version, flags, granule position, serial number,
// sequence number, CRC, the segment table, the data.
const (
	oggHeaderLen  = 27
	oggContinued  = 0x01
	oggFirst      = 0x02
	oggMaxSegs    = 255
	oggMaxPages   = 1 << 12
	oggNoGranule  = ^uint64(0)
	oggSeqOffset  = 18
	oggCRCOffset  = 22
	opusR128Delta = 5.0 // R128 gains are against -23 LUFS, ReplayGain's against -18
)

type oggPage struct {
	flags   byte
	granule uint64
	serial  uint32
	seq     uint32
	segs    []byte
	data    []byte
}

func (p oggPage) len() int { return oggHeaderLen + len(p.segs) + len(p.data) }

func readOggPage(r io.Reader) (oggPage, error) {
	h := make([]byte, oggHeaderLen)
	if _, err := io.ReadFull(r, h); err != nil {
		return oggPage{}, err
	}
	if string(h[:4]) != "OggS" || h[4] != 0 {
		return oggPage{}, fmt.Errorf("%w: a broken Ogg page", ErrUnsupported)
	}
	p := oggPage{
		flags:   h[5],
		granule: binary.LittleEndian.Uint64(h[6:]),
		serial:  binary.LittleEndian.Uint32(h[14:]),
		seq:     binary.LittleEndian.Uint32(h[18:]),
		segs:    make([]byte, h[26]),
	}
	if _, err := io.ReadFull(r, p.segs); err != nil {
		return oggPage{}, err
	}
	n := 0
	for _, s := range p.segs {
		n += int(s)
	}
	p.data = make([]byte, n)
	if _, err := io.ReadFull(r, p.data); err != nil {
		return oggPage{}, err
	}
	want := binary.LittleEndian.Uint32(h[22:])
	if p.crc() != want {
		return oggPage{}, fmt.Errorf("%w: an Ogg page with a wrong checksum", ErrUnsupported)
	}
	return p, nil
}

func (p oggPage) bytes() []byte {
	b := make([]byte, 0, p.len())
	b = append(b, "OggS"...)
	b = append(b, 0, p.flags)
	b = binary.LittleEndian.AppendUint64(b, p.granule)
	b = binary.LittleEndian.AppendUint32(b, p.serial)
	b = binary.LittleEndian.AppendUint32(b, p.seq)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = append(b, byte(len(p.segs)))
	b = append(b, p.segs...)
	b = append(b, p.data...)
	binary.LittleEndian.PutUint32(b[oggCRCOffset:], oggCRC(b))
	return b
}

func (p oggPage) crc() uint32 { return binary.LittleEndian.Uint32(p.bytes()[oggCRCOffset:]) }

var oggTable = func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24
		for range 8 {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04C11DB7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return t
}()

// oggCRC is Ogg's checksum: CRC-32 with polynomial 0x04C11DB7, not
// reflected, over the page with its checksum field zero.
func oggCRC(b []byte) uint32 {
	var c uint32
	for _, x := range b {
		c = c<<8 ^ oggTable[byte(c>>24)^x]
	}
	return c
}

// oggCodec is what an Ogg stream's header packets look like.
type oggCodec struct {
	commentMagic string
	// headers after the comment, before the audio: Vorbis' setup header.
	after int
	opus  bool
}

func oggCodecOf(id []byte) (oggCodec, bool) {
	switch {
	case bytes.HasPrefix(id, []byte("\x01vorbis")):
		return oggCodec{commentMagic: "\x03vorbis", after: 1}, true
	case bytes.HasPrefix(id, []byte("OpusHead")):
		return oggCodec{commentMagic: "OpusTags", opus: true}, true
	}
	return oggCodec{}, false
}

// oggHead plans an Ogg Vorbis or Opus file's new comment header. The
// header pages are laid out again with the new packet, as many of them as
// before when it fits, so the pages after keep their numbers; otherwise
// every later page of the stream is numbered again.
func oggHead(r *io.SectionReader, fields []Field, overwrite bool) (plan, error) {
	br := bufio.NewReader(io.NewSectionReader(r, 0, r.Size()))
	first, err := readOggPage(br)
	if err != nil {
		return plan{}, oggBroken(err)
	}
	codec, ok := oggCodecOf(first.data)
	if !ok || first.flags&oggFirst == 0 || len(first.segs) == 0 || first.segs[len(first.segs)-1] == oggMaxSegs {
		return plan{}, fmt.Errorf("%w: an Ogg stream other than Vorbis or Opus", ErrUnsupported)
	}

	// The header pages after the first, up to the end of the last header
	// packet, which ends its page: the audio starts on a page of its own.
	want := 1 + codec.after
	start := int64(first.len())
	end := start
	var pages []oggPage
	var packets [][]byte
	var cur []byte
	for len(packets) < want {
		p, err := readOggPage(br)
		if err != nil {
			return plan{}, oggBroken(err)
		}
		if p.serial != first.serial {
			return plan{}, fmt.Errorf("%w: an Ogg file of several streams", ErrUnsupported)
		}
		if len(pages) >= oggMaxPages {
			return plan{}, fmt.Errorf("%w: Ogg headers too large", ErrUnsupported)
		}
		pages = append(pages, p)
		end += int64(p.len())
		pos := 0
		for i, s := range p.segs {
			cur = append(cur, p.data[pos:pos+int(s)]...)
			pos += int(s)
			if s < oggMaxSegs {
				if len(packets) == want {
					return plan{}, fmt.Errorf("%w: audio on an Ogg header page", ErrUnsupported)
				}
				packets = append(packets, cur)
				cur = nil
				if len(packets) == want && i != len(p.segs)-1 {
					return plan{}, fmt.Errorf("%w: audio on an Ogg header page", ErrUnsupported)
				}
			}
		}
	}
	if !bytes.HasPrefix(packets[0], []byte(codec.commentMagic)) {
		return plan{}, fmt.Errorf("%w: a broken Ogg comment header", ErrUnsupported)
	}

	body := packets[0][len(codec.commentMagic):]
	_, entries, rest, err := parseVorbis(body)
	if err != nil {
		return plan{}, err
	}
	written := fields
	if codec.opus {
		written = opusFields(fields, entries)
	}
	newBody, kept, changed, err := applyVorbis(body, written, overwrite)
	if err != nil {
		return plan{}, err
	}
	kept = append(kept, droppedPeaks(fields, written)...)
	if !changed {
		return plan{kept: kept}, nil
	}
	if codec.opus {
		newBody = fitOpusPadding(newBody, len(body), rest)
	}
	packets[0] = append([]byte(codec.commentMagic), newBody...)

	newPages, err := paginate(packets, pages)
	if err != nil {
		return plan{}, err
	}
	var head []byte
	for _, p := range newPages {
		head = append(head, p.bytes()...)
	}
	p := plan{kept: kept, edits: []edit{{off: start, oldLen: int(end - start), data: head}}}
	if delta := len(newPages) - len(pages); delta != 0 {
		renumbered, err := renumberOgg(r, end, first.serial, delta)
		if err != nil {
			return plan{}, err
		}
		p.edits = append(p.edits, renumbered...)
	}
	return p, nil
}

func oggBroken(err error) error {
	if errors.Is(err, ErrUnsupported) {
		return err
	}
	return fmt.Errorf("%w: a broken Ogg file", ErrUnsupported)
}

// opusFields are the fields as an Opus file keeps them. RFC 7845 asks for
// R128 gains, in 1/256 dB against -23 LUFS, and no peaks; a file that
// already has ReplayGain's keys keeps them, as its players read those.
func opusFields(fields []Field, entries []string) []Field {
	for _, e := range entries {
		upper := strings.ToUpper(e)
		if strings.HasPrefix(upper, "REPLAYGAIN_TRACK_GAIN=") || strings.HasPrefix(upper, "REPLAYGAIN_ALBUM_GAIN=") {
			return fields
		}
	}
	var out []Field
	for _, f := range fields {
		switch f.Key {
		case TrackGain, AlbumGain:
			key := "R128_TRACK_GAIN"
			if f.Key == AlbumGain {
				key = "R128_ALBUM_GAIN"
			}
			db, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(f.Value), "dB")), 64)
			if err != nil {
				continue
			}
			q := math.Round((db - opusR128Delta) * 256)
			q = max(math.MinInt16, min(math.MaxInt16, q))
			out = append(out, Field{Key: key, Value: strconv.Itoa(int(q))})
		case TrackPeak, AlbumPeak:
		default:
			out = append(out, f)
		}
	}
	return out
}

// droppedPeaks are the fields opusFields left out: kept as the file had
// them, as far as the caller is concerned.
func droppedPeaks(fields, written []Field) []string {
	if len(fields) == len(written) {
		return nil
	}
	var out []string
	for _, f := range fields {
		if f.Key == TrackPeak || f.Key == AlbumPeak {
			out = append(out, f.Key)
		}
	}
	return out
}

// fitOpusPadding resizes an Opus comment header's padding, when it has
// some, so the packet keeps its length. RFC 7845: data after the
// comments whose first byte has its lowest bit set is to be kept; past
// that byte it is free to resize.
func fitOpusPadding(body []byte, oldLen int, rest []byte) []byte {
	if len(rest) == 0 || rest[0]&1 == 0 || len(body) == oldLen {
		return body
	}
	n := len(rest) + oldLen - len(body)
	if n < 1 {
		return body
	}
	comments := body[:len(body)-len(rest)]
	padding := make([]byte, n)
	copy(padding, rest)
	return append(comments[:len(comments):len(comments)], padding...)
}

// paginate lays packets out on pages like the old ones: as many as before
// when they fit (255 segments a page), the old pages' segment counts
// where they can stay. Header packets carry granule position 0; a page on
// which none ends carries none (-1), as Ogg asks.
func paginate(packets [][]byte, old []oggPage) ([]oggPage, error) {
	var segs []byte
	var ends []bool // a packet ends with this segment
	var data []byte
	for _, pk := range packets {
		n := len(pk)
		for n >= oggMaxSegs {
			segs = append(segs, oggMaxSegs)
			ends = append(ends, false)
			n -= oggMaxSegs
		}
		segs = append(segs, byte(n))
		ends = append(ends, true)
		data = append(data, pk...)
	}
	count := len(old)
	if len(segs) > count*oggMaxSegs {
		count = (len(segs) + oggMaxSegs - 1) / oggMaxSegs
	}
	if count > len(segs) {
		count = len(segs)
	}
	if count > oggMaxPages {
		return nil, fmt.Errorf("%w: Ogg headers too large", ErrUnsupported)
	}

	var out []oggPage
	s, pos := 0, 0
	continued := false
	for i := range count {
		left := len(segs) - s
		after := count - i - 1
		take := left
		if after > 0 {
			take = oggMaxSegs
			if i < len(old) {
				take = len(old[i].segs)
			}
			take = max(take, left-after*oggMaxSegs, 1)
			take = min(take, left-after, oggMaxSegs)
		}
		p := oggPage{serial: old[0].serial, seq: old[0].seq + uint32(i), granule: oggNoGranule}
		if continued {
			p.flags = oggContinued
		}
		n := 0
		for k := s; k < s+take; k++ {
			n += int(segs[k])
			if ends[k] {
				p.granule = 0
			}
		}
		p.segs = segs[s : s+take]
		p.data = data[pos : pos+n]
		continued = !ends[s+take-1]
		s += take
		pos += n
		out = append(out, p)
	}
	return out, nil
}

// renumberOgg are the edits that move every later page of the stream by
// delta in sequence: the number and the checksum, 8 bytes a page.
func renumberOgg(r *io.SectionReader, from int64, serial uint32, delta int) ([]edit, error) {
	br := bufio.NewReaderSize(io.NewSectionReader(r, from, r.Size()-from), 1<<16)
	var edits []edit
	off := from
	for off < r.Size() {
		p, err := readOggPage(br)
		if err != nil {
			return nil, oggBroken(err)
		}
		if p.serial == serial {
			p.seq = uint32(int64(p.seq) + int64(delta))
			b := p.bytes()
			edits = append(edits, edit{off: off + oggSeqOffset, oldLen: 8, data: b[oggSeqOffset : oggSeqOffset+8]})
		}
		off += int64(p.len())
	}
	return edits, nil
}
