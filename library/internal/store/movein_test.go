package store

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// A library to move into: songs as another server might name them, with
// the traps the matching must not fall into.
type moveInEnv struct {
	t    *testing.T
	st   *Store
	ctx  context.Context
	lib  int64
	user *User
}

func newMoveInEnv(t *testing.T) *moveInEnv {
	t.Helper()
	ctx := context.Background()
	st := openTestStore(t, nil)
	u, err := st.CreateUser(ctx, "someone", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := st.CreateLibrary(ctx, "Music", "/music", []string{u.ID})
	if err != nil {
		t.Fatal(err)
	}
	return &moveInEnv{t: t, st: st, ctx: ctx, lib: lib.ID, user: u}
}

type testSong struct {
	id, path, title, artist, album, recording, isrc string
	disc, track                                     int
	duration                                        float64
	missing                                         bool
}

func (e *moveInEnv) song(s testSong) {
	e.t.Helper()
	if s.isrc == "" {
		s.isrc = "[]"
	}
	if _, err := e.st.DB().Exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, artist, album,
		disc, track, duration, mbz_recording_id, isrc, missing, created_at, updated_at)
		VALUES (?, ?, ?, 0, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
		s.id, e.lib, s.path, s.title, s.title, s.artist, s.album, s.disc, s.track, s.duration,
		s.recording, s.isrc, s.missing); err != nil {
		e.t.Fatal(err)
	}
}

func (e *moveInEnv) libs() Libraries { return Libraries{e.lib} }

func (e *moveInEnv) move(in MoveIn, dryRun bool) *MoveInReport {
	e.t.Helper()
	rep, err := e.st.MoveInAccount(e.ctx, e.user.ID, e.libs(), false, in, dryRun)
	if err != nil {
		e.t.Fatal(err)
	}
	return rep
}

func TestMovingInFindsTheSongsByWhatIdentifiesThem(t *testing.T) {
	e := newMoveInEnv(t)
	for _, s := range []testSong{
		{id: "mb", path: "A/X/01 One.flac", title: "One", artist: "A", album: "X", track: 1, duration: 200, recording: "rec-1"},
		{id: "isrc", path: "A/X/02 Two.flac", title: "Two", artist: "A", album: "X", track: 2, duration: 180, isrc: `["GBAAA0000001"]`},
		{id: "file", path: "B/Y/03 Odd Name.mp3", title: "Three", artist: "B", album: "Y", track: 3, duration: 150},
		{id: "tags", path: "C/Z/01.flac", title: "Café", artist: "Ü-Band", album: "Z", track: 1, duration: 240},
		{id: "edit", path: "C/Z/02.flac", title: "Long", artist: "C", album: "Z", track: 2, duration: 420},
		{id: "feat", path: "D/W/01.flac", title: "Duet", artist: "D feat. E", album: "W", track: 1, duration: 210},
		// The same title on two albums: without an album, no telling which.
		{id: "live", path: "F/Live/01.flac", title: "Hit", artist: "F", album: "Live", track: 1, duration: 300},
		{id: "studio", path: "F/Studio/01.flac", title: "Hit", artist: "F", album: "Studio", track: 1, duration: 300},
		// Kept twice on one album: either is right, the present one first.
		{id: "twice-gone", path: "G/V/01.mp3", title: "Same", artist: "G", album: "V", track: 1, duration: 100, missing: true},
		{id: "twice", path: "G/V/01.flac", title: "Same", artist: "G", album: "V", track: 1, duration: 100},
	} {
		e.song(s)
	}
	cases := []struct {
		name string
		in   MoveInSong
		want string
	}{
		{"recording", MoveInSong{Title: "renamed", Recording: "rec-1", Duration: 200}, "mb"},
		{"recording written otherwise", MoveInSong{Title: "renamed", Recording: " REC-1 "}, "mb"},
		{"isrc", MoveInSong{Title: "renamed", ISRC: []string{"gbaaa0000001"}}, "isrc"},
		{"real path", MoveInSong{Title: "other", Path: "/data/music/B/Y/03 Odd Name.mp3"}, "file"},
		{"real path, other case", MoveInSong{Title: "other", Path: `D:\Music\b\y\03 odd name.MP3`}, "file"},
		{"tags, folded", MoveInSong{Title: "cafe", Artist: "u-band", Album: "z", Duration: 241, Path: "Ü-Band/Z/01-01 - Café.flac"}, "tags"},
		{"another length", MoveInSong{Title: "Long", Artist: "C", Album: "Z", Duration: 200}, ""},
		{"artist written otherwise", MoveInSong{Title: "Duet", Artist: "D", Album: "W", Duration: 210}, "feat"},
		{"album decides", MoveInSong{Title: "Hit", Artist: "F", Album: "Studio", Duration: 300}, "studio"},
		{"no telling which", MoveInSong{Title: "Hit", Artist: "F", Duration: 300}, ""},
		{"kept twice", MoveInSong{Title: "Same", Artist: "G", Album: "V"}, "twice"},
		{"not here", MoveInSong{Title: "Nothing", Artist: "Nobody"}, ""},
	}
	m, err := e.st.moveInMatcher(e.ctx, e.libs())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := m.song(c.in); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Only the libraries the account sees.
	other, _ := e.st.CreateLibrary(e.ctx, "Other", "/elsewhere", nil)
	if _, err := e.st.DB().Exec(`UPDATE song SET library_id = ? WHERE id = 'mb'`, other.ID); err != nil {
		t.Fatal(err)
	}
	m, _ = e.st.moveInMatcher(e.ctx, e.libs())
	if got := m.song(cases[0].in); got != "" {
		t.Errorf("found in a library not seen: %q", got)
	}
}

