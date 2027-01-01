package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// APIVersion is the Subsonic API version answered, the one Navidrome
// reports.
const APIVersion = "1.16.1"

// ServerType is how the library introduces itself in OpenSubsonic's `type`;
// Beacon's frontend and connect recognise it by this.
const ServerType = "beacon"

// Response is the envelope every answer is wrapped in. The shapes follow
// Navidrome's (server/subsonic/responses), so apps that work with it find
// what they expect; only what the library answers so far is here.
type Response struct {
	XMLName       xml.Name `xml:"http://subsonic.org/restapi subsonic-response" json:"-"`
	Status        string   `xml:"status,attr" json:"status"`
	Version       string   `xml:"version,attr" json:"version"`
	Type          string   `xml:"type,attr" json:"type"`
	ServerVersion string   `xml:"serverVersion,attr" json:"serverVersion"`
	OpenSubsonic  bool     `xml:"openSubsonic,attr" json:"openSubsonic"`

	Error                  *Error                 `xml:"error,omitempty" json:"error,omitempty"`
	License                *License               `xml:"license,omitempty" json:"license,omitempty"`
	OpenSubsonicExtensions *[]Extension           `xml:"openSubsonicExtensions,omitempty" json:"openSubsonicExtensions,omitempty"`
	TokenInfo              *TokenInfo             `xml:"tokenInfo,omitempty" json:"tokenInfo,omitempty"`
	TranscodeDecision      *TranscodeDecision     `xml:"transcodeDecision,omitempty" json:"transcodeDecision,omitempty"`
	Bookmarks              *Bookmarks             `xml:"bookmarks,omitempty" json:"bookmarks,omitempty"`
	MusicFolders           *MusicFolders          `xml:"musicFolders,omitempty" json:"musicFolders,omitempty"`
	Indexes                *Indexes               `xml:"indexes,omitempty" json:"indexes,omitempty"`
	Directory              *Directory             `xml:"directory,omitempty" json:"directory,omitempty"`
	AlbumList              *AlbumList             `xml:"albumList,omitempty" json:"albumList,omitempty"`
	SearchResult2          *SearchResult2         `xml:"searchResult2,omitempty" json:"searchResult2,omitempty"`
	Starred                *SearchResult2         `xml:"starred,omitempty" json:"starred,omitempty"`
	Artists                *Artists               `xml:"artists,omitempty" json:"artists,omitempty"`
	Artist                 *ArtistWithAlbums      `xml:"artist,omitempty" json:"artist,omitempty"`
	Album                  *AlbumWithSongs        `xml:"album,omitempty" json:"album,omitempty"`
	Song                   *Child                 `xml:"song,omitempty" json:"song,omitempty"`
	AlbumList2             *AlbumList2            `xml:"albumList2,omitempty" json:"albumList2,omitempty"`
	RandomSongs            *Songs                 `xml:"randomSongs,omitempty" json:"randomSongs,omitempty"`
	SongsByGenre           *Songs                 `xml:"songsByGenre,omitempty" json:"songsByGenre,omitempty"`
	Genres                 *Genres                `xml:"genres,omitempty" json:"genres,omitempty"`
	SearchResult3          *SearchResult3         `xml:"searchResult3,omitempty" json:"searchResult3,omitempty"`
	Starred2               *SearchResult3         `xml:"starred2,omitempty" json:"starred2,omitempty"`
	NowPlaying             *NowPlaying            `xml:"nowPlaying,omitempty" json:"nowPlaying,omitempty"`
	ArtistInfo             *ArtistInfo            `xml:"artistInfo,omitempty" json:"artistInfo,omitempty"`
	ArtistInfo2            *ArtistInfo2           `xml:"artistInfo2,omitempty" json:"artistInfo2,omitempty"`
	AlbumInfo              *AlbumInfo             `xml:"albumInfo,omitempty" json:"albumInfo,omitempty"`
	SimilarSongs           *Songs                 `xml:"similarSongs,omitempty" json:"similarSongs,omitempty"`
	SimilarSongs2          *Songs                 `xml:"similarSongs2,omitempty" json:"similarSongs2,omitempty"`
	TopSongs               *Songs                 `xml:"topSongs,omitempty" json:"topSongs,omitempty"`
	Playlists              *Playlists             `xml:"playlists,omitempty" json:"playlists,omitempty"`
	Playlist               *PlaylistWithSongs     `xml:"playlist,omitempty" json:"playlist,omitempty"`
	PlayQueue              *PlayQueue             `xml:"playQueue,omitempty" json:"playQueue,omitempty"`
	PlayQueueByIndex       *PlayQueueByIndex      `xml:"playQueueByIndex,omitempty" json:"playQueueByIndex,omitempty"`
	InternetRadioStations  *InternetRadioStations `xml:"internetRadioStations,omitempty" json:"internetRadioStations,omitempty"`
	User                   *User                  `xml:"user,omitempty" json:"user,omitempty"`
	Users                  *Users                 `xml:"users,omitempty" json:"users,omitempty"`
	ScanStatus             *ScanStatus            `xml:"scanStatus,omitempty" json:"scanStatus,omitempty"`
	Lyrics                 *Lyrics                `xml:"lyrics,omitempty" json:"lyrics,omitempty"`
	LyricsList             *LyricsList            `xml:"lyricsList,omitempty" json:"lyricsList,omitempty"`
	SonicMatches           *[]SonicMatch          `xml:"sonicMatch,omitempty" json:"sonicMatch,omitempty"`
}

