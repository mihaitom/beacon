package tagedit

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// ErrField: the file's format cannot hold this value. The message starts
// with the field's name (see FieldError).
var ErrField = errors.New("this format cannot hold it")

// FieldError is ErrField with the field it is about: one of the names of
// Edit.Fields, "cover", or a TagLib key an undo names.
type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("%s: %v: %s", e.Field, ErrField, e.Reason)
}

func (e *FieldError) Unwrap() error { return ErrField }

// family is how a format keeps its tags. Formats of one family have the
// same limits.
type family int

const (
	id3 family = iota + 1
	vorbis
	mp4
	ape
	asf
)

// The formats tagwrite writes too; .aac has no tags worth the name.
var families = map[string]family{
	".mp3": id3, ".wav": id3, ".aif": id3, ".aiff": id3, ".dsf": id3,
	".flac": vorbis, ".ogg": vorbis, ".oga": vorbis, ".opus": vorbis,
	".m4a": mp4, ".m4b": mp4, ".mp4": mp4, ".alac": mp4,
	".wv": ape, ".ape": ape, ".mpc": ape,
	".wma": asf,
}

func familyOf(path string) (family, error) {
	f, ok := families[strings.ToLower(filepath.Ext(path))]
	if !ok {
		return 0, fmt.Errorf("%w: %s files", tagwrite.ErrUnsupported, filepath.Ext(path))
	}
	return f, nil
}

// Supported says whether a file's format is written at all.
func Supported(path string) bool {
	_, err := familyOf(path)
	return err == nil
}

// spec is one field and the TagLib keys it goes by.
type spec struct {
	name string
	key  string // written; TagLib turns it into the format's own name
	// also are the other keys tags.Parse takes the field from, in its
	// order; an edit removes them, or they would go on having a say.
	also []string
	// combine: the values of all keys count, not only the first key's.
	combine bool
	// other names some taggers write and Beacon does not read. Not shown,
	// but removed by an edit, or other players would show the old value.
	other []string
}

var specs = []spec{
	{name: "title", key: "TITLE"},
	{name: "artist", key: "ARTIST"},
	{name: "artists", key: "ARTISTS"},
	{name: "album", key: "ALBUM"},
	{name: "albumartist", key: "ALBUMARTIST", other: []string{"ALBUM ARTIST", "ALBUM_ARTIST"}},
	{name: "albumartists", key: "ALBUMARTISTS", other: []string{"ALBUM ARTISTS", "ALBUM_ARTISTS"}},
	{name: "discsubtitle", key: "DISCSUBTITLE"},
	{name: "date", key: "DATE", also: []string{"YEAR"}},
	{name: "originaldate", key: "ORIGINALDATE", also: []string{"ORIGINALYEAR"}},
	{name: "genre", key: "GENRE"},
	{name: "titlesort", key: "TITLESORT"},
	{name: "artistsort", key: "ARTISTSORT"},
	{name: "albumsort", key: "ALBUMSORT"},
	{name: "albumartistsort", key: "ALBUMARTISTSORT"},
	{name: "label", key: "LABEL"},
	{name: "isrc", key: "ISRC"},
	{name: "comment", key: "COMMENT"},
	{name: "albumversion", key: "ALBUMVERSION",
		also: []string{"MUSICBRAINZ_ALBUMCOMMENT", "MUSICBRAINZ ALBUM COMMENT", "RELEASECOMMENT"}},
	{name: "releasetype", key: "RELEASETYPE", also: []string{"MUSICBRAINZ_ALBUMTYPE"}, combine: true},
	{name: "compilation", key: "COMPILATION"},
	{name: "media", key: "MEDIA"},
	{name: "catalognumber", key: "CATALOGNUMBER"},
	{name: "barcode", key: "BARCODE"},
	{name: "releasecountry", key: "RELEASECOUNTRY"},
	{name: "releasestatus", key: "RELEASESTATUS", other: []string{"MUSICBRAINZ_ALBUMSTATUS"}},
	{name: "mb_recording", key: "MUSICBRAINZ_TRACKID"},
	{name: "mb_releasetrack", key: "MUSICBRAINZ_RELEASETRACKID"},
	{name: "mb_release", key: "MUSICBRAINZ_ALBUMID"},
	{name: "mb_releasegroup", key: "MUSICBRAINZ_RELEASEGROUPID"},
	{name: "mb_artist", key: "MUSICBRAINZ_ARTISTID"},
	{name: "mb_albumartist", key: "MUSICBRAINZ_ALBUMARTISTID"},
	{name: "acoustid", key: "ACOUSTID_ID"},
}

