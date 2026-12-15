package takein

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/mihaitom/beacon/library/internal/playreport"
)

// The routes connect answers the library with (connect/routes/library_take_in.py).
const (
	SongPath  = "/library-take-in/song"
	CoverPath = "/library-take-in/cover"
)

// Connect fetches from connect, which asks the linked server with the
// account's login there.
type Connect struct {
	URL, Token string
	// No timeout of its own: a large file takes its time. The job gives a
	// download up when it stalls, through the context.
	Client *http.Client
}

// NewConnect is a Fetcher for connect at address.
func NewConnect(address, token string) *Connect {
	return &Connect{URL: strings.TrimRight(address, "/"), Token: token, Client: &http.Client{}}
}

// Song is the song's original file.
func (c *Connect) Song(ctx context.Context, username, server, ref string) (File, error) {
	return c.get(ctx, SongPath, username, server, ref)
}

// Cover is the picture behind a cover id, as large as the server has it.
func (c *Connect) Cover(ctx context.Context, username, server, coverArt string) (File, error) {
	return c.get(ctx, CoverPath, username, server, coverArt)
}

func (c *Connect) get(ctx context.Context, route, username, server, id string) (File, error) {
	q := url.Values{"user": {username}, "server": {server}, "id": {id}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+route+"?"+q.Encode(), nil)
	if err != nil {
		return File{}, err
	}
	req.Header.Set(playreport.TokenHeader, c.Token)
	resp, err := c.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return File{}, ctx.Err()
		}
		return File{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if resp.StatusCode == http.StatusOK {
		return File{Body: resp.Body, Length: resp.ContentLength, Type: resp.Header.Get("Content-Type")}, nil
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusForbidden:
		return File{}, &Refusal{Why: WhyRefused}
	case http.StatusNotFound:
		// Also connect without the route or the server not linked (any more).
		return File{}, &Refusal{Why: WhyNotFound}
	case http.StatusServiceUnavailable:
		// connect starting, or nginx in front of it while it restarts.
		return File{}, fmt.Errorf("%w: %s", ErrUnreachable, resp.Status)
	}
	return File{}, fmt.Errorf("connect answered %s", resp.Status)
}
