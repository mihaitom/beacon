package subsonic

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/testmusic"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// decide posts the app's profiles to getTranscodeDecision.
func (e *env) decide(id, mediaType, body string) map[string]any {
	e.t.Helper()
	q := auth(owner, ownerPw, "mediaId", id, "mediaType", mediaType)
	resp, err := http.Post(e.srv.URL+"/rest/getTranscodeDecision.view?"+q.Encode(), "application/json", strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		e.t.Fatal(err)
	}
	return out["subsonic-response"]
}

func decision(r map[string]any) map[string]any {
	d, _ := r["transcodeDecision"].(map[string]any)
	return d
}

const (
	playsFlac = `{"name": "t", "platform": "test", "directPlayProfiles": [{"containers": ["flac"], "audioCodecs": ["flac"], "protocols": ["http"]}]}`
	wantsMp3  = `{"name": "t", "platform": "test", "maxTranscodingAudioBitrate": 96000,
		"directPlayProfiles": [{"containers": ["mp3"], "audioCodecs": ["mp3"], "protocols": ["http"]}],
		"transcodingProfiles": [{"container": "mp3", "audioCodec": "mp3", "protocol": "http"}]}`
)

func TestATranscodeDecisionLeadsToItsStream(t *testing.T) {
	e := newEnv(t)
	gain := e.ids["Gain"] // a flac
	original, _ := os.ReadFile(filepath.Join(e.root, "Alpha/First/02.flac"))

	d := decision(e.decide(gain, "song", playsFlac))
	if d["canDirectPlay"] != true || d["canTranscode"] != false || d["transcodeParams"] == "" || d["transcodeStream"] != nil {
		t.Fatalf("flac for a flac player: %v", d)
	}
	if src := d["sourceStream"].(map[string]any); src["codec"] != "flac" || src["container"] != "flac" || src["protocol"] != "http" {
		t.Errorf("source %v", src)
	}
	resp, body := e.get("getTranscodeStream", auth(owner, ownerPw, "mediaId", gain, "mediaType", "song", "transcodeParams", d["transcodeParams"].(string)))
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, original) {
		t.Errorf("direct play: %d, %d bytes", resp.StatusCode, len(body))
	}

	d = decision(e.decide(gain, "song", wantsMp3))
	reasons, _ := d["transcodeReason"].([]any)
	if d["canDirectPlay"] != false || d["canTranscode"] != true || len(reasons) != 1 || reasons[0] != "ContainerNotSupported" {
		t.Fatalf("mp3 for an mp3 player: %v", d)
	}
	if target := d["transcodeStream"].(map[string]any); target["codec"] != "mp3" || target["audioBitrate"] != float64(96000) {
		t.Errorf("target %v", target)
	}
	params := d["transcodeParams"].(string)
	resp, body = e.get("getTranscodeStream", auth(owner, ownerPw, "mediaId", gain, "mediaType", "song", "transcodeParams", params))
	if resp.Header.Get("Content-Type") != "audio/mpeg" || len(body) < 2 || !(bytes.HasPrefix(body, []byte("ID3")) || body[0] == 0xff) {
		t.Errorf("transcode: %s, starts %x", resp.Header.Get("Content-Type"), body[:min(len(body), 4)])
	}
	// An offset leaves out the start.
	_, later := e.get("getTranscodeStream", auth(owner, ownerPw, "mediaId", gain, "mediaType", "song", "transcodeParams", params, "offset", "1"))
	if len(later) == 0 || len(later) >= len(body) {
		t.Errorf("from 1 s: %d bytes, from the start %d", len(later), len(body))
	}

	// A file the app plays as it is goes out as it is, and no transcode
	// is offered beside it, as Navidrome answers.
	both := `{"name": "t", "platform": "t", "directPlayProfiles": [{"containers": ["flac"], "audioCodecs": [], "protocols": ["http"]}],
		"transcodingProfiles": [{"container": "mp3", "audioCodec": "mp3", "protocol": "http"}]}`
	d = decision(e.decide(gain, "song", both))
	if d["canDirectPlay"] != true || d["canTranscode"] != false || d["transcodeStream"] != nil {
		t.Fatalf("either: %v", d)
	}
	if _, body := e.get("getTranscodeStream", auth(owner, ownerPw, "mediaId", gain, "mediaType", "song", "transcodeParams", d["transcodeParams"].(string))); !bytes.Equal(body, original) {
		t.Error("either: not the file")
	}

	// Nothing that fits: no ticket.
	d = decision(e.decide(gain, "song", `{"name": "t", "platform": "t"}`))
	if d["canDirectPlay"] != false || d["canTranscode"] != false || d["transcodeParams"] != nil || d["errorReason"] == "" {
		t.Errorf("nothing fits: %v", d)
	}
}

