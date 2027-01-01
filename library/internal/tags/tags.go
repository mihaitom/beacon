// Package tags turns what TagLib reads from a file into the fields the
// library stores: one place that knows which tag means what, so the scanner
// never looks at a raw key.
package tags

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ReadVersion goes up whenever Parse reads a file differently, or what is
// stored from it is worked out differently (2: Fold keeps Japanese and
// other non-Latin marks, so song order titles change; 3: whether a file has
// a title of its own; 4: numbers of a vinyl's side; 5: who the album artist's
// first MusicBrainz id is). A library read with an
// older one has every file read again on its next scan, since an unchanged
// file is otherwise never looked at twice.
const ReadVersion = 5

// VariousArtistsMBID is MusicBrainz' "Various Artists", the album artist
// of a compilation that names none.
const (
	VariousArtists     = "Various Artists"
	VariousArtistsMBID = "89ad4ac3-39f7-470e-963a-56509c546377"
)

// Credit is one artist of a song or an album.
type Credit struct {
	Name string
	Sort string
	MBID string
}

// ReplayGain holds what the file says; nil where it says nothing, which is
// not the same as 0 dB.
type ReplayGain struct {
	TrackGain *float64
	TrackPeak *float64
	AlbumGain *float64
	AlbumPeak *float64
}

// Properties are the audio stream's, as TagLib reports them.
type Properties struct {
	Duration   float64 // seconds
	BitRate    int     // kbit/s
	SampleRate int
	BitDepth   int
	Channels   int
	HasPicture bool
}

// Track is everything the library keeps of one file's tags.
type Track struct {
	Title     string
	SortTitle string

	Artists       []Credit
	DisplayArtist string

	AlbumArtists       []Credit
	DisplayAlbumArtist string
	// The first of its MusicBrainz ids, see AlbumArtistByID.
	albumArtistID string

	Album        string
	SortAlbum    string
	AlbumVersion string

	Track, Disc  int
	TrackSide    string // "A1", for a number that is none; Track is 0 then
	DiscSubtitle string

	Date, OriginalDate, ReleaseDate    string
	Year, OriginalYear, ReleaseYear    int
	Genres, ISRC, Labels, ReleaseTypes []string
	Moods                              []string
	Compilation                        bool
	Comment                            string
	Lyrics                             string
	BPM                                int
	ExplicitStatus                     string

	MBReleaseTrackID string
	MBRecordingID    string
	MBAlbumID        string
	MBReleaseGroupID string

	ReplayGain ReplayGain
}

// Separators inside a single ARTIST or ALBUMARTIST value, the same set
// Navidrome splits on by default and in any case ("Feat."), so both group a
// library alike. " & " is left out on purpose: it is part of too many band
// names.
var artistSeparators = regexp.MustCompile(`(?i) / | feat\. | feat | ft\. | ft |; `)

// Genres are split more eagerly, again as Navidrome does.
var genreSeparators = regexp.MustCompile(`[;/,]`)

// MBIDs and release types, when a tagger wrote them as one value.
var listSeparators = regexp.MustCompile(`[;/]`)