// Error codes from the Subsonic API.
const (
	ErrGeneric      = 0
	ErrMissingParam = 10
	ErrWrongLogin   = 40
	ErrNotSupported = 42
	// OpenSubsonic's apiKey: sent with u, p, t or s, or not one.
	ErrConflictingAuth = 43
	ErrInvalidAPIKey   = 44
	ErrNotAuthorized   = 50
	ErrNotFound        = 70
)

type Error struct {
	Code    int    `xml:"code,attr" json:"code"`
	Message string `xml:"message,attr" json:"message"`
}

type License struct {
	Valid bool `xml:"valid,attr" json:"valid"`
}

// SonicMatch is a song with its similarity, an element of its own in XML
// as Navidrome sends it.
type SonicMatch struct {
	Entry      Child   `xml:"entry" json:"entry"`
	Similarity float64 `xml:"similarity" json:"similarity"`
}

type Extension struct {
	Name     string  `xml:"name,attr" json:"name"`
	Versions []int32 `xml:"versions" json:"versions"`
}

type MusicFolder struct {
	ID   int64  `xml:"id,attr" json:"id"`
	Name string `xml:"name,attr" json:"name"`
}

type MusicFolders struct {
	Folders []MusicFolder `xml:"musicFolder" json:"musicFolder,omitempty"`
}

type ArtistRef struct {
	ID   string `xml:"id,attr" json:"id"`
	Name string `xml:"name,attr" json:"name"`
}

type ItemGenre struct {
	Name string `xml:"name,attr" json:"name"`
}

// Array is a list sent as [] when empty, never as null: what OpenSubsonic
// clients expect of a list field they were promised.
type Array[T any] []T

func (a Array[T]) MarshalJSON() ([]byte, error) {
	if len(a) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal([]T(a))
}

type ItemDate struct {
	Year  int `xml:"year,attr,omitempty" json:"year,omitempty"`
	Month int `xml:"month,attr,omitempty" json:"month,omitempty"`
	Day   int `xml:"day,attr,omitempty" json:"day,omitempty"`
}

// MarshalXML leaves an empty date out, as Navidrome does; in JSON it is {}.
func (d ItemDate) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	if d == (ItemDate{}) {
		return nil
	}
	type itemDate ItemDate
	return e.EncodeElement(itemDate(d), start)
}

type RecordLabel struct {
	Name string `xml:"name,attr" json:"name"`
}

type ReplayGain struct {
	TrackGain    *float64 `xml:"trackGain,attr,omitempty" json:"trackGain,omitempty"`
	AlbumGain    *float64 `xml:"albumGain,attr,omitempty" json:"albumGain,omitempty"`
	TrackPeak    *float64 `xml:"trackPeak,attr,omitempty" json:"trackPeak,omitempty"`
	AlbumPeak    *float64 `xml:"albumPeak,attr,omitempty" json:"albumPeak,omitempty"`
	BaseGain     *float64 `xml:"baseGain,attr,omitempty" json:"baseGain,omitempty"`
	FallbackGain *float64 `xml:"fallbackGain,attr,omitempty" json:"fallbackGain,omitempty"`
}