// numbered is a number and its total: "3/12" in one key where the format
// has it so, a key each in Vorbis comments.
type numbered struct {
	name, total   string // the fields
	key, totalKey string
	otherTotalKey string
}

var numbers = []numbered{
	{name: "track", total: "tracktotal", key: "TRACKNUMBER", totalKey: "TRACKTOTAL", otherTotalKey: "TOTALTRACKS"},
	{name: "disc", total: "disctotal", key: "DISCNUMBER", totalKey: "DISCTOTAL", otherTotalKey: "TOTALDISCS"},
}

// fieldOfKey names the field a key belongs to, or the key itself.
var fieldOfKey = func() map[string]string {
	m := map[string]string{}
	for _, s := range specs {
		for _, k := range append(append([]string{s.key}, s.also...), s.other...) {
			m[k] = s.name
		}
	}
	for _, n := range numbers {
		m[n.key], m[n.totalKey], m[n.otherTotalKey] = n.name, n.total, n.total
	}
	return m
}()

var known = func() map[string]bool {
	m := map[string]bool{}
	for _, name := range fieldOfKey {
		m[name] = true
	}
	return m
}()

func fieldName(key string) string {
	if name, ok := fieldOfKey[key]; ok {
		return name
	}
	return key
}

// ofTheSong are tags about the song that no field is for. Those about the
// file or its sound, such as its loudness, are none.
var ofTheSong = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields(`ARRANGER ARTISTWEBPAGE ASIN COMPOSER COMPOSERSORT CONDUCTOR COPYRIGHT DJMIXER
		ENGINEER GROUPING LANGUAGE LYRICIST LYRICS MIXER MOOD MOVEMENTCOUNT MOVEMENTNAME MOVEMENTNUMBER
		ORIGINALALBUM ORIGINALARTIST ORIGINALLYRICIST PERFORMER PRODUCER REMIXER SCRIPT SUBTITLE
		SYNCEDLYRICS UNSYNCEDLYRICS WORK WRITER`) {
		m[k] = true
	}
	return m
}()

// OfTheSong are the keys in raw that say something of the song and belong to
// no field: what an edit of all fields would leave of another song.
func OfTheSong(raw map[string][]string) []string {
	var out []string
	for key := range raw {
		// "PERFORMER:GUITAR", "LYRICS:ENG"
		name, _, _ := strings.Cut(key, ":")
		if fieldOfKey[key] == "" && (ofTheSong[name] || strings.HasPrefix(key, "MUSICBRAINZ_")) {
			out = append(out, key)
		}
	}
	return out
}

// FieldsOf names the fields a TagLib map holds. path only says the format.
func FieldsOf(path string, raw map[string][]string) map[string][]string {
	fam, _ := familyOf(path)
	out := map[string][]string{}
	for _, s := range specs {
		if v := s.values(raw); len(v) > 0 {
			out[s.name] = v
		}
	}
	for _, n := range numbers {
		num, total := n.read(fam, raw)
		if num != "" {
			out[n.name] = []string{num}
		}
		if total != "" {
			out[n.total] = []string{total}
		}
	}
	return out
}

