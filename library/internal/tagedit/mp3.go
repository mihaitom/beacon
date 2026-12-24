package tagedit

import (
	"io"
	"os"
	"slices"
	"strings"
)

// TagLib keeps an MP3's ID3v1 tag, made for the save if there is none, like
// its ID3v2 one. That has the year and the track as numbers and one comment:
// a year or track TagLib finds no number in ("0000", a record's "A1") is
// lost with any save, and of several comments the first is there twice.
// Several comments or lyrics also lose their languages, in one TXXX frame.
// And of a comment that itself has several values only the first is left.
var mp3Lost = []string{"DATE", "TRACKNUMBER", "COMMENT", "LYRICS"}

// inLanguages are those of them with a language, and their frames.
var inLanguages = map[string]string{"COMMENT": "COMM", "LYRICS": "USLT"}

func (f id3Frame) lostKey() string {
	switch f.id {
	case "TDRC":
		return "DATE"
	case "TRCK":
		return "TRACKNUMBER"
	}
	texts := f.texts()
	if len(texts) == 0 {
		return ""
	}
	name := decodeID3(f.content[0], texts[0])
	for key, id := range inLanguages {
		// With another description it is a tag of its own.
		if f.id == id && name == "" || (f.id == id || f.id == "TXXX") && strings.EqualFold(name, key) {
			return key
		}
	}
	return ""
}

func atRisk(key string, values []string) bool {
	if inLanguages[key] != "" {
		return len(values) > 1
	}
	return len(values) > 0 && !strings.ContainsAny(leadingDigits(values[0]), "123456789")
}

func leadingDigits(s string) string {
	s = strings.TrimSpace(s)
	return s[:len(s)-len(strings.TrimLeft(s, "0123456789"))]
}

// restoreMP3 puts into the written copy what TagLib lost of after, the tags
// it was to have. Comments and lyrics nobody changed are taken from the
// original, with their languages.
func restoreMP3(path, original string, after map[string][]string, changed []string) error {
	put := map[string][]id3Frame{}
	for _, key := range mp3Lost {
		if atRisk(key, after[key]) {
			put[key] = mp3Frames(key, after[key])
		}
	}
	_, were, err := leadingFrames(original)
	if err != nil {
		return err
	}
	// Beside such a comment TagLib may lose others too: all are put back.
	several := slices.ContainsFunc(were, id3Frame.several)
	if len(put) == 0 && !several {
		return nil
	}
	unchanged := func(f id3Frame) bool {
		key := f.languageKey()
		return key != "" && !slices.Contains(changed, key)
	}
	for key := range inLanguages {
		if put[key] == nil || slices.Contains(changed, key) {
			continue
		}
		frames := slices.DeleteFunc(slices.Clone(were), func(f id3Frame) bool { return f.lostKey() != key })
		// None, if they come from an APE tag.
		if len(frames) > 0 {
			put[key] = frames
		}
	}
	size, frames, err := leadingFrames(path)
	if err != nil {
		return err
	}
	frames = slices.DeleteFunc(frames, func(f id3Frame) bool { return put[f.lostKey()] != nil })
	for _, key := range mp3Lost {
		frames = append(frames, put[key]...)
	}
	if several {
		frames = slices.DeleteFunc(frames, unchanged)
		frames = append(frames, slices.DeleteFunc(were, func(f id3Frame) bool { return !unchanged(f) })...)
	}
	return replaceID3(path, size, frames)
}

// languageKey is the tag TagLib makes of a frame with a comment or lyrics,
// "" for any other frame.
func (f id3Frame) languageKey() string {
	texts := f.texts()
	if len(texts) == 0 {
		return ""
	}
	name := asciiUpper(decodeID3(f.content[0], texts[0]))
	for key, id := range inLanguages {
		switch {
		case f.id == id && name == "":
			return key
		case f.id == id && name != key:
			return key + ":" + name
		case (f.id == id || f.id == "TXXX") && (name == key || strings.HasPrefix(name, key+":")):
			return name
		}
	}
	return ""
}

func mp3Frames(key string, values []string) []id3Frame {
	const utf8 = "\x03"
	text := func(id string) []id3Frame {
		return []id3Frame{{id, []byte(utf8 + strings.Join(values, "\x00"))}}
	}
	switch key {
	case "DATE":
		return text("TDRC")
	case "TRACKNUMBER":
		return text("TRCK")
	}
	var out []id3Frame
	for _, v := range values {
		out = append(out, id3Frame{inLanguages[key], []byte(utf8 + "XXX\x00" + v)})
	}
	return out
}

// leadingFrames are the frames of the tag at the start of a file, and how
// long the tag is, 0 without one.
func leadingFrames(path string) (int, []id3Frame, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	h := make([]byte, 10)
	if _, err := io.ReadFull(f, h); err != nil || string(h[:3]) != "ID3" {
		return 0, nil, nil
	}
	size, ok := syncsafe(h[6:])
	if !ok {
		return 0, nil, unsupported("a broken ID3 header")
	}
	tag := append(h, make([]byte, size)...)
	if _, err := io.ReadFull(f, tag[10:]); err != nil {
		return 0, nil, unsupported("an ID3 tag longer than the file")
	}
	_, frames, err := framesOf(tag)
	return len(tag), frames, err
}

const mp3Padding = 1024

// replaceID3 writes the frames as the tag of a copy, over the first old
// bytes. What follows moves only if they do not fit.
func replaceID3(path string, old int, frames []id3Frame) error {
	tag := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0}
	sized := func(b []byte, n int) {
		for i := 3; i >= 0; i-- {
			b[i], n = byte(n&0x7F), n>>7
		}
	}
	for _, f := range frames {
		at := len(tag)
		tag = append(append(append(tag, f.id...), 0, 0, 0, 0, 0, 0), f.content...)
		sized(tag[at+4:at+8], len(f.content))
	}
	if len(tag) <= old {
		tag = append(tag, make([]byte, old-len(tag))...)
	} else {
		tag = append(tag, make([]byte, mp3Padding)...)
	}
	if len(tag) >= 1<<28 {
		return unsupported("an ID3 tag of that size")
	}
	sized(tag[6:10], len(tag)-10)

	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err = shift(f, int64(old), int64(len(tag)-old)); err == nil {
		_, err = f.WriteAt(tag, 0)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// shift moves everything behind from by bytes towards the end.
func shift(f *os.File, from, by int64) error {
	if by == 0 {
		return nil
	}
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	for end := fi.Size(); end > from; {
		n := min(int64(len(buf)), end-from)
		end -= n
		if _, err := f.ReadAt(buf[:n], end); err != nil {
			return err
		}
		if _, err := f.WriteAt(buf[:n], end+by); err != nil {
			return err
		}
	}
	return nil
}