// MarshalXML leaves an empty element out, as Navidrome does; in JSON it is {}.
func (r ReplayGain) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	if r == (ReplayGain{}) {
		return nil
	}
	type replayGain ReplayGain
	return e.EncodeElement(replayGain(r), start)
}

type Contributor struct {
	Role    string    `xml:"role,attr" json:"role"`
	SubRole string    `xml:"subRole,attr,omitempty" json:"subRole,omitempty"`
	Artist  ArtistRef `xml:"artist" json:"artist"`
}

type DiscTitle struct {
	Disc     int    `xml:"disc,attr" json:"disc"`
	Title    string `xml:"title,attr" json:"title"`
	CoverArt string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
}

type Work struct {
	Name          string `xml:"name,attr" json:"name"`
	MusicBrainzID string `xml:"musicBrainzId,attr,omitempty" json:"musicBrainzId,omitempty"`
}

type Movement struct {
	Name   string `xml:"name,attr" json:"name"`
	Number int    `xml:"number,attr,omitempty" json:"number,omitempty"`
	Count  int    `xml:"count,attr,omitempty" json:"count,omitempty"`
}

// The OpenSubsonic parts of a song, an album, an artist and a playlist are
// their own structs, embedded by pointer as in Navidrome, so an answer
// for a legacy app (clients.go) can leave them out.

