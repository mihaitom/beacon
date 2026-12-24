package tagedit

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
)

// TagLib itself loses these with any save.
func TestAnMP3KeepsWhatIsNoNumberAndEveryComment(t *testing.T) {
	v1 := make([]byte, 128)
	copy(v1, "TAGOld title")
	copy(v1[93:], "1987An old comment")
	long := strings.Repeat("long ", 2000)
	comment := func(lang, text string) string { return frame4("COMM", "\x03"+lang+"\x00"+text) }
	for name, tag := range map[string][]byte{
		"a year of zeros":        id3Tag(4, frame4("TDRC", "\x030000")),
		"a year of zeros in 2.3": id3Tag(3, frame3("TYER", "\x000000")),
		"a word for a date":      id3Tag(4, frame4("TDRC", "\x03unknown")),
		"a record's side":        id3Tag(4, frame4("TRCK", "\x03A1")),
		"track 0 of 12":          id3Tag(4, frame4("TRCK", "\x030/12")),
		"the same comment twice": id3Tag(4, comment("eng", "12A - 130"), comment("ivl", "12A - 130")),
		"comments in UTF-16": id3Tag(3, frame3("COMM", "\x01eng\xff\xfe\x00\x00\xff\xfea\x00"),
			frame3("COMM", "\x01deu\xff\xfe\x00\x00\xff\xfeb\x00")),
		"comments and one of a program": id3Tag(4, comment("eng", "a"), comment("deu", "b"), frame4("COMM", "\x03engiTunNORM\x00 0001")),
		"long comments":                 id3Tag(4, comment("eng", long), comment("deu", long+"2")),
		"an own field for comments":     id3Tag(4, comment("eng", "a"), frame4("TXXX", "\x03COMMENT\x00b\x00c")),
		"a long word for a date":        id3Tag(4, frame4("TDRC", "\x03"+strings.Repeat("unknown ", 1000))),
		"comments and an empty frame":   id3Tag(4, comment("eng", "a"), comment("deu", "b"), frame4("TXXX", "")),
		"a comment called one":          id3Tag(4, frame4("COMM", "\x03engComment\x00a"), comment("deu", "b")),
		"lyrics in two languages":       id3Tag(4, frame4("USLT", "\x03eng\x00a"), frame4("USLT", "\x03deu\x00b")),
		"what looks odd and is not": id3Tag(3, frame3("TPE2", "\x01"), frame3("COMM", "\x01eng\x00\x00\xff\xfea\x00\x00\x00"),
			frame3("TPE1", "\x01\xff\xfex\x00\x00\x00y\x00"), frame3("TALB", "\x02\x00a")),
		"a second tag without anything in it": append(id3Tag(4, frame4("TALB", "\x03a")), id3Tag(4, strings.Repeat("\x00", 50))...),
		"all of it":                           id3Tag(4, frame4("TDRC", "\x030000"), frame4("TRCK", "\x03B2"), comment("eng", "a"), comment("deu", "b")),
	} {
		for _, end := range []string{"", string(v1)} {
			t.Run(name, func(t *testing.T) {
				path := mp3With(t, tag, end)
				want := read(t, path).Tags
				write(t, path, otherTitle)
				want["TITLE"] = []string{"Other"}
				if got := read(t, path).Tags; !reflect.DeepEqual(got, want) {
					t.Errorf("reads %q, want %q", got, want)
				}
				write(t, path, Edit{Cover: &Cover{Data: picJPEG(t, 10)}})
				if got := read(t, path); !reflect.DeepEqual(got.Tags, want) || !got.HasFront() {
					t.Errorf("with a cover %q, want %q", got.Tags, want)
				}
			})
		}
	}
}

func TestCommentsAndLyricsKeepTheirLanguages(t *testing.T) {
	path := mp3With(t, id3Tag(4, frame4("COMM", "\x03eng\x00a"), frame4("COMM", "\x03deu\x00b"),
		frame4("USLT", "\x03eng\x00c"), frame4("USLT", "\x03deu\x00d")), "")
	write(t, path, otherTitle)
	b, _ := os.ReadFile(path)
	for _, want := range []string{"\x03eng\x00a", "\x03deu\x00b", "\x03eng\x00c", "\x03deu\x00d"} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("%q is gone", want)
		}
	}
}

func TestSuchValuesAreWrittenAndTakenBack(t *testing.T) {
	path := mp3With(t, id3Tag(4, frame4("TDRC", "\x030000"), frame4("TRCK", "\x03A1"), frame4("COMM", "\x03eng\x00a"),
		frame4("COMM", "\x03deu\x00b")), "")
	was := read(t, path).Tags
	p, err := Prepare(context.Background(), newJournal(), path, expectOf(t, path), Edit{Fields: map[string][]string{
		"date": {"1975"}, "track": {"B3"}, "comment": {"x", "y", "z"}}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := read(t, path).Tags
	if want := map[string][]string{"DATE": {"1975"}, "TRACKNUMBER": {"B3"}, "COMMENT": {"x", "y", "z"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("reads %q", got)
	}
	write(t, path, Edit{Raw: p.Before})
	if got := read(t, path).Tags; !reflect.DeepEqual(got, was) {
		t.Errorf("taken back %q, want %q", got, was)
	}
}

// A file that makes the code panic must not end the library.
func TestAPanicIsAnError(t *testing.T) {
	err := func() (err error) {
		defer caught(&err)
		var none []string
		_ = none[0]
		return nil
	}()
	if err == nil {
		t.Error("no error")
	}
}
