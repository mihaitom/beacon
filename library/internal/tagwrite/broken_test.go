package tagwrite

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func wav(form int, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	if form == 0 {
		form = 4 + len(body)
	}
	b := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(form))
	return append(append(b, "WAVE"...), body...)
}

func riffPart(id string, n int, data []byte) []byte {
	return append(binary.LittleEndian.AppendUint32([]byte(id), uint32(n)), data...)
}

func TestBroken(t *testing.T) {
	audio := bytes.Repeat([]byte{1, 2, 3, 4}, 300)
	zeros := make([]byte, 100_000)
	jpeg := bytes.Repeat([]byte{0xC4, 0x93, 0xCD, 0x75, 0x7E}, 60)
	format := riffPart("fmt ", 16, make([]byte, 16))
	data := riffPart("data", len(audio), audio)
	list := riffPart("LIST", 4, []byte("INFO"))
	whole := len(format) + len(data) + 4
	for name, c := range map[string]struct {
		file   []byte
		broken bool
	}{
		"in order":                   {wav(0, format, data, list), false},
		"a picture after the audio":  {wav(0, format, data, jpeg), true},
		"zeros, then a picture":      {wav(0, format, data, zeros, jpeg), true},
		"audio past the form":        {wav(400, format, data, jpeg), true},
		"only the form wrong":        {wav(400, format, data, list), false},
		"form wrong, then zeros":     {wav(400, format, data, zeros), false},
		"form wrong, a bare tag":     {wav(400, format, data, []byte("ID3\x03\x00\x00\x00\x00\x00\x00")), false},
		"padded with zeros":          {wav(0, format, data, zeros), false},
		"more after the form":        {wav(whole, format, data, jpeg), false},
		"a bare ID3 tag":             {wav(0, format, data, []byte("ID3\x03\x00\x00\x00\x00\x00\x00")), false},
		"a form without the headers": {wav(len(audio), format, data, list), false},
		"a form never updated":       {wav(400, format, data), false},
		"no lengths, as from a pipe": {wav(0xFFFFFFFF, format, riffPart("data", 0xFFFFFFFF, audio)), false},
		"a length of nothing":        {wav(4, format, data), false},
		"an odd chunk, no pad byte":  {wav(0, format, riffPart("data", 5, audio[:5]), list), false},
		"an odd chunk, padded":       {wav(0, format, riffPart("data", 5, audio[:6]), list), false},
		"cut short":                  {wav(0, format, data)[:600], false},
		"no WAV at all":              {jpeg, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "a.wav")
			if err := os.WriteFile(p, c.file, 0o644); err != nil {
				t.Fatal(err)
			}
			if got := Broken(p); got != c.broken {
				t.Errorf("broken: %v", got)
			}
		})
	}
}

func TestABrokenFileIsRefusedAsOne(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.wav")
	file := wav(0, riffPart("fmt ", 16, make([]byte, 16)), riffPart("data", 8, make([]byte, 8)),
		bytes.Repeat([]byte{0xC4, 0x93, 0xCD, 0x75}, 60))
	if err := os.WriteFile(p, file, 0o644); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	_, err := Write(t.Context(), nil, p, Expect{ModTime: fi.ModTime(), Size: fi.Size()}, []Field{{Key: BPM, Value: "100"}}, Options{})
	if !errors.Is(err, ErrBroken) || !errors.Is(err, ErrUnsupported) {
		t.Errorf("%v", err)
	}
	if now, _ := os.ReadFile(p); !bytes.Equal(now, file) {
		t.Error("it was written to")
	}
}
