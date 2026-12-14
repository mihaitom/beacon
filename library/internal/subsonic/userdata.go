package subsonic

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// What an account keeps: favourites and ratings, playlists, the play queue,
// and the radio stations every account shares.

// starredTime is a mark's time, nil for none; played times too.
func starredTime(ms int64) *time.Time {
	if ms == 0 {
		return nil
	}
	t := time.UnixMilli(ms).UTC()
	return &t
}

// annotateSongs, annotateAlbums and annotateArtists put the account's
// favourites, ratings and plays on what an answer lists.
func (s *Server) annotateSongs(ctx context.Context, r *request, songs []Child) error {
	ids := make([]string, len(songs))
	for i, c := range songs {
		ids[i] = c.ID
	}
	marks, err := s.store.Annotations(ctx, r.user.ID, store.ItemSong, ids)
	if err != nil {
		return err
	}
	positions, err := s.store.BookmarkPositions(ctx, r.user.ID, ids)
	if err != nil {
		return err
	}
	for i := range songs {
		a := marks[songs[i].ID]
		songs[i].Starred, songs[i].UserRating, songs[i].AverageRating = starredTime(a.StarredAt), a.Rating, a.AverageRating
		songs[i].PlayCount, songs[i].Played = a.PlayCount, starredTime(a.PlayedAt)
		songs[i].BookmarkPosition = positions[songs[i].ID]
	}
	return nil
}

func (s *Server) annotateAlbums(ctx context.Context, r *request, albums []AlbumID3) error {
	ids := make([]string, len(albums))
	for i, a := range albums {
		ids[i] = a.ID
	}
	marks, err := s.store.Annotations(ctx, r.user.ID, store.ItemAlbum, ids)
	if err != nil {
		return err
	}
	for i := range albums {
		a := marks[albums[i].ID]
		albums[i].Starred, albums[i].UserRating, albums[i].AverageRating = starredTime(a.StarredAt), a.Rating, a.AverageRating
		albums[i].PlayCount, albums[i].Played = a.PlayCount, starredTime(a.PlayedAt)
	}
	return nil
}

// annotateChildren marks v1 entries: songs, and albums as directories.
func (s *Server) annotateChildren(ctx context.Context, r *request, entries []Child) error {
	var songs, albums []int
	for i, c := range entries {
		if c.IsDir {
			albums = append(albums, i)
		} else {
			songs = append(songs, i)
		}
	}
	for kind, at := range map[string][]int{store.ItemSong: songs, store.ItemAlbum: albums} {
		if len(at) == 0 {
			continue
		}
		ids := make([]string, len(at))
		for i, j := range at {
			ids[i] = entries[j].ID
		}
		marks, err := s.store.Annotations(ctx, r.user.ID, kind, ids)
		if err != nil {
			return err
		}
		var positions map[string]int64
		if kind == store.ItemSong {
			if positions, err = s.store.BookmarkPositions(ctx, r.user.ID, ids); err != nil {
				return err
			}
		}
		for _, j := range at {
			a := marks[entries[j].ID]
			entries[j].Starred, entries[j].UserRating, entries[j].AverageRating = starredTime(a.StarredAt), a.Rating, a.AverageRating
			entries[j].PlayCount, entries[j].Played = a.PlayCount, starredTime(a.PlayedAt)
			entries[j].BookmarkPosition = positions[entries[j].ID]
		}
	}
	return nil
}

func (s *Server) annotateArtistsV1(ctx context.Context, r *request, artists []ArtistV1) error {
	ids := make([]string, len(artists))
	for i, a := range artists {
		ids[i] = a.ID
	}
	marks, err := s.store.Annotations(ctx, r.user.ID, store.ItemArtist, ids)
	if err != nil {
		return err
	}
	for i := range artists {
		a := marks[artists[i].ID]
		artists[i].Starred, artists[i].UserRating, artists[i].AverageRating = starredTime(a.StarredAt), a.Rating, a.AverageRating
	}
	return nil
}

