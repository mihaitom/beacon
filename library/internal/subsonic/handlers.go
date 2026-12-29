package subsonic

import (
	"cmp"
	"context"
	"errors"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/transcode"
)

func (s *Server) ping(context.Context, *request) (*Response, error) { return s.envelope(), nil }

func (s *Server) getLicense(context.Context, *request) (*Response, error) {
	r := s.envelope()
	r.License = &License{Valid: true}
	return r, nil
}

func (s *Server) getOpenSubsonicExtensions(ctx context.Context, _ *request) (*Response, error) {
	r := s.envelope()
	extensions := []Extension{
		{Name: "apiKeyAuthentication", Versions: []int32{1}},
		{Name: "formPost", Versions: []int32{1}},
		{Name: "indexBasedQueue", Versions: []int32{1}},
		{Name: "playbackReport", Versions: []int32{1}},
		{Name: "transcoding", Versions: []int32{1}},
		{Name: "songLyrics", Versions: []int32{1}},
		{Name: "topSongsByArtistId", Versions: []int32{1}},
		{Name: "transcodeOffset", Versions: []int32{1}},
	}
	if s.sonicAvailable(ctx) {
		extensions = append(extensions, Extension{Name: "sonicSimilarity", Versions: []int32{1}})
	}
	r.OpenSubsonicExtensions = &extensions
	return r, nil
}

// tokenInfo says whose the apiKey is; asked with another login it says
// whose that is, as there is no reason to refuse it.
func (s *Server) tokenInfo(_ context.Context, r *request) (*Response, error) {
	resp := s.envelope()
	resp.TokenInfo = &TokenInfo{Username: r.user.Username}
	return resp, nil
}

