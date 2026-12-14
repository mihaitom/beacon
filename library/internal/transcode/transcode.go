// Package transcode decides what an app gets from stream, the file or a
// transcode, and runs ffmpeg for the latter (docs/plans/own-library.md,
// "Transcoding for other apps").
package transcode

import (
	"slices"
	"strconv"
	"strings"
)

// Format is a format the library transcodes to. build/ffmpeg/
// required-components names its encoder and muxer.
type Format struct {
	Name        string
	ContentType string
	// DefaultKbps is its bit rate when none is asked for; 0 for lossless.
	DefaultKbps int
	codec       string
	muxer       string
	// suffixes are the files already in this format.
	suffixes []string
}

// Formats are the formats, by the name an app asks for, Navidrome's
// defaults among them.
var Formats = map[string]Format{
	"mp3":  {Name: "mp3", ContentType: "audio/mpeg", DefaultKbps: 192, codec: "libmp3lame", muxer: "mp3", suffixes: []string{"mp3"}},
	"opus": {Name: "opus", ContentType: "audio/ogg", DefaultKbps: 128, codec: "libopus", muxer: "ogg", suffixes: []string{"opus"}},
	"aac":  {Name: "aac", ContentType: "audio/aac", DefaultKbps: 256, codec: "aac", muxer: "adts", suffixes: []string{"aac"}},
	"flac": {Name: "flac", ContentType: "audio/flac", codec: "flac", muxer: "flac", suffixes: []string{"flac"}},
}

// DefaultFormat is what a file is brought down to when only a bit rate
// is asked for, as Navidrome's default downsampling format.
const DefaultFormat = "opus"

// Request is what decides: the app's request and its setting, and the file.
type Request struct {
	Format  string // the request's format, "raw" for the file
	MaxKbps int    // the request's highest bit rate, 0 for none
	// The app's own setting, on its app password.
	AppFormat  string
	AppMaxKbps int
	// The file.
	Suffix string
	Kbps   int
}

// Decision is the file (Raw) or a transcode to Format at Kbps (0 for a
// lossless one).
type Decision struct {
	Raw    bool
	Format Format
	Kbps   int
	// Channels and SampleRate bring a transcode down to them; 0 keeps the
	// file's.
	Channels, SampleRate int
}

// Decide is Navidrome's order: raw is the file; else the format asked
// for, the app's, or with only a bit rate the default; the lower of the
// two bit rates, sent at that rate; and a target the file already meets is the file. No
// format and no limit is always the file: AudioMuse saves what stream
// sends under the song's suffix.
func Decide(q Request) Decision {
	if strings.EqualFold(q.Format, "raw") {
		return Decision{Raw: true}
	}
	limit := lowest(q.MaxKbps, q.AppMaxKbps)
	name := strings.ToLower(q.Format)
	if name == "" {
		name = q.AppFormat
	}
	if name == "" {
		if limit == 0 || q.Kbps <= limit {
			return Decision{Raw: true}
		}
		name = DefaultFormat
	}
	f, ok := Formats[name]
	// A format the library has no encoder for: the file, as Navidrome
	// answers a format it has no transcoding for.
	if !ok {
		return Decision{Raw: true}
	}
	if slices.Contains(f.suffixes, strings.ToLower(q.Suffix)) && (limit == 0 || q.Kbps <= limit) {
		return Decision{Raw: true}
	}
	// The bit rate allowed is the one sent, as in Navidrome; the format's
	// own only without one.
	kbps := f.DefaultKbps
	if limit > 0 {
		kbps = limit
	}
	// A lossless target keeps no bit rate: a limit is for lossy ones.
	if f.DefaultKbps == 0 {
		kbps = 0
	}
	return Decision{Format: f, Kbps: kbps}
}

func lowest(a, b int) int {
	switch {
	case a <= 0:
		return max(b, 0)
	case b <= 0:
		return a
	}
	return min(a, b)
}

// Args are ffmpeg's arguments for a decision: the first audio stream of
// path from offset seconds on, to stdout, without the file's pictures.
func Args(path string, d Decision, offset int) []string {
	args := []string{"-v", "error", "-nostdin"}
	if offset > 0 {
		args = append(args, "-ss", strconv.Itoa(offset))
	}
	args = append(args, "-i", path, "-map", "0:a:0", "-vn", "-c:a", d.Format.codec)
	if d.Kbps > 0 {
		args = append(args, "-b:a", strconv.Itoa(d.Kbps)+"k")
	}
	if d.Channels > 0 {
		args = append(args, "-ac", strconv.Itoa(d.Channels))
	}
	if d.SampleRate > 0 {
		args = append(args, "-ar", strconv.Itoa(d.SampleRate))
	}
	return append(args, "-f", d.Format.muxer, "-")
}

// EstimatedLength is a transcode's length in bytes, for an app that asks
// for one (estimateContentLength): its bit rate over what is left of the
// song. 0 when there is no telling, as for a lossless one.
func EstimatedLength(d Decision, duration float64, offset int) int64 {
	left := duration - float64(offset)
	if d.Kbps == 0 || left <= 0 {
		return 0
	}
	return int64(left * float64(d.Kbps) * 1000 / 8)
}