// Child is a song, or an album as a directory (Subsonic v1).
type Child struct {
	ID                    string     `xml:"id,attr" json:"id"`
	Parent                string     `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	IsDir                 bool       `xml:"isDir,attr" json:"isDir"`
	Title                 string     `xml:"title,attr" json:"title"`
	Name                  string     `xml:"name,attr,omitempty" json:"name,omitempty"`
	Album                 string     `xml:"album,attr,omitempty" json:"album,omitempty"`
	Artist                string     `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	Track                 int        `xml:"track,attr,omitempty" json:"track,omitempty"`
	Year                  int        `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre                 string     `xml:"genre,attr,omitempty" json:"genre,omitempty"`
	CoverArt              string     `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	Size                  int64      `xml:"size,attr,omitempty" json:"size,omitempty"`
	ContentType           string     `xml:"contentType,attr,omitempty" json:"contentType,omitempty"`
	Suffix                string     `xml:"suffix,attr,omitempty" json:"suffix,omitempty"`
	Starred               *time.Time `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	TranscodedContentType string     `xml:"transcodedContentType,attr,omitempty" json:"transcodedContentType,omitempty"`
	TranscodedSuffix      string     `xml:"transcodedSuffix,attr,omitempty" json:"transcodedSuffix,omitempty"`
	Duration              int        `xml:"duration,attr,omitempty" json:"duration,omitempty"`
	BitRate               int        `xml:"bitRate,attr,omitempty" json:"bitRate,omitempty"`
	Path                  string     `xml:"path,attr,omitempty" json:"path,omitempty"`
	PlayCount             int64      `xml:"playCount,attr,omitempty" json:"playCount,omitempty"`
	DiscNumber            int        `xml:"discNumber,attr,omitempty" json:"discNumber,omitempty"`
	Created               *time.Time `xml:"created,attr,omitempty" json:"created,omitempty"`
	AlbumID               string     `xml:"albumId,attr,omitempty" json:"albumId,omitempty"`
	ArtistID              string     `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	Type                  string     `xml:"type,attr,omitempty" json:"type,omitempty"`
	UserRating            int        `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	AverageRating         float64    `xml:"averageRating,attr,omitempty" json:"averageRating,omitempty"`
	// An album as a directory (Subsonic v1) only.
	SongCount int  `xml:"songCount,attr,omitempty" json:"songCount,omitempty"`
	IsVideo   bool `xml:"isVideo,attr,omitempty" json:"isVideo,omitempty"`
	// Milliseconds, where the account has a bookmark in the song.
	BookmarkPosition   int64 `xml:"bookmarkPosition,attr,omitempty" json:"bookmarkPosition,omitempty"`
	*OpenSubsonicChild `xml:",omitempty" json:",omitempty"`
}

// OpenSubsonicChild is always sent to OpenSubsonic apps, empty where the
// file has nothing.
type OpenSubsonicChild struct {
	Played             *time.Time         `xml:"played,attr,omitempty" json:"played,omitempty"`
	BPM                int                `xml:"bpm,attr,omitempty" json:"bpm"`
	Comment            string             `xml:"comment,attr,omitempty" json:"comment"`
	SortName           string             `xml:"sortName,attr,omitempty" json:"sortName"`
	MediaType          string             `xml:"mediaType,attr,omitempty" json:"mediaType"`
	MusicBrainzID      string             `xml:"musicBrainzId,attr,omitempty" json:"musicBrainzId"`
	ISRC               Array[string]      `xml:"isrc,omitempty" json:"isrc"`
	Genres             Array[ItemGenre]   `xml:"genres,omitempty" json:"genres"`
	ReplayGain         ReplayGain         `xml:"replayGain,omitempty" json:"replayGain"`
	ChannelCount       int                `xml:"channelCount,attr,omitempty" json:"channelCount"`
	SamplingRate       int                `xml:"samplingRate,attr,omitempty" json:"samplingRate"`
	BitDepth           int                `xml:"bitDepth,attr,omitempty" json:"bitDepth"`
	Moods              Array[string]      `xml:"moods,omitempty" json:"moods"`
	Artists            Array[ArtistRef]   `xml:"artists,omitempty" json:"artists"`
	DisplayArtist      string             `xml:"displayArtist,attr,omitempty" json:"displayArtist"`
	AlbumArtists       Array[ArtistRef]   `xml:"albumArtists,omitempty" json:"albumArtists"`
	DisplayAlbumArtist string             `xml:"displayAlbumArtist,attr,omitempty" json:"displayAlbumArtist"`
	Contributors       Array[Contributor] `xml:"contributors,omitempty" json:"contributors"`
	DisplayComposer    string             `xml:"displayComposer,attr,omitempty" json:"displayComposer"`
	ExplicitStatus     string             `xml:"explicitStatus,attr,omitempty" json:"explicitStatus"`
	Groupings          Array[string]      `xml:"groupings,omitempty" json:"groupings"`
	Works              Array[Work]        `xml:"works,omitempty" json:"works"`
	Movements          Array[Movement]    `xml:"movements,omitempty" json:"movements"`
}

type Songs struct {
	Songs []Child `xml:"song" json:"song,omitempty"`
}

type ArtistID3 struct {
	ID                     string     `xml:"id,attr" json:"id"`
	Name                   string     `xml:"name,attr" json:"name"`
	CoverArt               string     `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	AlbumCount             int        `xml:"albumCount,attr" json:"albumCount"`
	Starred                *time.Time `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating             int        `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	AverageRating          float64    `xml:"averageRating,attr,omitempty" json:"averageRating,omitempty"`
	ArtistImageURL         string     `xml:"artistImageUrl,attr,omitempty" json:"artistImageUrl,omitempty"`
	*OpenSubsonicArtistID3 `xml:",omitempty" json:",omitempty"`
}

type OpenSubsonicArtistID3 struct {
	MusicBrainzID string `xml:"musicBrainzId,attr,omitempty" json:"musicBrainzId"`
	SortName      string `xml:"sortName,attr,omitempty" json:"sortName"`
	// Disambiguation is Beacon's own: which artist of several of that name.
	Disambiguation string        `xml:"disambiguation,attr,omitempty" json:"disambiguation,omitempty"`
	Roles          Array[string] `xml:"roles,omitempty" json:"roles"`
}

type Index struct {
	Name    string      `xml:"name,attr" json:"name"`
	Artists []ArtistID3 `xml:"artist" json:"artist"`
}

type Artists struct {
	Index           []Index `xml:"index" json:"index,omitempty"`
	LastModified    int64   `xml:"lastModified,attr" json:"lastModified"`
	IgnoredArticles string  `xml:"ignoredArticles,attr" json:"ignoredArticles"`
}

type ArtistWithAlbums struct {
	ArtistID3
	Album []AlbumID3 `xml:"album" json:"album,omitempty"`
}