func TestMovingInReplacesWhatTheAccountHad(t *testing.T) {
	e := newMoveInEnv(t)
	e.song(testSong{id: "s1", path: "a.flac", title: "One", artist: "A", album: "X", duration: 100})
	e.song(testSong{id: "s2", path: "b.flac", title: "Two", artist: "A", album: "X", duration: 100})
	e.song(testSong{id: "s3", path: "c.flac", title: "Three", artist: "A", album: "X", duration: 100})
	ctx := e.ctx
	// What the account had, and another's public playlist.
	e.st.Star(ctx, e.user.ID, "song", []string{"s3"}, true)
	e.st.SetRating(ctx, e.user.ID, "song", "s2", 2)
	old, _ := e.st.CreatePlaylist(ctx, e.user.ID, "Old", []string{"s3"})
	e.st.SetBookmark(ctx, e.user.ID, "s3", 5000, "", "app", e.libs())
	e.st.SavePlayQueue(ctx, e.user.ID, []string{"s3"}, 0, 0, "app")
	other, _ := e.st.CreateUser(ctx, "other", "pw", false)
	theirs, _ := e.st.CreatePlaylist(ctx, other.ID, "Theirs", []string{"s1"})

	in := MoveIn{
		Songs: []MoveInSong{
			{Ref: "n1", Title: "One", Artist: "A", Album: "X", MoveInMarks: MoveInMarks{StarredAt: 2000, PlayCount: 3, PlayedAt: 9000}},
			// The same song twice there: marks joined.
			{Ref: "n1b", Title: "One", Artist: "A", Album: "X", MoveInMarks: MoveInMarks{StarredAt: 1000, Rating: 4, PlayCount: 2, PlayedAt: 5000}},
			{Ref: "n2", Title: "Two", Artist: "A", Album: "X"},
			{Ref: "gone", Title: "Nowhere", Artist: "Nobody"},
		},
		Playlists: []MoveInPlaylist{
			{Ref: "p-fav", Name: "Favs", Comment: "c", Public: true, Songs: []string{"n2", "gone", "n1"}},
			{Ref: "p-smart", Name: "Smart", Rules: []byte(`{"all": [{"inPlaylist": {"id": "p-fav"}}]}`)},
			{Ref: "p-odd", Name: "Odd", Rules: []byte(`{"all": [{"is": {"nosuchfield": 1}}]}`), Songs: []string{"n2"}},
		},
		Bookmarks:     []MoveInBookmark{{Song: "n2", Position: 1234}, {Song: "gone", Position: 1}},
		Queue:         &MoveInQueue{Songs: []string{"n1", "gone", "n2"}, Current: "n2", Position: 777},
		RadioStations: []RadioStation{{Name: "R", StreamURL: "http://radio.example/a"}},
	}

	dry := e.move(in, true)
	if dry.Songs != (MoveInCount{Sent: 4, Matched: 3}) || dry.DoneAt != 0 {
		t.Errorf("dry run: %+v", dry)
	}
	if dry.Replaced != (MoveInHeld{Favourites: 1, Ratings: 1, Playlists: 1, Bookmarks: 1, Queue: 1}) {
		t.Errorf("what it replaces: %+v", dry.Replaced)
	}
	if len(dry.Missing) != 1 || dry.Missing[0].Title != "Nowhere" || !slices.Equal(dry.SmartAsSongs, []string{"Odd"}) {
		t.Errorf("dry run: %+v", dry)
	}
	if a, _ := e.st.Annotations(ctx, e.user.ID, "song", []string{"s3"}); a["s3"].StarredAt == 0 {
		t.Error("a dry run changed something")
	}
	if _, err := e.st.LastMoveIn(ctx, e.user.ID); err != ErrNotFound {
		t.Errorf("a dry run was kept: %v", err)
	}

	rep := e.move(in, false)
	if rep.DoneAt == 0 || rep.RadioStations != 0 {
		t.Errorf("%+v", rep)
	}
	marks, _ := e.st.Annotations(ctx, e.user.ID, "song", []string{"s1", "s2", "s3"})
	one := marks["s1"]
	if one.StarredAt != 1000 || one.Rating != 4 || one.PlayCount != 5 || one.PlayedAt != 9000 {
		t.Errorf("joined marks: %+v", one)
	}
	if marks["s3"].StarredAt != 0 || marks["s2"].Rating != 0 {
		t.Errorf("old marks kept: %+v", marks)
	}

	lists, _ := e.st.Playlists(ctx, e.user.ID, e.libs())
	byName := map[string]*Playlist{}
	for _, p := range lists {
		byName[p.Name] = p
	}
	if _, ok := byName["Old"]; ok {
		t.Error("the old playlist is still there")
	}
	var kept int
	e.st.DB().QueryRow(`SELECT count(*) FROM playlist WHERE id IN (?, ?)`, old, theirs).Scan(&kept)
	if kept != 1 {
		t.Errorf("of the old playlist and another account's, %d kept", kept)
	}
	if _, _, err := e.st.Playlist(ctx, theirs, other.ID, e.libs()); err != nil {
		t.Errorf("another account's playlist went too: %v", err)
	}
	favs := byName["Favs"]
	if favs == nil || !favs.Public || favs.Comment != "c" {
		t.Fatalf("Favs: %+v", favs)
	}
	songs, _ := e.st.PlaylistSongs(ctx, favs.ID, e.libs())
	if ids := songIDs(songs); !slices.Equal(ids, []string{"s2", "s1"}) {
		t.Errorf("Favs songs %v", ids)
	}
	// Its rules name the playlist by its new id, and were worked out.
	smartList, err := e.st.GetSmartPlaylist(ctx, byName["Smart"].ID, e.user.ID)
	if err != nil || !strings.Contains(string(smartList.Rules), favs.ID) {
		t.Errorf("smart rules %v %v", smartList, err)
	}
	if songs, _ := e.st.PlaylistSongs(ctx, byName["Smart"].ID, e.libs()); !slices.Equal(songIDs(songs), []string{"s1", "s2"}) &&
		!slices.Equal(songIDs(songs), []string{"s2", "s1"}) {
		t.Errorf("smart songs %v", songIDs(songs))
	}
	if odd, _ := e.st.PlaylistSongs(ctx, byName["Odd"].ID, e.libs()); !slices.Equal(songIDs(odd), []string{"s2"}) {
		t.Errorf("rules that cannot run keep their songs: %v", songIDs(odd))
	}

	marks2, _ := e.st.Bookmarks(ctx, e.user.ID, e.libs())
	if len(marks2) != 1 || marks2[0].Song.ID != "s2" || marks2[0].Position != 1234 {
		t.Errorf("bookmarks %+v", marks2)
	}
	q, err := e.st.GetPlayQueue(ctx, e.user.ID, e.libs())
	if err != nil || !slices.Equal(songIDs(q.Songs), []string{"s1", "s2"}) || q.Current != 1 || q.Position != 777 {
		t.Errorf("queue %+v %v", q, err)
	}
	if stations, _ := e.st.RadioStations(ctx); len(stations) != 0 {
		t.Errorf("an account that is not an administrator brought stations: %v", stations)
	}
	if last, err := e.st.LastMoveIn(ctx, e.user.ID); err != nil || last.DoneAt != rep.DoneAt || last.Songs.Matched != 3 || last.SongIDs != nil || last.SongsHere != nil {
		t.Errorf("last %+v %v", last, err)
	}
	if rep.SongIDs["n1"] != "s1" || rep.SongIDs["n1b"] != "s1" || rep.SongIDs["n2"] != "s2" || len(rep.SongIDs) != 3 || dry.SongIDs != nil {
		t.Errorf("song ids %v, dry run %v", rep.SongIDs, dry.SongIDs)
	}
	// Each as the library itself shows it, for connect's play history.
	if len(rep.SongsHere) != 2 || dry.SongsHere != nil {
		t.Errorf("songs here %v, dry run %v", rep.SongsHere, dry.SongsHere)
	}
	for id, got := range rep.SongsHere {
		songs, err := e.st.songs(ctx, `s.id = ?`, id)
		if err != nil || len(songs) != 1 {
			t.Fatalf("song %s: %v %v", id, songs, err)
		}
		if sg := songs[0]; got.Title == "" || got.Title != sg.Title || got.Artist != sg.Artist || got.Album != sg.Album ||
			got.AlbumID != sg.AlbumID || got.CoverArtID != sg.CoverArt || got.Duration != sg.Duration {
			t.Errorf("%s described as %+v, shown as %+v", id, got, sg)
		}
	}
}

