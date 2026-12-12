package subsonic

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

func (s *Server) ping(context.Context, *request) (*Response, error) { return s.envelope(), nil }

func (s *Server) getLicense(context.Context, *request) (*Response, error) {
	r := s.envelope()
	r.License = &License{Valid: true}
	return r, nil
}

func (s *Server) getOpenSubsonicExtensions(context.Context, *request) (*Response, error) {
	r := s.envelope()
	r.OpenSubsonicExtensions = &[]Extension{
		{Name: "formPost", Versions: []int32{1}},
		{Name: "songLyrics", Versions: []int32{1}},
	}
	return r, nil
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
	for _, a := range artists {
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

// getArtistInfo2 and getAlbumInfo2 answer what the files know, the
// MusicBrainz id; biographies and similar artists are phase 5's.
func (s *Server) getArtistInfo2(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	artist, _, err := s.store.Artist(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.ArtistInfo2 = &ArtistInfo{MusicBrainzID: artist.MBID}
	return resp, nil
}

func (s *Server) getAlbumInfo2(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	album, _, err := s.store.Album(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.AlbumInfo = &AlbumInfo{MusicBrainzID: album.MBAlbumID}
	return resp, nil
}

func (s *Server) emptySongs(set func(*Response, *Songs)) handler {
	return func(context.Context, *request) (*Response, error) {
		resp := s.envelope()
		set(resp, &Songs{})
		return resp, nil
	}
}

func (s *Server) getAlbumList2(ctx context.Context, r *request) (*Response, error) {
	listType, err := r.required("type")
	if err != nil {
		return nil, err
	}
	q := store.AlbumList{
		Type:     listType,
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

// Favourites, plays, playlists, the queue and radio stations are kept from
// phase 3 on; until then they are honestly empty.
func (s *Server) getStarred2(context.Context, *request) (*Response, error) {
	resp := s.envelope()
	resp.Starred2 = &SearchResult3{}
	return resp, nil
}

func (s *Server) getNowPlaying(context.Context, *request) (*Response, error) {
	resp := s.envelope()
	resp.NowPlaying = &NowPlaying{}
	return resp, nil
}

func (s *Server) getPlaylists(context.Context, *request) (*Response, error) {
	resp := s.envelope()
	resp.Playlists = &Playlists{}
	return resp, nil
}

// getPlaylist finds nothing: there are no playlists yet.
func (s *Server) getPlaylist(context.Context, *request) (*Response, error) {
	return nil, fail(ErrNotFound, "playlist not found")
}

func (s *Server) getPlayQueue(context.Context, *request) (*Response, error) {
	return s.envelope(), nil
}

func (s *Server) getInternetRadioStations(context.Context, *request) (*Response, error) {
	resp := s.envelope()
	resp.InternetRadioStations = &InternetRadioStations{}
	return resp, nil
}

// scrobble is accepted and not kept yet: refusing it would show an error
// for every song played.
func (s *Server) scrobble(context.Context, *request) (*Response, error) { return s.envelope(), nil }

func (s *Server) search3(ctx context.Context, r *request) (*Response, error) {
	q := store.Search{
		Query:        r.str("query"),
		ArtistCount:  clamp(r.intOr("artistCount", 20), 0, 500),
		ArtistOffset: max(r.intOr("artistOffset", 0), 0),
		AlbumCount:   clamp(r.intOr("albumCount", 20), 0, 500),
		AlbumOffset:  max(r.intOr("albumOffset", 0), 0),
		SongCount:    clamp(r.intOr("songCount", 20), 0, 500),
		SongOffset:   max(r.intOr("songOffset", 0), 0),
	}
	artists, albums, songs, err := s.store.SearchAll(ctx, q, r.folders())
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

// stream sends the file as it is, with Range. Transcoding for other apps
// is phase 4; Beacon transcodes in connect.
func (s *Server) stream(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	song, err := s.store.Song(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(ondisk.Path(song.LibraryPath, song.Path))
	if err != nil {
		return nil, fail(ErrNotFound, "the file is not there")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	r.w.Header().Set("Content-Type", contentType(song.Suffix))
	if strings.HasSuffix(r.URL.Path, "download") || strings.HasSuffix(r.URL.Path, "download.view") {
		r.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(song.Path)}))
	}
	http.ServeContent(r.w, r.Request, "", info.ModTime(), f)
	return nil, errAnswered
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
	resp := s.envelope()
	resp.LyricsList = &LyricsList{}
	for _, l := range lyrics {
		sl := StructuredLyrics{Lang: l.Lang, Synced: l.Synced, Offset: l.Offset,
			DisplayArtist: l.DisplayArtist, DisplayTitle: l.DisplayTitle, Line: []Line{}}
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
		if data, err := os.ReadFile(ondisk.Path(libPath, base+ext)); err == nil {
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
		Username:     u.Username,
		AdminRole:    u.IsAdmin,
		SettingsRole: true,
		DownloadRole: true,
		StreamRole:   true,
		CoverArtRole: true,
		Folder:       libs,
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
		AlbumID: s.AlbumID, Type: "music", MediaType: "song",
		BPM: s.BPM, Comment: s.Comment, SortName: s.SortTitle, MusicBrainzID: s.MBRecordingID,
		ISRC: orEmpty(s.ISRC), Moods: orEmpty(s.Moods),
		ReplayGain:   ReplayGain{TrackGain: s.TrackGain, TrackPeak: s.TrackPeak, AlbumGain: s.AlbumGain, AlbumPeak: s.AlbumPeak},
		ChannelCount: s.Channels, SamplingRate: s.SampleRate, BitDepth: s.BitDepth,
		Artists: refs(s.Artists), DisplayArtist: s.Artist,
		AlbumArtists: refs(s.AlbumArtists), DisplayAlbumArtist: s.AlbumArtist,
		Contributors: []struct{}{}, ExplicitStatus: s.ExplicitStatus,
		Genres: []ItemGenre{},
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
		Year: a.Year, Genre: a.Genre, Genres: []ItemGenre{}, MusicBrainzID: a.MBAlbumID,
		IsCompilation: a.Compilation, SortName: a.SortName, DiscTitles: []struct{}{},
		OriginalReleaseDate: ItemDate{Year: a.OriginalYear}, ReleaseDate: ItemDate{Year: a.ReleaseYear},
		ReleaseTypes: orEmpty(a.ReleaseTypes), RecordLabels: []RecordLabel{}, Moods: orEmpty(a.Moods),
		Artists: refs(a.Artists), DisplayArtist: a.Artist, ExplicitStatus: a.ExplicitStatus, Version: a.Version,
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
		MusicBrainzID: a.MBID, SortName: a.SortName, Roles: []string{"albumartist"},
	}
}

func refs(rs []store.Ref) []ArtistRef {
	out := make([]ArtistRef, 0, len(rs))
	for _, r := range rs {
		out = append(out, ArtistRef{ID: r.ID, Name: r.Name})
	}
	return out
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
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
