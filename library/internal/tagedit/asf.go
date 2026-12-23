package tagedit

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"
)

// ASF's GUIDs as they stand in a file.
const (
	asfHeaderGUID    = "\x30\x26\xB2\x75\x8E\x66\xCF\x11\xA6\xD9\x00\xAA\x00\x62\xCE\x6C"
	asfFileProps     = "\xA1\xDC\xAB\x8C\x47\xA9\xCF\x11\x8E\xE4\x00\xC0\x0C\x20\x53\x65"
	asfDescription   = "\x33\x26\xB2\x75\x8E\x66\xCF\x11\xA6\xD9\x00\xAA\x00\x62\xCE\x6C"
	asfExtContent    = "\x40\xA4\xD0\xD2\x07\xE3\xD2\x11\x97\xF0\x00\xA0\xC9\x5E\xA8\x50"
	asfHeaderExt     = "\xB5\x03\xBF\x5F\x2E\xA9\xCF\x11\x8E\xE3\x00\xC0\x0C\x20\x53\x65"
	asfMetadata      = "\xEA\xCB\xF8\xC5\xAF\x5B\x77\x48\x84\x67\xAA\x8C\x44\xFA\x4C\xCA"
	asfMetadataLib   = "\x94\x1C\x23\x44\x98\x94\xD1\x49\xA1\x41\x1D\x13\x4E\x45\x70\x54"
	asfPadding       = "\x74\xD4\x06\x18\xDF\xCA\x09\x45\xA4\xBA\x9A\xAB\xCB\x96\xAA\xE8"
	maxASFHeader     = 64 << 20
	asfObjectLen     = 24
	asfFileSizeAt    = 16
	asfPictureName   = "WM/Picture"
	asfHeaderObjects = asfObjectLen + 6
)

// asfShown are the attributes TagLib shows as tags.
var asfShown = func() map[string]bool {
	m := map[string]bool{asfPictureName: true}
	for _, k := range []string{"WM/AlbumTitle", "WM/AlbumArtist", "WM/Composer", "WM/Writer", "WM/Conductor",
		"WM/ModifiedBy", "WM/Year", "WM/OriginalReleaseYear", "WM/Producer", "WM/ContentGroupDescription",
		"WM/SubTitle", "WM/SetSubTitle", "WM/TrackNumber", "WM/PartOfSet", "WM/Genre", "WM/BeatsPerMinute", "WM/Mood",
		"WM/InitialKey", "WM/ISRC", "WM/Lyrics", "WM/Media", "WM/Publisher", "WM/CatalogNo", "WM/Barcode",
		"WM/EncodedBy", "WM/EncodingSettings", "WM/EncodingTime", "WM/AudioFileURL", "WM/AuthorURL", "WM/Language",
		"WM/OriginalAlbumTitle", "WM/OriginalArtist", "WM/OriginalFilename", "WM/OriginalLyricist", "WM/Script",
		"WM/AlbumSortOrder", "WM/AlbumArtistSortOrder", "WM/ArtistSortOrder", "WM/TitleSortOrder", "WM/ARTISTS",
		"MusicBrainz/Artist Id", "MusicBrainz/Album Id", "MusicBrainz/Album Artist Id", "MusicBrainz/Track Id",
		"MusicBrainz/Release Track Id", "MusicBrainz/Release Group Id", "MusicBrainz/Work Id", "MusicBrainz/Album Type",
		"MusicBrainz/Album Status", "MusicBrainz/Album Release Country", "MusicIP/PUID", "Acoustid/Id",
		"Acoustid/Fingerprint", "ASIN"} {
		m[k] = true
	}
	return m
}()

type asfObject struct {
	guid string
	data []byte
}

func asfObjects(b []byte) ([]asfObject, error) {
	var out []asfObject
	for len(b) > 0 {
		if len(b) < asfObjectLen {
			return nil, unsupported("a broken ASF header")
		}
		n := binary.LittleEndian.Uint64(b[16:])
		if n < asfObjectLen || n > uint64(len(b)) {
			return nil, unsupported("a broken ASF header")
		}
		out = append(out, asfObject{string(b[:16]), b[asfObjectLen:n]})
		b = b[n:]
	}
	return out, nil
}

