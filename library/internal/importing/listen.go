package importing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/loudness"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// What only the sound says: whether two songs of other lengths are one, and
// whether a file still plays to its end. It takes seconds a file, so the page
// gets it later than the rest; an answer holds as long as the files are the
// same.

func naturals(n ...int) string { return fmt.Sprint(n) }

func stamp(s store.DuplicateCandidate) string {
	return fmt.Sprint(s.ID, "\x00", s.LibraryPath, "\x00", s.Path, "\x00", s.Mtime, "\x00", s.Size)
}

// ErrUnheard: a file could not be read or decoded for reasons that say
// nothing about it, a share that dropped out for one.
var ErrUnheard = errors.New("a file could not be listened to")

// sameSong: known is false while that is still being found out. An error,
// with listen only, is a file that cannot be read now.
func (j *Job) sameSong(ctx context.Context, listen bool, a, b store.DuplicateCandidate) (same, known bool, err error) {
	if duplicates.SameLength(a, b) {
		return true, true, nil
	}
	if j.copies == nil {
		return false, true, nil
	}
	same, known, err = j.answer(ctx, listen, "same\x00"+stamp(a)+"\x00"+stamp(b), func(ctx context.Context) (bool, error) {
		same, err := j.copies.SameAudio(ctx, a, b)
		if err != nil {
			err = fmt.Errorf("%w: %w", ErrUnheard, err)
		}
		return same, err
	})
	if !listen {
		err = nil // asked again soon
	}
	return same, known, err
}

// damaged: s does not play as long as it says; other is how long the same
// song is in another file. An error: that could not be found out.
func (j *Job) damaged(ctx context.Context, listen bool, s store.DuplicateCandidate, other float64) (damaged, known bool, err error) {
	return j.answer(ctx, listen, "damaged\x00"+stamp(s)+fmt.Sprint("\x00", other), func(ctx context.Context) (bool, error) {
		return damagedFile(ctx, ondisk.Path(s.LibraryPath, s.Path), s.Suffix, s.Duration, other)
	})
}

type question struct {
	key string
	ask func(context.Context) (bool, error)
}

// failure is a question without an answer, asked again after listenAgain.
type failure struct {
	err error
	at  time.Time
}

const listenAgain = time.Minute

func (j *Job) answer(ctx context.Context, now bool, key string, ask func(context.Context) (bool, error)) (yes, known bool, err error) {
	j.mu.Lock()
	yes, known = j.answers[key]
	if !known && !now {
		if f, failed := j.unheard[key]; failed && j.now().Sub(f.at) < listenAgain {
			err = f.err
		} else if !j.asked[key] {
			j.asked[key] = true
			j.questions = append(j.questions, question{key, ask})
			wake(j.listenNow)
		}
	}
	j.mu.Unlock()
	if known || !now {
		return yes, known, err
	}
	yes, err = j.settleQuestion(ctx, question{key, ask})
	return yes, err == nil, err
}

func (j *Job) settleQuestion(ctx context.Context, q question) (bool, error) {
	yes, err := q.ask(ctx)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.asked, q.key)
	if err != nil {
		j.log.Info("a file could not be listened to", "err", err)
		j.unheard[q.key] = failure{err, j.now()}
		return false, err
	}
	delete(j.unheard, q.key)
	j.answers[q.key] = yes
	return yes, nil
}

func (j *Job) runListening(ctx context.Context) {
	for ctx.Err() == nil {
		if j.listenNext(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-j.listenNow:
		}
	}
}

func (j *Job) listenNext(ctx context.Context) bool {
	j.mu.Lock()
	if len(j.questions) == 0 {
		j.mu.Unlock()
		return false
	}
	q := j.questions[0]
	j.questions = j.questions[1:]
	j.mu.Unlock()
	j.settleQuestion(ctx, q)
	return true
}

// ffmpeg's words for a format it was built without.
var noDecoder = regexp.MustCompile(`(?i)decoder .*not found|unknown decoder`)

// ffmpegWorks: it decodes a second of silence. One that cannot, built
// without what this needs or out of memory, says nothing about a song.
func ffmpegWorks(ctx context.Context) bool {
	const size = 2 * listenRate
	wav := binary.LittleEndian.AppendUint32([]byte("RIFF"), 36+size)
	wav = append(wav, "WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00"...)
	wav = binary.LittleEndian.AppendUint32(wav, listenRate)
	wav = binary.LittleEndian.AppendUint32(wav, size)
	wav = append(wav, "\x02\x00\x10\x00data"...)
	wav = binary.LittleEndian.AppendUint32(wav, size)
	cmd := exec.CommandContext(ctx, loudness.FFmpeg(), loudness.DecodeArgs("pipe:0", listenRate, 1)...)
	cmd.Stdin = bytes.NewReader(append(wav, make([]byte, size)...))
	out, err := cmd.Output()
	return err == nil && len(out) > 0
}

// The rate is enough to count by.
const (
	listenRate  = 8000
	bytesPerSec = listenRate * 4
)

// damagedFile decodes a whole file and compares with the length it names. A
// file is only called damaged when it can be read and comes out so twice.
func damagedFile(ctx context.Context, path, suffix string, duration, other float64) (bool, error) {
	if tagwrite.Broken(path) {
		return true, nil // it plays to its end, but the end is noise
	}
	damaged, err := playsShort(ctx, path, suffix, duration, other)
	if err != nil || !damaged {
		return false, err
	}
	if err := ondisk.ReadWhole(ctx, path); err != nil {
		return false, fmt.Errorf("%w: %w", ErrUnheard, err)
	}
	return playsShort(ctx, path, suffix, duration, other)
}

func playsShort(ctx context.Context, path, suffix string, duration, other float64) (bool, error) {
	cmd := exec.CommandContext(ctx, loudness.FFmpeg(), loudness.DecodeArgs(path, listenRate, 1)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("%w: %w", ErrUnheard, err)
	}
	unix.Setpriority(unix.PRIO_PROCESS, cmd.Process.Pid, 10)
	n, _ := io.Copy(io.Discard, out)
	err = cmd.Wait()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || !exit.Exited()) {
		return false, fmt.Errorf("%w: %w", ErrUnheard, err)
	}
	if n == 0 && (noDecoder.Match(stderr.Bytes()) || !ffmpegWorks(ctx)) {
		return false, fmt.Errorf("%w: ffmpeg: %s", ErrUnheard, strings.TrimSpace(stderr.String()))
	}
	missing := duration - float64(n)/bytesPerSec
	switch strings.ToLower(suffix) {
	case "flac", "wav", "aiff", "aif", "wv", "ape":
		// The length is exact. Errors alone may be about an old tag at the
		// end, which is no sound.
		return n == 0 || (missing > 0.05 && (stderr.Len() > 0 || missing > 1)), nil
	}
	// Without an index a lossy file's length is an estimate, so the other
	// file has to be longer too.
	return n == 0 || (missing > max(2, duration/50) && other-float64(n)/bytesPerSec > 2), nil
}