// annotateDirectory marks a directory as the artist or album it is.
func (s *Server) annotateDirectory(ctx context.Context, r *request, d *Directory) error {
	kind := d.kind
	marks, err := s.store.Annotations(ctx, r.user.ID, kind, []string{d.ID})
	if err != nil {
		return err
	}
	a := marks[d.ID]
	d.Starred, d.UserRating, d.AverageRating = starredTime(a.StarredAt), a.Rating, a.AverageRating
	if kind == store.ItemAlbum {
		d.PlayCount, d.Played = a.PlayCount, starredTime(a.PlayedAt)
	}
	return s.annotateChildren(ctx, r, d.Child)
}

func (s *Server) annotateArtists(ctx context.Context, r *request, artists []ArtistID3) error {
	ids := make([]string, len(artists))
	for i, a := range artists {
		ids[i] = a.ID
	}
	marks, err := s.store.Annotations(ctx, r.user.ID, store.ItemArtist, ids)
	if err != nil {
		return err
	}
	roles, err := s.store.ArtistRoles(ctx, ids, r.libs)
	if err != nil {
		return err
	}
	for i := range artists {
		a := marks[artists[i].ID]
		artists[i].Starred, artists[i].UserRating, artists[i].AverageRating = starredTime(a.StarredAt), a.Rating, a.AverageRating
		if osa := artists[i].OpenSubsonicArtistID3; osa != nil {
			osa.Roles = artistRoles(roles[artists[i].ID])
		}
	}
	return nil
}

// artistRoles are Navidrome's names: maincredit is either of the others.
func artistRoles(r [2]bool) []string {
	var out []string
	if r[0] {
		out = append(out, "albumartist")
	}
	if r[1] {
		out = append(out, "artist")
	}
	if r[0] || r[1] {
		out = append(out, "maincredit")
	}
	return out
}

