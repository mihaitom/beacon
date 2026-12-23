package tagedit

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"io"
	"os"
	"slices"
	"strings"
)

// maxMoov is the largest movie box read, as in tagwrite.
const maxMoov = 256 << 20

const itunes = "com.apple.iTunes"

type atom struct {
	kind     string
	from, to int64 // the content
}

// atomsIn lists the boxes between from and to.
func atomsIn(r io.ReaderAt, from, to int64) ([]atom, error) {
	bad := unsupported("a broken MP4 file")
	var out []atom
	h := make([]byte, 16)
	for at := from; at < to; {
		n, _ := r.ReadAt(h, at)
		if n < 8 || to-at < 8 {
			return nil, bad
		}
		size, hdr := int64(binary.BigEndian.Uint32(h)), int64(8)
		switch size {
		case 0:
			size = to - at
		case 1:
			if n < 16 {
				return nil, bad
			}
			size, hdr = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		if size < hdr || size > to-at {
			return nil, bad
		}
		out = append(out, atom{kind: string(h[4:8]), from: at + hdr, to: at + size})
		at += size
	}
	return out, nil
}

// mp4 hashes the media, and all of the movie box but the tags. The offsets
// to the media move with the tags' length: what counts is that each still
// points to the same byte of it.
func (c *content) mp4(r *io.SectionReader) error {
	top, err := atomsIn(r, 0, r.Size())
	if err != nil {
		return err
	}
	var media []atom
	audio, other := sha256.New(), sha256.New()
	movies := 0
	for _, a := range top {
		switch a.kind {
		case "mdat":
			media = append(media, a)
			if err := copyRegion(audio, r, a.from, a.to); err != nil {
				return err
			}
		case "moov":
			movies++
		case "moof":
			return unsupported("a fragmented MP4 file")
		case "free", "skip":
		default:
			other.Write([]byte(a.kind))
			if err := copyRegion(other, r, a.from, a.to); err != nil {
				return err
			}
		}
	}
	if len(media) == 0 || movies != 1 {
		return unsupported("an MP4 file without audio")
	}
	movie := top[slices.IndexFunc(top, func(a atom) bool { return a.kind == "moov" })]
	if movie.to-movie.from > maxMoov {
		return unsupported("a movie box too large")
	}
	b := make([]byte, movie.to-movie.from)
	if _, err := r.ReadAt(b, movie.from); err != nil {
		return err
	}
	if err := c.movie(other, b, media, ""); err != nil {
		return err
	}
	c.sum("the audio", audio)
	c.sum("something other than the tags", other)
	return nil
}

// containers are the boxes with boxes inside on the way to the offsets.
var containers = map[string]bool{"trak": true, "mdia": true, "minf": true, "stbl": true}

func (c *content) movie(h hash.Hash, b []byte, media []atom, inside string) error {
	r := bytes.NewReader(b)
	atoms, err := atomsIn(r, 0, int64(len(b)))
	if err != nil && inside == "udta" {
		// QuickTime ends the box with a zero of its own.
		if n := len(b) - 4; n >= 0 && bytes.Equal(b[n:], make([]byte, 4)) {
			atoms, err = atomsIn(r, 0, int64(n))
		}
	}
	if err != nil {
		return err
	}
	for _, a := range atoms {
		data := b[a.from:a.to]
		switch {
		case a.kind == "free", a.kind == "skip":
		case a.kind == "stco", a.kind == "co64":
			// TagLib leaves the kind of table as it is.
			h.Write([]byte(a.kind))
			if len(data) < 8 {
				return unsupported("a broken MP4 file")
			}
			step := 4
			if a.kind == "co64" {
				step = 8
			}
			for e := data[8:]; len(e) >= step; e = e[step:] {
				off := int64(binary.BigEndian.Uint32(e))
				if step == 8 {
					off = int64(binary.BigEndian.Uint64(e))
				}
				i := slices.IndexFunc(media, func(m atom) bool { return off >= m.from && off < m.to })
				if i < 0 {
					return unsupported("an MP4 file that points outside its audio")
				}
				h.Write(binary.BigEndian.AppendUint64([]byte{byte(i)}, uint64(off-media[i].from)))
			}
		case containers[a.kind]:
			h.Write([]byte(a.kind))
			if err := c.movie(h, data, media, a.kind); err != nil {
				return err
			}
		case a.kind == "udta" && inside == "":
			// TagLib makes the box where there is none, so an empty one is
			// no difference.
			if err := c.movie(h, data, media, a.kind); err != nil {
				return err
			}
		case a.kind == "meta" && inside == "udta":
			if err := c.items(data); err != nil {
				return err
			}
		default:
			h.Write([]byte(a.kind))
			h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(data))))
			h.Write(data)
		}
	}
	return nil
}

// mp4Shown are the items TagLib shows as tags or pictures; gnre becomes ©gen.
var mp4Shown = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields(`aART catg covr cpil cprt desc disk egid gnre ownr pcst pgap purl shwm soaa
		soal soar soco sonm sosn tmpo trkn tven tves tvnn tvsh tvsn ©ART ©alb ©cmt ©day ©enc ©gen ©grp ©lyr ©mvc
		©mvi ©mvn ©nam ©too ©wrk ©wrt keyw`) {
		m[strings.Replace(k, "©", "\xa9", 1)] = true
	}
	return m
}()

