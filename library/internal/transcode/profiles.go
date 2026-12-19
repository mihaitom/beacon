package transcode

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ClientInfo is what an app sends getTranscodeDecision: what it plays as
// it is, what it would rather have transcoded to, in order, and limits per
// codec (OpenSubsonic's transcoding extension). Bit rates are in bits per
// second.
type ClientInfo struct {
	Name                       string               `json:"name"`
	Platform                   string               `json:"platform"`
	MaxAudioBitrate            int                  `json:"maxAudioBitrate"`
	MaxTranscodingAudioBitrate int                  `json:"maxTranscodingAudioBitrate"`
	DirectPlayProfiles         []DirectPlayProfile  `json:"directPlayProfiles"`
	TranscodingProfiles        []TranscodingProfile `json:"transcodingProfiles"`
	CodecProfiles              []CodecProfile       `json:"codecProfiles"`
}

type DirectPlayProfile struct {
	Containers       []string `json:"containers"`
	AudioCodecs      []string `json:"audioCodecs"`
	Protocols        []string `json:"protocols"`
	MaxAudioChannels int      `json:"maxAudioChannels"`
}

type TranscodingProfile struct {
	Container        string `json:"container"`
	AudioCodec       string `json:"audioCodec"`
	Protocol         string `json:"protocol"`
	MaxAudioChannels int    `json:"maxAudioChannels"`
}

type CodecProfile struct {
	Type        string       `json:"type"`
	Name        string       `json:"name"`
	Limitations []Limitation `json:"limitations"`
}

type Limitation struct {
	Name       string   `json:"name"`
	Comparison string   `json:"comparison"`
	Values     []string `json:"values"`
	Required   bool     `json:"required"`
}

// Stream is a stream as the app is told of it: the file, or a transcode.
// Bit rate in bits per second; 0 for unknown.
type Stream struct {
	Protocol   string
	Container  string
	Codec      string
	Channels   int
	Bitrate    int
	SampleRate int
	BitDepth   int
}

// Source is the file as the library knows it.
type Source struct {
	Suffix                               string
	Kbps, SampleRate, BitDepth, Channels int
	// Codec, when the caller looked into the file: an .ogg holds Vorbis or
	// Opus, which the suffix does not tell.
	Codec string
}

// Choice is getTranscodeDecision's answer.
type Choice struct {
	DirectPlay bool
	// Transcode is set when a transcoding profile could be met and the
	// file cannot go as it is, as Navidrome decides.
	Transcode *Decision
	// Reasons say per direct play profile why it did not fit, for the
	// app's log.
	Reasons        []string
	Source, Target Stream
	// Error says why neither is possible.
	Error string
}

// Limitation names and comparisons the extension knows.
var (
	limitationNames = []string{"audioChannels", "audioBitrate", "audioProfile", "audioSamplerate", "audioBitdepth"}
	comparisons     = []string{"Equals", "NotEquals", "LessThanEqual", "GreaterThanEqual"}
)

// Validate refuses client info with a limitation the extension does not
// know, as Navidrome does, rather than reading it as no limitation.
func Validate(c ClientInfo) error {
	for _, p := range c.CodecProfiles {
		if !strings.EqualFold(p.Type, "AudioCodec") {
			return fmt.Errorf("unknown codec profile type %q", p.Type)
		}
		for _, l := range p.Limitations {
			if !slices.Contains(limitationNames, l.Name) {
				return fmt.Errorf("unknown limitation %q", l.Name)
			}
			if !slices.Contains(comparisons, l.Comparison) {
				return fmt.Errorf("unknown comparison %q", l.Comparison)
			}
		}
	}
	return nil
}

// SourceStream describes the file: its codec from the suffix, as nothing
// more is stored. An MP4 file with a bit depth is ALAC, one without AAC.
func SourceStream(f Source) Stream {
	suffix := strings.ToLower(f.Suffix)
	codec := map[string]string{
		"mp3": "mp3", "flac": "flac", "ogg": "vorbis", "oga": "vorbis", "opus": "opus",
		"aac": "aac", "wav": "pcm", "aif": "pcm", "aiff": "pcm", "wv": "wavpack",
		"ape": "ape", "dsf": "dsd", "dff": "dsd", "mpc": "musepack", "wma": "wma", "tta": "tta",
	}[suffix]
	if sameContainer(suffix, "mp4") {
		codec = "aac"
		if f.BitDepth > 0 {
			codec = "alac"
		}
	}
	if f.Codec != "" {
		codec = f.Codec
	}
	if codec == "" {
		codec = suffix
	}
	return Stream{Protocol: "http", Container: suffix, Codec: codec, Channels: f.Channels,
		Bitrate: f.Kbps * 1000, SampleRate: f.SampleRate, BitDepth: f.BitDepth}
}

