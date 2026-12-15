// Package scrobbling sends each account's plays to the services it chose:
// ListenBrainz, or another service with ListenBrainz's API, such as Maloja
// (at /apis/listenbrainz) or Koito. Every play waits in the database until
// its service took it (docs/plans/own-library.md, "Scrobbling and play
// history"); what is playing now is said once, without a second try, as
// Navidrome does.
package scrobbling

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// ListenBrainzURL is ListenBrainz's API root.
const ListenBrainzURL = "https://api.listenbrainz.org"

// NewHTTP is the connection a Client sends with. An account may name any
// address, a Maloja in the house included, so the server sends where an
// account says; it does not follow a redirect elsewhere, never asks a
// link-local address, where a cloud host answers with its own secrets, and
// never this machine, where connect, the library itself and whatever
// shares the host's network answer.
func NewHTTP() *http.Client {
	return newHTTP(refuseLocal)
}

func newHTTP(control func(network, address string, c syscall.RawConn) error) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: control}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = dialer.DialContext
	transport.Proxy = nil
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

var errLocal = errors.New("link-local addresses and this machine are not asked")

// refuseLocal checks the address actually dialled, after the name was
// looked up, so a name that resolves there is refused too. 0.0.0.0 and ::
// reach this machine as well, and so do its own addresses in the network:
// connect listens on all of them. The rest of the network is allowed, a
// Maloja on another machine at home.
func refuseLocal(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsLoopback() ||
		ip.IsUnspecified() || slices.ContainsFunc(metadata, ip.Equal) {
		return errLocal
	}
	own, err := ownAddresses()
	if err != nil {
		return err
	}
	if slices.ContainsFunc(own, ip.Equal) {
		return errLocal
	}
	return nil
}

// ownAddresses are this machine's, asked at every dial: they change with
// the network, and a scrobble is rare.
var ownAddresses = func() ([]net.IP, error) {
	addrs, err := net.InterfaceAddrs()
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			ips = append(ips, n.IP)
		}
	}
	return ips, err
}

var metadata = []net.IP{net.ParseIP("fd00:ec2::254"), net.ParseIP("100.100.100.200")}

// Client speaks ListenBrainz's API to any root.
type Client struct {
	HTTP *http.Client
	// Version is Beacon's, sent as the submission client's.
	Version string
}

// Why a service refused, as the settings word it.
var (
	// ErrToken: the service does not take the token.
	ErrToken = errors.New("token")
	// ErrNotListenBrainz: something answers at the address, but not
	// ListenBrainz's API.
	ErrNotListenBrainz = errors.New("not_listenbrainz")
	// ErrBusy: the service asks to come back later.
	ErrBusy = errors.New("busy")
	// ErrUnreachable: nothing answers at the address.
	ErrUnreachable = errors.New("unreachable")
)

// SendError is a delivery that did not go through.
type SendError struct {
	// Status is the HTTP status; 0 when nothing answered.
	Status int
	Err    error
	// RetryIn is the wait the service asked for, 0 for none.
	RetryIn time.Duration
}

func (e *SendError) Error() string {
	if e.Status == 0 {
		return e.Err.Error()
	}
	return fmt.Sprintf("HTTP %d: %v", e.Status, e.Err)
}

func (e *SendError) Unwrap() error { return e.Err }

// Refused says the service will not take what was sent, however often it
// is sent again: a listen it cannot read, or a batch too large for it.
func (e *SendError) Refused() bool {
	switch e.Status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return true
	}
	return false
}

// Validate asks whose the token is.
func (c *Client) Validate(ctx context.Context, root, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, root+"/1/validate-token", nil)
	if err != nil {
		return "", ErrUnreachable
	}
	req.Header.Set("Authorization", "Token "+token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", ErrUnreachable
	}
	defer resp.Body.Close()
	var answer struct {
		Valid    *bool  `json:"valid"`
		UserName string `json:"user_name"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&answer)
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", ErrToken
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		return "", ErrBusy
	case resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusGatewayTimeout:
		// A proxy in front of a service that is down.
		return "", ErrUnreachable
	case resp.StatusCode == http.StatusOK && decodeErr != nil:
		// Not JSON: ListenBrainz now answers anonymous GETs with a page
		// that verifies a browser (seen 2026-12-14, even for this one).
		// Its POSTs still answer, so the token is checked by submitting.
		return "", c.validateBySubmitting(ctx, root, token)
	case resp.StatusCode != http.StatusOK || answer.Valid == nil:
		return "", ErrNotListenBrainz
	case !*answer.Valid:
		return "", ErrToken
	}
	return answer.UserName, nil
}

// validateBySubmitting submits nothing: the service checks the token
// before it reads what came, so ListenBrainz's own answer to the empty
// submission, "ok" or a complaint about it that is not about the token,
// means the token passed. A bare status is not enough: a page that
// answers every POST is no ListenBrainz. Whose token it is stays unknown.
func (c *Client) validateBySubmitting(ctx context.Context, root, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, root+"/1/submit-listens",
		strings.NewReader(`{"listen_type": "import", "payload": []}`))
	if err != nil {
		return ErrUnreachable
	}
	req.Header.Set("Authorization", "Token "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return ErrUnreachable
	}
	defer resp.Body.Close()
	var answer struct {
		Status string `json:"status"`
		Code   int    `json:"code"`
		Error  string `json:"error"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&answer)
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrToken
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		return ErrBusy
	case decodeErr != nil:
		return ErrNotListenBrainz
	case resp.StatusCode == http.StatusOK && answer.Status == "ok":
		return nil
	case resp.StatusCode == http.StatusBadRequest && answer.Code == http.StatusBadRequest && answer.Error != "":
		if about := strings.ToLower(answer.Error); strings.Contains(about, "token") || strings.Contains(about, "auth") {
			return ErrToken
		}
		return nil
	}
	return ErrNotListenBrainz
}

