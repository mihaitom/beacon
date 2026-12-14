package subsonic

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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

	// A file the app plays as it is goes out as it is, though it could
	// have been transcoded too.
	both := `{"name": "t", "platform": "t", "directPlayProfiles": [{"containers": ["flac"], "audioCodecs": [], "protocols": ["http"]}],
		"transcodingProfiles": [{"container": "mp3", "audioCodec": "mp3", "protocol": "http"}]}`
	d = decision(e.decide(gain, "song", both))
	if d["canDirectPlay"] != true || d["canTranscode"] != true {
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