// containerAliases are names apps use for the same container. .alac is an
// MP4 file too.
var containerAliases = [][]string{{"m4a", "mp4", "m4b", "alac"}, {"ogg", "oga"}, {"aac", "adts"}, {"aif", "aiff"}}

func sameContainer(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if a == b {
		return true
	}
	for _, names := range containerAliases {
		if slices.Contains(names, a) && slices.Contains(names, b) {
			return true
		}
	}
	return false
}

// targets are the transcoding profiles the library can meet: by codec,
// the format and the containers it comes in. Over http only: no HLS.
var targets = map[string]struct {
	format     string
	containers []string
}{
	"mp3":  {"mp3", []string{"mp3"}},
	"opus": {"opus", []string{"ogg", "opus"}},
	"aac":  {"aac", []string{"aac"}},
	"flac": {"flac", []string{"flac"}},
}

// targetFor is the target a transcoding profile names: by its codec, or
// without one by its container, as Navidrome reads it.
func targetFor(p TranscodingProfile) (string, bool) {
	codec := strings.ToLower(p.AudioCodec)
	if codec == "" {
		for name, t := range targets {
			if slices.ContainsFunc(t.containers, func(c string) bool { return sameContainer(c, p.Container) }) {
				codec = name
			}
		}
	}
	t, ok := targets[codec]
	if !ok || !slices.ContainsFunc(t.containers, func(c string) bool { return sameContainer(c, p.Container) }) {
		return "", false
	}
	return t.format, true
}

// noneOrHTTP: a profile that names no protocol takes any, as Navidrome's.
func noneOrHTTP(protocols ...string) bool {
	return len(protocols) == 0 || slices.ContainsFunc(protocols, func(v string) bool { return v == "" || strings.EqualFold(v, "http") })
}

// kbps turns a bit rate in bits per second into kbps, rounded; a positive
// one never into 0, which means no limit.
func kbps(bps int) int {
	if bps <= 0 {
		return 0
	}
	return max((bps+500)/1000, 1)
}

// Choose matches an app's profiles against the file: the file itself
// when a direct play profile takes it, else the first transcoding profile
// the library can meet within every required limitation. appMaxKbps is
// the highest bit rate set on the app's password.
func Choose(c ClientInfo, f Source, appMaxKbps int) Choice {
	src := SourceStream(f)
	ch := Choice{Source: src}
	limit := lowest(lowest(kbps(c.MaxAudioBitrate), kbps(c.MaxTranscodingAudioBitrate)), appMaxKbps)
	directLimit := lowest(kbps(c.MaxAudioBitrate), appMaxKbps)
	for _, p := range c.DirectPlayProfiles {
		reason := directPlayMisses(p, src, c.CodecProfiles)
		if reason == "" && directLimit > 0 && f.Kbps > directLimit {
			reason = "AudioBitrateNotSupported"
		}
		if reason == "" {
			ch.DirectPlay = true
			ch.Reasons = nil
			return ch
		}
		ch.Reasons = append(ch.Reasons, reason)
	}
	for _, p := range c.TranscodingProfiles {
		format, ok := targetFor(p)
		if !ok || !noneOrHTTP(p.Protocol) {
			continue
		}
		f := Formats[format]
		// A lossless target cannot be held to a bit rate.
		if f.DefaultKbps == 0 && slices.ContainsFunc(limitsOf(c.CodecProfiles, f.Name), func(l Limitation) bool {
			return l.Required && l.Name == "audioBitrate"
		}) {
			continue
		}
		d, out := target(f, p, src, limit, c.CodecProfiles)
		if missed(out, c.CodecProfiles) != "" {
			continue
		}
		ch.Transcode, ch.Target = &d, out
		return ch
	}
	ch.Error = "no direct play or transcoding profile fits"
	return ch
}

func directPlayMisses(p DirectPlayProfile, src Stream, codecs []CodecProfile) string {
	switch {
	case !noneOrHTTP(p.Protocols...):
		return "ProtocolNotSupported"
	case len(p.Containers) > 0 && !slices.ContainsFunc(p.Containers, func(v string) bool { return sameContainer(v, src.Container) }):
		return "ContainerNotSupported"
	case len(p.AudioCodecs) > 0 && !slices.ContainsFunc(p.AudioCodecs, func(v string) bool { return strings.EqualFold(v, src.Codec) }):
		return "AudioCodecNotSupported"
	case p.MaxAudioChannels > 0 && src.Channels > p.MaxAudioChannels:
		return "AudioChannelsNotSupported"
	}
	return missed(src, codecs)
}