// annotate puts the account's marks on everything a whole answer holds.
func (s *Server) annotate(ctx context.Context, r *request, resp *Response) error {
	var errs []error
	songs := func(c []Child) { errs = append(errs, s.annotateSongs(ctx, r, c)) }
	albums := func(a []AlbumID3) { errs = append(errs, s.annotateAlbums(ctx, r, a)) }
	artists := func(a []ArtistID3) { errs = append(errs, s.annotateArtists(ctx, r, a)) }
	// The whole index at once, not a query per heading.
	if resp.Artists != nil {
		var all []ArtistID3
		for _, idx := range resp.Artists.Index {
			all = append(all, idx.Artists...)
		}
		artists(all)
		for _, idx := range resp.Artists.Index {
			all = all[copy(idx.Artists, all):]
		}
	}
	if a := resp.Artist; a != nil {
		one := []ArtistID3{a.ArtistID3}
		artists(one)
		a.ArtistID3 = one[0]
		albums(a.Album)
	}
	if a := resp.Album; a != nil {
		one := []AlbumID3{a.AlbumID3}
		albums(one)
		a.AlbumID3 = one[0]
		songs(a.Song)
	}
	if resp.Song != nil {
		one := []Child{*resp.Song}
		songs(one)
		*resp.Song = one[0]
	}
	if resp.ArtistInfo != nil {
		errs = append(errs, s.annotateArtistsV1(ctx, r, resp.ArtistInfo.SimilarArtists))
	}
	if resp.ArtistInfo2 != nil {
		artists(resp.ArtistInfo2.SimilarArtists)
	}
	if resp.AlbumList2 != nil {
		albums(resp.AlbumList2.Album)
	}
	if resp.Indexes != nil {
		var all []ArtistV1
		for _, idx := range resp.Indexes.Index {
			all = append(all, idx.Artists...)
		}
		errs = append(errs, s.annotateArtistsV1(ctx, r, all))
		for _, idx := range resp.Indexes.Index {
			all = all[copy(idx.Artists, all):]
		}
	}
	if resp.Directory != nil {
		errs = append(errs, s.annotateDirectory(ctx, r, resp.Directory))
	}
	if resp.AlbumList != nil {
		errs = append(errs, s.annotateChildren(ctx, r, resp.AlbumList.Album))
	}
	for _, res := range []*SearchResult2{resp.SearchResult2, resp.Starred} {
		if res != nil {
			errs = append(errs, s.annotateArtistsV1(ctx, r, res.Artist))
			errs = append(errs, s.annotateChildren(ctx, r, res.Album), s.annotateChildren(ctx, r, res.Song))
		}
	}
	for _, list := range []*Songs{resp.RandomSongs, resp.SongsByGenre, resp.SimilarSongs, resp.SimilarSongs2, resp.TopSongs} {
		if list != nil {
			songs(list.Songs)
		}
	}
	for _, res := range []*SearchResult3{resp.SearchResult3, resp.Starred2} {
		if res != nil {
			artists(res.Artist)
			albums(res.Album)
			songs(res.Song)
		}
	}
	if resp.Playlist != nil {
		songs(resp.Playlist.Entry)
	}
	if resp.SonicMatches != nil {
		matches := *resp.SonicMatches
		entries := make([]Child, len(matches))
		for i := range matches {
			entries[i] = matches[i].Entry
		}
		songs(entries)
		for i := range matches {
			matches[i].Entry = entries[i]
		}
	}
	if resp.PlayQueue != nil {
		songs(resp.PlayQueue.Entry)
	}
	if resp.Bookmarks != nil {
		entries := resp.Bookmarks.Bookmark
		one := make([]Child, len(entries))
		for i := range entries {
			one[i] = entries[i].Entry
		}
		songs(one)
		for i := range entries {
			entries[i].Entry = one[i]
		}
	}
	if resp.PlayQueueByIndex != nil {
		songs(resp.PlayQueueByIndex.Entry)
	}
	if resp.NowPlaying != nil {
		entries := resp.NowPlaying.Entry
		one := make([]Child, len(entries))
		for i := range entries {
			one[i] = entries[i].Child
		}
		songs(one)
		for i := range entries {
			entries[i].Child = one[i]
		}
	}
	return errors.Join(errs...)
}

// marked are the items star, unstar and setRating name: id (whatever it
// is), albumId and artistId, each possibly repeated.
func (s *Server) marked(ctx context.Context, r *request) (map[string][]string, error) {
	var ids []string
	for _, param := range []string{"id", "albumId", "artistId"} {
		ids = append(ids, r.Form[param]...)
	}
	if len(ids) == 0 {
		return nil, fail(ErrMissingParam, "required parameter id, albumId or artistId is missing")
	}
	// An id that is gone or not this account's is passed over, as
	// Navidrome: an app's offline copy may hold one.
	out := map[string][]string{}
	for _, id := range ids {
		kind, err := s.store.ItemType(ctx, id, r.libs)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[kind] = append(out[kind], id)
	}
	return out, nil
}

func (s *Server) star(on bool) handler {
	return func(ctx context.Context, r *request) (*Response, error) {
		items, err := s.marked(ctx, r)
		if err != nil {
			return nil, err
		}
		for kind, ids := range items {
			if err := s.store.Star(ctx, r.user.ID, kind, ids, on); err != nil {
				return nil, err
			}
		}
		return s.envelope(), nil
	}
}

func (s *Server) setRating(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	if r.str("rating") == "" {
		return nil, fail(ErrMissingParam, "required parameter rating is missing")
	}
	rating, err := strconv.Atoi(r.str("rating"))
	if err != nil || rating < 0 || rating > 5 {
		return nil, fail(ErrGeneric, "rating must be 0 to 5")
	}
	kind, err := s.store.ItemType(ctx, id, r.libs)
	if err != nil {
		return nil, err
	}
	if err := s.store.SetRating(ctx, r.user.ID, kind, id, rating); err != nil {
		return nil, err
	}
	return s.envelope(), nil
}