type AlbumID3 struct {
	ID                    string     `xml:"id,attr" json:"id"`
	Name                  string     `xml:"name,attr" json:"name"`
	Artist                string     `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	ArtistID              string     `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	CoverArt              string     `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	SongCount             int        `xml:"songCount,attr" json:"songCount"`
	Duration              int        `xml:"duration,attr" json:"duration"`
	PlayCount             int64      `xml:"playCount,attr,omitempty" json:"playCount,omitempty"`
	Created               time.Time  `xml:"created,attr" json:"created"`
	Starred               *time.Time `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	Year                  int        `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre                 string     `xml:"genre,attr,omitempty" json:"genre,omitempty"`
	*OpenSubsonicAlbumID3 `xml:",omitempty" json:",omitempty"`
}

// OpenSubsonicAlbumID3 sends userRating 0 for an unrated album, as
// Navidrome does, against the specification's minimum of 1.
type OpenSubsonicAlbumID3 struct {
	Played              *time.Time         `xml:"played,attr,omitempty" json:"played,omitempty"`
	UserRating          int                `xml:"userRating,attr,omitempty" json:"userRating"`
	AverageRating       float64            `xml:"averageRating,attr,omitempty" json:"averageRating,omitempty"`
	Genres              Array[ItemGenre]   `xml:"genres,omitempty" json:"genres"`
	MusicBrainzID       string             `xml:"musicBrainzId,attr,omitempty" json:"musicBrainzId"`
	IsCompilation       bool               `xml:"isCompilation,attr,omitempty" json:"isCompilation"`
	SortName            string             `xml:"sortName,attr,omitempty" json:"sortName"`
	DiscTitles          Array[DiscTitle]   `xml:"discTitles,omitempty" json:"discTitles"`
	OriginalReleaseDate ItemDate           `xml:"originalReleaseDate,omitempty" json:"originalReleaseDate"`
	ReleaseDate         ItemDate           `xml:"releaseDate,omitempty" json:"releaseDate"`
	ReleaseTypes        Array[string]      `xml:"releaseTypes,omitempty" json:"releaseTypes"`
	RecordLabels        Array[RecordLabel] `xml:"recordLabels,omitempty" json:"recordLabels"`
	Moods               Array[string]      `xml:"moods,omitempty" json:"moods"`
	Artists             Array[ArtistRef]   `xml:"artists,omitempty" json:"artists"`
	DisplayArtist       string             `xml:"displayArtist,attr,omitempty" json:"displayArtist"`
	ExplicitStatus      string             `xml:"explicitStatus,attr,omitempty" json:"explicitStatus"`
	Version             string             `xml:"version,attr,omitempty" json:"version"`
}

type AlbumWithSongs struct {
	AlbumID3
	Song []Child `xml:"song" json:"song,omitempty"`
}

type AlbumList2 struct {
	Album []AlbumID3 `xml:"album" json:"album,omitempty"`
}

type Genre struct {
	Name       string `xml:",chardata" json:"value"`
	SongCount  int    `xml:"songCount,attr" json:"songCount"`
	AlbumCount int    `xml:"albumCount,attr" json:"albumCount"`
}

type Genres struct {
	Genre []Genre `xml:"genre" json:"genre,omitempty"`
}

type SearchResult3 struct {
	Artist []ArtistID3 `xml:"artist" json:"artist,omitempty"`
	Album  []AlbumID3  `xml:"album" json:"album,omitempty"`
	Song   []Child     `xml:"song" json:"song,omitempty"`
}

type NowPlaying struct {
	Entry []NowPlayingEntry `xml:"entry" json:"entry,omitempty"`
}

type NowPlayingEntry struct {
	Child
	Username     string  `xml:"username,attr" json:"username"`
	MinutesAgo   int     `xml:"minutesAgo,attr" json:"minutesAgo"`
	PlayerID     int     `xml:"playerId,attr" json:"playerId"`
	PlayerName   string  `xml:"playerName,attr,omitempty" json:"playerName,omitempty"`
	State        string  `xml:"state,attr" json:"state"`
	PositionMs   int64   `xml:"positionMs,attr" json:"positionMs"`
	PlaybackRate float64 `xml:"playbackRate,attr" json:"playbackRate"`
}

type ArtistInfoBase struct {
	Biography      string `xml:"biography,omitempty" json:"biography,omitempty"`
	MusicBrainzID  string `xml:"musicBrainzId,omitempty" json:"musicBrainzId,omitempty"`
	LastFmURL      string `xml:"lastFmUrl,omitempty" json:"lastFmUrl,omitempty"`
	SmallImageURL  string `xml:"smallImageUrl,omitempty" json:"smallImageUrl,omitempty"`
	MediumImageURL string `xml:"mediumImageUrl,omitempty" json:"mediumImageUrl,omitempty"`
	LargeImageURL  string `xml:"largeImageUrl,omitempty" json:"largeImageUrl,omitempty"`
	// PictureCredit is Beacon's own, for a picture whose licence wants its
	// author named.
	PictureCredit *store.PictureCredit `xml:"pictureCredit,omitempty" json:"pictureCredit,omitempty"`
}

// ArtistInfo is getArtistInfo's: similar artists in Subsonic v1's shape.
type ArtistInfo struct {
	ArtistInfoBase
	SimilarArtists []ArtistV1 `xml:"similarArtist,omitempty" json:"similarArtist,omitempty"`
}

// ArtistInfo2 is getArtistInfo2's: similar artists as ID3 artists.
type ArtistInfo2 struct {
	ArtistInfoBase
	SimilarArtists []ArtistID3 `xml:"similarArtist,omitempty" json:"similarArtist,omitempty"`
}

type AlbumInfo struct {
	Notes          string `xml:"notes,omitempty" json:"notes,omitempty"`
	MusicBrainzID  string `xml:"musicBrainzId,omitempty" json:"musicBrainzId,omitempty"`
	LastFmURL      string `xml:"lastFmUrl,omitempty" json:"lastFmUrl,omitempty"`
	SmallImageURL  string `xml:"smallImageUrl,omitempty" json:"smallImageUrl,omitempty"`
	MediumImageURL string `xml:"mediumImageUrl,omitempty" json:"mediumImageUrl,omitempty"`
	LargeImageURL  string `xml:"largeImageUrl,omitempty" json:"largeImageUrl,omitempty"`
}

type Playlist struct {
	ID                    string    `xml:"id,attr" json:"id"`
	Name                  string    `xml:"name,attr" json:"name"`
	Comment               string    `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	SongCount             int       `xml:"songCount,attr" json:"songCount"`
	Duration              int       `xml:"duration,attr" json:"duration"`
	Public                bool      `xml:"public,attr" json:"public,omitempty"`
	Owner                 string    `xml:"owner,attr,omitempty" json:"owner,omitempty"`
	Created               time.Time `xml:"created,attr" json:"created"`
	Changed               time.Time `xml:"changed,attr" json:"changed"`
	CoverArt              string    `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	*OpenSubsonicPlaylist `xml:",omitempty" json:",omitempty"`
}

type OpenSubsonicPlaylist struct {
	Readonly bool `xml:"readonly,attr,omitempty" json:"readonly"`
	// ValidUntil is a smart playlist's: when its songs are worked out again.
	ValidUntil *time.Time `xml:"validUntil,attr,omitempty" json:"validUntil,omitempty"`
}

type PlaylistWithSongs struct {
	Playlist
	Entry []Child `xml:"entry" json:"entry,omitempty"`
}

type Playlists struct {
	Playlist []Playlist `xml:"playlist" json:"playlist,omitempty"`
}

// An empty queue has the zero time as its change, as on Navidrome: the
// specification requires the field.
type PlayQueue struct {
	Entry     []Child   `xml:"entry" json:"entry,omitempty"`
	Current   string    `xml:"current,attr,omitempty" json:"current,omitempty"`
	Position  int64     `xml:"position,attr,omitempty" json:"position,omitempty"`
	Username  string    `xml:"username,attr" json:"username"`
	Changed   time.Time `xml:"changed,attr" json:"changed"`
	ChangedBy string    `xml:"changedBy,attr" json:"changedBy"`
}

type PlayQueueByIndex struct {
	Entry        []Child   `xml:"entry" json:"entry,omitempty"`
	CurrentIndex *int      `xml:"currentIndex,attr,omitempty" json:"currentIndex,omitempty"`
	Position     int64     `xml:"position,attr,omitempty" json:"position,omitempty"`
	Username     string    `xml:"username,attr" json:"username"`
	Changed      time.Time `xml:"changed,attr" json:"changed"`
	ChangedBy    string    `xml:"changedBy,attr" json:"changedBy"`
}

type InternetRadioStation struct {
	ID          string `xml:"id,attr" json:"id"`
	Name        string `xml:"name,attr" json:"name"`
	StreamURL   string `xml:"streamUrl,attr" json:"streamUrl"`
	HomePageURL string `xml:"homePageUrl,attr,omitempty" json:"homePageUrl,omitempty"`
}

type InternetRadioStations struct {
	Stations []InternetRadioStation `xml:"internetRadioStation" json:"internetRadioStation,omitempty"`
}

type User struct {
	Username            string  `xml:"username,attr" json:"username"`
	Email               string  `xml:"email,attr,omitempty" json:"email,omitempty"`
	ScrobblingEnabled   bool    `xml:"scrobblingEnabled,attr" json:"scrobblingEnabled"`
	AdminRole           bool    `xml:"adminRole,attr" json:"adminRole"`
	SettingsRole        bool    `xml:"settingsRole,attr" json:"settingsRole"`
	DownloadRole        bool    `xml:"downloadRole,attr" json:"downloadRole"`
	UploadRole          bool    `xml:"uploadRole,attr" json:"uploadRole"`
	PlaylistRole        bool    `xml:"playlistRole,attr" json:"playlistRole"`
	CoverArtRole        bool    `xml:"coverArtRole,attr" json:"coverArtRole"`
	CommentRole         bool    `xml:"commentRole,attr" json:"commentRole"`
	PodcastRole         bool    `xml:"podcastRole,attr" json:"podcastRole"`
	StreamRole          bool    `xml:"streamRole,attr" json:"streamRole"`
	JukeboxRole         bool    `xml:"jukeboxRole,attr" json:"jukeboxRole"`
	ShareRole           bool    `xml:"shareRole,attr" json:"shareRole"`
	VideoConversionRole bool    `xml:"videoConversionRole,attr" json:"videoConversionRole"`
	Folder              []int64 `xml:"folder,omitempty" json:"folder,omitempty"`
}

type Users struct {
	User []User `xml:"user" json:"user"`
}

type ScanStatus struct {
	Scanning    bool       `xml:"scanning,attr" json:"scanning"`
	Count       int64      `xml:"count,attr" json:"count"`
	FolderCount int64      `xml:"folderCount,attr" json:"folderCount"`
	LastScan    *time.Time `xml:"lastScan,attr,omitempty" json:"lastScan,omitempty"`
}

type Lyrics struct {
	Artist string `xml:"artist,omitempty,attr" json:"artist,omitempty"`
	Title  string `xml:"title,omitempty,attr" json:"title,omitempty"`
	Value  string `xml:",chardata" json:"value"`
}

type Line struct {
	Start *int64 `xml:"start,attr,omitempty" json:"start,omitempty"`
	Value string `xml:",chardata" json:"value"`
}

type StructuredLyrics struct {
	DisplayArtist string `xml:"displayArtist,attr,omitempty" json:"displayArtist,omitempty"`
	DisplayTitle  string `xml:"displayTitle,attr,omitempty" json:"displayTitle,omitempty"`
	Lang          string `xml:"lang,attr" json:"lang"`
	Line          []Line `xml:"line" json:"line"`
	Offset        int64  `xml:"offset,attr,omitempty" json:"offset,omitempty"`
	Synced        bool   `xml:"synced,attr" json:"synced"`
}

type LyricsList struct {
	StructuredLyrics []StructuredLyrics `xml:"structuredLyrics,omitempty" json:"structuredLyrics,omitempty"`
}

// TranscodeDecision is OpenSubsonic's answer to getTranscodeDecision.
type TranscodeDecision struct {
	CanDirectPlay   bool           `xml:"canDirectPlay,attr" json:"canDirectPlay"`
	CanTranscode    bool           `xml:"canTranscode,attr" json:"canTranscode"`
	TranscodeReason []string       `xml:"transcodeReason,omitempty" json:"transcodeReason,omitempty"`
	ErrorReason     string         `xml:"errorReason,attr,omitempty" json:"errorReason,omitempty"`
	TranscodeParams string         `xml:"transcodeParams,attr,omitempty" json:"transcodeParams,omitempty"`
	SourceStream    *StreamDetails `xml:"sourceStream,omitempty" json:"sourceStream,omitempty"`
	TranscodeStream *StreamDetails `xml:"transcodeStream,omitempty" json:"transcodeStream,omitempty"`
}

// StreamDetails is a stream in it. Bit rate in bits per second.
type StreamDetails struct {
	Protocol        string `xml:"protocol,attr" json:"protocol"`
	Container       string `xml:"container,attr" json:"container"`
	Codec           string `xml:"codec,attr" json:"codec"`
	AudioChannels   int    `xml:"audioChannels,attr,omitempty" json:"audioChannels,omitempty"`
	AudioBitrate    int    `xml:"audioBitrate,attr,omitempty" json:"audioBitrate,omitempty"`
	AudioSamplerate int    `xml:"audioSamplerate,attr,omitempty" json:"audioSamplerate,omitempty"`
	AudioBitdepth   int    `xml:"audioBitdepth,attr,omitempty" json:"audioBitdepth,omitempty"`
}

// TokenInfo is whom an apiKey signs in (OpenSubsonic's tokenInfo).
type TokenInfo struct {
	Username string `xml:"username,attr" json:"username"`
}

// The folder-shaped answers of Subsonic v1. Like Navidrome, Beacon's
// "folders" are artists and albums: an artist's directory holds its
// albums, an album's its songs.

// ArtistV1 is an artist in getIndexes, search2 and getStarred.
type ArtistV1 struct {
	ID             string     `xml:"id,attr" json:"id"`
	Name           string     `xml:"name,attr" json:"name"`
	CoverArt       string     `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	ArtistImageURL string     `xml:"artistImageUrl,attr,omitempty" json:"artistImageUrl,omitempty"`
	Starred        *time.Time `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating     int        `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	AverageRating  float64    `xml:"averageRating,attr,omitempty" json:"averageRating,omitempty"`
}

