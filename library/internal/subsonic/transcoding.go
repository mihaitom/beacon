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
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/transcode"
)

// Where sending a song failed before anything went out.
var (
	errNotThere        = errors.New("the file is not there")
	errTranscodeFailed = errors.New("transcoding failed")
	errTooManyAtOnce   = errors.New("too many songs transcoded at once for this account")
)

// maxTranscodes is how many ffmpegs one account runs at once: a few
// devices playing and an app caching ahead, not one account taking every
// core of the server from the others.
const maxTranscodes = 8

// transcodes counts the ffmpegs running per account.
type transcodes struct {
	mu      sync.Mutex
	running map[string]int
}

// start takes one of the account's places, false when it has none left;
// done gives it back.
func (t *transcodes) start(userID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running[userID] >= maxTranscodes {
		return false
	}
	if t.running == nil {
		t.running = map[string]int{}
	}
	t.running[userID]++
	return true
}

func (t *transcodes) done(userID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running[userID]--; t.running[userID] <= 0 {
		delete(t.running, userID)
	}
}

// streamError is stream's answer to them: a Subsonic error.
func streamError(err error) error {
	switch {
	case errors.Is(err, errNotThere):
		return fail(ErrNotFound, err.Error())
	case errors.Is(err, errTranscodeFailed), errors.Is(err, errTooManyAtOnce):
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
	if !s.transcodes.start(r.user.ID) {
		return errTooManyAtOnce
	}
	defer s.transcodes.done(r.user.ID)
	var length int64
	if r.boolOr("estimateContentLength", false) {
		d.Constant = true
		length = transcode.EstimatedLength(d, song.Duration, offset)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.ffmpeg, transcode.Args(path, d, offset)...)
	stderr := &capped{max: 4 << 10}
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Stopped and reaped once, however the answer ends: an app that hangs
	// up, or a song sent whole, ends ffmpeg too.
	finish := sync.OnceValue(func() error {
		cancel()
		return cmd.Wait()
	})
	defer finish()
	// A file ffmpeg hangs on (a share that stopped answering) ends the
	// request rather than holding it until the app gives up.
	stall := time.AfterFunc(s.firstByteTimeout, cancel)
	first := make([]byte, 32*1024)
	n, err := io.ReadAtLeast(out, first, 1)
	stalled := !stall.Stop()
	if n == 0 {
		finish()
		s.log.Warn("transcoding failed", "song", song.ID, "format", d.Format.Name, "stalled", stalled,
			"err", err, "ffmpeg", stderr.String())
		return errTranscodeFailed
	}
	h := r.w.Header()
	h.Set("Content-Type", d.Format.ContentType)
	// A transcode cannot be entered in the middle: seeking is timeOffset.
	h.Set("Accept-Ranges", "none")
	if length > 0 {
		h.Set("Content-Length", strconv.FormatInt(length, 10))
	}
	if r.Method == "HEAD" {
		return errAnswered
	}
	body := io.MultiReader(bytes.NewReader(first[:n]), out)
	if length > 0 {
		cut, err := sendExactly(r.w, body, length)
		if cut > 0 {
			s.log.Warn("transcode longer than its estimate, end cut off", "song", song.ID, "format", d.Format.Name, "bytes", cut)
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			s.log.Debug("transcode cut short", "song", song.ID, "err", err)
		}
		return errAnswered
	}
	if _, err := io.Copy(r.w, body); err != nil && !errors.Is(err, context.Canceled) {
		s.log.Debug("transcode cut short", "song", song.ID, "err", err)
	}
	return errAnswered
}

// sendExactly sends length bytes of body. net/http sends no more than
// the Content-Length told and breaks the answer off at a byte more, so a
// transcode is made to fit its estimate: zeros after a shorter one, which
// every decoder skips past the last frame, and a longer one cut, saying
// by how much.
func sendExactly(w io.Writer, body io.Reader, length int64) (cut int64, err error) {
	sent, err := io.Copy(w, io.LimitReader(body, length))
	if err != nil {
		return 0, err
	}
	if sent < length {
		_, err = io.Copy(w, io.LimitReader(zeros{}, length-sent))
		return 0, err
	}
	cut, _ = io.Copy(io.Discard, body)
	return cut, nil
}

// firstByteTimeout is how long ffmpeg may take to its first bytes. It
// starts from the file's beginning or an offset, which takes it well
// under a second even over a network share.
const firstByteTimeout = 15 * time.Second

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// capped keeps the first max bytes written to it: ffmpeg's error output,
// for the log.
type capped struct {
	bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// The transcoding extension: getTranscodeDecision matches the app's
// profiles against the file and hands out a ticket, signed and bound to
// the account, the song and the file as it is; getTranscodeStream sends
// what the ticket says. Navidrome's 48 hours.
const ticketLife = 48 * time.Hour

const ticketPurpose = "transcode"

type ticket struct {
	// Purpose keeps a signature made for something else from passing.
	Purpose    string `json:"p"`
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
	t.Purpose = ticketPurpose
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
	if json.Unmarshal(payload, &t) != nil || t.Purpose != ticketPurpose {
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
	if err := transcode.Validate(client); err != nil {
		return nil, fail(ErrGeneric, "the client info: "+err.Error())
	}
	appMax := 0
	if r.login != nil && !r.login.ForBeacon {
		appMax = r.login.StreamMaxKbps
	}
	choice := transcode.Choose(client, transcode.Source{
		Suffix: song.Suffix, Kbps: song.BitRate, SampleRate: song.SampleRate,
		BitDepth: song.BitDepth, Channels: song.Channels, Codec: oggCodec(song),
	}, appMax)
	out := &TranscodeDecision{
		CanDirectPlay: choice.DirectPlay, CanTranscode: choice.Transcode != nil,
		TranscodeReason: choice.Reasons, ErrorReason: choice.Error,
		SourceStream: streamDetails(choice.Source),
	}
	t := ticket{User: r.user.ID, Song: song.ID, Size: song.Size, Expires: s.timeNow().Add(ticketLife).Unix()}
	if choice.Transcode != nil {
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

// oggCodec looks into an Ogg file for Opus, which the suffix does not
// tell from Vorbis: its first page carries the codec's header. "" for
// any other file, or one that cannot be read.
func oggCodec(song *store.Song) string {
	if suffix := strings.ToLower(song.Suffix); suffix != "ogg" && suffix != "oga" {
		return ""
	}
	f, err := os.Open(ondisk.Path(song.LibraryPath, song.Path))
	if err != nil {
		return ""
	}
	defer f.Close()
	head := make([]byte, 64)
	n, _ := io.ReadFull(f, head)
	switch {
	case bytes.Contains(head[:n], []byte("OpusHead")):
		return "opus"
	case bytes.Contains(head[:n], []byte("\x01vorbis")):
		return "vorbis"
	}
	return ""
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
		s.log.Warn("transcode stream failed", "song", r.str("mediaId"), "err", err)
		return refuse(http.StatusInternalServerError, "the stream failed")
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
	case err == nil, errors.Is(err, errAnswered):
		return nil, errAnswered
	case errors.Is(err, errNotThere):
		return refuse(http.StatusNotFound, err.Error())
	case errors.Is(err, errTranscodeFailed):
		return refuse(http.StatusInternalServerError, err.Error())
	case errors.Is(err, errTooManyAtOnce):
		return refuse(http.StatusTooManyRequests, err.Error())
	}
	s.log.Warn("transcode stream failed", "song", song.ID, "err", err)
	return refuse(http.StatusInternalServerError, "the stream failed")
}
