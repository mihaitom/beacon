package transcode

import "testing"

var hiRes = Source{Suffix: "flac", Kbps: 3000, SampleRate: 96000, BitDepth: 24, Channels: 6}

func direct(containers, codecs []string, protocols ...string) DirectPlayProfile {
	if len(protocols) == 0 {
		protocols = []string{"http"}
	}
	return DirectPlayProfile{Containers: containers, AudioCodecs: codecs, Protocols: protocols}
}

func limit(codec, name, comparison string, required bool, values ...string) CodecProfile {
	return CodecProfile{Type: "AudioCodec", Name: codec, Limitations: []Limitation{
		{Name: name, Comparison: comparison, Values: values, Required: required}}}
}

func TestADirectPlayProfileTakesTheFileOrSaysWhyNot(t *testing.T) {
	for name, c := range map[string]struct {
		client ClientInfo
		src    Source
		app    int
		reason string // "" for direct play
	}{
		"flac as flac":            {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct([]string{"flac"}, []string{"flac"})}}, hiRes, 0, ""},
		"any container and codec": {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct(nil, nil)}}, hiRes, 0, ""},
		"hls only":                {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct(nil, nil, "hls")}}, hiRes, 0, "ProtocolNotSupported"},
		"another container":       {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct([]string{"mp3"}, nil)}}, hiRes, 0, "ContainerNotSupported"},
		"m4a is mp4":              {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct([]string{"mp4"}, []string{"aac"})}}, Source{Suffix: "m4a", Kbps: 256}, 0, ""},
		"an alac m4a is no aac":   {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct([]string{"mp4"}, []string{"aac"})}}, Source{Suffix: "m4a", BitDepth: 16}, 0, "AudioCodecNotSupported"},
		"too many channels":       {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{{Protocols: []string{"http"}, MaxAudioChannels: 2}}}, hiRes, 0, "AudioChannelsNotSupported"},
		"above the bit rate":      {ClientInfo{MaxAudioBitrate: 320000, DirectPlayProfiles: []DirectPlayProfile{direct(nil, nil)}}, hiRes, 0, "AudioBitrateNotSupported"},
		"above the app's":         {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct(nil, nil)}}, hiRes, 320, "AudioBitrateNotSupported"},
		"a required limitation": {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct(nil, nil)},
			CodecProfiles: []CodecProfile{limit("flac", "audioSamplerate", "LessThanEqual", true, "48000")}}, hiRes, 0, "AudioSampleRateNotSupported"},
		"no protocols named": {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{{}}}, hiRes, 0, ""},
		"an m4b audiobook in mp4": {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct([]string{"mp4"}, []string{"aac"})}},
			Source{Suffix: "m4b", Kbps: 64}, 0, ""},
		"an alac file is alac in mp4": {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct([]string{"m4a"}, []string{"alac"})}},
			Source{Suffix: "alac", BitDepth: 16}, 0, ""},
		"opus in ogg, as looked into": {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct([]string{"ogg"}, []string{"opus"})}},
			Source{Suffix: "ogg", Codec: "opus"}, 0, ""},
		"vorbis in ogg otherwise": {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct([]string{"ogg"}, []string{"opus"})}},
			Source{Suffix: "ogg"}, 0, "AudioCodecNotSupported"},
		"one not required": {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct(nil, nil)},
			CodecProfiles: []CodecProfile{limit("flac", "audioSamplerate", "LessThanEqual", false, "48000")}}, hiRes, 0, ""},
		"another codec's limitation": {ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct(nil, nil)},
			CodecProfiles: []CodecProfile{limit("mp3", "audioSamplerate", "LessThanEqual", true, "48000")}}, hiRes, 0, ""},
	} {
		got := Choose(c.client, c.src, c.app)
		if got.DirectPlay != (c.reason == "") {
			t.Errorf("%s: direct play %v, reasons %v", name, got.DirectPlay, got.Reasons)
		}
		if c.reason != "" && (len(got.Reasons) != 1 || got.Reasons[0] != c.reason) {
			t.Errorf("%s: reasons %v, want %s", name, got.Reasons, c.reason)
		}
	}
}

