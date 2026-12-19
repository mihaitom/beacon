package loudness

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Track is one song's measurement.
type Track struct {
	LUFS     float64
	Gain     float64 // dB, against ReferenceLUFS
	Peak     float64 // true peak, 1 at full scale
	Blocks   []float64
	Measured bool // false for a song too short or silent to have a loudness
}

// Album is an album's gain over all its songs' blocks, and its loudest
// song's peak.
type Album struct {
	LUFS     float64
	Gain     float64
	Peak     float64
	Measured bool
}

// FFmpeg is the ffmpeg to decode with: FFMPEG_PATH, as connect reads it,
// or the one on PATH.
func FFmpeg() string {
	if p := os.Getenv("FFMPEG_PATH"); p != "" {
		return p
	}
	return "ffmpeg"
}

// DecodeArgs are the arguments that decode a file for measuring: mono as
// mono, since ffmpeg's upmix to stereo lowers each side by 3 dB, anything
// else as stereo; 32-bit float, so a lossy file's samples above full
// scale arrive as they are. build/ffmpeg/required-components has to name
// what they use.
func DecodeArgs(path string, rate, channels int) []string {
	return []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-i", path,
		"-vn", "-ac", strconv.Itoa(channels), "-ar", strconv.Itoa(rate),
		"-f", "f32le", "pipe:1",
	}
}

// MeasureRate is the rate a file with the given sample rate is decoded at:
// its own, so nothing is resampled, unless it has none worth trusting or a
// DSD file's megahertz.
func MeasureRate(sampleRate int) int {
	if sampleRate >= 8000 && sampleRate <= 384000 {
		return sampleRate
	}
	return 48000
}

// MeasureFile decodes a file with ffmpeg and measures it. sampleRate and
// channels are the file's, as its tags report them.
func MeasureFile(ctx context.Context, ffmpeg, path string, sampleRate, channels int) (Track, error) {
	rate := MeasureRate(sampleRate)
	if channels != 1 {
		channels = 2
	}
	cmd := exec.CommandContext(ctx, ffmpeg, DecodeArgs(path, rate, channels)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Track{}, err
	}
	if err := cmd.Start(); err != nil {
		return Track{}, err
	}
	// Measuring runs in the background: the decode yields the CPU, and
	// with it the disk (Linux takes I/O priority from niceness), to
	// browsing and casts.
	unix.Setpriority(unix.PRIO_PROCESS, cmd.Process.Pid, 10)
	meter := NewMeter(rate, channels)
	readErr := feed(meter, out, channels)
	if readErr != nil {
		cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return Track{}, err
	}
	if readErr != nil {
		return Track{}, readErr
	}
	if waitErr != nil {
		return Track{}, fmt.Errorf("ffmpeg: %w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	return result(meter), nil
}

func result(m *Meter) Track {
	t := Track{Peak: m.TruePeak(), Blocks: m.Blocks()}
	t.LUFS, t.Measured = Integrated(t.Blocks)
	if t.Measured {
		t.Gain = Gain(t.LUFS)
	}
	return t
}

func feed(m *Meter, r io.Reader, channels int) error {
	br := bufio.NewReaderSize(r, 1<<16)
	raw := make([]byte, 1<<16)
	samples := make([]float32, len(raw)/4)
	var carry int
	for {
		n, err := br.Read(raw[carry:])
		n += carry
		// Whole frames only: a read ends wherever it ends, a frame or a
		// sample cut in half included, and the rest waits for the next.
		whole := n - n%(4*channels)
		for i := range whole / 4 {
			samples[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
		}
		m.Feed(samples[:whole/4])
		carry = copy(raw, raw[whole:n])
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// MeasureAlbum puts an album's measured songs together: gated over all of
// their blocks at once, as if the album were one song, so a quiet
// interlude does not pull it down.
func MeasureAlbum(tracks []Track) Album {
	var blocks []float64
	var a Album
	for _, t := range tracks {
		blocks = append(blocks, t.Blocks...)
		a.Peak = math.Max(a.Peak, t.Peak)
	}
	a.LUFS, a.Measured = Integrated(blocks)
	if a.Measured {
		a.Gain = Gain(a.LUFS)
	}
	return a
}