func (s spec) values(raw map[string][]string) []string {
	var out []string
	for _, k := range append([]string{s.key}, s.also...) {
		for _, v := range nonEmpty(raw[k]) {
			if !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		if len(out) > 0 && !s.combine {
			break
		}
	}
	return out
}

func (n numbered) read(fam family, raw map[string][]string) (num, total string) {
	first := func(key string) string {
		if v := nonEmpty(raw[key]); len(v) > 0 {
			return v[0]
		}
		return ""
	}
	num, total, _ = strings.Cut(first(n.key), "/")
	num, total = strings.TrimSpace(num), strings.TrimSpace(total)
	for _, k := range []string{n.totalKey, n.otherTotalKey} {
		if isZero(total) {
			total = first(k)
		}
	}
	if isZero(total) {
		total = ""
	}
	// MP4 has a pair of numbers, so a total alone reads as "0/12".
	if fam == mp4 && isZero(num) {
		num = ""
	}
	return num, total
}

func isZero(s string) bool { return strings.Trim(s, "0") == "" }

func nonEmpty(values []string) []string {
	var out []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// Result is the complete TagLib map the file will have once e is written,
// or the ErrField writing it would end with. path only says the format.
func Result(path string, current map[string][]string, e Edit) (map[string][]string, error) {
	fam, err := familyOf(path)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for k, v := range current {
		if len(v) > 0 {
			out[k] = slices.Clone(v)
		}
	}
	set := func(key string, values ...string) {
		values = slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == "" })
		if len(values) == 0 {
			delete(out, key)
		} else {
			out[key] = values
		}
	}

	for name := range e.Fields {
		if !known[name] {
			return nil, &FieldError{name, "no such field"}
		}
	}
	for _, s := range specs {
		values, ok := e.Fields[s.name]
		if !ok {
			continue
		}
		values = nonEmpty(values)
		// A value the file has already stays under the key it is in.
		if slices.Equal(values, s.values(current)) && len(values) > 0 {
			continue
		}
		set(s.key, values...)
		for _, k := range append(slices.Clone(s.also), s.other...) {
			delete(out, k)
		}
	}
	for _, n := range numbers {
		if err := n.apply(fam, current, e.Fields, set); err != nil {
			return nil, err
		}
	}
	// What the fields changed; the rest is an undo's, which may put back
	// what no edit could have written.
	byField := changedKeys(current, out)
	for key, values := range e.Raw {
		if slices.Contains(byField, key) {
			return nil, fmt.Errorf("%s is in both the fields and the raw tags of one edit", key)
		}
		set(key, values...)
	}
	for _, key := range changedKeys(current, out) {
		if err := fits(fam, key, out, slices.Contains(byField, key)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (n numbered) apply(fam family, current, fields map[string][]string, set func(string, ...string)) error {
	numEdit, numGiven := fields[n.name]
	totalEdit, totalGiven := fields[n.total]
	if !numGiven && !totalGiven {
		return nil
	}
	oldNum, oldTotal := n.read(fam, current)
	num, total := oldNum, oldTotal
	if numGiven {
		v := nonEmpty(numEdit)
		if len(v) > 1 {
			return &FieldError{n.name, "more than one value"}
		}
		var slash string
		num, slash, _ = strings.Cut(strings.Join(v, ""), "/")
		num, slash = strings.TrimSpace(num), strings.TrimSpace(slash)
		if slash != "" && !totalGiven {
			total = slash // "3/12" typed into the number
		}
	}
	if totalGiven {
		v := nonEmpty(totalEdit)
		if len(v) > 1 {
			return &FieldError{n.total, "more than one value"}
		}
		total = strings.Join(v, "")
		if strings.Contains(total, "/") {
			return &FieldError{n.total, "not a number"}
		}
	}
	if fam == mp4 {
		var err error
		if num, err = mp4Number(n.name, num); err != nil {
			return err
		}
		if total, err = mp4Number(n.total, total); err != nil {
			return err
		}
	}
	if num == oldNum && total == oldTotal {
		return nil
	}

	if fam == vorbis {
		set(n.key, num)
		set(n.totalKey, total)
		// Many taggers write both names; the second one follows.
		if len(current[n.otherTotalKey]) > 0 {
			set(n.otherTotalKey, total)
		}
		return nil
	}
	set(n.totalKey)
	set(n.otherTotalKey)
	switch {
	case total == "":
		set(n.key, num)
	case num != "":
		set(n.key, num+"/"+total)
	case fam == mp4:
		set(n.key, "0/"+total)
	case fam == asf:
		return &FieldError{n.total, "a total without a number"}
	default:
		set(n.key)
		set(n.totalKey, total)
	}
	return nil
}

// mp4Number is a number as MP4's 16 bits read back: "03" as "3".
func mp4Number(field, s string) (string, error) {
	if s == "" {
		return "", nil
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 1 || v > 0xFFFF {
		return "", &FieldError{field, "only a number from 1 to 65535"}
	}
	return strconv.Itoa(v), nil
}

// changedKeys are the keys whose values differ, sorted.
func changedKeys(before, after map[string][]string) []string {
	var out []string
	for k, v := range after {
		if !slices.Equal(v, before[k]) {
			out = append(out, k)
		}
	}
	for k, v := range before {
		if len(v) > 0 && len(after[k]) == 0 {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// asfKeys are the keys TagLib has a name for in WMA; it drops any other
// without a word.
var asfKeys = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields(`ACOUSTID_FINGERPRINT ACOUSTID_ID ALBUM ALBUMARTIST ALBUMARTISTSORT
		ALBUMSORT ARTIST ARTISTS ARTISTSORT ARTISTWEBPAGE ASIN BARCODE BPM CATALOGNUMBER COMMENT COMPOSER
		CONDUCTOR COPYRIGHT DATE DISCNUMBER DISCSUBTITLE ENCODEDBY ENCODING ENCODINGTIME FILEWEBPAGE GENRE
		INITIALKEY ISRC LABEL LANGUAGE LYRICIST LYRICS MEDIA MOOD MUSICBRAINZ_ALBUMARTISTID
		MUSICBRAINZ_ALBUMID MUSICBRAINZ_ARTISTID MUSICBRAINZ_RELEASEGROUPID MUSICBRAINZ_RELEASETRACKID
		MUSICBRAINZ_TRACKID MUSICBRAINZ_WORKID MUSICIP_PUID ORIGINALALBUM ORIGINALARTIST ORIGINALDATE
		ORIGINALFILENAME ORIGINALLYRICIST PRODUCER RELEASECOUNTRY RELEASESTATUS RELEASETYPE REMIXER SCRIPT
		SUBTITLE TITLE TITLESORT TRACKNUMBER WORK`) {
		m[k] = true
	}
	return m
}()

// fits is ErrField for values the format would lose or change. It may put
// them into the form the format gives back.
func fits(fam family, key string, tags map[string][]string, byField bool) error {
	values := tags[key]
	if len(values) == 0 {
		return nil
	}
	bad := func(reason string) error { return &FieldError{fieldName(key), reason} }
	if key == "" || strings.IndexFunc(key, func(r rune) bool { return r < ' ' || r > '}' || r == '=' }) >= 0 ||
		strings.ToUpper(key) != key {
		return bad("not a tag's name")
	}
	for _, v := range values {
		// A vertical tab is what separates values on their way to TagLib.
		if strings.ContainsAny(v, "\x00\v") || !utf8.ValidString(v) {
			return bad("a character tags cannot hold")
		}
	}
	single := func() error {
		if len(values) > 1 {
			return bad("more than one value")
		}
		return nil
	}
	switch fam {
	case id3:
		switch key {
		case "MUSICBRAINZ_TRACKID": // a UFID frame, of up to 64 bytes
			if len(values[0]) > 64 {
				return bad("longer than 64 bytes")
			}
			return single()
		case "GENRE":
			// A number is one of ID3v1's genres and reads back as its name.
			for _, v := range values {
				if n, err := strconv.Atoi(strings.Trim(v, "()")); err == nil && n >= 0 && n < 256 {
					return bad("a number, which ID3 takes for a genre of its list")
				}
			}
		}
	case mp4:
		if key == "COMPILATION" {
			switch strings.ToLower(values[0]) {
			case "1", "true", "yes":
				tags[key] = []string{"1"}
			case "0", "false", "no":
				tags[key] = []string{"0"}
			default:
				return bad("only yes or no")
			}
			return single()
		}
	case asf:
		if !asfKeys[key] {
			return bad("WMA has no such tag")
		}
		// TagLib and other readers disagree on the order of several. An
		// undo may put back what the file had.
		if byField {
			return single()
		}
	}
	return nil
}
