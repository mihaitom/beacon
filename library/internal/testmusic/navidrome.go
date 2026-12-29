package testmusic

import (
	"strconv"
	"testing"
)

// The MusicBrainz ids NavidromeLibrary tags with.
const (
	MBIDBeatles               = "b10bbbfc-cf9e-42e0-be17-e2c3e1d2600d"
	MBIDAbbeyRoad             = "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d"
	MBIDAbbeyRoadGroup        = "f1e2d3c4-b5a6-4978-8a9b-0c1d2e3f4a5b"
	MBIDComeTogether          = "c1d2e3f4-a5b6-4c7d-8e9f-0a1b2c3d4e5f"
	MBIDComeTogetherRecording = "d1e2f3a4-b5c6-4d7e-8f9a-0b1c2d3e4f5a"
	MBIDSomething             = "e1f2a3b4-c5d6-4e7f-8a9b-0c1d2e3f4a5b"
	MBIDSomethingRecording    = "f1a2b3c4-d5e6-4f7a-8b9c-0d1e2f3a4b5c"
)

// NavidromeLibrary writes the library of Navidrome's e2e suite
// (server/subsonic/e2e, v0.65.0) into root: 7 artists, 8 albums, 20 songs,
// 4 genres. Formats the generator cannot write (DSD, ALAC, MKA) are
// replaced by ones it can, under titles that say so; the counts are
// Navidrome's.
func NavidromeLibrary(t testing.TB, root string) {
	album := func(artist, name string, year int, genre string, extra ...string) func(int, string, ...string) map[string][]string {
		return func(track int, title string, more ...string) map[string][]string {
			tags := Song(title, artist, name, track)
			tags["ALBUMARTIST"] = []string{artist}
			tags["DATE"] = []string{strconv.Itoa(year)}
			tags["GENRE"] = []string{genre}
			for _, kv := range [][]string{extra, more} {
				for i := 0; i+1 < len(kv); i += 2 {
					tags[kv[i]] = []string{kv[i+1]}
				}
			}
			return tags
		}
	}
	abbeyRoad := album("The Beatles", "Abbey Road", 1969, "Rock", "MUSICBRAINZ_ARTISTID", MBIDBeatles,
		"MUSICBRAINZ_ALBUMARTISTID", MBIDBeatles, "MUSICBRAINZ_ALBUMID", MBIDAbbeyRoad,
		"MUSICBRAINZ_RELEASEGROUPID", MBIDAbbeyRoadGroup)
	help := album("The Beatles", "Help!", 1965, "Rock")
	ledZep := album("Led Zeppelin", "IV", 1971, "Rock")
	kindOfBlue := album("Miles Davis", "Kind of Blue", 1959, "Jazz")
	pop := album("Various", "Pop", 2020, "Pop")
	bebop := album("シートベルツ", "COWBOY BEBOP", 1998, "Jazz")
	formats := album("Test Artist", "Transcode Formats", 2024, "Test")
	lyrics := album("Lyric Tester", "Lyrics", 2024, "Test")

	for path, tags := range map[string]map[string][]string{
		"Rock/The Beatles/Abbey Road/01 - Come Together.mp3": abbeyRoad(1, "Come Together",
			"MUSICBRAINZ_RELEASETRACKID", MBIDComeTogether, "MUSICBRAINZ_TRACKID", MBIDComeTogetherRecording, "BPM", "120"),
		"Rock/The Beatles/Abbey Road/02 - Something.mp3": abbeyRoad(2, "Something",
			"MUSICBRAINZ_RELEASETRACKID", MBIDSomething, "MUSICBRAINZ_TRACKID", MBIDSomethingRecording),
		"Rock/The Beatles/Help!/01 - Help.mp3":                  help(1, "Help!"),
		"Rock/Led Zeppelin/IV/01 - Stairway To Heaven.mp3":      ledZep(1, "Stairway To Heaven"),
		"Jazz/Miles Davis/Kind of Blue/01 - So What.mp3":        kindOfBlue(1, "So What"),
		"Pop/01 - Standalone Track.mp3":                         pop(1, "Standalone Track"),
		"CJK/シートベルツ/COWBOY BEBOP/01 - プラチナ・ジェット.mp3":            bebop(1, "プラチナ・ジェット"),
		"Test/Transcode Formats/01 - TC FLAC Standard.flac":     formats(1, "TC FLAC Standard"),
		"Test/Transcode Formats/02 - TC FLAC HiRes.flac":        formats(2, "TC FLAC HiRes"),
		"Test/Transcode Formats/03 - TC AAC Track.m4a":          formats(3, "TC AAC Track"),
		"Test/Transcode Formats/04 - TC Vorbis Track.ogg":       formats(4, "TC Vorbis Track"),
		"Test/Transcode Formats/05 - TC Opus Track.opus":        formats(5, "TC Opus Track"),
		"Test/Transcode Formats/06 - TC MP3 Track.mp3":          formats(6, "TC MP3 Track"),
		"Test/Transcode Formats/07 - TC FLAC Multichannel.flac": formats(7, "TC FLAC Multichannel"),
		"Lyrics/Embedded/01 - Embedded Enhanced LRC.mp3":        lyrics(1, "Embedded Enhanced LRC"),
		"Lyrics/Embedded/02 - Embedded Plain.mp3":               lyrics(2, "Embedded Plain", "LYRICS", "A plain line"),
		"Lyrics/Embedded/03 - Embedded TTML.mp3":                lyrics(3, "Embedded TTML"),
		"Lyrics/Sidecar/01 - Sidecar LRC.mp3":                   lyrics(4, "Sidecar LRC"),
		"Lyrics/Sidecar/02 - Sidecar SRT.mp3":                   lyrics(5, "Sidecar SRT"),
		"Lyrics/Sidecar/03 - Sidecar YAML.mp3":                  lyrics(6, "Sidecar YAML"),
	} {
		Write(t, root, path, tags)
	}
}