func TestATranscodeDecisionNeedsAPostAndASong(t *testing.T) {
	e := newEnv(t)
	gain := e.ids["Gain"]
	if resp, _ := e.get("getTranscodeDecision", auth(owner, ownerPw, "mediaId", gain, "mediaType", "song")); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", resp.StatusCode)
	}
	if r := e.decide(gain, "song", "not json"); errorCode(r) != ErrGeneric {
		t.Errorf("not JSON: %v", r)
	}
	if r := e.decide(gain, "podcast", playsFlac); errorCode(r) != ErrNotFound {
		t.Errorf("a podcast: %v", r)
	}
	if r := e.decide("nothing", "song", playsFlac); errorCode(r) != ErrNotFound {
		t.Errorf("no such song: %v", r)
	}
	if !strings.Contains(e.rawBody("getOpenSubsonicExtensions", auth(owner, ownerPw)), `"transcoding"`) {
		t.Error("the extension is not announced")
	}
}

func (e *env) rawBody(method string, params url.Values) string {
	_, body := e.get(method, params)
	return string(body)
}

func TestATranscodeStreamTakesOnlyItsOwnTicket(t *testing.T) {
	e := newEnv(t)
	gain, opening := e.ids["Gain"], e.ids["Opening"]
	params := decision(e.decide(gain, "song", wantsMp3))["transcodeParams"].(string)
	stream := func(as url.Values, extra ...string) int {
		for i := 0; i+1 < len(extra); i += 2 {
			as.Set(extra[i], extra[i+1])
		}
		resp, _ := e.get("getTranscodeStream", as)
		return resp.StatusCode
	}
	owned := func(extra ...string) int {
		base := []string{"mediaId", gain, "mediaType", "song", "transcodeParams", params}
		return stream(auth(owner, ownerPw), append(base, extra...)...)
	}
	if code := owned("transcodeParams", ""); code != http.StatusBadRequest {
		t.Errorf("no ticket: %d", code)
	}
	if code := owned("transcodeParams", params[:len(params)-2]+"AA"); code != http.StatusBadRequest {
		t.Errorf("a tampered ticket: %d", code)
	}
	if code := owned("mediaId", opening); code != http.StatusBadRequest {
		t.Errorf("another song's: %d", code)
	}
	e.asOther("ping")
	if code := stream(auth(other, e.otherPw), "mediaId", gain, "mediaType", "song", "transcodeParams", params); code != http.StatusBadRequest {
		t.Errorf("another account's: %d", code)
	}
	if code := owned("mediaType", "podcast"); code != http.StatusNotFound {
		t.Errorf("a podcast: %d", code)
	}

	e.api.timeNow = func() time.Time { return time.Now().Add(ticketLife + time.Minute) }
	if code := owned(); code != http.StatusGone {
		t.Errorf("an expired ticket: %d", code)
	}
	e.api.timeNow = time.Now

	// The file changed since the decision.
	file := filepath.Join(e.root, "Alpha/First/02.flac")
	if _, err := e.store.DB().ExecContext(context.Background(), `UPDATE song SET size = size + 1 WHERE id = ?`, gain); err != nil {
		t.Fatal(err)
	}
	if code := owned(); code != http.StatusGone {
		t.Errorf("a changed file: %d", code)
	}
	if _, err := e.store.DB().ExecContext(context.Background(), `UPDATE song SET size = size - 1 WHERE id = ?`, gain); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if code := owned(); code != http.StatusNotFound {
		t.Errorf("a file gone: %d", code)
	}
}

func TestAnEstimatedLengthIsTheLengthSent(t *testing.T) {
	e := newEnv(t)
	gain := e.ids["Gain"]
	for _, format := range []string{"opus", "mp3", "aac"} {
		resp, body := e.get("stream", auth(owner, ownerPw, "id", gain, "format", format, "maxBitRate", "64", "estimateContentLength", "true"))
		told, _ := strconv.Atoi(resp.Header.Get("Content-Length"))
		if resp.StatusCode != http.StatusOK || told == 0 || len(body) != told {
			t.Errorf("%s: %d, told %d, sent %d", format, resp.StatusCode, told, len(body))
			continue
		}
		// And it still plays: ffmpeg reads it to the end.
		cmd := exec.Command("ffmpeg", "-v", "error", "-i", "pipe:0", "-f", "null", "-")
		cmd.Stdin = bytes.NewReader(body)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s does not decode: %v %s", format, err, out)
		}
	}
}

