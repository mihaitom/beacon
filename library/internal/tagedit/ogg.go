package tagedit

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"io"
)

// ogg hashes a stream's packets, all but the comment. The pages around them
// may be laid out anew and are numbered anew, so what counts of a page is
// the time it says, and at which packet.
func (c *content) ogg(r *io.SectionReader) error {
	br := bufio.NewReaderSize(r, 1<<20)
	packets, times, others := sha256.New(), sha256.New(), sha256.New()
	var serial, seq uint32
	var started, ended bool
	var packet, packetLen uint64
	h := make([]byte, 27)
	for first := true; ; first = false {
		if _, err := io.ReadFull(br, h); err == io.EOF {
			break
		} else if err != nil {
			return unsupported("a broken Ogg file")
		}
		if string(h[:4]) != "OggS" || h[4] != 0 {
			return unsupported("a broken Ogg page")
		}
		segs := make([]byte, h[26])
		if _, err := io.ReadFull(br, segs); err != nil {
			return unsupported("a broken Ogg page")
		}
		n := 0
		for _, s := range segs {
			n += int(s)
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(br, data); err != nil {
			return unsupported("a broken Ogg page")
		}
		sum := binary.LittleEndian.Uint32(h[22:])
		binary.LittleEndian.PutUint32(h[22:], 0)
		if oggCRC(oggCRC(oggCRC(0, h), segs), data) != sum {
			return unsupported("an Ogg page with a wrong checksum")
		}
		num := binary.LittleEndian.Uint32(h[18:])
		if first {
			serial = binary.LittleEndian.Uint32(h[14:])
			if n > 5 && string(data[:5]) == "\x7fFLAC" {
				// TagLib writes one that it cannot read any more.
				return unsupported("FLAC in Ogg")
			}
		}
		if ended || binary.LittleEndian.Uint32(h[14:]) != serial {
			// Another stream, beside this one or after it.
			clear(h[18:26])
			others.Write(h)
			others.Write(segs)
			others.Write(data)
			continue
		}
		if started && num != seq+1 {
			return unsupported("an Ogg file with a page missing")
		}
		started, seq = true, num
		for _, s := range segs {
			if packet != 1 {
				packets.Write(data[:s])
			}
			data = data[s:]
			packetLen += uint64(s)
			if s < 255 {
				if packet != 1 {
					packets.Write(binary.LittleEndian.AppendUint64([]byte{0xA5}, packetLen))
				}
				packet, packetLen = packet+1, 0
			}
		}
		// The header packets are at 0, where they end on a page of their own.
		if granule := binary.LittleEndian.Uint64(h[6:]); granule != 0 && granule != ^uint64(0) {
			times.Write(binary.LittleEndian.AppendUint64(nil, granule))
			times.Write(binary.LittleEndian.AppendUint64(nil, packet))
		}
		ended = h[5]&4 != 0
	}
	if packet < 3 {
		return unsupported("an Ogg file without audio")
	}
	c.sum("the audio", packets)
	c.sum("the audio's timing", times)
	c.sum("another stream", others)
	return nil
}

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

func oggCRC(c uint32, b []byte) uint32 {
	for _, x := range b {
		c = c<<8 ^ oggTable[byte(c>>24)^x]
	}
	return c
}