// SplitCredits writes an album whose album artist sings on none of its
// songs, with a guest on one: an artist that is only an album artist, one
// that is only a song's, and one credited beside another. 3 artists, 1
// album, 2 songs.
func SplitCredits(t testing.TB, root string) {
	for i, s := range [][2]string{{"Solo Song", "Solo Singer"}, {"Duet Song", "Solo Singer feat. Guest Star"}} {
		tags := Song(s[0], s[1], "Split Credits", i+1)
		tags["ALBUMARTIST"] = []string{"The Compilers"}
		tags["DATE"] = []string{"2001"}
		tags["GENRE"] = []string{"Pop"}
		Write(t, root, "Split/0"+strconv.Itoa(i+1)+" - "+s[0]+".mp3", tags)
	}
}

// SortNames writes two albums whose order depends on articles, discs and
// release dates, with dates in full, in part and none, and sort names that
// put an artist where its name without the article does. 2 artists, 2
// albums, 5 songs.
func SortNames(t testing.TB, root string) {
	for _, s := range []struct {
		title, artist, sort, album, disc string
		track                            int
		dates                            [3]string // DATE, ORIGINALDATE, RELEASEDATE
	}{
		{"The Zenith", "The Archers", "Archers, The", "The Zoo", "1", 2, [3]string{"1999-05-17", "1999", "2010-03"}},
		{"Élan", "The Archers", "Archers, The", "The Zoo", "1", 1, [3]string{"1999", "1999-05", "2010-03-04"}},
		{"Aftermath", "The Archers", "Archers, The", "The Zoo", "2", 1, [3]string{"1999-05-17", "1999-05-17", "2010"}},
		{"Quarry", "The Moles", "", "A Burrow", "", 2, [3]string{}},
		{"Tunnel", "The Moles", "", "A Burrow", "", 1, [3]string{}},
	} {
		tags := Song(s.title, s.artist, s.album, s.track)
		tags["ALBUMARTIST"] = []string{s.artist}
		tags["GENRE"] = []string{"Sorting"}
		if s.sort != "" {
			tags["ARTISTSORT"], tags["ALBUMARTISTSORT"] = []string{s.sort}, []string{s.sort}
		}
		if s.disc != "" {
			tags["DISCNUMBER"] = []string{s.disc}
		}
		for i, key := range []string{"DATE", "ORIGINALDATE", "RELEASEDATE"} {
			if s.dates[i] != "" {
				tags[key] = []string{s.dates[i]}
			}
		}
		Write(t, root, "Sorting/"+s.album+"/"+s.disc+strconv.Itoa(s.track)+" - "+s.title+".mp3", tags)
	}
}