type IndexV1 struct {
	Name    string     `xml:"name,attr" json:"name"`
	Artists []ArtistV1 `xml:"artist" json:"artist"`
}

type Indexes struct {
	Index           []IndexV1 `xml:"index" json:"index,omitempty"`
	LastModified    int64     `xml:"lastModified,attr" json:"lastModified"`
	IgnoredArticles string    `xml:"ignoredArticles,attr" json:"ignoredArticles"`
}

type Directory struct {
	ID            string     `xml:"id,attr" json:"id"`
	Name          string     `xml:"name,attr" json:"name"`
	Parent        string     `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	Starred       *time.Time `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating    int        `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	AverageRating float64    `xml:"averageRating,attr,omitempty" json:"averageRating,omitempty"`
	PlayCount     int64      `xml:"playCount,attr,omitempty" json:"playCount,omitempty"`
	Played        *time.Time `xml:"played,attr,omitempty" json:"played,omitempty"`
	CoverArt      string     `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	SongCount     int        `xml:"songCount,attr,omitempty" json:"songCount,omitempty"`
	AlbumCount    int        `xml:"albumCount,attr,omitempty" json:"albumCount,omitempty"`
	Child         []Child    `xml:"child" json:"child,omitempty"`
	// What the directory is, for the marks put on it.
	kind string
}

type AlbumList struct {
	Album []Child `xml:"album" json:"album,omitempty"`
}

type SearchResult2 struct {
	Artist []ArtistV1 `xml:"artist" json:"artist,omitempty"`
	Album  []Child    `xml:"album" json:"album,omitempty"`
	Song   []Child    `xml:"song" json:"song,omitempty"`
}

type Bookmarks struct {
	Bookmark []BookmarkEntry `xml:"bookmark" json:"bookmark,omitempty"`
}

type BookmarkEntry struct {
	Entry    Child     `xml:"entry" json:"entry"`
	Position int64     `xml:"position,attr" json:"position"`
	Username string    `xml:"username,attr" json:"username"`
	Comment  string    `xml:"comment,attr" json:"comment"`
	Created  time.Time `xml:"created,attr" json:"created"`
	Changed  time.Time `xml:"changed,attr" json:"changed"`
}