// maxStarred is how many favourite albums getStarred2 lists: all of them,
// in practice.
const maxStarred = 100000

func (s *Server) getStarred2(ctx context.Context, r *request) (*Response, error) {
	artists, albums, songs, err := s.starred(ctx, r)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Starred2 = &SearchResult3{Song: children(songs)}
	for _, a := range albums {
		resp.Starred2.Album = append(resp.Starred2.Album, albumID3(a))
	}
	for _, a := range artists {
		resp.Starred2.Artist = append(resp.Starred2.Artist, artistID3(a))
	}
	return resp, nil
}

// starred is getStarred's and getStarred2's query.
func (s *Server) starred(ctx context.Context, r *request) ([]*store.Artist, []*store.Album, []*store.Song, error) {
	libs := r.folders()
	songs, err := s.store.StarredSongs(ctx, r.user.ID, libs)
	if err != nil {
		return nil, nil, nil, err
	}
	albums, err := s.store.Albums(ctx, store.AlbumList{Type: "starred", UserID: r.user.ID, Size: maxStarred}, libs)
	if err != nil {
		return nil, nil, nil, err
	}
	artists, err := s.store.StarredArtists(ctx, r.user.ID, libs)
	return artists, albums, songs, err
}

// Bookmarks.

func (s *Server) createBookmark(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	// No position, or one that is not a number, is the start, as Navidrome
	// takes it.
	position, err := strconv.ParseInt(r.str("position"), 10, 64)
	if err != nil {
		position = 0
	}
	if err := s.store.SetBookmark(ctx, r.user.ID, id, position, r.str("comment"), r.str("c"), r.libs); err != nil {
		return nil, err
	}
	return s.envelope(), nil
}

func (s *Server) deleteBookmark(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	return s.envelope(), s.store.DeleteBookmark(ctx, r.user.ID, id)
}

func (s *Server) getBookmarks(ctx context.Context, r *request) (*Response, error) {
	marks, err := s.store.Bookmarks(ctx, r.user.ID, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Bookmarks = &Bookmarks{}
	for _, b := range marks {
		resp.Bookmarks.Bookmark = append(resp.Bookmarks.Bookmark, BookmarkEntry{
			Entry: child(b.Song), Position: b.Position, Username: r.user.Username, Comment: b.Comment,
			Created: time.UnixMilli(b.Created).UTC(), Changed: time.UnixMilli(b.Changed).UTC(),
		})
	}
	return resp, nil
}

// Playlists.

func playlistInfo(p *store.Playlist, userID string) Playlist {
	out := Playlist{
		ID: p.ID, Name: p.Name, Comment: p.Comment, SongCount: p.SongCount, Duration: int(p.Duration + 0.5),
		Public: p.Public, Owner: p.Owner, Created: time.Unix(p.Created, 0).UTC(), Changed: time.Unix(p.Updated, 0).UTC(),
		// A smart playlist's songs are its rules' to choose, as on Navidrome.
		CoverArt: p.CoverArt, OpenSubsonicPlaylist: &OpenSubsonicPlaylist{Readonly: p.OwnerID != userID || p.Smart},
	}
	if !p.ValidUntil.IsZero() {
		until := p.ValidUntil.UTC()
		out.ValidUntil = &until
	}
	return out
}

func (s *Server) getPlaylists(ctx context.Context, r *request) (*Response, error) {
	lists, err := s.store.Playlists(ctx, r.user.ID, r.libs)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Playlists = &Playlists{}
	for _, p := range lists {
		resp.Playlists.Playlist = append(resp.Playlists.Playlist, playlistInfo(p, r.user.ID))
	}
	return resp, nil
}

func (s *Server) playlist(ctx context.Context, r *request, id string) (*Response, error) {
	p, songs, err := s.store.Playlist(ctx, id, r.user.ID, r.libs)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fail(ErrNotFound, "playlist not found")
	}
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.Playlist = &PlaylistWithSongs{Playlist: playlistInfo(p, r.user.ID), Entry: children(songs)}
	return resp, nil
}