func TestTheFirstTranscodingProfileTheLibraryCanMeetIsTaken(t *testing.T) {
	profile := func(container, codec, protocol string) TranscodingProfile {
		return TranscodingProfile{Container: container, AudioCodec: codec, Protocol: protocol}
	}
	for name, c := range map[string]struct {
		client ClientInfo
		app    int
		want   Decision
		target Stream
	}{
		"skips hls, vorbis and mp4, takes opus": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{profile("mp3", "mp3", "hls"), profile("ogg", "vorbis", "http"),
				profile("mp4", "aac", "http"), profile("ogg", "opus", "http"), profile("mp3", "mp3", "http")}},
			0, Decision{Format: Formats["opus"], Kbps: 128, Channels: 6},
			Stream{Protocol: "http", Container: "ogg", Codec: "opus", Channels: 6, Bitrate: 128000, SampleRate: 48000}},
		"the transcoding bit rate": {
			ClientInfo{MaxTranscodingAudioBitrate: 96000, TranscodingProfiles: []TranscodingProfile{profile("mp3", "mp3", "http")}},
			0, Decision{Format: Formats["mp3"], Kbps: 96, Channels: 2, SampleRate: 48000}, Stream{Codec: "mp3", Bitrate: 96000}},
		"the app's bit rate": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{profile("mp3", "mp3", "http")}},
			64, Decision{Format: Formats["mp3"], Kbps: 64, Channels: 2, SampleRate: 48000}, Stream{Codec: "mp3", Bitrate: 64000}},
		"the codec's limits": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{profile("mp3", "mp3", "http")}, CodecProfiles: []CodecProfile{
				limit("mp3", "audioBitrate", "LessThanEqual", false, "128000"), limit("mp3", "audioChannels", "LessThanEqual", true, "2"),
				limit("mp3", "audioSamplerate", "LessThanEqual", true, "48000")}},
			0, Decision{Format: Formats["mp3"], Kbps: 128, Channels: 2, SampleRate: 48000},
			Stream{Codec: "mp3", Bitrate: 128000, Channels: 2, SampleRate: 48000}},
		"opus stays at 48 kHz": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{profile("opus", "opus", "http")},
				CodecProfiles: []CodecProfile{limit("opus", "audioSamplerate", "LessThanEqual", false, "44100")}},
			0, Decision{Format: Formats["opus"], Kbps: 128, Channels: 6}, Stream{Codec: "opus", SampleRate: 48000}},
		"the profile's channels": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{{Container: "aac", AudioCodec: "aac", Protocol: "http", MaxAudioChannels: 2}}},
			0, Decision{Format: Formats["aac"], Kbps: 256, Channels: 2}, Stream{Container: "aac", Codec: "aac", Channels: 2}},
		"a flac it cannot bring to 16 bits is passed over": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{profile("flac", "flac", "http"), profile("mp3", "mp3", "http")},
				CodecProfiles: []CodecProfile{limit("flac", "audioBitdepth", "LessThanEqual", true, "16")}},
			0, Decision{Format: Formats["mp3"], Kbps: 192, Channels: 2, SampleRate: 48000}, Stream{Codec: "mp3"}},
		"mp3 is told as the encoder makes it": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{profile("mp3", "mp3", "http")}},
			0, Decision{Format: Formats["mp3"], Kbps: 192, Channels: 2, SampleRate: 48000},
			Stream{Codec: "mp3", Channels: 2, SampleRate: 48000}},
		"no protocol and no codec: the container's": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{{Container: "ogg"}}},
			0, Decision{Format: Formats["opus"], Kbps: 128, Channels: 6}, Stream{Codec: "opus", Container: "ogg"}},
		"a required Equals is brought to": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{profile("aac", "aac", "http")}, CodecProfiles: []CodecProfile{
				limit("aac", "audioSamplerate", "Equals", true, "44100", "48000"), limit("aac", "audioChannels", "Equals", true, "2")}},
			0, Decision{Format: Formats["aac"], Kbps: 256, Channels: 2, SampleRate: 48000},
			Stream{Codec: "aac", Channels: 2, SampleRate: 48000}},
		"an Equals above the file's is brought up to": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{profile("opus", "opus", "http")}, CodecProfiles: []CodecProfile{
				limit("opus", "audioChannels", "Equals", true, "8", "7")}},
			0, Decision{Format: Formats["opus"], Kbps: 128, Channels: 7}, Stream{Codec: "opus", Channels: 7}},
		"a bit rate below 1 kbps is still a limit": {
			ClientInfo{MaxTranscodingAudioBitrate: 400, TranscodingProfiles: []TranscodingProfile{profile("opus", "opus", "http")}},
			0, Decision{Format: Formats["opus"], Kbps: 1, Channels: 6}, Stream{Codec: "opus", Bitrate: 1000}},
		"a flac held to a bit rate is passed over": {
			ClientInfo{TranscodingProfiles: []TranscodingProfile{profile("flac", "flac", "http"), profile("opus", "opus", "http")},
				CodecProfiles: []CodecProfile{limit("flac", "audioBitrate", "LessThanEqual", true, "128000")}},
			0, Decision{Format: Formats["opus"], Kbps: 128, Channels: 6}, Stream{Codec: "opus"}},
	} {
		got := Choose(c.client, hiRes, c.app)
		if got.Transcode == nil {
			t.Errorf("%s: no transcode", name)
			continue
		}
		d := *got.Transcode
		if d.Format.Name != c.want.Format.Name || d.Kbps != c.want.Kbps || d.Channels != c.want.Channels || d.SampleRate != c.want.SampleRate {
			t.Errorf("%s: %+v, want %+v", name, d, c.want)
		}
		w := c.target
		if got.Target.Codec != w.Codec || (w.Bitrate != 0 && got.Target.Bitrate != w.Bitrate) || (w.Channels != 0 && got.Target.Channels != w.Channels) ||
			(w.SampleRate != 0 && got.Target.SampleRate != w.SampleRate) || (w.Container != "" && got.Target.Container != w.Container) {
			t.Errorf("%s: target %+v, want %+v", name, got.Target, w)
		}
	}
}