// target is a transcode to f within the profile, the bit rate limit, the
// codec's limitations and what the encoder takes. LessThanEqual and
// Equals are met by bringing the value to them, required or not; the
// other comparisons can only be checked, by missed, afterwards.
func target(f Format, p TranscodingProfile, src Stream, limitKbps int, codecs []CodecProfile) (Decision, Stream) {
	bitrate := f.DefaultKbps
	if limitKbps > 0 && f.DefaultKbps > 0 {
		bitrate = min(bitrate, limitKbps)
	}
	channels, rate := src.Channels, src.SampleRate
	if p.MaxAudioChannels > 0 && (channels == 0 || channels > p.MaxAudioChannels) {
		channels = p.MaxAudioChannels
	}
	for _, l := range limitsOf(codecs, f.Name) {
		switch l.Name {
		case "audioBitrate":
			if bitrate > 0 {
				bitrate = kbps(bring(bitrate*1000, l))
			}
		case "audioChannels":
			channels = bring(channels, l)
		case "audioSamplerate":
			rate = bring(rate, l)
		}
	}
	bitrate, channels, rate = f.fit(bitrate, channels, rate)
	if f.Name == "opus" {
		rate = 48000
	}
	d := Decision{Format: f, Kbps: bitrate}
	if channels != src.Channels {
		d.Channels = channels
	}
	if rate != src.SampleRate && f.Name != "opus" {
		d.SampleRate = rate
	}
	out := Stream{Protocol: "http", Container: f.muxer, Codec: f.Name, Channels: channels,
		SampleRate: rate, Bitrate: bitrate * 1000}
	if f.Name == "aac" {
		out.Container = "aac"
	}
	if f.DefaultKbps == 0 {
		out.BitDepth = src.BitDepth
	}
	return d, out
}

// bring brings a value (0 for unknown) to what a LessThanEqual or Equals
// limitation allows: the most allowed below it, else the least allowed.
func bring(have int, l Limitation) int {
	values := numbers(l.Values)
	if len(values) == 0 {
		return have
	}
	switch l.Comparison {
	case "LessThanEqual":
		if values[0] > 0 && (have == 0 || have > values[0]) {
			return values[0]
		}
	case "Equals":
		below := slices.DeleteFunc(slices.Clone(values), func(v int) bool { return have > 0 && v > have })
		if len(below) > 0 {
			return slices.Max(below)
		}
		return slices.Min(values)
	}
	return have
}

func numbers(values []string) []int {
	out := make([]int, 0, len(values))
	for _, v := range values {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func limitsOf(codecs []CodecProfile, codec string) []Limitation {
	var out []Limitation
	for _, c := range codecs {
		if strings.EqualFold(c.Type, "AudioCodec") && strings.EqualFold(c.Name, codec) {
			out = append(out, c.Limitations...)
		}
	}
	return out
}

// missed names the first required limitation of the stream's codec it
// does not meet, "" for none. One whose value is unknown (0) is not held
// against it.
func missed(s Stream, codecs []CodecProfile) string {
	for _, l := range limitsOf(codecs, s.Codec) {
		if !l.Required || len(l.Values) == 0 {
			continue
		}
		var have int
		switch l.Name {
		case "audioChannels":
			have = s.Channels
		case "audioBitrate":
			have = s.Bitrate
		case "audioSamplerate":
			have = s.SampleRate
		case "audioBitdepth":
			have = s.BitDepth
		default:
			// audioProfile: the library knows none.
			continue
		}
		if have == 0 || meets(have, l) {
			continue
		}
		return map[string]string{
			"audioChannels": "AudioChannelsNotSupported", "audioBitrate": "AudioBitrateNotSupported",
			"audioSamplerate": "AudioSampleRateNotSupported", "audioBitdepth": "AudioBitDepthNotSupported",
		}[l.Name]
	}
	return ""
}

func meets(have int, l Limitation) bool {
	values := numbers(l.Values)
	if len(values) == 0 {
		return true
	}
	switch l.Comparison {
	case "Equals":
		return slices.Contains(values, have)
	case "NotEquals":
		return !slices.Contains(values, have)
	case "LessThanEqual":
		return have <= values[0]
	case "GreaterThanEqual":
		return have >= values[0]
	}
	return false
}
