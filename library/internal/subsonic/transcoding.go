package subsonic

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/transcode"
)

// transcode sends a song through ffmpeg. Nothing goes out before ffmpeg
// produced its first bytes, so a file it cannot read is still an error
// the app can read rather than an empty song.
func (s *Server) transcode(ctx context.Context, r *request, song *store.Song, d transcode.Decision) (*Response, error) {
	path := ondisk.Path(song.LibraryPath, song.Path)
	if _, err := os.Stat(path); err != nil {
		return nil, fail(ErrNotFound, "the file is not there")
	}
	offset := max(r.intOr("timeOffset", 0), 0)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.ffmpeg, transcode.Args(path, d, offset)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// Stopped and reaped however the answer ends: an app that hangs up,
	// or a song sent whole, ends ffmpeg too.
	defer func() {
		cancel()
		cmd.Wait()
	}()
	first := make([]byte, 32*1024)
	n, err := io.ReadAtLeast(out, first, 1)
	if n == 0 {
		cmd.Wait()
		s.log.Warn("transcoding failed", "song", song.ID, "format", d.Format.Name, "err", err, "ffmpeg", stderr.String())
		return nil, fail(ErrGeneric, "transcoding failed")
	}
	h := r.w.Header()
	h.Set("Content-Type", d.Format.ContentType)
	// A transcode cannot be entered in the middle: seeking is timeOffset.
	h.Set("Accept-Ranges", "none")
	if r.boolOr("estimateContentLength", false) {
		if length := transcode.EstimatedLength(d, song.Duration, offset); length > 0 {
			h.Set("Content-Length", strconv.FormatInt(length, 10))
		}
	}
	if r.Method == "HEAD" {
		return nil, errAnswered
	}
	if _, err := r.w.Write(first[:n]); err == nil {
		if _, err := io.Copy(r.w, out); err != nil && !errors.Is(err, context.Canceled) {
			s.log.Debug("transcode cut short", "song", song.ID, "err", err)
		}
	}
	return nil, errAnswered
}
