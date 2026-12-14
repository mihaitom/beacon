package transcode

import (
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
}

// Choice is getTranscodeDecision's answer.
type Choice struct {
	DirectPlay bool
	// Transcode is set when a transcoding profile could be met.
	Transcode *Decision
	// Reasons say per direct play profile why it did not fit, for the
	// app's log.
	Reasons        []string
	Source, Target Stream
	// Error says why neither is possible.
	Error string
}

// SourceStream describes the file: its codec from the suffix, as nothing
// more is stored. An m4a with a bit depth is ALAC, one without AAC.
func SourceStream(f Source) Stream {
	suffix := strings.ToLower(f.Suffix)
	codec := map[string]string{
		"mp3": "mp3", "flac": "flac", "ogg": "vorbis", "oga": "vorbis", "opus": "opus",
		"aac": "aac", "wav": "pcm", "aif": "pcm", "aiff": "pcm", "wv": "wavpack",
		"ape": "ape", "dsf": "dsd", "dff": "dsd", "mpc": "musepack", "wma": "wma", "tta": "tta",
	}[suffix]
	if suffix == "m4a" || suffix == "mp4" {
		codec = "aac"
		if f.BitDepth > 0 {
			codec = "alac"
		}
	}
	if codec == "" {
		codec = suffix
	}
	return Stream{Protocol: "http", Container: suffix, Codec: codec, Channels: f.Channels,
		Bitrate: f.Kbps * 1000, SampleRate: f.SampleRate, BitDepth: f.BitDepth}
}

// containerAliases are names apps use for the same container.
var containerAliases = [][]string{{"m4a", "mp4", "m4b"}, {"ogg", "oga"}, {"aac", "adts"}, {"aif", "aiff"}}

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

// Choose matches an app's profiles against the file: the file itself
// when a direct play profile takes it, else the first transcoding profile
// the library can meet within every required limitation. appMaxKbps is
// the highest bit rate set on the app's password.
func Choose(c ClientInfo, f Source, appMaxKbps int) Choice {
	src := SourceStream(f)
	ch := Choice{Source: src}
	limit := lowest(lowest(c.MaxAudioBitrate, c.MaxTranscodingAudioBitrate)/1000, appMaxKbps)
	directLimit := lowest(c.MaxAudioBitrate/1000, appMaxKbps)
	for _, p := range c.DirectPlayProfiles {
		reason := directPlayMisses(p, src, c.CodecProfiles)
		if reason == "" && directLimit > 0 && f.Kbps > directLimit {
			reason = "AudioBitrateNotSupported"
		}
		if reason == "" {
			ch.DirectPlay = true
			ch.Reasons = nil
			break
		}
		ch.Reasons = append(ch.Reasons, reason)
	}
	for _, p := range c.TranscodingProfiles {
		t, ok := targets[strings.ToLower(p.AudioCodec)]
		if !ok || !strings.EqualFold(p.Protocol, "http") ||
			!slices.ContainsFunc(t.containers, func(name string) bool { return sameContainer(name, p.Container) }) {
			continue
		}
		d, out := target(Formats[t.format], p, src, limit, c.CodecProfiles)
		if missed(out, c.CodecProfiles) != "" {
			continue
		}
		ch.Transcode, ch.Target = &d, out
		break
	}
	if !ch.DirectPlay && ch.Transcode == nil {
		ch.Error = "no direct play or transcoding profile fits"
	}
	return ch
}

func directPlayMisses(p DirectPlayProfile, src Stream, codecs []CodecProfile) string {
	switch {
	case !slices.ContainsFunc(p.Protocols, func(v string) bool { return strings.EqualFold(v, "http") }):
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

// target is a transcode to f within the profile, the bit rate limit and
// the codec's upper limits.
func target(f Format, p TranscodingProfile, src Stream, limitKbps int, codecs []CodecProfile) (Decision, Stream) {
	d := Decision{Format: f, Kbps: f.DefaultKbps}
	if limitKbps > 0 && f.DefaultKbps > 0 {
		d.Kbps = min(d.Kbps, limitKbps)
	}
	out := Stream{Protocol: "http", Container: f.muxer, Codec: f.Name, Channels: src.Channels,
		SampleRate: src.SampleRate}
	if f.Name == "aac" {
		out.Container = "aac"
	}
	if f.Name == "opus" {
		// Opus is 48 kHz whatever goes in.
		out.SampleRate = 48000
	}
	if f.DefaultKbps == 0 {
		out.BitDepth = src.BitDepth
	}
	channels := p.MaxAudioChannels
	for _, l := range limitsOf(codecs, f.Name) {
		if l.Comparison != "LessThanEqual" || len(l.Values) == 0 {
			continue
		}
		v, err := strconv.Atoi(l.Values[0])
		if err != nil || v <= 0 {
			continue
		}
		switch l.Name {
		case "audioBitrate":
			if d.Kbps > 0 {
				d.Kbps = min(d.Kbps, max(v/1000, 1))
			}
		case "audioChannels":
			channels = lowest(channels, v)
		case "audioSamplerate":
			if f.Name != "opus" && out.SampleRate > v {
				d.SampleRate, out.SampleRate = v, v
			}
		}
	}
	if channels > 0 && (out.Channels == 0 || out.Channels > channels) {
		d.Channels, out.Channels = channels, channels
	}
	out.Bitrate = d.Kbps * 1000
	return d, out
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
	values := make([]int, 0, len(l.Values))
	for _, v := range l.Values {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			values = append(values, n)
		}
	}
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
	return true
}
