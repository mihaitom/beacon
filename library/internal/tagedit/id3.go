package tagedit

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"unicode/utf16"
)

// id3Shown are the frames TagLib shows as tags, which the comparison of the
// tags covers. TXXX, COMM, USLT and the pictures are too.
var id3Shown = func() map[string]bool {
	m := map[string]bool{}
	for _, id := range strings.Fields(`TALB TBPM TCAT TCMP TCOM TCON TCOP TDEN TDES TDLY TDOR TDRC TDRL TDTG
		TENC TEXT TFLT TGID TIT1 TIT2 TIT3 TKEY TLAN TLEN TMED TMOO TOAL TOFN TOLY TOPE TOWN TPE1 TPE2 TPE3
		TPE4 TPOS TPRO TPUB TRCK TRSN TRSO TSO2 TSOA TSOC TSOP TSOT TSRC TSSE TSST GRP1 MVIN MVNM
		WCOP WFED WOAF WOAR WOAS WORS WPAY WPUB TXXX WXXX COMM USLT APIC
		TYER TDAT TIME TORY`) { // the last four become TDRC and TDOR
		m[id] = true
	}
	return m
}()

// id3Dropped are frames of ID3v2.3 that 2.4, which TagLib writes, does not
// know, and that say nothing anybody misses: the recording dates in words,
// the file's size.
var id3Dropped = map[string]bool{"TRDA": true, "TSIZ": true}

// id3v22 are 2.2's names for the frames TagLib carries over.
var id3v22 = func() map[string]string {
	m := map[string]string{}
	for _, pair := range strings.Fields(`BUF:RBUF CNT:PCNT COM:COMM ETC:ETCO GEO:GEOB IPL:IPLS MCI:MCDI
		MLL:MLLT PIC:APIC POP:POPM REV:RVRB SLT:SYLT STC:SYTC TAL:TALB TBP:TBPM TCM:TCOM TCO:TCON TCP:TCMP
		TCR:TCOP TDA:TDAT TDY:TDLY TEN:TENC TFT:TFLT TIM:TIME TKE:TKEY TLA:TLAN TLE:TLEN TMT:TMED TOA:TOPE
		TOF:TOFN TOL:TOLY TOR:TORY TOT:TOAL TP1:TPE1 TP2:TPE2 TP3:TPE3 TP4:TPE4 TPA:TPOS TPB:TPUB TRC:TSRC
		TRD:TRDA TRK:TRCK TS2:TSO2 TSA:TSOA TSC:TSOC TSP:TSOP TSS:TSSE TST:TSOT TT1:TIT1 TT2:TIT2 TT3:TIT3
		TXT:TEXT TXX:TXXX TYE:TYER UFI:UFID ULT:USLT WAF:WOAF WAR:WOAR WAS:WOAS WCM:WCOM WCP:WCOP WPB:WPUB
		WXX:WXXX RVA:RVAD EQU:EQUA TSI:TSIZ GP1:GRP1 MVI:MVIN MVN:MVNM PCS:PCST CRM:CRM`) {
		from, to, _ := strings.Cut(pair, ":")
		m[from] = to
	}
	return m
}()

func syncsafe(b []byte) (int, bool) {
	n := 0
	for _, x := range b[:4] {
		if x&0x80 != 0 {
			return 0, false
		}
		n = n<<7 | int(x)
	}
	return n, true
}

type id3Frame struct {
	id      string
	content []byte
}

// id3Frames counts the frames of a tag, header included, that TagLib does
// not show.
func (c *content) id3Frames(tag []byte) error {
	major, frames, err := framesOf(tag)
	if err != nil {
		return err
	}
	for _, f := range frames {
		if !f.several() {
			continue
		}
		if !c.mp3 {
			return unsupported("a %s frame with several values", f.id)
		}
		c.keep("ID3 "+f.id, f.content) // restoreMP3
	}
	return c.keepFrames("", frames, major)
}

// framesOf reads a tag, header included. It refuses one TagLib would read
// or write wrongly.
func framesOf(tag []byte) (byte, []id3Frame, error) {
	if len(tag) < 10 || string(tag[:3]) != "ID3" {
		return 0, nil, unsupported("a broken ID3 tag")
	}
	major, flags := tag[3], tag[5]
	size, ok := syncsafe(tag[6:])
	if !ok || 10+size > len(tag) {
		return 0, nil, unsupported("a broken ID3 header")
	}
	if major < 2 || major > 4 {
		return 0, nil, unsupported("ID3v2.%d", major)
	}
	body := tag[10 : 10+size]
	if major < 4 && flags&0x80 != 0 {
		body = resync(body)
	}
	if flags&0x40 != 0 {
		// In 2.3 TagLib takes the header's size by 2.4's rule and then reads
		// no tags at all; in 2.2 the flag means a compression nobody defined.
		if major != 4 {
			return 0, nil, unsupported("an ID3v2.%d tag with an extended header", major)
		}
		if len(body) < 6 {
			return 0, nil, unsupported("a broken extended ID3 header")
		}
		n, ok := syncsafe(body)
		if !ok || n < 6 || n > len(body) {
			return 0, nil, unsupported("a broken extended ID3 header")
		}
		body = body[n:]
	}
	frames, err := parseID3(body, major, flags&0x80 != 0)
	if err != nil {
		return 0, nil, err
	}
	for i, f := range frames {
		if len(f.content) == 0 && i < len(frames)-1 {
			// TagLib stops at it, and a save would drop all that follows.
			return 0, nil, unsupported("an empty %s frame in front of others", f.id)
		}
		if err := f.legible(); err != nil {
			return 0, nil, err
		}
	}
	return major, frames, nil
}

