package subsonic

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/transcode"
)

// Where sending a song failed before anything went out.
var (
	errNotThere        = errors.New("the file is not there")
	errTranscodeFailed = errors.New("transcoding failed")
)

// streamError is stream's answer to them: a Subsonic error.
func streamError(err error) error {
	switch {
	case errors.Is(err, errNotThere):
		return fail(ErrNotFound, err.Error())
	case errors.Is(err, errTranscodeFailed):
		return fail(ErrGeneric, err.Error())
	}
	return err
}

// transcode sends a song through ffmpeg from offset seconds on:
// errAnswered once it went out. Nothing goes out before ffmpeg produced
// its first bytes, so a file it cannot read is still an error the app can
// read rather than an empty song.
func (s *Server) transcode(ctx context.Context, r *request, song *store.Song, d transcode.Decision, offset int) error {
	path := ondisk.Path(song.LibraryPath, song.Path)
	if _, err := os.Stat(path); err != nil {
		return errNotThere
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.ffmpeg, transcode.Args(path, d, offset)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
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
		return errTranscodeFailed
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
		return errAnswered
	}
	if _, err := r.w.Write(first[:n]); err == nil {
		if _, err := io.Copy(r.w, out); err != nil && !errors.Is(err, context.Canceled) {
			s.log.Debug("transcode cut short", "song", song.ID, "err", err)
		}
	}
	return errAnswered
}

// The transcoding extension: getTranscodeDecision matches the app's
// profiles against the file and hands out a ticket, signed and bound to
// the account, the song and the file as it is; getTranscodeStream sends
// what the ticket says. Navidrome's 48 hours.
const ticketLife = 48 * time.Hour

type ticket struct {
	User       string `json:"u"`
	Song       string `json:"s"`
	Size       int64  `json:"z"`
	Format     string `json:"f,omitempty"` // "" for the file
	Kbps       int    `json:"k,omitempty"`
	Channels   int    `json:"c,omitempty"`
	SampleRate int    `json:"r,omitempty"`
	Expires    int64  `json:"e"`
}

func (s *Server) issue(t ticket) (string, error) {
	payload, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	sig, err := s.store.Sign(payload)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(sig), nil
}

// redeem reads a ticket, nil for one the library did not sign.
func (s *Server) redeem(value string) *ticket {
	enc := base64.RawURLEncoding
	p, sig, ok := strings.Cut(value, ".")
	payload, err1 := enc.DecodeString(p)
	mac, err2 := enc.DecodeString(sig)
	if !ok || err1 != nil || err2 != nil || !s.store.Signed(payload, mac) {
		return nil
	}
	var t ticket
	if json.Unmarshal(payload, &t) != nil {
		return nil
	}
	return &t
}

func (s *Server) getTranscodeDecision(ctx context.Context, r *request) (*Response, error) {
	// The app's profiles come as the body, so only POST, as Navidrome.
	if r.Method != http.MethodPost {
		r.w.Header().Set("Allow", http.MethodPost)
		http.Error(r.w, "getTranscodeDecision takes POST", http.StatusMethodNotAllowed)
		return nil, errAnswered
	}
	song, err := s.transcodedSong(ctx, r)
	if err != nil {
		return nil, err
	}
	var client transcode.ClientInfo
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&client); err != nil {
		return nil, fail(ErrGeneric, "the client info is not valid JSON")
	}
	appMax := 0
	if r.login != nil {
		appMax = r.login.StreamMaxKbps
	}
	choice := transcode.Choose(client, transcode.Source{
		Suffix: song.Suffix, Kbps: song.BitRate, SampleRate: song.SampleRate,
		BitDepth: song.BitDepth, Channels: song.Channels,
	}, appMax)
	out := &TranscodeDecision{
		CanDirectPlay: choice.DirectPlay, CanTranscode: choice.Transcode != nil,
		TranscodeReason: choice.Reasons, ErrorReason: choice.Error,
		SourceStream: streamDetails(choice.Source),
	}
	t := ticket{User: r.user.ID, Song: song.ID, Size: song.Size, Expires: s.timeNow().Add(ticketLife).Unix()}
	if !choice.DirectPlay && choice.Transcode != nil {
		d := choice.Transcode
		t.Format, t.Kbps, t.Channels, t.SampleRate = d.Format.Name, d.Kbps, d.Channels, d.SampleRate
	}
	if choice.Transcode != nil {
		out.TranscodeStream = streamDetails(choice.Target)
	}
	if choice.DirectPlay || choice.Transcode != nil {
		if out.TranscodeParams, err = s.issue(t); err != nil {
			return nil, err
		}
	}
	resp := s.envelope()
	resp.TranscodeDecision = out
	return resp, nil
}

// transcodedSong is the song a transcoding request names: songs only, the
// library has no podcasts.
func (s *Server) transcodedSong(ctx context.Context, r *request) (*store.Song, error) {
	id, err := r.required("mediaId")
	if err != nil {
		return nil, err
	}
	kind, err := r.required("mediaType")
	if err != nil {
		return nil, err
	}
	if kind != "song" {
		return nil, fail(ErrNotFound, "only songs are transcoded")
	}
	return s.store.Song(ctx, id, r.libs)
}

func streamDetails(st transcode.Stream) *StreamDetails {
	return &StreamDetails{
		Protocol: st.Protocol, Container: st.Container, Codec: st.Codec, AudioChannels: st.Channels,
		AudioBitrate: st.Bitrate, AudioSamplerate: st.SampleRate, AudioBitdepth: st.BitDepth,
	}
}

// getTranscodeStream answers with HTTP statuses, as the extension asks:
// the stream is no Subsonic response.
func (s *Server) getTranscodeStream(ctx context.Context, r *request) (*Response, error) {
	refuse := func(status int, msg string) (*Response, error) {
		http.Error(r.w, msg, status)
		return nil, errAnswered
	}
	t := s.redeem(r.str("transcodeParams"))
	switch {
	case r.str("mediaId") == "" || r.str("mediaType") == "" || r.str("transcodeParams") == "":
		return refuse(http.StatusBadRequest, "mediaId, mediaType and transcodeParams are required")
	case t == nil || t.User != r.user.ID || t.Song != r.str("mediaId"):
		return refuse(http.StatusBadRequest, "transcodeParams are not valid here")
	case s.timeNow().Unix() > t.Expires:
		return refuse(http.StatusGone, "transcodeParams expired: ask getTranscodeDecision again")
	}
	song, err := s.transcodedSong(ctx, r)
	if errors.Is(err, store.ErrNotFound) || errors.As(err, new(*apiError)) {
		return refuse(http.StatusNotFound, "no such song")
	}
	if err != nil {
		return nil, err
	}
	// The file changed since the decision: what was decided may not fit it.
	if song.Size != t.Size {
		return refuse(http.StatusGone, "the file changed: ask getTranscodeDecision again")
	}
	if t.Format == "" {
		err = s.serveFile(r, song, false)
	} else {
		d := transcode.Decision{Format: transcode.Formats[t.Format], Kbps: t.Kbps, Channels: t.Channels, SampleRate: t.SampleRate}
		err = s.transcode(ctx, r, song, d, max(r.intOr("offset", 0), 0))
	}
	switch {
	case errors.Is(err, errNotThere):
		return refuse(http.StatusNotFound, err.Error())
	case errors.Is(err, errTranscodeFailed):
		return refuse(http.StatusInternalServerError, err.Error())
	}
	return nil, err
}
