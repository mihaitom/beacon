package tempo

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Stretch is how much of a song is analysed: the middle of it, where the
// beat is, not the intro or the fade.
const Stretch = 120.0

// window is the (start, length) analysed of a song lasting duration
// seconds; length 0 means all of it, for a song of unknown length.
func window(duration float64) (start, length float64) {
	if duration <= Stretch {
		return 0, 0
	}
	return (duration - Stretch) / 2, Stretch
}

// DecodeArgs are the arguments that decode a stretch for measuring:
// mono, Rate, 32-bit float. build/ffmpeg/required-components has to name
// what they use.
func DecodeArgs(path string, start, length float64) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if length > 0 {
		// Before -i: ffmpeg seeks in the file rather than decoding its
		// way there.
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 3, 64),
			"-t", strconv.FormatFloat(length, 'f', 3, 64))
	}
	return append(args, "-i", path, "-vn", "-ac", "1", "-ar", strconv.Itoa(Rate),
		"-f", "f32le", "pipe:1")
}

// MeasureFile decodes the middle of a file with ffmpeg and measures its
// tempo. ok is false when it has none to be sure of, as for Measure.
func MeasureFile(ctx context.Context, ffmpeg, path string, duration float64) (r Result, ok bool, err error) {
	start, length := window(duration)
	cmd := exec.CommandContext(ctx, ffmpeg, DecodeArgs(path, start, length)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, false, err
	}
	if err := cmd.Start(); err != nil {
		return Result{}, false, err
	}
	// Measuring runs in the background: the decode yields the CPU, and
	// with it the disk (Linux takes I/O priority from niceness), to
	// browsing and casts.
	unix.Setpriority(unix.PRIO_PROCESS, cmd.Process.Pid, 10)
	samples, readErr := readFloats(out)
	if readErr != nil {
		cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return Result{}, false, err
	}
	if readErr != nil {
		return Result{}, false, readErr
	}
	if waitErr != nil {
		return Result{}, false, fmt.Errorf("ffmpeg: %w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	r, ok = Measure(samples)
	return r, ok, nil
}

// readFloats reads all of it: at most Stretch seconds for a song of known
// length (5 MB), the whole song for one without.
func readFloats(r io.Reader) ([]float32, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	out := make([]float32, len(data)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:]))
	}
	return out, nil
}
