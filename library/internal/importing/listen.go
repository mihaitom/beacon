package importing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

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

// sameSong: known is false while that is still being found out.
func (j *Job) sameSong(ctx context.Context, listen bool, a, b store.DuplicateCandidate) (same, known bool) {
	if duplicates.SameLength(a, b) {
		return true, true
	}
	if j.copies == nil {
		return false, true
	}
	return j.answer(ctx, listen, "same\x00"+stamp(a)+"\x00"+stamp(b), func(ctx context.Context) (bool, error) {
		return j.copies.SameAudio(ctx, a, b), nil
	})
}

// damaged: s does not play as long as it says; other is how long the same
// song is in another file.
func (j *Job) damaged(ctx context.Context, listen bool, s store.DuplicateCandidate, other float64) (damaged, known bool) {
	return j.answer(ctx, listen, "damaged\x00"+stamp(s)+fmt.Sprint("\x00", other), func(ctx context.Context) (bool, error) {
		return damagedFile(ctx, ondisk.Path(s.LibraryPath, s.Path), s.Suffix, s.Duration, other)
	})
}

type question struct {
	key string
	ask func(context.Context) (bool, error)
}

func (j *Job) answer(ctx context.Context, now bool, key string, ask func(context.Context) (bool, error)) (yes, known bool) {
	j.mu.Lock()
	yes, known = j.answers[key]
	if !known && !now && !j.asked[key] {
		j.asked[key] = true
		j.questions = append(j.questions, question{key, ask})
		wake(j.listenNow)
	}
	j.mu.Unlock()
	if known || !now {
		return yes, known
	}
	return j.settleQuestion(ctx, question{key, ask}), true
}

func (j *Job) settleQuestion(ctx context.Context, q question) bool {
	yes, err := q.ask(ctx)
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		// Nothing is said against a file for that.
		j.log.Info("a file could not be listened to", "err", err)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.asked, q.key)
	j.answers[q.key] = yes
	return yes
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

// The rate is enough to count by.
const (
	listenRate  = 8000
	bytesPerSec = listenRate * 4
)

// damagedFile decodes a whole file and compares with the length it names.
func damagedFile(ctx context.Context, path, suffix string, duration, other float64) (bool, error) {
	if tagwrite.Broken(path) {
		return true, nil // it plays to its end, but the end is noise
	}
	cmd := exec.CommandContext(ctx, loudness.FFmpeg(), loudness.DecodeArgs(path, listenRate, 1)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	unix.Setpriority(unix.PRIO_PROCESS, cmd.Process.Pid, 10)
	n, _ := io.Copy(io.Discard, out)
	err = cmd.Wait()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return false, err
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