// texts are the texts of a frame, the description before the value where it
// has one, as they are stored.
func (f id3Frame) texts() [][]byte {
	b, skip := f.content, 1
	if f.id == "COMM" || f.id == "USLT" {
		skip = 4 // a language
	} else if f.id[0] != 'T' && f.id != "WXXX" {
		return nil
	}
	if len(b) <= skip {
		return nil
	}
	end := []byte{0}
	if b[0] == 1 || b[0] == 2 {
		end = []byte{0, 0}
	}
	var out [][]byte
	from := skip
	for at := skip; at+len(end) <= len(b); at += len(end) {
		if bytes.Equal(b[at:at+len(end)], end) {
			out = append(out, b[from:at])
			from = at + len(end)
		}
	}
	return append(out, b[from:])
}

// several says whether a comment or lyrics have more than the one value they
// may. TagLib reads the first, and writes only that.
func (f id3Frame) several() bool {
	if f.id != "COMM" && f.id != "USLT" {
		return false
	}
	texts := f.texts()
	return len(texts) > 2 && slices.ContainsFunc(texts[2:], func(b []byte) bool { return len(bytes.Trim(b, "\x00")) > 0 })
}

// legible refuses a text TagLib reads as empty or in part, and then drops:
// nothing of that shows in the tags compared.
func (f id3Frame) legible() error {
	texts := f.texts()
	if len(texts) == 0 {
		return nil
	}
	first := texts[:1] // whose byte order the others share
	if f.id == "COMM" || f.id == "USLT" {
		first = texts[:min(len(texts), 2)]
	}
	for _, b := range first {
		if f.content[0] == 1 && len(b) > 0 && !bytes.HasPrefix(b, []byte{0xFF, 0xFE}) && !bytes.HasPrefix(b, []byte{0xFE, 0xFF}) {
			return unsupported("a %s frame in UTF-16 without its byte order", f.id)
		}
	}
	return nil
}

func decodeID3(encoding byte, text []byte) string {
	return id3Text(append([]byte{encoding}, text...))[0]
}

func (c *content) keepFrames(inside string, frames []id3Frame, major byte) error {
	for _, f := range frames {
		id, b := f.id, f.content
		name := inside + "ID3 " + id
		switch {
		case inside == "" && id3Shown[id], major < 4 && id3Dropped[id]:
		case id == "UFID" && bytes.HasPrefix(b, []byte("http://musicbrainz.org\x00")) && inside == "":
		case id == "IPLS", id == "TIPL", id == "TMCL":
			// TagLib sorts people into two frames by what they did.
			for pair := range slices.Chunk(id3Text(b), 2) {
				// Those it shows are compared with the tags, and may be
				// taken out on purpose.
				if len(pair) == 2 && (inside != "" || !c.showsPerson(pair[0], pair[1])) {
					c.keep(inside+"ID3 people", []byte(strings.Join(pair, "\x00")))
				}
			}
		case id[0] == 'T' && id != "TXXX":
			c.keep(name, []byte(strings.Join(id3Text(b), "\x00")))
		case id == "POPM":
			// The counter may be left out, or any number of bytes long.
			if i := bytes.IndexByte(b, 0); i >= 0 && i+1 < len(b) {
				count := bytes.TrimLeft(b[i+2:], "\x00")
				c.keep(name, append(bytes.Clone(b[:i+2]), count...))
			} else {
				c.keep(name, b)
			}
		case id == "PCNT":
			c.keep(name, bytes.TrimLeft(b, "\x00"))
		case id == "CHAP", id == "CTOC":
			if err := c.keepChapter(name, id, b, major); err != nil {
				return err
			}
		default:
			c.keep(name, b)
		}
	}
	return nil
}

// id3Roles are TagLib's keys for what people did, but for the instruments:
// those are "PERFORMER:GUITAR".
var id3Roles = map[string]string{"ARRANGER": "ARRANGER", "ENGINEER": "ENGINEER", "PRODUCER": "PRODUCER", "DJ-MIX": "DJMIXER", "MIX": "MIXER"}