func (s *Server) getMusicFolders(ctx context.Context, r *request) (*Response, error) {
	libs, err := s.store.LibrariesByID(ctx, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.MusicFolders = &MusicFolders{}
	for _, l := range libs {
		resp.MusicFolders.Folders = append(resp.MusicFolders.Folders, MusicFolder{ID: l.ID, Name: l.Name})
	}
	return resp, nil
}

func (s *Server) getArtists(ctx context.Context, r *request) (*Response, error) {
	artists, err := s.store.Artists(ctx, r.folders())
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Artists = &Artists{IgnoredArticles: strings.Join(tags.IgnoredArticles, " "), LastModified: s.lastModified()}
	for _, a := range byIndexLetter(artists) {
		letter := tags.IndexLetter(a.OrderName)
		n := len(resp.Artists.Index)
		if n == 0 || resp.Artists.Index[n-1].Name != letter {
			resp.Artists.Index = append(resp.Artists.Index, Index{Name: letter})
			n++
		}
		resp.Artists.Index[n-1].Artists = append(resp.Artists.Index[n-1].Artists, artistID3(a))
	}
	return resp, nil
}

// lastModified is 0 before the first scan, not the zero time's large
// negative millisecond count.
func (s *Server) lastModified() int64 {
	st := s.scanner.Status()
	if st.LastScan.IsZero() {
		return 0
	}
	return st.LastScan.UnixMilli()
}

func (s *Server) getArtist(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	artist, albums, err := s.store.Artist(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Artist = &ArtistWithAlbums{ArtistID3: artistID3(artist)}
	for _, a := range albums {
		resp.Artist.Album = append(resp.Artist.Album, albumID3(a))
	}
	return resp, nil
}

func (s *Server) getAlbum(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	album, songs, err := s.store.Album(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Album = &AlbumWithSongs{AlbumID3: albumID3(album), Song: children(songs)}
	return resp, nil
}

func (s *Server) getSong(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	song, err := s.store.Song(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	c := child(song)
	resp.Song = &c
	return resp, nil
}

func (s *Server) getGenres(ctx context.Context, r *request) (*Response, error) {
	genres, err := s.store.Genres(ctx, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Genres = &Genres{}
	for _, g := range genres {
		resp.Genres.Genre = append(resp.Genres.Genre, Genre{Name: g.Name, SongCount: g.SongCount, AlbumCount: g.AlbumCount})
	}
	return resp, nil
}

func (s *Server) getAlbumList2(ctx context.Context, r *request) (*Response, error) {
	albums, err := s.albumList(ctx, r)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.AlbumList2 = &AlbumList2{}
	for _, a := range albums {
		resp.AlbumList2.Album = append(resp.AlbumList2.Album, albumID3(a))
	}
	return resp, nil
}

// albumList is getAlbumList's and getAlbumList2's query.
func (s *Server) albumList(ctx context.Context, r *request) ([]*store.Album, error) {
	listType, err := r.required("type")
	if err != nil {
		return nil, err
	}
	q := store.AlbumList{
		Type:     listType,
		UserID:   r.user.ID,
		Size:     clamp(r.intOr("size", 10), 0, 500),
		Offset:   max(r.intOr("offset", 0), 0),
		FromYear: r.intOr("fromYear", 0),
		ToYear:   r.intOr("toYear", 0),
		Genre:    r.str("genre"),
	}
	if listType == "byYear" && (r.str("fromYear") == "" || r.str("toYear") == "") {
		return nil, fail(ErrMissingParam, "byYear needs fromYear and toYear")
	}
	if listType == "byGenre" && q.Genre == "" {
		return nil, fail(ErrMissingParam, "byGenre needs genre")
	}
	albums, err := s.store.Albums(ctx, q, r.folders())
	if errors.Is(err, store.ErrUnknownListType) {
		return nil, fail(ErrGeneric, "unknown list type "+listType)
	}
	return albums, err
}

func (s *Server) getRandomSongs(ctx context.Context, r *request) (*Response, error) {
	songs, err := s.store.RandomSongs(ctx, clamp(r.intOr("size", 10), 0, 500), r.str("genre"),
		r.intOr("fromYear", 0), r.intOr("toYear", 0), r.folders())
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.RandomSongs = &Songs{Songs: children(songs)}
	return resp, nil
}

func (s *Server) getSongsByGenre(ctx context.Context, r *request) (*Response, error) {
	genre, err := r.required("genre")
	if err != nil {
		return nil, err
	}
	songs, err := s.store.SongsByGenre(ctx, genre, clamp(r.intOr("count", 10), 0, 500), max(r.intOr("offset", 0), 0), r.folders())
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.SongsByGenre = &Songs{Songs: children(songs)}
	return resp, nil
}

func (s *Server) search3(ctx context.Context, r *request) (*Response, error) {
	artists, albums, songs, err := s.search(ctx, r)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.SearchResult3 = &SearchResult3{Song: children(songs)}
	for _, a := range artists {
		resp.SearchResult3.Artist = append(resp.SearchResult3.Artist, artistID3(a))
	}
	for _, a := range albums {
		resp.SearchResult3.Album = append(resp.SearchResult3.Album, albumID3(a))
	}
	return resp, nil
}

// search is search2's and search3's query.
func (s *Server) search(ctx context.Context, r *request) ([]*store.Artist, []*store.Album, []*store.Song, error) {
	// No upper limit, as in Navidrome: clients page through the whole
	// catalogue with an empty query and take a short page for its end.
	// Beacon asks 3000 at a time; capped at 500, it stopped at 500 songs.
	q := store.Search{
		Query:        r.str("query"),
		ArtistCount:  max(r.intOr("artistCount", 20), 0),
		ArtistOffset: max(r.intOr("artistOffset", 0), 0),
		AlbumCount:   max(r.intOr("albumCount", 20), 0),
		AlbumOffset:  max(r.intOr("albumOffset", 0), 0),
		SongCount:    max(r.intOr("songCount", 20), 0),
		SongOffset:   max(r.intOr("songOffset", 0), 0),
	}
	return s.store.SearchAll(ctx, q, r.folders())
}

// stream sends the file as it is, with Range, or a transcode where the
// app asks for one or its setting says so (transcode.Decide). download
// always sends the file, to an account allowed to download. Beacon
// transcodes in connect and asks for none.
func (s *Server) stream(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	song, err := s.store.Song(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	download := strings.HasSuffix(r.URL.Path, "download") || strings.HasSuffix(r.URL.Path, "download.view")
	if download && !r.user.CanDownload {
		return nil, fail(ErrNotAuthorized, "this account may not download")
	}
	if !download {
		q := transcode.Request{
			Format: r.str("format"), MaxKbps: max(r.intOr("maxBitRate", 0), 0),
			Suffix: song.Suffix, Kbps: song.BitRate, Channels: song.Channels,
		}
		if r.login != nil && !r.login.ForBeacon {
			q.AppFormat, q.AppMaxKbps = r.login.StreamFormat, r.login.StreamMaxKbps
		}
		if d := transcode.Decide(q); !d.Raw {
			return nil, streamError(s.transcode(ctx, r, song, d, max(r.intOr("timeOffset", 0), 0)))
		}
	}
	return nil, streamError(s.serveFile(r, song, download))
}

// serveFile sends the file as it is, with Range: errAnswered, or
// errNotThere before anything went out.
func (s *Server) serveFile(r *request, song *store.Song, download bool) error {
	f, err := os.Open(ondisk.Path(song.LibraryPath, song.Path))
	if err != nil {
		return errNotThere
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	r.w.Header().Set("Content-Type", contentType(song.Suffix))
	if download {
		r.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(song.Path)}))
	}
	http.ServeContent(r.w, r.Request, "", info.ModTime(), f)
	return errAnswered
}

func (s *Server) getCoverArt(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	img, err := s.covers.Get(ctx, id, clamp(r.intOr("size", 0), 0, 3000), r.libs)
	if errors.Is(err, artwork.ErrNoCover) || errors.Is(err, store.ErrNotFound) {
		http.Error(r.w, "no cover", http.StatusNotFound)
		return nil, errAnswered
	}
	if err != nil {
		return nil, err
	}
	// A versioned id never changes its picture (see the album table).
	if strings.Contains(id, "_") {
		r.w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		r.w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	r.w.Header().Set("Content-Type", img.ContentType)
	r.w.Write(img.Data)
	return nil, errAnswered
}

func (s *Server) getLyricsBySongID(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	lyrics, err := s.songLyrics(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	song, err := s.store.Song(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.LyricsList = &LyricsList{}
	// The song's own artist and title where the lyrics name none, as
	// Navidrome.
	for _, l := range lyrics {
		sl := StructuredLyrics{Lang: l.Lang, Synced: l.Synced, Offset: l.Offset,
			DisplayArtist: cmp.Or(l.DisplayArtist, song.Artist), DisplayTitle: cmp.Or(l.DisplayTitle, song.Title), Line: []Line{}}
		for _, line := range l.Lines {
			sl.Line = append(sl.Line, Line{Start: line.Start, Value: line.Value})
		}
		resp.LyricsList.StructuredLyrics = append(resp.LyricsList.StructuredLyrics, sl)
	}
	return resp, nil
}

// songLyrics reads a song's lyrics in Navidrome's default order: a .lrc
// next to the file, a .txt, then the tag.
func (s *Server) songLyrics(ctx context.Context, id string, libs store.Libraries) ([]tags.Lyrics, error) {
	tag, libPath, rel, err := s.store.SongLyrics(ctx, id, libs)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(rel, path.Ext(rel))
	for _, ext := range []string{".lrc", ".txt"} {
		if data, err := readInside(libPath, base+ext); err == nil {
			if l, ok := tags.ParseLyrics(string(data)); ok {
				return []tags.Lyrics{l}, nil
			}
		}
	}
	if l, ok := tags.ParseLyrics(tag); ok {
		return []tags.Lyrics{l}, nil
	}
	return nil, nil
}

// readInside reads a file of the library, but not one a link leads out of
// it: such a link would hand any file on the server to whoever may listen.
func readInside(libPath, rel string) ([]byte, error) {
	file, err := filepath.EvalSymlinks(ondisk.Path(libPath, rel))
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(libPath)
	if err != nil {
		return nil, err
	}
	if in, err := filepath.Rel(root, file); err != nil || !filepath.IsLocal(in) {
		return nil, os.ErrPermission
	}
	return os.ReadFile(file)
}

// getLyrics is the older call, by artist and title: it answers from the
// first song that fits and has lyrics.
func (s *Server) getLyrics(ctx context.Context, r *request) (*Response, error) {
	resp := s.envelope()
	resp.Lyrics = &Lyrics{}
	artist, title := r.str("artist"), r.str("title")
	if title == "" {
		return resp, nil
	}
	_, _, songs, err := s.store.SearchAll(ctx, store.Search{Query: title, SongCount: 20}, r.libs)
	if err != nil {
		return nil, err
	}
	for _, song := range songs {
		if !strings.EqualFold(song.Title, title) || (artist != "" && !strings.EqualFold(song.Artist, artist)) {
			continue
		}
		lyrics, err := s.songLyrics(ctx, song.ID, r.libs)
		if err != nil || len(lyrics) == 0 {
			continue
		}
		var lines []string
		for _, l := range lyrics[0].Lines {
			lines = append(lines, l.Value)
		}
		resp.Lyrics = &Lyrics{Artist: song.Artist, Title: song.Title, Value: strings.Join(lines, "\n")}
		break
	}
	return resp, nil
}

func (s *Server) getUser(ctx context.Context, r *request) (*Response, error) {
	username, err := r.required("username")
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(username, r.user.Username) && !r.user.IsAdmin {
		return nil, fail(ErrNotAuthorized, "only an administrator may ask about other accounts")
	}
	u, err := s.store.UserByName(ctx, username)
	if err != nil {
		return nil, err
	}
	// The name compared above folds case as Go does, the database only
	// ASCII: "Ä" asking about "ä" finds someone else.
	if u.ID != r.user.ID && !r.user.IsAdmin {
		return nil, fail(ErrNotAuthorized, "only an administrator may ask about other accounts")
	}
	libs, err := s.store.UserLibraries(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	user := userInfo(u, libs)
	resp.User = &user
	return resp, nil
}

func (s *Server) getUsers(ctx context.Context, r *request) (*Response, error) {
	if !r.user.IsAdmin {
		return nil, fail(ErrNotAuthorized, "only an administrator may list accounts")
	}
	users, err := s.store.Users(ctx)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Users = &Users{User: []User{}}
	for _, u := range users {
		libs, err := s.store.UserLibraries(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		resp.Users.User = append(resp.Users.User, userInfo(u, libs))
	}
	return resp, nil
}

func userInfo(u *store.User, libs store.Libraries) User {
	return User{
		Username:          u.Username,
		AdminRole:         u.IsAdmin,
		ScrobblingEnabled: true,
		DownloadRole:      u.CanDownload,
		StreamRole:        true,
		CoverArtRole:      true,
		Folder:            libs,
	}
}

func (s *Server) getScanStatus(ctx context.Context, r *request) (*Response, error) {
	st := s.scanner.Status()
	resp := s.envelope()
	resp.ScanStatus = &ScanStatus{Scanning: st.Scanning, Count: st.Count}
	if !st.Scanning {
		songs, _, _, err := s.store.Counts(ctx)
		if err != nil {
			return nil, err
		}
		resp.ScanStatus.Count = int64(songs)
	}
	if !st.LastScan.IsZero() {
		t := st.LastScan.UTC()
		resp.ScanStatus.LastScan = &t
	}
	return resp, nil
}

func (s *Server) startScan(ctx context.Context, r *request) (*Response, error) {
	if !r.user.IsAdmin {
		return nil, fail(ErrNotAuthorized, "only an administrator may start a scan")
	}
	// The scan outlives the request.
	s.scanner.Start(context.WithoutCancel(ctx))
	return s.getScanStatus(ctx, r)
}

// Conversions to the API's shapes.

func child(s *store.Song) Child {
	created := time.Unix(s.Created, 0).UTC()
	c := Child{
		ID: s.ID, Parent: s.AlbumID, Title: s.Title, Album: withVersion(s.Album, s.AlbumVersion), Artist: s.Artist,
		Track: s.Track, Year: s.Year, CoverArt: s.CoverArt, Size: s.Size,
		ContentType: contentType(s.Suffix), Suffix: s.Suffix, Duration: int(s.Duration + 0.5),
		BitRate: s.BitRate, Path: s.Path, DiscNumber: s.Disc, Created: &created,
		AlbumID: s.AlbumID, Type: "music",
		OpenSubsonicChild: &OpenSubsonicChild{
			MediaType: "song", BPM: s.BPM, Comment: s.Comment, SortName: tags.OrderName(s.Title, s.SortTitle), MusicBrainzID: s.MBRecordingID,
			ISRC: s.ISRC, Moods: s.Moods,
			ReplayGain:   ReplayGain{TrackGain: s.TrackGain, TrackPeak: s.TrackPeak, AlbumGain: s.AlbumGain, AlbumPeak: s.AlbumPeak},
			ChannelCount: s.Channels, SamplingRate: s.SampleRate, BitDepth: s.BitDepth,
			Artists: refs(s.Artists), DisplayArtist: s.Artist,
			AlbumArtists: refs(s.AlbumArtists), DisplayAlbumArtist: s.AlbumArtist,
			ExplicitStatus: s.ExplicitStatus,
		},
	}
	if len(s.Genres) > 0 {
		c.Genre = s.Genres[0]
	}
	for _, g := range s.Genres {
		c.Genres = append(c.Genres, ItemGenre{Name: g})
	}
	if len(s.Artists) > 0 {
		c.ArtistID = s.Artists[0].ID
	}
	return c
}

func children(songs []*store.Song) []Child {
	out := make([]Child, 0, len(songs))
	for _, s := range songs {
		out = append(out, child(s))
	}
	return out
}

// withVersion names an album with its version, "Duran Duran (debut album)",
// as Navidrome does by default: two albums of one name stay apart in every
// app, including those that never read the version field.
func withVersion(name, version string) string {
	if version == "" || strings.HasSuffix(strings.ToLower(name), "("+strings.ToLower(version)+")") {
		return name
	}
	return name + " (" + version + ")"
}

func albumID3(a *store.Album) AlbumID3 {
	out := AlbumID3{
		ID: a.ID, Name: withVersion(a.Name, a.Version), Artist: a.Artist, ArtistID: a.ArtistID, CoverArt: a.CoverArt,
		SongCount: a.SongCount, Duration: int(a.Duration + 0.5), Created: time.Unix(a.Created, 0).UTC(),
		Year: a.Year, Genre: a.Genre,
		OpenSubsonicAlbumID3: &OpenSubsonicAlbumID3{
			MusicBrainzID: a.MBAlbumID, IsCompilation: a.Compilation, SortName: tags.OrderName(a.Name, a.SortName),
			OriginalReleaseDate: ItemDate{Year: a.OriginalYear}, ReleaseDate: ItemDate{Year: a.ReleaseYear},
			ReleaseTypes: a.ReleaseTypes, Moods: a.Moods,
			Artists: refs(a.Artists), DisplayArtist: a.Artist, ExplicitStatus: a.ExplicitStatus, Version: a.Version,
		},
	}
	for _, g := range a.Genres {
		out.Genres = append(out.Genres, ItemGenre{Name: g})
	}
	for _, l := range a.Labels {
		out.RecordLabels = append(out.RecordLabels, RecordLabel{Name: l})
	}
	return out
}

func artistID3(a *store.Artist) ArtistID3 {
	return ArtistID3{
		ID: a.ID, Name: a.Name, CoverArt: a.CoverArt, AlbumCount: a.AlbumCount,
		OpenSubsonicArtistID3: &OpenSubsonicArtistID3{
			MusicBrainzID: a.MBID, SortName: a.OrderName,
		},
	}
}

func refs(rs []store.Ref) []ArtistRef {
	var out []ArtistRef
	for _, r := range rs {
		out = append(out, ArtistRef{ID: r.ID, Name: r.Name})
	}
	return out
}

// contentType maps a suffix to what a player expects; Go's own table lacks
// most audio types.
func contentType(suffix string) string {
	switch strings.ToLower(suffix) {
	case "mp3":
		return "audio/mpeg"
	case "flac":
		return "audio/flac"
	case "ogg", "oga":
		return "audio/ogg"
	case "opus":
		return "audio/ogg"
	case "m4a", "m4b", "mp4", "alac":
		return "audio/mp4"
	case "aac":
		return "audio/aac"
	case "wav":
		return "audio/wav"
	case "aif", "aiff":
		return "audio/aiff"
	case "wv":
		return "audio/x-wavpack"
	case "ape":
		return "audio/x-ape"
	case "mpc":
		return "audio/x-musepack"
	case "wma":
		return "audio/x-ms-wma"
	case "dsf":
		return "audio/dsd"
	}
	return "application/octet-stream"
}