// ffmpeg refuses 7.1 as AAC, more than 7.1 as FLAC and many a layout as Opus
// before its first byte.
func TestSurroundIsBroughtDownToWhatTheFormatTakes(t *testing.T) {
	surround := func(root, name, layout string) {
		file := filepath.Join(root, name)
		out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "anullsrc=channel_layout="+layout+":sample_rate=48000",
			"-t", "1", "-metadata", "title="+layout, "-c:a", "pcm_s16le", file).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", layout, err, out)
		}
	}
	e := newEnvWith(t, func(t *testing.T, root string) {
		defaultMusic(t, root)
		surround(root, "a.wav", "7.1")
		surround(root, "b.wav", "7.1.4")
		surround(root, "c.wav", "5.1(side)")
		surround(root, "d.wav", "4.0")
		surround(root, "e.wav", "2.1")
	})
	songs := map[string]string{}
	rows, err := e.store.DB().Query(`SELECT path, id FROM song WHERE channels > 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var path, id string
		if err := rows.Scan(&path, &id); err != nil {
			t.Fatal(err)
		}
		songs[path] = id
	}
	if len(songs) != 5 {
		t.Fatalf("songs with more than two channels: %v", songs)
	}
	channels := func(format string, body []byte) string {
		file := filepath.Join(t.TempDir(), "out."+format)
		if err := os.WriteFile(file, body, 0o644); err != nil {
			t.Fatal(err)
		}
		out, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=channels", "-of", "csv=p=0", file).CombinedOutput()
		return strings.TrimSpace(string(out))
	}
	for _, c := range []struct{ path, format, want string }{{"a.wav", "aac", "6"}, {"b.wav", "aac", "6"}, {"b.wav", "flac", "8"},
		{"a.wav", "opus", "8"}, {"b.wav", "opus", "8"}, {"c.wav", "opus", "6"}, {"d.wav", "opus", "4"}, {"e.wav", "opus", "3"}} {
		id := songs[c.path]
		_, body := e.get("stream", auth(owner, ownerPw, "id", id, "format", c.format))
		if got := channels(c.format, body); got != c.want {
			t.Errorf("stream %s as %s: %q channels, want %s", c.path, c.format, got, c.want)
		}
		d := decision(e.decide(id, "song", `{"name": "t", "platform": "t", "transcodingProfiles": [{"container": "`+c.format+`", "audioCodec": "`+c.format+`", "protocol": "http"}]}`))
		params, _ := d["transcodeParams"].(string)
		_, body = e.get("getTranscodeStream", auth(owner, ownerPw, "mediaId", id, "mediaType", "song", "transcodeParams", params))
		if got := channels(c.format, body); got != c.want {
			t.Errorf("getTranscodeStream %s as %s: %q channels, want %s", c.path, c.format, got, c.want)
		}
	}
}

func TestATranscodeThatCannotStartOrHangsIsAnError(t *testing.T) {
	e := newEnv(t)
	gain := e.ids["Gain"]
	params := decision(e.decide(gain, "song", wantsMp3))["transcodeParams"].(string)
	stream := func() int {
		resp, _ := e.get("getTranscodeStream", auth(owner, ownerPw, "mediaId", gain, "mediaType", "song", "transcodeParams", params))
		return resp.StatusCode
	}
	e.api.ffmpeg = filepath.Join(t.TempDir(), "no-ffmpeg")
	if code := stream(); code != http.StatusInternalServerError {
		t.Errorf("no ffmpeg: %d", code)
	}
	hang := filepath.Join(t.TempDir(), "hang")
	if err := os.WriteFile(hang, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.api.ffmpeg, e.api.firstByteTimeout = hang, 200*time.Millisecond
	started := time.Now()
	if code := stream(); code != http.StatusInternalServerError || time.Since(started) > 10*time.Second {
		t.Errorf("a hanging ffmpeg: %d after %v", code, time.Since(started))
	}
	if r := e.call("stream", auth(owner, ownerPw, "id", gain, "format", "mp3")); errorCode(r) != ErrGeneric {
		t.Errorf("stream with a hanging ffmpeg: %v", r)
	}
}

func TestOpusInAnOggFileIsRecognised(t *testing.T) {
	testmusic.Require(t)
	dir := t.TempDir()
	opus := testmusic.Write(t, dir, "a.opus", nil)
	data, _ := os.ReadFile(opus)
	os.WriteFile(filepath.Join(dir, "b.ogg"), data, 0o644)
	testmusic.Write(t, dir, "c.ogg", nil)
	for name, want := range map[string]string{"b.ogg": "opus", "c.ogg": "vorbis", "a.opus": ""} {
		if got := oggCodec(&store.Song{LibraryPath: dir, Path: name, Suffix: strings.TrimPrefix(filepath.Ext(name), ".")}); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestATranscodeDecisionRefusesUnknownLimitations(t *testing.T) {
	e := newEnv(t)
	body := `{"name": "t", "platform": "t", "codecProfiles": [{"type": "AudioCodec", "name": "mp3",
		"limitations": [{"name": "audioLoudness", "comparison": "Equals", "values": ["1"], "required": true}]}]}`
	if r := e.decide(e.ids["Gain"], "song", body); errorCode(r) != ErrGeneric {
		t.Errorf("%v", r)
	}
}

func TestATranscodeIsMadeToFitItsLength(t *testing.T) {
	var out bytes.Buffer
	if cut, err := sendExactly(&out, strings.NewReader("abc"), 5); err != nil || cut != 0 || out.String() != "abc\x00\x00" {
		t.Errorf("shorter: %q, cut %d, %v", out.String(), cut, err)
	}
	out.Reset()
	if cut, err := sendExactly(&out, strings.NewReader("abcdefg"), 5); err != nil || cut != 2 || out.String() != "abcde" {
		t.Errorf("longer: %q, cut %d, %v", out.String(), cut, err)
	}
}

func TestAnEstimatedLengthAsksForAConstantBitRate(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	wrapper := filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\necho \"$@\" >> " + args + "\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e.api.ffmpeg = wrapper
	gain := e.ids["Gain"]
	e.get("stream", auth(owner, ownerPw, "id", gain, "format", "opus"))
	e.get("stream", auth(owner, ownerPw, "id", gain, "format", "opus", "estimateContentLength", "true"))
	got, _ := os.ReadFile(args)
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 || strings.Contains(lines[0], "-vbr off") || !strings.Contains(lines[1], "-vbr off") {
		t.Errorf("ffmpeg ran with %q", lines)
	}
}

func TestATicketSignedForSomethingElseIsRefused(t *testing.T) {
	e := newEnv(t)
	gain := e.ids["Gain"]
	u, _ := e.store.UserByName(context.Background(), owner)
	var size int64
	e.store.DB().QueryRow(`SELECT size FROM song WHERE id = ?`, gain).Scan(&size)
	payload, _ := json.Marshal(map[string]any{"u": u.ID, "s": gain, "z": size, "e": time.Now().Add(time.Hour).Unix()})
	sig, err := e.store.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	other := base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)
	resp, _ := e.get("getTranscodeStream", auth(owner, ownerPw, "mediaId", gain, "mediaType", "song", "transcodeParams", other))
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("%d", resp.StatusCode)
	}
}

func TestAPairedBeaconIsNeverHeldToAnAppsBitRate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u, _ := e.store.UserByName(ctx, owner)
	_, secret, err := e.store.CreateBeaconKeyPassword(ctx, u.ID, "Beacon key: desk")
	if err != nil {
		t.Fatal(err)
	}
	// Set as a migration from before the mark could have left it.
	if _, err := e.store.DB().Exec(`UPDATE app_password SET stream_format = 'opus', stream_max_kbps = 64 WHERE for_beacon`); err != nil {
		t.Fatal(err)
	}
	gain := e.ids["Gain"]
	if resp, _ := e.get("stream", auth(owner, secret, "id", gain)); resp.Header.Get("Content-Type") != "audio/flac" {
		t.Errorf("stream: %s", resp.Header.Get("Content-Type"))
	}
	q := auth(owner, secret, "mediaId", gain, "mediaType", "song")
	resp, err := http.Post(e.srv.URL+"/rest/getTranscodeDecision?"+q.Encode(), "application/json", strings.NewReader(playsFlac))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if d := decision(out["subsonic-response"]); d["canDirectPlay"] != true {
		t.Errorf("decision: %v", d)
	}
}