type item struct {
	kind string
	// for a freeform item, who defined it, its name, and where in the box
	// that lies
	mean, name string
	nameAt     int64
	data       [][]byte // each with its type and locale in front
}

// itemsOf lists the tags in a meta box's content.
func itemsOf(meta []byte) ([]item, error) {
	r := bytes.NewReader(meta)
	// QuickTime writes the box without the version ISO gives it.
	from := int64(4)
	if len(meta) >= 8 && string(meta[4:8]) == "hdlr" {
		from = 0
	}
	if int64(len(meta)) < from {
		return nil, unsupported("a broken MP4 file")
	}
	atoms, err := atomsIn(r, from, int64(len(meta)))
	if err != nil {
		return nil, err
	}
	var out []item
	for _, list := range atoms {
		if list.kind != "ilst" {
			continue
		}
		items, err := atomsIn(r, list.from, list.to)
		if err != nil {
			return nil, err
		}
		for _, a := range items {
			it := item{kind: a.kind}
			if a.kind == "free" {
				continue
			}
			inner, err := atomsIn(r, a.from, a.to)
			if err != nil {
				return nil, err
			}
			for _, d := range inner {
				data := meta[d.from:d.to]
				switch {
				case d.kind == "data" && len(data) >= 8:
					it.data = append(it.data, data)
				case d.kind == "mean" && len(data) >= 4:
					it.mean = string(data[4:])
				case d.kind == "name" && len(data) >= 4:
					it.name, it.nameAt = string(data[4:]), d.from+4
				}
			}
			out = append(out, it)
		}
	}
	return out, nil
}

func (c *content) items(meta []byte) error {
	items, err := itemsOf(meta)
	if err != nil {
		return err
	}
	for _, it := range items {
		if mp4Shown[it.kind] {
			continue
		}
		freeform := it.kind == "----"
		for _, d := range it.data {
			kind, value := binary.BigEndian.Uint32(d)&0xFFFFFF, d[8:]
			if freeform && it.mean == itunes && kind == 1 {
				continue // text, which TagLib shows under its name
			}
			if kind != 1 {
				// A number keeps its value, not its width.
				if !freeform && len(value) <= 8 {
					value = bytes.TrimLeft(value, "\x00")
				}
			}
			c.keep("MP4 "+it.kind+" "+it.mean+" "+it.name, value)
		}
	}
	return nil
}

// freeformNames puts the names of iTunes' freeform items into capitals, as
// TagLib writes them, and answers a function that puts them back. TagLib
// finds an item only under the capital name, so it would leave the
// "originaldate" that Picard writes and add an ORIGINALDATE beside it, both
// of which count when read; and players look for "iTunSMPB" as spelled.
//
// A name in the file in two spellings is left alone, as TagLib cannot hold
// both, unless its value changes (changed, by TagLib's keys) anyway.
func freeformNames(path string, tags map[string][]string, changed []string) (func() error, error) {
	places, err := freeformPlaces(path)
	if err != nil {
		return nil, err
	}
	spellings := map[string][]string{}
	for _, p := range places {
		up := asciiUpper(p.name)
		if !slices.Contains(spellings[up], p.name) {
			spellings[up] = append(spellings[up], p.name)
		}
	}
	original := map[string]string{}
	var renames []place
	for _, p := range places {
		up := asciiUpper(p.name)
		// Not under its own name: one TagLib knows as something else
		// ("MusicBrainz Album Id"), and finds as it is.
		_, shown := tags[up]
		if up == p.name && len(spellings[up]) == 1 || !shown {
			continue
		}
		if len(spellings[up]) > 1 && !slices.Contains(changed, up) {
			continue
		}
		original[up] = spellings[up][0]
		renames = append(renames, place{p.at, up})
	}
	if err := putNames(path, renames); err != nil {
		return nil, err
	}
	return func() error {
		places, err := freeformPlaces(path)
		if err != nil {
			return err
		}
		var back []place
		for _, p := range places {
			if name, ok := original[p.name]; ok {
				back = append(back, place{p.at, name})
			}
		}
		return putNames(path, back)
	}, nil
}

// place is a freeform item's name and where in the file it stands.
type place struct {
	at   int64
	name string
}

func freeformPlaces(path string) ([]place, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	at := atom{to: fi.Size()}
	for _, kind := range []string{"moov", "udta", "meta"} {
		atoms, err := atomsIn(f, at.from, at.to)
		i := slices.IndexFunc(atoms, func(a atom) bool { return a.kind == kind })
		if i < 0 {
			// Broken only after the box looked for, or no tags at all.
			return nil, err
		}
		at = atoms[i]
	}
	meta := make([]byte, at.to-at.from)
	if _, err := f.ReadAt(meta, at.from); err != nil {
		return nil, err
	}
	items, err := itemsOf(meta)
	if err != nil {
		return nil, err
	}
	var out []place
	for _, it := range items {
		if it.kind == "----" && it.mean == itunes && it.name != "" {
			out = append(out, place{at.from + it.nameAt, it.name})
		}
	}
	return out, nil
}

// putNames writes names of the same length over the ones there.
func putNames(path string, names []place) error {
	if len(names) == 0 {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	for _, n := range names {
		if _, err := f.WriteAt([]byte(n.name), n.at); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}