func TestAnAdministratorBringsOnlyNewRadioStations(t *testing.T) {
	e := newMoveInEnv(t)
	e.st.CreateRadioStation(e.ctx, RadioStation{Name: "Here", StreamURL: "http://radio.example/a"})
	in := MoveIn{RadioStations: []RadioStation{
		{Name: "Same address", StreamURL: " http://radio.example/a "},
		{Name: "New", StreamURL: "http://radio.example/b"},
		{Name: "New twice", StreamURL: "http://radio.example/b"},
		{Name: "No address"},
	}}
	rep, err := e.st.MoveInAccount(e.ctx, e.user.ID, e.libs(), true, in, false)
	if err != nil || rep.RadioStations != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	stations, _ := e.st.RadioStations(e.ctx)
	if len(stations) != 2 || stations[0].Name != "Here" || stations[1].Name != "New" {
		t.Errorf("%+v", stations)
	}
}

func songIDs(songs []*Song) []string {
	out := []string{}
	for _, s := range songs {
		out = append(out, s.ID)
	}
	return out
}

func TestMovingInFindsAlbumsAndArtists(t *testing.T) {
	e := newMoveInEnv(t)
	db := e.st.DB()
	for _, q := range []string{
		`INSERT INTO album (id, library_id, key, name, order_name, album_artist, mbz_album_id, created_at, updated_at) VALUES
			('al-mb', ?1, 'k1', 'Renamed', 'renamed', 'A', 'rel-1', 0, 0),
			('al-tag', ?1, 'k2', 'Été', 'ete', 'Ä Band', '', 0, 0),
			('al-solo', ?1, 'k3', 'Only Name', 'only name', 'Someone', '', 0, 0),
			('al-twin1', ?1, 'k4', 'Greatest Hits', 'greatest hits', 'X', '', 0, 0),
			('al-twin2', ?1, 'k5', 'Greatest Hits', 'greatest hits', 'Y', '', 0, 0)`,
		`INSERT INTO artist (id, key, name, order_name, mbz_artist_id, created_at, updated_at) VALUES
			('ar-mb', 'a1', 'Other Name', 'other name', 'art-1', 0, 0),
			('ar-tag', 'a2', 'Ä Band', 'a band', '', 0, 0),
			('ar-unseen', 'a3', 'Unseen', 'unseen', '', 0, 0)`,
		`INSERT INTO album_artist (album_id, artist_id, position) VALUES ('al-mb', 'ar-mb', 0), ('al-tag', 'ar-tag', 0)`,
	} {
		if _, err := db.Exec(q, e.lib); err != nil {
			t.Fatal(err)
		}
	}
	m, err := e.st.moveInMatcher(e.ctx, e.libs())
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[MoveInAlbum]string{
		{Name: "x", MBID: "rel-1"}:                 "al-mb",
		{Name: "ete", Artist: "a band"}:            "al-tag",
		{Name: "Only Name", Artist: "Other"}:       "al-solo",
		{Name: "Greatest Hits", Artist: "Nobody"}:  "",
		{Name: "Greatest Hits", Artist: "Y"}:       "al-twin2",
		{Name: "Nothing", Artist: "A", MBID: "no"}: "",
	} {
		if got := m.album(in); got != want {
			t.Errorf("%+v: %q, want %q", in, got, want)
		}
	}
	for in, want := range map[MoveInArtist]string{
		{Name: "x", MBID: "art-1"}: "ar-mb",
		{Name: "a band"}:           "ar-tag",
		{Name: "Unseen"}:           "", // no song or album of it here
	} {
		if got := m.artist(in); got != want {
			t.Errorf("%+v: %q, want %q", in, got, want)
		}
	}
}