// Parse reads a file's tags, keyed as TagLib's property map keys them.
func Parse(raw map[string][]string) Track {
	t := Track{}
	get := func(key string) string { return first(raw[key]) }

	t.Title = get("TITLE")
	t.SortTitle = get("TITLESORT")
	t.Album = get("ALBUM")
	t.SortAlbum = get("ALBUMSORT")
	// ID3 keeps MusicBrainz' release comment in a TXXX frame TagLib does not
	// know, so it arrives under its own description, spaces and all.
	t.AlbumVersion = firstOf(raw, "ALBUMVERSION", "MUSICBRAINZ_ALBUMCOMMENT", "MUSICBRAINZ ALBUM COMMENT", "RELEASECOMMENT")

	t.Artists = credits(raw, "ARTISTS", "ARTIST", "ARTISTSORT", "MUSICBRAINZ_ARTISTID")
	t.DisplayArtist = displayName(raw["ARTIST"], t.Artists)

	t.Track, _ = numberAndTotal(get("TRACKNUMBER"))
	t.TrackSide = vinylSide(get("TRACKNUMBER"))
	t.Disc, _ = numberAndTotal(get("DISCNUMBER"))
	t.DiscSubtitle = get("DISCSUBTITLE")

	t.Date = firstOf(raw, "DATE", "YEAR")
	t.OriginalDate = firstOf(raw, "ORIGINALDATE", "ORIGINALYEAR")
	t.ReleaseDate = get("RELEASEDATE")
	t.Year = yearOf(t.Date)
	t.OriginalYear = yearOf(t.OriginalDate)
	t.ReleaseYear = yearOf(t.ReleaseDate)

	t.Genres = splitAll(raw["GENRE"], genreSeparators)
	t.ISRC = nonEmpty(raw["ISRC"])
	t.Labels = nonEmpty(raw["LABEL"])
	t.Moods = nonEmpty(raw["MOOD"])
	t.ReleaseTypes = lowerAll(splitAll(append(append([]string{}, raw["RELEASETYPE"]...), raw["MUSICBRAINZ_ALBUMTYPE"]...), listSeparators))
	t.Comment = get("COMMENT")
	t.Lyrics = lyricsOf(raw)
	t.BPM = bpm(get("BPM"))
	t.ExplicitStatus = explicitStatus(get("ITUNESADVISORY"))

	t.MBReleaseTrackID = get("MUSICBRAINZ_RELEASETRACKID")
	t.MBRecordingID = get("MUSICBRAINZ_TRACKID")
	t.MBAlbumID = get("MUSICBRAINZ_ALBUMID")
	t.MBReleaseGroupID = get("MUSICBRAINZ_RELEASEGROUPID")

	t.Compilation = truthy(get("COMPILATION"))
	t.AlbumArtists = credits(raw, "ALBUMARTISTS", "ALBUMARTIST", "ALBUMARTISTSORT", "MUSICBRAINZ_ALBUMARTISTID")
	t.DisplayAlbumArtist = displayName(raw["ALBUMARTIST"], t.AlbumArtists)
	t.albumArtistID = strings.ToLower(first(splitAll(raw["MUSICBRAINZ_ALBUMARTISTID"], listSeparators)))
	if len(t.AlbumArtists) == 1 && t.AlbumArtists[0].MBID == VariousArtistsMBID {
		t.Compilation = true
	}
	// Without an album artist, the song's first artist stands in, not the
	// whole credit: "A" and "A feat. B" on one album are one album.
	// Navidrome takes the whole credit here and splits such an album.
	if len(t.AlbumArtists) == 0 {
		switch {
		case t.Compilation:
			t.AlbumArtists = []Credit{{Name: VariousArtists, MBID: VariousArtistsMBID}}
		case len(t.Artists) > 0:
			t.AlbumArtists = []Credit{t.Artists[0]}
		}
		t.DisplayAlbumArtist = joinNames(t.AlbumArtists)
	}

	t.ReplayGain = replayGain(raw)
	return t
}

// lyricsOf takes the other names lyrics go by where LYRICS is empty.
// "LYRICS:ENG" is TagLib's form of an ID3 frame with a description.
// ReadVersion did not go up for it: files read before get theirs when they
// change, which is not worth reading every library again.
func lyricsOf(raw map[string][]string) string {
	if v := firstOf(raw, "LYRICS", "SYNCEDLYRICS", "UNSYNCEDLYRICS"); v != "" {
		return v
	}
	var described []string
	for key := range raw {
		if strings.HasPrefix(key, "LYRICS:") {
			described = append(described, key)
		}
	}
	// Sorted, so that every scan takes the same one.
	slices.Sort(described)
	return firstOf(raw, described...)
}

// credits builds the artist list: the multi-valued tag (ARTISTS) wins over
// the display tag (ARTIST), which is split on the usual separators. MBIDs
// and sort names are only paired with a name where the counts line up;
// a guess would attach one artist's id to another.
func credits(raw map[string][]string, multiKey, displayKey, sortKey, mbidKey string) []Credit {
	names := nonEmpty(raw[multiKey])
	if len(names) == 0 {
		names = splitAll(raw[displayKey], artistSeparators)
	}
	if len(names) == 0 {
		return nil
	}
	mbids := splitAll(raw[mbidKey], listSeparators)
	sorts := nonEmpty(raw[sortKey])
	out := make([]Credit, len(names))
	for i, name := range names {
		out[i].Name = name
		if len(mbids) == len(names) {
			out[i].MBID = strings.ToLower(mbids[i])
		}
		if len(sorts) == len(names) {
			out[i].Sort = sorts[i]
		}
	}
	return out
}