func (s *Server) getPlaylist(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	return s.playlist(ctx, r, id)
}

// playlistError words a refused playlist change.
func playlistError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotOwner):
		return fail(ErrNotAuthorized, "only the playlist's owner may change it")
	case errors.Is(err, store.ErrNotFound):
		return fail(ErrNotFound, "playlist or song not found")
	case errors.Is(err, store.ErrSmartSongs):
		return fail(ErrGeneric, "a smart playlist's songs come from its rules")
	}
	return err
}

// createPlaylist makes a playlist, or with playlistId replaces the songs
// of one; it answers with the playlist, as OpenSubsonic has it.
func (s *Server) createPlaylist(ctx context.Context, r *request) (*Response, error) {
	songs := r.Form["songId"]
	if err := s.store.CheckSongs(ctx, songs, r.libs); err != nil {
		return nil, playlistError(err)
	}
	id := r.str("playlistId")
	if id == "" {
		name, err := r.required("name")
		if err != nil {
			return nil, err
		}
		if id, err = s.store.CreatePlaylist(ctx, r.user.ID, name, songs); err != nil {
			return nil, err
		}
	} else {
		c := store.PlaylistChange{Songs: append([]string{}, songs...)}
		if name := r.str("name"); name != "" {
			c.Name = &name
		}
		if err := s.store.ChangePlaylist(ctx, id, r.user.ID, r.libs, c); err != nil {
			return nil, playlistError(err)
		}
	}
	return s.playlist(ctx, r, id)
}

func (s *Server) updatePlaylist(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("playlistId")
	if err != nil {
		return nil, err
	}
	var c store.PlaylistChange
	if _, ok := r.Form["name"]; ok {
		name := r.str("name")
		c.Name = &name
	}
	if _, ok := r.Form["comment"]; ok {
		comment := r.str("comment")
		c.Comment = &comment
	}
	if v := r.str("public"); v != "" {
		public := v == "true"
		c.Public = &public
	}
	c.Add = r.Form["songIdToAdd"]
	if err := s.store.CheckSongs(ctx, c.Add, r.libs); err != nil {
		return nil, playlistError(err)
	}
	for _, v := range r.Form["songIndexToRemove"] {
		i, err := strconv.Atoi(v)
		if err != nil || i < 0 {
			return nil, fail(ErrGeneric, "songIndexToRemove must be an index")
		}
		c.Remove = append(c.Remove, i)
	}
	if err := s.store.ChangePlaylist(ctx, id, r.user.ID, r.libs, c); err != nil {
		return nil, playlistError(err)
	}
	return s.envelope(), nil
}

func (s *Server) deletePlaylist(ctx context.Context, r *request) (*Response, error) {
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	if err := s.store.DeletePlaylist(ctx, id, r.user.ID); err != nil {
		return nil, playlistError(err)
	}
	return s.envelope(), nil
}

// The play queue. An account with none gets its name alone, as from
// Navidrome.

func (s *Server) getPlayQueue(ctx context.Context, r *request) (*Response, error) {
	resp := s.envelope()
	q, err := s.store.GetPlayQueue(ctx, r.user.ID, r.libs)
	if errors.Is(err, store.ErrNotFound) {
		resp.PlayQueue = &PlayQueue{Username: r.user.Username}
		return resp, nil
	}
	if err != nil {
		return nil, err
	}
	resp.PlayQueue = &PlayQueue{Entry: children(q.Songs), Position: q.Position, Username: r.user.Username,
		Changed: time.UnixMilli(q.ChangedAt).UTC(), ChangedBy: q.ChangedBy}
	if q.Current >= 0 {
		resp.PlayQueue.Current = q.Songs[q.Current].ID
	}
	return resp, nil
}