func TestTwoOfTheOtherServersSongsFoundAsOneKeepTheLaterBookmark(t *testing.T) {
	e := newMoveInEnv(t)
	e.song(testSong{id: "s1", path: "a.flac", title: "One", artist: "A", album: "X", duration: 100})
	e.move(MoveIn{
		Songs: []MoveInSong{
			{Ref: "a", Title: "One", Artist: "A", Album: "X"},
			{Ref: "b", Title: "One", Artist: "A", Album: "X"},
		},
		Bookmarks: []MoveInBookmark{
			{Song: "a", Position: 10, Comment: "first", Created: 1000, Changed: 1000},
			{Song: "b", Position: 20, Comment: "later", Created: 2000, Changed: 3000},
		},
		// The song playing there was not found: the start of the queue.
		Queue: &MoveInQueue{Songs: []string{"a"}, Current: "elsewhere", Position: 500},
	}, false)
	marks, _ := e.st.Bookmarks(e.ctx, e.user.ID, e.libs())
	if len(marks) != 1 || marks[0].Position != 20 || marks[0].Comment != "later" {
		t.Errorf("%+v", marks)
	}
	var created, changed int64
	e.st.DB().QueryRow(`SELECT created_at, updated_at FROM bookmark`).Scan(&created, &changed)
	if created != 1000 || changed != 3000 {
		t.Errorf("created %d, changed %d", created, changed)
	}
	q, err := e.st.GetPlayQueue(e.ctx, e.user.ID, e.libs())
	if err != nil || q.Current != 0 || q.Position != 0 {
		t.Errorf("queue %+v %v", q, err)
	}
}
