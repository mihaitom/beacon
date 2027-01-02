// Package onlinelyrics asks connect for the lyrics Beacon shows for a song,
// so other apps get the same: a match picked by hand, or what the lyrics
// services have, with the listener's timing correction.
package onlinelyrics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// Path is connect's route.
const Path = "/library-lyrics"

// An app waits for this answer. connect finishes the lookup anyway, so the
// next time the lyrics are there.
const timeout = 20 * time.Second

// Client asks connect.
type Client struct {
	URL, Token string
	HTTP       *http.Client
}

// New asks the connect at connectURL.
func New(connectURL, token string) *Client {
	return &Client{URL: strings.TrimRight(connectURL, "/"), Token: token, HTTP: &http.Client{Timeout: timeout}}
}

// Found is connect's answer.
type Found struct {
	// Lyrics is nil where the file's own are to be shown, or none.
	Lyrics *tags.Lyrics
	// Later is the account's timing correction in milliseconds, for the
	// file's own lyrics too.
	Later int64
	// Hidden is a song the account wants no lyrics for, not even the file's.
	Hidden bool
}

type question struct {
	Username string   `json:"username"`
	SongID   string   `json:"song_id"`
	Title    string   `json:"title"`
	Artist   string   `json:"artist"`
	Album    string   `json:"album"`
	Duration float64  `json:"duration"`
	ISRC     []string `json:"isrc"`
	InFile   bool     `json:"in_file"`
}

type answer struct {
	Synced bool    `json:"synced"`
	Offset float64 `json:"offset"`
	Hidden bool    `json:"hidden"`
	Lines  []struct {
		Time float64 `json:"time"`
		Text string  `json:"text"`
	} `json:"lines"`
}

// Lyrics is what username sees in Beacon for the song; inFile says the file
// has lyrics of its own, which only a match picked by hand replaces.
func (c *Client) Lyrics(ctx context.Context, username string, song *store.Song, inFile bool) (Found, error) {
	// Rounded as Beacon gets it, so connect knows the song it was asked for
	// there.
	body, err := json.Marshal(question{Username: username, SongID: song.ID, Title: song.Title, Artist: song.Artist,
		Album: song.Album, Duration: math.Round(song.Duration), ISRC: append([]string{}, song.ISRC...), InFile: inFile})
	if err != nil {
		return Found{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+Path, bytes.NewReader(body))
	if err != nil {
		return Found{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Library-Token", c.Token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Found{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Found{}, fmt.Errorf("connect answered %d", resp.StatusCode)
	}
	var a answer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&a); err != nil {
		return Found{}, err
	}
	found := Found{Later: millis(a.Offset), Hidden: a.Hidden}
	if len(a.Lines) == 0 {
		return found, nil
	}
	found.Lyrics = &tags.Lyrics{Lang: tags.UnknownLang, Synced: a.Synced}
	for _, line := range a.Lines {
		l := tags.LyricLine{Value: line.Text}
		if a.Synced {
			start := millis(line.Time)
			l.Start = &start
		}
		found.Lyrics.Lines = append(found.Lyrics.Lines, l)
	}
	return found, nil
}

func millis(seconds float64) int64 { return int64(math.Round(seconds * 1000)) }