func (s *Server) getPlayQueueByIndex(ctx context.Context, r *request) (*Response, error) {
	resp := s.envelope()
	q, err := s.store.GetPlayQueue(ctx, r.user.ID, r.libs)
	if errors.Is(err, store.ErrNotFound) {
		resp.PlayQueueByIndex = &PlayQueueByIndex{Username: r.user.Username}
		return resp, nil
	}
	if err != nil {
		return nil, err
	}
	resp.PlayQueueByIndex = &PlayQueueByIndex{Entry: children(q.Songs), Position: q.Position,
		Username: r.user.Username, Changed: time.UnixMilli(q.ChangedAt).UTC(), ChangedBy: q.ChangedBy}
	if q.Current >= 0 {
		current := q.Current
		resp.PlayQueueByIndex.CurrentIndex = &current
	}
	return resp, nil
}

func (s *Server) savePlayQueue(byIndex bool) handler {
	return func(ctx context.Context, r *request) (*Response, error) {
		ids := r.Form["id"]
		if err := s.store.CheckSongs(ctx, ids, r.libs); err != nil {
			return nil, fail(ErrNotFound, "song not found")
		}
		current := 0
		if byIndex && len(ids) > 0 {
			i, err := strconv.Atoi(r.str("currentIndex"))
			if err != nil || i < 0 || i >= len(ids) {
				return nil, fail(ErrMissingParam, "currentIndex must name one of the songs")
			}
			current = i
		} else if want := r.str("current"); want != "" {
			for i, id := range ids {
				if id == want {
					current = i
					break
				}
			}
		}
		position, _ := strconv.ParseInt(r.str("position"), 10, 64)
		if err := s.store.SavePlayQueue(ctx, r.user.ID, ids, current, max(position, 0), r.str("c")); err != nil {
			return nil, err
		}
		return s.envelope(), nil
	}
}

// Radio stations, shared by every account; only an administrator changes
// them, as in Navidrome.

func (s *Server) getInternetRadioStations(ctx context.Context, r *request) (*Response, error) {
	stations, err := s.store.RadioStations(ctx)
	if err != nil {
		return nil, err
	}
	resp := s.envelope()
	resp.InternetRadioStations = &InternetRadioStations{}
	for _, st := range stations {
		resp.InternetRadioStations.Stations = append(resp.InternetRadioStations.Stations,
			InternetRadioStation{ID: st.ID, Name: st.Name, StreamURL: st.StreamURL, HomePageURL: st.HomepageURL})
	}
	return resp, nil
}

func (s *Server) radioStation(r *request, needID bool) (store.RadioStation, error) {
	if !r.user.IsAdmin {
		return store.RadioStation{}, fail(ErrNotAuthorized, "only an administrator may change radio stations")
	}
	st := store.RadioStation{HomepageURL: r.str("homepageUrl")}
	var err error
	if needID {
		if st.ID, err = r.required("id"); err != nil {
			return st, err
		}
	}
	if st.Name, err = r.required("name"); err != nil {
		return st, err
	}
	st.StreamURL, err = r.required("streamUrl")
	return st, err
}

func (s *Server) createInternetRadioStation(ctx context.Context, r *request) (*Response, error) {
	st, err := s.radioStation(r, false)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.CreateRadioStation(ctx, st); err != nil {
		return nil, err
	}
	return s.envelope(), nil
}

func (s *Server) updateInternetRadioStation(ctx context.Context, r *request) (*Response, error) {
	st, err := s.radioStation(r, true)
	if err != nil {
		return nil, err
	}
	if err := s.store.UpdateRadioStation(ctx, st); err != nil {
		return nil, err
	}
	return s.envelope(), nil
}

func (s *Server) deleteInternetRadioStation(ctx context.Context, r *request) (*Response, error) {
	if !r.user.IsAdmin {
		return nil, fail(ErrNotAuthorized, "only an administrator may change radio stations")
	}
	id, err := r.required("id")
	if err != nil {
		return nil, err
	}
	if err := s.store.DeleteRadioStation(ctx, id); err != nil {
		return nil, err
	}
	return s.envelope(), nil
}