func TestAProfileThatFitsLeavesNoReasons(t *testing.T) {
	got := Choose(ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct([]string{"mp3"}, nil), direct(nil, nil)}}, hiRes, 0)
	if !got.DirectPlay || len(got.Reasons) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestAFileThatPlaysAsItIsIsNotTranscoded(t *testing.T) {
	got := Choose(ClientInfo{DirectPlayProfiles: []DirectPlayProfile{direct(nil, nil)},
		TranscodingProfiles: []TranscodingProfile{{Container: "mp3", AudioCodec: "mp3"}}}, hiRes, 0)
	if !got.DirectPlay || got.Transcode != nil {
		t.Errorf("%+v", got)
	}
}

func TestUnknownLimitationsAreRefused(t *testing.T) {
	for _, c := range []CodecProfile{
		{Type: "VideoCodec", Name: "h264"},
		limit("mp3", "audioLoudness", "LessThanEqual", true, "1"),
		limit("mp3", "audioBitrate", "About", true, "1"),
	} {
		if Validate(ClientInfo{CodecProfiles: []CodecProfile{c}}) == nil {
			t.Errorf("%+v passed", c)
		}
	}
	if err := Validate(ClientInfo{CodecProfiles: []CodecProfile{limit("mp3", "audioProfile", "NotEquals", false, "x")}}); err != nil {
		t.Error(err)
	}
}

func TestNothingThatFitsSaysSo(t *testing.T) {
	got := Choose(ClientInfo{TranscodingProfiles: []TranscodingProfile{{Container: "mp4", AudioCodec: "aac", Protocol: "hls"}}}, hiRes, 0)
	if got.DirectPlay || got.Transcode != nil || got.Error == "" {
		t.Errorf("%+v", got)
	}
	if got.Source.Codec != "flac" || got.Source.Bitrate != 3000000 || got.Source.BitDepth != 24 {
		t.Errorf("source %+v", got.Source)
	}
}

func TestComparisons(t *testing.T) {
	for _, c := range []struct {
		have int
		l    Limitation
		want bool
	}{
		{2, Limitation{Comparison: "Equals", Values: []string{"1", "2"}}, true},
		{6, Limitation{Comparison: "Equals", Values: []string{"1", "2"}}, false},
		{6, Limitation{Comparison: "NotEquals", Values: []string{"6"}}, false},
		{44100, Limitation{Comparison: "GreaterThanEqual", Values: []string{"44100", "1"}}, true},
		{22050, Limitation{Comparison: "GreaterThanEqual", Values: []string{"44100"}}, false},
		{320000, Limitation{Comparison: "LessThanEqual", Values: []string{"320000"}}, true},
	} {
		if got := meets(c.have, c.l); got != c.want {
			t.Errorf("%d %s %v: %v", c.have, c.l.Comparison, c.l.Values, got)
		}
	}
}