// asf hashes what follows the header, which is the audio, and the header's
// objects that are no tags.
func (c *content) asf(r *io.SectionReader) error {
	h := make([]byte, asfHeaderObjects)
	if _, err := r.ReadAt(h, 0); err != nil {
		return unsupported("a broken ASF header")
	}
	size := binary.LittleEndian.Uint64(h[16:])
	if size < asfHeaderObjects || size > maxASFHeader || int64(size) > r.Size() {
		return unsupported("a broken ASF header")
	}
	b := make([]byte, size-asfHeaderObjects)
	if _, err := r.ReadAt(b, asfHeaderObjects); err != nil {
		return err
	}
	objects, err := asfObjects(b)
	if err != nil {
		return err
	}
	if len(objects) != int(binary.LittleEndian.Uint32(h[24:])) {
		return unsupported("a broken ASF header")
	}
	var rest []string
	for i := 0; i < len(objects); i++ {
		o := objects[i]
		switch o.guid {
		case asfPadding:
		case asfHeaderExt:
			if len(o.data) < 22 {
				return unsupported("a broken ASF header")
			}
			inner, err := asfObjects(o.data[22:])
			if err != nil {
				return err
			}
			objects = append(objects, inner...)
		case asfDescription:
			if err := c.asfRating(o.data); err != nil {
				return err
			}
		case asfExtContent, asfMetadata, asfMetadataLib:
			if err := c.asfAttributes(o); err != nil {
				return err
			}
		case asfFileProps:
			// The file's size, which TagLib does not keep up to date.
			data := slices.Clone(o.data)
			if len(data) < asfFileSizeAt+8 {
				return unsupported("a broken ASF header")
			}
			clear(data[asfFileSizeAt : asfFileSizeAt+8])
			rest = append(rest, o.guid+string(data))
		default:
			rest = append(rest, o.guid+string(o.data))
		}
	}
	sort.Strings(rest)
	sum := sha256.New()
	for _, s := range rest {
		fmt.Fprintf(sum, "%d:%s", len(s), s)
	}
	c.sum("something other than the tags", sum)
	return c.region("the audio", r, int64(size), r.Size())
}

// asfRating keeps the last of the description's five texts, which TagLib
// does not show.
func (c *content) asfRating(b []byte) error {
	if len(b) < 10 {
		return unsupported("a broken ASF description")
	}
	at := 10
	for i := range 5 {
		n := int(binary.LittleEndian.Uint16(b[2*i:]))
		if at+n > len(b) {
			return unsupported("a broken ASF description")
		}
		if s := utf16LE(b[at : at+n]); i == 4 && s != "" {
			c.keep("ASF Rating", []byte(s))
		}
		at += n
	}
	return nil
}

func (c *content) asfAttributes(o asfObject) error {
	bad := unsupported("a broken ASF attribute")
	b := o.data
	if len(b) < 2 {
		return bad
	}
	count := int(binary.LittleEndian.Uint16(b))
	b = b[2:]
	for range count {
		var name string
		var kind, nameLen, valueLen int
		if o.guid == asfExtContent {
			if len(b) < 2 {
				return bad
			}
			nameLen = int(binary.LittleEndian.Uint16(b))
			if len(b) < 2+nameLen+4 {
				return bad
			}
			name = utf16LE(b[2 : 2+nameLen])
			kind = int(binary.LittleEndian.Uint16(b[2+nameLen:]))
			valueLen = int(binary.LittleEndian.Uint16(b[4+nameLen:]))
			b = b[6+nameLen:]
		} else {
			if len(b) < 12 {
				return bad
			}
			nameLen = int(binary.LittleEndian.Uint16(b[4:]))
			kind = int(binary.LittleEndian.Uint16(b[6:]))
			valueLen = int(binary.LittleEndian.Uint32(b[8:]))
			if len(b) < 12+nameLen {
				return bad
			}
			name = utf16LE(b[12 : 12+nameLen])
			b = b[12+nameLen:]
		}
		if valueLen < 0 || valueLen > len(b) {
			return bad
		}
		value := b[:valueLen]
		b = b[valueLen:]
		if asfShown[name] {
			continue
		}
		switch kind {
		case 0:
			value = []byte(utf16LE(value))
		case 2, 3, 4, 5: // a number of 2 to 8 bytes, by which object it is in
			for len(value) > 0 && value[len(value)-1] == 0 {
				value = value[:len(value)-1]
			}
		}
		c.keep(fmt.Sprintf("ASF %s (%d)", name, kind), value)
	}
	return nil
}

func utf16LE(b []byte) string {
	units := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(b[i:]))
	}
	return strings.TrimRight(string(utf16.Decode(units)), "\x00")
}