func (c *content) showsPerson(role, name string) bool {
	role = strings.ToUpper(role)
	shown := slices.Concat(c.tags[id3Roles[role]], c.tags["PERFORMER:"+role])
	// It takes several names in one apart.
	return !slices.ContainsFunc(strings.Split(name, ","), func(one string) bool {
		return !slices.ContainsFunc(shown, func(s string) bool { return strings.TrimSpace(s) == strings.TrimSpace(one) })
	})
}

// keepChapter takes a chapter or a list of them apart: the frames inside are
// written in the tag's version, so their bytes may change.
func (c *content) keepChapter(name, id string, b []byte, major byte) error {
	bad := unsupported("a broken %s frame", id)
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return bad
	}
	at := i + 1
	if id == "CHAP" {
		at += 16
	} else {
		if at+2 > len(b) {
			return bad
		}
		n := int(b[at+1])
		at += 2
		for range n {
			k := bytes.IndexByte(b[min(at, len(b)):], 0)
			if k < 0 {
				return bad
			}
			at += k + 1
		}
	}
	if at > len(b) {
		return bad
	}
	c.keep(name, b[:at])
	frames, err := parseID3(b[at:], major, false)
	if err != nil {
		return err
	}
	return c.keepFrames(name+" "+string(b[:i])+": ", frames, major)
}

func parseID3(b []byte, major byte, unsync bool) ([]id3Frame, error) {
	idLen, hdr := 4, 10
	if major == 2 {
		idLen, hdr = 3, 6
	}
	validID := func(s []byte) bool {
		for _, x := range s {
			if (x < 'A' || x > 'Z') && (x < '0' || x > '9') {
				return false
			}
		}
		return true
	}
	var out []id3Frame
	for at := 0; at+hdr <= len(b) && b[at] != 0; {
		h := b[at : at+hdr]
		if !validID(h[:idLen]) {
			return nil, unsupported("an unreadable ID3 frame")
		}
		id := string(h[:idLen])
		var size int
		var flags byte
		switch major {
		case 2:
			size = int(h[3])<<16 | int(h[4])<<8 | int(h[5])
			if long, ok := id3v22[id]; ok {
				id = long
			}
		case 3:
			size, flags = int(binary.BigEndian.Uint32(h[4:])), h[9]
		default:
			plain := int(binary.BigEndian.Uint32(h[4:]))
			n, ok := syncsafe(h[4:])
			// Old iTunes wrote 2.4's sizes as 2.3's; TagLib looks for the
			// next frame as well to tell.
			follows := func(n int) bool {
				next := at + hdr + n
				return next == len(b) || next < len(b) && (b[next] == 0 || next+idLen <= len(b) && validID(b[next:next+idLen]))
			}
			if !ok || !follows(n) && follows(plain) {
				n = plain
			}
			size, flags = n, h[9]
		}
		if size < 0 || at+hdr+size > len(b) {
			return nil, unsupported("an ID3 frame longer than its tag")
		}
		content := b[at+hdr : at+hdr+size]
		// TagLib is built without zlib, and would write such a frame back as
		// one that is not compressed.
		if major == 3 && flags&0xE0 != 0 || major == 4 && flags&0x4C != 0 {
			return nil, unsupported("a compressed, encrypted or grouped %s frame", id)
		}
		if major == 4 {
			if flags&1 != 0 {
				if len(content) < 4 {
					return nil, unsupported("an unreadable ID3 frame")
				}
				content = content[4:]
			}
			if flags&2 != 0 || unsync {
				content = resync(content)
			}
		}
		out = append(out, id3Frame{id: id, content: content})
		at += hdr + size
	}
	return out, nil
}

// resync takes out the zeros unsynchronisation puts after 0xFF.
func resync(b []byte) []byte { return bytes.ReplaceAll(b, []byte{0xFF, 0}, []byte{0xFF}) }

// id3Text is a text frame's values, whatever encoding they are in.
func id3Text(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	enc, b := b[0], b[1:]
	var s string
	switch enc {
	case 1, 2:
		order := binary.ByteOrder(binary.BigEndian)
		var units []uint16
		for i := 0; i+1 < len(b); i += 2 {
			u := order.Uint16(b[i:])
			// Each value may have a mark of its own.
			if enc == 1 && u == 0xFFFE {
				if order == binary.ByteOrder(binary.BigEndian) {
					order = binary.LittleEndian
				} else {
					order = binary.BigEndian
				}
				continue
			}
			if u != 0xFEFF {
				units = append(units, u)
			}
		}
		s = string(utf16.Decode(units))
	case 0:
		runes := make([]rune, len(b))
		for i, x := range b {
			runes[i] = rune(x)
		}
		s = string(runes)
	default:
		s = string(b)
	}
	return strings.Split(strings.TrimRight(s, "\x00"), "\x00")
}