type listenType string

const (
	single     listenType = "single"
	importMany listenType = "import"
	playingNow listenType = "playing_now"
)

type submission struct {
	ListenType listenType `json:"listen_type"`
	Payload    []listen   `json:"payload"`
}

type listen struct {
	ListenedAt    int64         `json:"listened_at,omitempty"`
	TrackMetadata trackMetadata `json:"track_metadata"`
}

type trackMetadata struct {
	ArtistName     string         `json:"artist_name"`
	TrackName      string         `json:"track_name"`
	ReleaseName    string         `json:"release_name,omitempty"`
	AdditionalInfo additionalInfo `json:"additional_info"`
}

// additionalInfo is what Navidrome sends: the ids let ListenBrainz link
// the listen to MusicBrainz without guessing by name.
type additionalInfo struct {
	MediaPlayer             string   `json:"media_player"`
	SubmissionClient        string   `json:"submission_client"`
	SubmissionClientVersion string   `json:"submission_client_version,omitempty"`
	TrackNumber             int      `json:"tracknumber,omitempty"`
	ArtistNames             []string `json:"artist_names,omitempty"`
	ArtistMBIDs             []string `json:"artist_mbids,omitempty"`
	RecordingMBID           string   `json:"recording_mbid,omitempty"`
	ReleaseMBID             string   `json:"release_mbid,omitempty"`
	ReleaseGroupMBID        string   `json:"release_group_mbid,omitempty"`
	DurationMs              int      `json:"duration_ms,omitempty"`
}

func (c *Client) listen(l store.ScrobbleListen) listen {
	out := listen{TrackMetadata: trackMetadata{
		ArtistName: l.Artist, TrackName: l.Title, ReleaseName: l.Album,
		AdditionalInfo: additionalInfo{
			MediaPlayer: "Beacon", SubmissionClient: "Beacon", SubmissionClientVersion: c.Version,
			TrackNumber: l.Track, ArtistNames: l.ArtistNames, ArtistMBIDs: l.ArtistMBIDs,
			RecordingMBID: l.RecordingMBID, ReleaseMBID: l.ReleaseMBID, ReleaseGroupMBID: l.ReleaseGroupMBID,
			DurationMs: int(l.Duration * 1000),
		},
	}}
	if l.PlayedAt != 0 {
		out.ListenedAt = l.PlayedAt / 1000
	}
	return out
}

// Submit sends plays, or with now set, the one playing now.
func (c *Client) Submit(ctx context.Context, root, token string, listens []store.ScrobbleListen, now bool) error {
	kind := importMany
	switch {
	case now:
		kind = playingNow
	case len(listens) == 1:
		kind = single
	}
	sub := submission{ListenType: kind}
	for _, l := range listens {
		sub.Payload = append(sub.Payload, c.listen(l))
	}
	body, err := json.Marshal(sub)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, root+"/1/submit-listens", bytes.NewReader(body))
	if err != nil {
		return &SendError{Err: ErrUnreachable}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Token "+token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return &SendError{Err: fmt.Errorf("%w: %v", ErrUnreachable, err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var answer struct {
		Error string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&answer)
	e := &SendError{Status: resp.StatusCode, Err: errors.New(strings.TrimSpace(answer.Error))}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		e.Err = ErrToken
	case http.StatusNotFound:
		e.Err = ErrNotListenBrainz
	case http.StatusTooManyRequests:
		// ListenBrainz says when, in X-RateLimit-Reset-In.
		if s, err := strconv.Atoi(resp.Header.Get("X-RateLimit-Reset-In")); err == nil && s > 0 {
			e.RetryIn = time.Duration(s) * time.Second
		}
	}
	if e.Err.Error() == "" {
		e.Err = errors.New(http.StatusText(resp.StatusCode))
	}
	return e
}
