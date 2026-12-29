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
	// The most its encoder takes: a higher bit rate fails ffmpeg, more
	// channels or a higher rate it brings down itself. 0 for no limit.
	MaxKbps, MaxChannels, MaxSampleRate int
	codec                               string
	muxer                               string
	// suffixes are the files already in this format.
	suffixes []string
	// overhead is what its container adds above the bit rate at a constant
	// rate, with room to spare: measured over 60 s of a tone and of noise,
	// mp3 0.05 %, opus 0.8-1.0 %, aac 0.7-1.9 %.
	overhead float64
}

// Formats are the formats, by the name an app asks for, Navidrome's
// defaults among them.
var Formats = map[string]Format{
	"mp3": {Name: "mp3", ContentType: "audio/mpeg", DefaultKbps: 192, MaxKbps: 320, MaxChannels: 2, MaxSampleRate: 48000,
		codec: "libmp3lame", muxer: "mp3", suffixes: []string{"mp3"}, overhead: 0.01},
	// Opus is 48 kHz whatever goes in.
	"opus": {Name: "opus", ContentType: "audio/ogg", DefaultKbps: 128, MaxKbps: 510, MaxChannels: 8, MaxSampleRate: 48000,
		codec: "libopus", muxer: "ogg", suffixes: []string{"opus"}, overhead: 0.05},
	// ADTS, the stream's framing, has no way to say 7.1.
	"aac": {Name: "aac", ContentType: "audio/aac", DefaultKbps: 256, MaxKbps: 512, MaxChannels: 6, MaxSampleRate: 96000,
		codec: "aac", muxer: "adts", suffixes: []string{"aac"}, overhead: 0.05},
	"flac": {Name: "flac", ContentType: "audio/flac", MaxChannels: 8, codec: "flac", muxer: "flac", suffixes: []string{"flac"}},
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
	Suffix   string
	Kbps     int
	Channels int // 0 for unknown
}

// Decision is the file (Raw) or a transcode to Format at Kbps (0 for a
// lossless one).
type Decision struct {
	Raw    bool
	Format Format
	Kbps   int
	// Channels and SampleRate are what a transcode is brought to; 0 keeps
	// the file's.
	Channels, SampleRate int
	// Constant asks for a constant bit rate, for a length told ahead.
	Constant bool
}

// fit brings a bit rate, channels and sample rate (0 for unknown) within
// what the format's encoder takes.
func (f Format) fit(kbps, channels, rate int) (int, int, int) {
	if f.MaxKbps > 0 && kbps > f.MaxKbps {
		kbps = f.MaxKbps
	}
	if f.MaxChannels > 0 && channels > f.MaxChannels {
		channels = f.MaxChannels
	}
	if f.MaxSampleRate > 0 && rate > f.MaxSampleRate {
		// 88.2 and 176.4 kHz stay in the 44.1 family, the rest go to the most.
		if rate%44100 == 0 {
			rate = f.MaxSampleRate / 44100 * 44100
		} else {
			rate = f.MaxSampleRate
		}
	}
	return kbps, channels, rate
}

// Decide is Navidrome's order: raw is the file; else the format asked
// for, the app's, or with only a bit rate the default; the lower of the
// two bit rates, sent at that rate; and a target the file already meets is the file. No
// format and no limit is always the file: AudioMuse saves what stream
// sends under the song's suffix. A format the library cannot make, or a
// lossless one asked to keep a bit rate, falls back to the default, as in
// Navidrome 0.65.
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
	if !ok || (f.DefaultKbps == 0 && limit > 0) {
		f = Formats[DefaultFormat]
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
	// A lossless target keeps no bit rate.
	if f.DefaultKbps == 0 {
		kbps = 0
	}
	kbps, channels, _ := f.fit(kbps, q.Channels, 0)
	return Decision{Format: f, Kbps: kbps, Channels: f.bringTo(channels, q.Channels)}
}

// opusLayouts are the speaker layouts libopus takes, by their number of
// channels. It refuses every other one, 5.1 with side speakers among them,
// before its first byte.
var opusLayouts = []string{"mono", "stereo", "3.0", "quad", "5.0", "5.1", "6.1", "7.1"}

// bringTo is what a Decision's Channels are for a file of so many: 0 where
// it can stay as it is.
func (f Format) bringTo(channels, have int) int {
	if channels == have && (f.Name != "opus" || channels <= 2) {
		return 0
	}
	return channels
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
	// mp3 is constant at a set bit rate already; the aac encoder has no
	// constant mode and stays within the overhead allowed for it.
	if d.Constant && d.Format.Name == "opus" {
		args = append(args, "-vbr", "off")
	}
	switch {
	case d.Format.Name == "opus" && d.Channels > 0 && d.Channels <= len(opusLayouts):
		// Not -ac: its layout for 3 or 4 channels is one libopus refuses.
		args = append(args, "-af", "aformat=channel_layouts="+opusLayouts[d.Channels-1])
	case d.Format.Name == "opus":
		// How many the file has is not known: the closest layout.
		args = append(args, "-af", "aformat=channel_layouts="+strings.Join(opusLayouts, "|"))
	case d.Channels > 0:
		args = append(args, "-ac", strconv.Itoa(d.Channels))
	}
	if d.SampleRate > 0 {
		args = append(args, "-ar", strconv.Itoa(d.SampleRate))
	}
	return append(args, "-f", d.Format.muxer, "-")
}

// EstimatedLength is a transcode's length in bytes, for an app that asks
// for one (estimateContentLength): its bit rate over what is left of the
// song, with the container's overhead and room for the headers on top, so
// a constant transcode (d.Constant) fits in. 0 when there is no telling,
// as for a lossless one.
func EstimatedLength(d Decision, duration float64, offset int) int64 {
	left := duration - float64(offset)
	if d.Kbps == 0 || left <= 0 {
		return 0
	}
	return int64(left*float64(d.Kbps)*1000/8*(1+d.Format.overhead)) + estimateHeadroom
}

// estimateHeadroom is room for a container's headers, which a short song
// would otherwise not have.
const estimateHeadroom = 16 << 10
