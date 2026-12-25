package tagedit

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// content is what a write of tags has to leave as it was, taken from the
// file itself and not through TagLib, which cannot report what it does not
// understand.
type content struct {
	// parts are hashes of what must come out equal: the audio, by itself
	// and byte for byte, and everything else that is no tag.
	parts map[string]string
	// kept are the things inside the tags TagLib does not show, a rating
	// or a chapter, with how often each is there. None may go missing.
	kept map[string]int
	mp3  bool
	// tags are the ones TagLib shows.
	tags map[string][]string
}

func newContent() *content {
	return &content{parts: map[string]string{}, kept: map[string]int{}}
}

func (c *content) keep(kind string, value []byte) {
	name := kind
	if len(value) > 0 {
		sum := sha256.Sum256(value)
		name += " " + hex.EncodeToString(sum[:8])
	}
	c.kept[name]++
}

func (c *content) sum(name string, h hash.Hash) { c.parts[name] = hex.EncodeToString(h.Sum(nil)) }

func (c *content) region(name string, r io.ReaderAt, from, to int64) error {
	h := sha256.New()
	if err := copyRegion(h, r, from, to); err != nil {
		return err
	}
	c.sum(name, h)
	return nil
}

func copyRegion(w io.Writer, r io.ReaderAt, from, to int64) error {
	if to < from {
		return unsupported("a broken file")
	}
	n, err := io.Copy(w, io.NewSectionReader(r, from, to-from))
	if err == nil && n != to-from {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// compare is ErrCheck for a part that changed, and ErrUnsupported for a file
// with something in its tags that TagLib drops.
func (c *content) compare(after *content) error {
	for name, sum := range c.parts {
		if after.parts[name] != sum {
			return fmt.Errorf("%w: %s changed", ErrCheck, name)
		}
	}
	if len(after.parts) != len(c.parts) {
		return fmt.Errorf("%w: the file has other parts than before", ErrCheck)
	}
	var lost []string
	for name, n := range c.kept {
		if after.kept[name] < n {
			lost = append(lost, name)
		}
	}
	if len(lost) > 0 {
		sort.Strings(lost)
		return unsupported("the tags would lose %q", lost)
	}
	return nil
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", tagwrite.ErrUnsupported, fmt.Sprintf(format, args...))
}

// readContent refuses a file that is not what its name says: TagLib might
// take it for something else than this does. tags are the ones TagLib
// shows, before the write or after it.
func readContent(path string, tags map[string][]string) (*content, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	r := io.NewSectionReader(f, 0, fi.Size())
	magic := make([]byte, 16)
	if n, _ := r.ReadAt(magic, 0); n < len(magic) {
		return nil, unsupported("too short to be music")
	}
	is := func(at int, s string) bool { return string(magic[at:at+len(s)]) == s }
	c := newContent()
	c.tags = tags
	ok := true
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".mp3":
		// It may start with anything, as players look for the first frame.
		c.mp3 = true
		if ok = !is(0, "RIFF") && !is(4, "ftyp") && !is(0, "OggS"); ok {
			err = c.framed(r, ext)
		}
	case ".flac", ".wv", ".ape", ".mpc":
		err = c.framed(r, ext)
	case ".wav":
		if ok = is(0, "RIFF") && is(8, "WAVE"); ok {
			err = c.riff(r, binary.LittleEndian, tags)
		}
	case ".aif", ".aiff":
		if ok = is(0, "FORM") && is(8, "AIF"); ok {
			err = c.riff(r, binary.BigEndian, tags)
		}
	case ".dsf":
		if ok = is(0, "DSD "); ok {
			err = c.dsf(r)
		}
	case ".ogg", ".oga", ".opus":
		if ok = is(0, "OggS"); ok {
			err = c.ogg(r)
		}
	case ".m4a", ".m4b", ".mp4", ".alac":
		if ok = is(4, "ftyp"); ok {
			err = c.mp4(r)
		}
	case ".wma":
		if ok = is(0, asfHeaderGUID); ok {
			err = c.asf(r)
		}
	default:
		ok = false
	}
	if !ok {
		return nil, errOtherFormat
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

var errOtherFormat = unsupported("not the format its name says")

// framed is a stream with tags before and after it: MP3, FLAC, and what
// carries APE tags.
func (c *content) framed(r *io.SectionReader, ext string) error {
	start, err := c.leadingID3(r, ext == ".mp3")
	if err != nil {
		return err
	}
	magic := make([]byte, 4)
	if _, err := r.ReadAt(magic, start); err != nil {
		return unsupported("no audio after the tag")
	}
	var ok bool
	switch m := string(magic); ext {
	case ".mp3":
		ok = m != "fLaC"
	case ".flac":
		ok = m == "fLaC"
	case ".wv":
		ok = m == "wvpk"
	case ".ape":
		ok = m == "MAC "
	case ".mpc":
		ok = m == "MPCK" || m[:3] == "MP+"
	}
	if !ok {
		return errOtherFormat
	}
	if ext == ".flac" {
		if start, err = c.flacBlocks(r, start+4); err != nil {
			return err
		}
	}
	end, err := c.trailingTags(r, start, ext)
	if err != nil {
		return err
	}
	return c.region("the audio", r, start, end)
}

func (c *content) leadingID3(r *io.SectionReader, tagsInUse bool) (int64, error) {
	var at int64
	h := make([]byte, 10)
	for first := true; ; first = false {
		if _, err := r.ReadAt(h, at); err != nil || string(h[:3]) != "ID3" {
			return at, nil
		}
		size, ok := syncsafe(h[6:])
		if !ok {
			return 0, unsupported("a broken ID3 header")
		}
		n := int64(10 + size)
		if h[3] == 4 && h[5]&0x10 != 0 {
			n += 10 // a footer
		}
		if at+n > r.Size() {
			return 0, unsupported("an ID3 tag longer than the file")
		}
		if tagsInUse {
			tag := make([]byte, n)
			if _, err := r.ReadAt(tag, at); err != nil {
				return 0, err
			}
			if first {
				if err := c.id3Frames(tag); err != nil {
					return 0, err
				}
			} else if _, frames, err := framesOf(tag); err != nil || len(frames) > 0 {
				// TagLib reads the first alone and drops this one.
				return 0, unsupported("a second ID3 tag")
			}
		}
		at += n
	}
}

// flacBlocks takes the metadata blocks from at, and answers where the audio
// starts.
func (c *content) flacBlocks(r *io.SectionReader, at int64) (int64, error) {
	h := make([]byte, 4)
	blocks := sha256.New()
	for {
		if _, err := r.ReadAt(h, at); err != nil {
			return 0, unsupported("a broken FLAC file")
		}
		n := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		kind := h[0] & 0x7F
		switch kind {
		case 1, 4, 6: // padding, comment, picture
		default:
			blocks.Write([]byte{kind, h[1], h[2], h[3]})
			if err := copyRegion(blocks, r, at+4, at+4+n); err != nil {
				return 0, unsupported("a broken FLAC file")
			}
		}
		at += 4 + n
		if h[0]&0x80 != 0 {
			break
		}
	}
	c.sum("a metadata block", blocks)
	return at, nil
}

// trailingTags answers where the audio ends, before an APE and an ID3v1
// tag. The ID3v1 tag repeats the ID3v2 one, and TagLib keeps them alike.
func (c *content) trailingTags(r *io.SectionReader, start int64, ext string) (int64, error) {
	end := r.Size()
	b := make([]byte, 32)
	if end-start >= 128 {
		if _, err := r.ReadAt(b[:3], end-128); err != nil {
			return 0, err
		}
		if string(b[:3]) == "TAG" {
			end -= 128
		}
	}
	if ext == ".flac" || end-start < 32 {
		return end, nil
	}
	if _, err := r.ReadAt(b, end-32); err != nil {
		return 0, err
	}
	if string(b[:8]) != "APETAGEX" {
		return end, nil
	}
	size := int64(binary.LittleEndian.Uint32(b[12:]))
	from := end - size
	if size < 32 || from < start {
		return 0, unsupported("a broken APE tag")
	}
	body := make([]byte, size-32)
	if _, err := r.ReadAt(body, from); err != nil {
		return 0, err
	}
	// In an MP3 the APE tag is not the one TagLib shows, so all of it counts.
	if err := c.apeItems(body, int(binary.LittleEndian.Uint32(b[16:])), ext == ".mp3"); err != nil {
		return 0, err
	}
	if binary.LittleEndian.Uint32(b[20:])&(1<<31) != 0 {
		from -= 32
	}
	if from < start {
		return 0, unsupported("a broken APE tag")
	}
	return from, nil
}

const apeFront = "COVER ART (FRONT)"

func (c *content) apeItems(b []byte, count int, all bool) error {
	for range count {
		if len(b) < 9 {
			return unsupported("a broken APE tag")
		}
		n := int64(binary.LittleEndian.Uint32(b))
		flags := binary.LittleEndian.Uint32(b[4:])
		k := bytes.IndexByte(b[8:], 0)
		if k < 0 || int64(9+k)+n > int64(len(b)) {
			return unsupported("a broken APE tag")
		}
		key := asciiUpper(string(b[8 : 8+k]))
		value := b[9+k : int64(9+k)+n]
		text := flags&6 == 0
		// The front and back covers are what TagLib shows as pictures.
		if all || !text && key != apeFront && key != "COVER ART (BACK)" {
			c.keep("APE "+key, value)
		}
		b = b[int64(9+k)+n:]
	}
	return nil
}

// dsf: a header with the file's size and the tag's place, the audio, and
// the ID3 tag to the end.
func (c *content) dsf(r *io.SectionReader) error {
	h := make([]byte, 28)
	if _, err := r.ReadAt(h, 0); err != nil || binary.LittleEndian.Uint64(h[4:]) != 28 {
		return unsupported("not a DSF file")
	}
	if int64(binary.LittleEndian.Uint64(h[12:])) != r.Size() {
		return unsupported("a DSF file of another size than it says")
	}
	at := int64(binary.LittleEndian.Uint64(h[20:]))
	if at == 0 {
		at = r.Size()
	}
	if at < 28 || at > r.Size() {
		return unsupported("a broken DSF header")
	}
	if at < r.Size() {
		tag := make([]byte, r.Size()-at)
		if _, err := r.ReadAt(tag, at); err != nil {
			return err
		}
		if err := c.id3Frames(tag); err != nil {
			return err
		}
	}
	return c.region("the audio", r, 28, at)
}

// riff is WAV and AIFF: chunks, of which the ID3 one is the tag. A WAV's
// INFO list is a second one.
func (c *content) riff(r *io.SectionReader, order binary.ByteOrder, tags map[string][]string) error {
	h := make([]byte, 12)
	if _, err := r.ReadAt(h, 0); err != nil {
		return err
	}
	end := 8 + int64(order.Uint32(h[4:]))
	if end > r.Size() {
		return unsupported("a file shorter than it says")
	}
	chunks := sha256.New()
	audio, id3s := false, 0
	var infos [][]byte
	for at := int64(12); at+8 <= end; {
		if _, err := r.ReadAt(h[:8], at); err != nil {
			return err
		}
		id, n := string(h[:4]), int64(order.Uint32(h[4:]))
		from, to := at+8, at+8+n
		if to > end {
			return unsupported("a chunk past the end of the file")
		}
		switch id {
		case "ID3 ", "id3 ":
			if id3s++; id3s > 1 {
				return unsupported("two ID3 chunks")
			}
			tag := make([]byte, n)
			if _, err := r.ReadAt(tag, from); err != nil {
				return err
			}
			if err := c.id3Frames(tag); err != nil {
				return err
			}
		default:
			info := false
			if id == "LIST" && n >= 4 {
				kind := make([]byte, 4)
				if _, err := r.ReadAt(kind, from); err != nil {
					return err
				}
				info = string(kind) == "INFO"
			}
			if info {
				list := make([]byte, n-4)
				if _, err := r.ReadAt(list, from+4); err != nil {
					return err
				}
				infos = append(infos, list)
				break
			}
			audio = audio || id == "data" || id == "SSND"
			chunks.Write(h[:8])
			if err := copyRegion(chunks, r, from, to); err != nil {
				return err
			}
		}
		at = to
		// Some writers leave out the byte an odd chunk is filled up with.
		if n&1 == 1 && at < end {
			if _, err := r.ReadAt(h[:1], at); err != nil {
				return err
			}
			if h[0] == 0 {
				at++
			}
		}
	}
	if !audio {
		return unsupported("no audio within the length the file says")
	}
	for _, list := range infos {
		// Without an ID3 tag TagLib shows the list, and with one only that.
		if err := c.infoFields(list, tags); err != nil {
			return err
		}
	}
	c.sum("the audio or another chunk", chunks)
	return c.region("what follows the chunks", r, end, r.Size())
}

// infoKeys are the INFO fields TagLib knows, by its keys. It writes them all
// anew from the tags it shows.
var infoKeys = map[string]string{
	"IART": "ARTIST", "IBPM": "BPM", "IBSU": "ARTISTWEBPAGE", "ICMT": "COMMENT", "ICNT": "RELEASECOUNTRY",
	"ICOP": "COPYRIGHT", "ICRD": "DATE", "IDIT": "ENCODINGTIME", "IEDT": "REMIXER", "IENG": "ARRANGER",
	"IGNR": "GENRE", "ILNG": "LANGUAGE", "IMED": "MEDIA", "IMUS": "COMPOSER", "INAM": "TITLE", "IPRD": "ALBUM",
	"IPRT": "TRACKNUMBER", "IPUB": "LABEL", "ISRC": "ISRC", "ISTR": "PERFORMER", "ITCH": "ENCODEDBY",
	"IWRI": "LYRICIST", "PRT1": "DISCSUBTITLE",
}

// infoFields keeps what the list knows and TagLib does not show: with an ID3
// tag in the file it only shows that. ISFT, the program that made the file,
// may go.
func (c *content) infoFields(b []byte, tags map[string][]string) error {
	for len(b) >= 8 {
		id, n := string(b[:4]), int64(binary.LittleEndian.Uint32(b[4:]))
		if 8+n > int64(len(b)) {
			return unsupported("a broken INFO list")
		}
		v := bytes.TrimRight(b[8:8+n], "\x00")
		if len(v) > 0 && id != "ISFT" && len(tags[infoKeys[id]]) == 0 {
			c.keep("INFO "+id, v)
		}
		b = b[min(int64(len(b)), 8+n+n&1):]
	}
	return nil
}