// displayName is how the file itself writes the credit ("A feat. B"), or
// the names joined where it has none.
func displayName(display []string, credits []Credit) string {
	values := nonEmpty(display)
	if len(values) == 1 {
		return values[0]
	}
	return joinNames(credits)
}

func joinNames(credits []Credit) string {
	names := make([]string, len(credits))
	for i, c := range credits {
		names[i] = c.Name
	}
	return strings.Join(names, ", ")
}

// numberAndTotal reads "3", "3/12" and "03".
func numberAndTotal(s string) (int, int) {
	num, total, _ := strings.Cut(strings.TrimSpace(s), "/")
	n, _ := strconv.Atoi(strings.TrimSpace(num))
	t, _ := strconv.Atoi(strings.TrimSpace(total))
	return max(n, 0), max(t, 0)
}

var side = regexp.MustCompile(`^([A-Z]{1,2}[0-9]{1,2}|[A-Z]|AA|BB)\s*(?:/\s*[0-9]*)?$`)

// vinylSide is a track number that names the side of a record: "A1", "B",
// "AA". "" for any other.
func vinylSide(s string) string {
	if m := side.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(s))); m != nil {
		return m[1]
	}
	return ""
}

// yearOf takes the year from "1983", "1983-05-02" or "1983-05".
func yearOf(date string) int {
	date = strings.TrimSpace(date)
	if len(date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil || y < 1 {
		return 0
	}
	return y
}

func bpm(s string) int {
	f, err := strconv.ParseFloat(strings.TrimSpace(strings.ReplaceAll(s, ",", ".")), 64)
	if err != nil || f <= 0 || f > 1000 {
		return 0
	}
	return int(math.Round(f))
}

// explicitStatus maps iTunes' advisory flag to OpenSubsonic's words.
func explicitStatus(s string) string {
	switch strings.TrimSpace(s) {
	case "1", "4":
		return "explicit"
	case "2":
		return "clean"
	}
	return ""
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// replayGain reads ReplayGain 2.0 tags, and Opus' R128 gains where those
// are missing. R128 values are Q7.8 fixed point against -23 LUFS, which is
// 5 dB quieter than ReplayGain's -18.
func replayGain(raw map[string][]string) ReplayGain {
	rg := ReplayGain{
		TrackGain: decibels(first(raw["REPLAYGAIN_TRACK_GAIN"])),
		TrackPeak: number(first(raw["REPLAYGAIN_TRACK_PEAK"])),
		AlbumGain: decibels(first(raw["REPLAYGAIN_ALBUM_GAIN"])),
		AlbumPeak: number(first(raw["REPLAYGAIN_ALBUM_PEAK"])),
	}
	if rg.TrackGain == nil {
		rg.TrackGain = r128(first(raw["R128_TRACK_GAIN"]))
	}
	if rg.AlbumGain == nil {
		rg.AlbumGain = r128(first(raw["R128_ALBUM_GAIN"]))
	}
	return rg
}

func decibels(s string) *float64 {
	s = strings.TrimSpace(s)
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "dB"), "DB"))
	return number(s)
}

func number(s string) *float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(strings.ReplaceAll(s, ",", ".")), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

func r128(s string) *float64 {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	db := float64(n)/256 + 5
	return &db
}

func first(values []string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func firstOf(raw map[string][]string, keys ...string) string {
	for _, k := range keys {
		if v := first(raw[k]); v != "" {
			return v
		}
	}
	return ""
}

func nonEmpty(values []string) []string {
	var out []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// splitAll splits every value on every separator and drops duplicates,
// keeping the first spelling and the order.
func splitAll(values []string, separators *regexp.Regexp) []string {
	var parts []string
	for _, v := range nonEmpty(values) {
		parts = append(parts, nonEmpty(separators.Split(v, -1))...)
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		key := strings.ToLower(p)
		if !seen[key] {
			seen[key] = true
			out = append(out, p)
		}
	}
	return out
}

func lowerAll(values []string) []string {
	for i, v := range values {
		values[i] = strings.ToLower(v)
	}
	return values
}
