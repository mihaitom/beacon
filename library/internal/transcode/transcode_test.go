package transcode

import (
	"slices"
	"testing"
)

func TestTheDecisionIsNavidromes(t *testing.T) {
	flac := Request{Suffix: "flac", Kbps: 900}
	mp3 := Request{Suffix: "mp3", Kbps: 320}
	with := func(q Request, change func(*Request)) Request { change(&q); return q }
	for name, c := range map[string]struct {
		q    Request
		want Decision
	}{
		"nothing asked: the file":           {flac, Decision{Raw: true}},
		"raw: the file, whatever the app's": {with(flac, func(q *Request) { q.Format, q.AppFormat = "RAW", "mp3" }), Decision{Raw: true}},
		"a format asked for":                {with(flac, func(q *Request) { q.Format = "mp3" }), Decision{Format: Formats["mp3"], Kbps: 192}},
		"the app's format":                  {with(flac, func(q *Request) { q.AppFormat = "opus" }), Decision{Format: Formats["opus"], Kbps: 128}},
		"the request's over the app's":      {with(flac, func(q *Request) { q.Format, q.AppFormat = "aac", "opus" }), Decision{Format: Formats["aac"], Kbps: 256}},
		"only a bit rate: the default":      {with(flac, func(q *Request) { q.MaxKbps = 96 }), Decision{Format: Formats["opus"], Kbps: 96}},
		"a bit rate the file is within":     {with(mp3, func(q *Request) { q.MaxKbps = 320 }), Decision{Raw: true}},
		"the lower of the two bit rates":    {with(flac, func(q *Request) { q.Format, q.MaxKbps, q.AppMaxKbps = "mp3", 256, 128 }), Decision{Format: Formats["mp3"], Kbps: 128}},
		"the app's bit rate alone":          {with(mp3, func(q *Request) { q.AppMaxKbps = 128 }), Decision{Format: Formats["opus"], Kbps: 128}},
		"a limit above the default":         {with(flac, func(q *Request) { q.Format, q.MaxKbps = "mp3", 320 }), Decision{Format: Formats["mp3"], Kbps: 320}},
		"the file's own format, within":     {with(mp3, func(q *Request) { q.Format = "mp3" }), Decision{Raw: true}},
		"the file's own format, above":      {with(mp3, func(q *Request) { q.Format, q.MaxKbps = "mp3", 128 }), Decision{Format: Formats["mp3"], Kbps: 128}},
		"lossless asked for":                {with(mp3, func(q *Request) { q.Format = "flac" }), Decision{Format: Formats["flac"]}},
		"lossless with a bit rate: default": {with(mp3, func(q *Request) { q.Format, q.MaxKbps = "flac", 128 }), Decision{Format: Formats["opus"], Kbps: 128}},
		"a format without an encoder":       {with(mp3, func(q *Request) { q.Format = "xyz" }), Decision{Format: Formats["opus"], Kbps: 128}},
		"the default, already the file's":   {with(Request{Suffix: "opus", Kbps: 96}, func(q *Request) { q.Format = "xyz" }), Decision{Raw: true}},
	} {
		if got := Decide(c.q); got.Raw != c.want.Raw || got.Format.Name != c.want.Format.Name || got.Kbps != c.want.Kbps {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestABitRateIsKeptWithinTheEncoders(t *testing.T) {
	if d := Decide(Request{Format: "mp3", MaxKbps: 1411, Suffix: "flac", Kbps: 1000}); d.Kbps != 320 {
		t.Errorf("mp3 at %d", d.Kbps)
	}
	for _, c := range []struct {
		f                      string
		channels, rate         int
		wantChannels, wantRate int
	}{
		{"mp3", 6, 96000, 2, 48000},
		{"mp3", 2, 88200, 2, 44100},
		{"aac", 6, 176400, 6, 88200},
		{"aac", 2, 44100, 2, 44100},
	} {
		_, ch, rate := Formats[c.f].fit(0, c.channels, c.rate)
		if ch != c.wantChannels || rate != c.wantRate {
			t.Errorf("%s from %d/%d: %d/%d", c.f, c.channels, c.rate, ch, rate)
		}
	}
}

// Opus names its channels above stereo: it does not take every layout of them.
func TestOnlyTooManyChannelsAreBroughtDown(t *testing.T) {
	for _, c := range []struct {
		format         string
		channels, want int
	}{
		{"aac", 8, 6}, {"aac", 7, 6}, {"aac", 6, 0}, {"aac", 2, 0}, {"aac", 0, 0},
		{"flac", 12, 8}, {"flac", 8, 0}, {"opus", 12, 8}, {"opus", 6, 6}, {"opus", 2, 0}, {"opus", 0, 0}, {"mp3", 6, 2}, {"mp3", 1, 0},
	} {
		if d := Decide(Request{Format: c.format, Suffix: "wav", Channels: c.channels}); d.Raw || d.Channels != c.want {
			t.Errorf("%s from %d channels: %+v, want %d", c.format, c.channels, d, c.want)
		}
	}
}

func TestArgsSeekAndLimit(t *testing.T) {
	got := Args("/m/a.flac", Decision{Format: Formats["opus"], Kbps: 96, Channels: 2, SampleRate: 44100}, 30)
	for _, want := range [][]string{{"-ss", "30"}, {"-c:a", "libopus"}, {"-b:a", "96k"}, {"-f", "ogg"}, {"-af", "aformat=channel_layouts=stereo"}, {"-ar", "44100"}} {
		if i := slices.Index(got, want[0]); i < 0 || got[i+1] != want[1] {
			t.Errorf("%v lacks %v", got, want)
		}
	}
	if i, j := slices.Index(got, "-ss"), slices.Index(got, "-i"); i > j {
		t.Error("seeks after opening the input: decodes everything before the offset")
	}
	if !slices.Contains(Args("/m/a.flac", Decision{Format: Formats["opus"], Kbps: 96, Constant: true}, 0), "-vbr") {
		t.Error("a constant opus without -vbr off")
	}
	if slices.Contains(Args("/m/a.mp3", Decision{Format: Formats["flac"]}, 0), "-b:a") {
		t.Error("a bit rate for a lossless target")
	}
}

func TestTheEstimatedLengthIsTheRestAtItsBitRate(t *testing.T) {
	d := Decision{Format: Formats["mp3"], Kbps: 128}
	if got := EstimatedLength(d, 100, 20); got != int64(80*128*1000/8*1.01)+estimateHeadroom {
		t.Errorf("%d", got)
	}
	if EstimatedLength(Decision{Format: Formats["flac"]}, 100, 0) != 0 || EstimatedLength(d, 10, 20) != 0 {
		t.Error("a length where there is no telling")
	}
}
