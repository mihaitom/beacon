package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// smartEnv is a library of four songs, one of them gone missing, and two
// accounts: me, who sees the library and has played and loved some, and
// other, who sees nothing.
type smartEnv struct {
	t         *testing.T
	st        *Store
	me, other string
}

func newSmartEnv(t *testing.T) *smartEnv {
	t.Helper()
	st := openTestStore(t, make([]byte, 32))
	ctx := context.Background()
	lib, err := st.EnsureLibrary(ctx, "Music", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	me, err := st.CreateUser(ctx, "me", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateUser(ctx, "other", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := st.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO user_library (user_id, library_id) VALUES (?, ?)`, me.ID, lib.ID)
	exec(`INSERT INTO artist (id, key, name, order_name, created_at, updated_at) VALUES
		('miles', 'miles', 'Miles Davis', 'miles davis', 0, 0), ('sabbath', 'sabbath', 'Black Sabbath', 'black sabbath', 0, 0)`)
	exec(`INSERT INTO genre (id, name) VALUES (1, 'Jazz'), (2, 'Rock')`)
	for _, s := range []struct {
		id, title, artist string
		genre, year, bpm  int
		missing           bool
	}{
		{"blue", "Blue in Green", "miles", 1, 1959, 0, false},
		{"sowhat", "So What", "miles", 1, 1959, 136, false},
		{"paranoid", "Paranoid", "sabbath", 2, 1970, 160, false},
		{"gone", "All Blues", "miles", 1, 1959, 0, true},
	} {
		exec(`INSERT INTO song (id, library_id, path, missing, mtime, size, title, order_title, year, bpm,
			created_at, updated_at) VALUES (?, ?, ?, ?, 0, 1, ?, ?, ?, ?, 0, 0)`,
			s.id, lib.ID, s.id+".flac", s.missing, s.title, s.title, s.year, s.bpm)
		exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES (?, ?, 0)`, s.id, s.artist)
		exec(`INSERT INTO song_genre (song_id, genre_id, position) VALUES (?, ?, 0)`, s.id, s.genre)
	}
	day := int64(24 * time.Hour / time.Millisecond)
	now := time.Now().UnixMilli()
	exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, play_count, played_at) VALUES
		(?, 'song', 'sowhat', ?, 5, ?), (?, 'song', 'paranoid', NULL, 1, ?)`,
		me.ID, now, now-2*day, me.ID, now-40*day)
	return &smartEnv{t: t, st: st, me: me.ID, other: other.ID}
}

// songs makes a smart playlist of the rules for owner and answers its
// songs.
func (e *smartEnv) songs(owner, rules string) []string {
	e.t.Helper()
	id := e.make(owner, rules)
	ids, err := playlistSongIDs(context.Background(), e.st.db, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return ids
}

func (e *smartEnv) make(owner, rules string) string {
	e.t.Helper()
	id, err := e.st.CreateSmartPlaylist(context.Background(), owner, "smart", "", false, []byte(rules))
	if err != nil {
		e.t.Fatalf("%s: %v", rules, err)
	}
	return id
}

func TestSmartRulesChooseTheSongs(t *testing.T) {
	e := newSmartEnv(t)
	for _, tc := range []struct {
		name, rules string
		want        []string
	}{
		{"a genre, any case; a missing song never", `{"all": [{"is": {"genre": "jazz"}}]}`,
			[]string{"blue", "sowhat"}},
		{"not a genre", `{"all": [{"isNot": {"genre": "Jazz"}}]}`, []string{"paranoid"}},
		{"an artist's name in part", `{"all": [{"contains": {"artist": "miles"}}]}`, []string{"blue", "sowhat"}},
		{"any of two", `{"any": [{"gt": {"year": 1965}}, {"is": {"loved": true}}]}`, []string{"paranoid", "sowhat"}},
		{"a group inside", `{"all": [{"is": {"genre": "Jazz"}}, {"any": [{"gt": {"bpm": 100}}, {"is": {"title": "nothing"}}]}]}`,
			[]string{"sowhat"}},
		{"played lately", `{"all": [{"inTheLast": {"lastplayed": 7}}]}`, []string{"sowhat"}},
		{"not played lately, never played included", `{"all": [{"notInTheLast": {"lastplayed": 30}}]}`,
			[]string{"blue", "paranoid"}},
		{"without a tempo", `{"all": [{"isMissing": {"bpm": true}}]}`, []string{"blue"}},
		{"a range, numbers as text", `{"all": [{"inTheRange": {"bpm": ["130", "150"]}}]}`, []string{"sowhat"}},
		{"most played first, at most two", `{"all": [{"all": []}], "sort": "-playcount", "limit": 2}`,
			[]string{"sowhat", "paranoid"}},
		{"order desc flips every field", `{"all": [{"all": []}], "sort": "title", "order": "desc"}`,
			[]string{"sowhat", "paranoid", "blue"}},
		{"a percentage is at least one", `{"all": [{"all": []}], "sort": "title", "limitPercent": 10}`, []string{"blue"}},
		{"an unknown sort field is skipped", `{"all": [{"all": []}], "sort": "nonsense,-year,title"}`,
			[]string{"paranoid", "blue", "sowhat"}},
		{"a number as text", `{"all": [{"gt": {"year": "1965"}}]}`, []string{"paranoid"}},
		{"an empty sort field is skipped", `{"all": [{"all": []}], "sort": ",-year,+title"}`,
			[]string{"paranoid", "blue", "sowhat"}},
		{"like signs are taken as they are", `{"all": [{"contains": {"title": "%"}}]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := e.songs(e.me, tc.rules); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	if got := e.songs(e.other, `{"all": [{"all": []}]}`); len(got) != 0 {
		t.Errorf("an owner who sees no library gets no songs: %v", got)
	}
}

func TestASmartPlaylistNamesOnlyPlaylistsItsOwnerMaySee(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	theirs, err := e.st.CreatePlaylist(ctx, e.other, "theirs", []string{"paranoid"})
	if err != nil {
		t.Fatal(err)
	}
	rules := `{"all": [{"inPlaylist": {"id": "` + theirs + `"}}]}`
	if got := e.songs(e.me, rules); len(got) != 0 {
		t.Errorf("someone else's private playlist: %v", got)
	}
	public := true
	if err := e.st.ChangePlaylist(ctx, theirs, e.other, nil, PlaylistChange{Public: &public}); err != nil {
		t.Fatal(err)
	}
	if got := e.songs(e.me, rules); !slices.Equal(got, []string{"paranoid"}) {
		t.Errorf("a public one: %v", got)
	}
	if got := e.songs(e.me, `{"all": [{"notInPlaylist": {"id": "`+theirs+`"}}], "sort": "title"}`); !slices.Equal(got, []string{"blue", "sowhat"}) {
		t.Errorf("not in it: %v", got)
	}
}

func TestASmartPlaylistInsideAnotherIsWorkedOutFirst(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	inner := e.make(e.me, `{"all": [{"is": {"loved": true}}]}`)
	outer := e.make(e.me, `{"all": [{"inPlaylist": {"id": "`+inner+`"}}]}`)
	if err := e.st.Star(ctx, e.me, "song", []string{"blue"}, true); err != nil {
		t.Fatal(err)
	}
	// Both due again.
	if _, err := e.st.db.Exec(`UPDATE playlist SET evaluated_at = 0`); err != nil {
		t.Fatal(err)
	}
	if err := e.st.RefreshSmartPlaylist(ctx, outer, false); err != nil {
		t.Fatal(err)
	}
	got, _ := playlistSongIDs(ctx, e.st.db, outer)
	slices.Sort(got)
	if !slices.Equal(got, []string{"blue", "sowhat"}) {
		t.Errorf("the inner playlist was not worked out first: %v", got)
	}
	// Naming each other ends.
	cyc := `{"all": [{"inPlaylist": {"id": "` + outer + `"}}]}`
	if err := e.st.ChangePlaylist(ctx, inner, e.me, nil, PlaylistChange{Rules: []byte(cyc)}); err != nil {
		t.Fatal(err)
	}
}

func TestASmartPlaylistIsWorkedOutAgainWhenItsOwnerOpensIt(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	libs, _ := e.st.UserLibraries(ctx, e.me)
	id := e.make(e.me, `{"all": [{"is": {"loved": true}}]}`)
	public := true
	if err := e.st.ChangePlaylist(ctx, id, e.me, libs, PlaylistChange{Public: &public}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Star(ctx, e.me, "song", []string{"blue"}, true); err != nil {
		t.Fatal(err)
	}
	p, songs, err := e.st.Playlist(ctx, id, e.me, libs)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 1 || !p.Smart || p.ValidUntil.IsZero() {
		t.Errorf("worked out again before it was due: %d songs, %+v", len(songs), p)
	}
	if _, err := e.st.db.Exec(`UPDATE playlist SET evaluated_at = 0`); err != nil {
		t.Fatal(err)
	}
	// Someone else opening it changes nothing.
	if _, songs, _ = e.st.Playlist(ctx, id, e.other, libs); len(songs) != 1 {
		t.Errorf("worked out for someone other than the owner: %d songs", len(songs))
	}
	if _, songs, _ = e.st.Playlist(ctx, id, e.me, libs); len(songs) != 2 {
		t.Errorf("not worked out again when due: %d songs", len(songs))
	}
}

func TestASmartPlaylistsSongsAreNotChangedByHand(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	id := e.make(e.me, `{"all": [{"all": []}]}`)
	for _, c := range []PlaylistChange{{Add: []string{"blue"}}, {Remove: []int{0}}, {Songs: []string{"blue"}}} {
		if err := e.st.ChangePlaylist(ctx, id, e.me, nil, c); !errors.Is(err, ErrSmartSongs) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	name := "renamed"
	if err := e.st.ChangePlaylist(ctx, id, e.me, nil, PlaylistChange{Name: &name}); err != nil {
		t.Errorf("renaming: %v", err)
	}
	plain, err := e.st.CreatePlaylist(ctx, e.me, "plain", []string{"blue"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.ChangePlaylist(ctx, plain, e.me, nil, PlaylistChange{Rules: []byte(`{"all": [{"all": []}]}`)}); !errors.Is(err, ErrSmartSongs) {
		t.Errorf("rules for a playlist of chosen songs: %v", err)
	}
	if err := e.st.ChangePlaylist(ctx, id, e.other, nil, PlaylistChange{Rules: []byte(`{"all": [{"all": []}]}`)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else's private one: %v", err)
	}
	// New rules take effect at once, and are kept as they came.
	rules := `{"all":[{"is":{"title":"Paranoid"}}],"someKey":1}`
	if err := e.st.ChangePlaylist(ctx, id, e.me, nil, PlaylistChange{Rules: []byte(rules)}); err != nil {
		t.Fatal(err)
	}
	if got, _ := playlistSongIDs(ctx, e.st.db, id); !slices.Equal(got, []string{"paranoid"}) {
		t.Errorf("new rules: %v", got)
	}
	if p, _ := e.st.GetSmartPlaylist(ctx, id, e.me); string(p.Rules) != rules {
		t.Errorf("rules not kept as they came: %s", p.Rules)
	}
}

// Each field reads what it names: the album's and the first artist's
// marks, the lists in the tags, file properties, dates.
func TestEachSmartFieldReadsItsOwnColumn(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.st.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	lib := 0
	e.st.db.QueryRow(`SELECT library_id FROM song LIMIT 1`).Scan(&lib)
	exec(`INSERT INTO album (id, library_id, key, name, order_name, created_at, updated_at) VALUES
		('kob', ?, 'kob', 'Kind of Blue', 'kind of blue', 0, 0), ('par', ?, 'par', 'Paranoid', 'paranoid', 0, 0)`, lib, lib)
	exec(`UPDATE song SET album_id = 'kob' WHERE id IN ('blue', 'sowhat', 'gone')`)
	exec(`UPDATE song SET album_id = 'par' WHERE id = 'paranoid'`)
	exec(`INSERT INTO album_artist (album_id, artist_id, position) VALUES ('kob', 'miles', 0), ('par', 'sabbath', 0)`)
	exec(`UPDATE song SET moods = '["Calm"]', suffix = 'flac' WHERE id = 'blue'`)
	exec(`UPDATE song SET labels = '["Columbia"]' WHERE id = 'sowhat'`)
	exec(`UPDATE song SET labels = '["A", "Z"]' WHERE id = 'paranoid'`)
	exec(`UPDATE song SET release_types = '["live"]', rg_track_gain = -7.5, created_at = ? WHERE id = 'paranoid'`,
		time.Date(2020, 6, 1, 12, 0, 0, 0, time.Local).Unix())
	exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, play_count) VALUES
		(?, 'album', 'kob', NULL, 3), (?, 'artist', 'sabbath', 1, 0)`, e.me, e.me)
	exec(`INSERT INTO annotation (user_id, item_type, item_id, rating) VALUES (?, 'song', 'blue', 5),
		(?, 'song', 'blue', 2), (?, 'song', 'sowhat', 4), (?, 'song', 'paranoid', 0)`, e.me, e.other, e.other, e.other)
	if err := e.st.SetRating(ctx, e.me, "album", "par", 4); err != nil {
		t.Fatal(err)
	}
	all := []string{"blue", "paranoid", "sowhat"}
	for _, tc := range []struct {
		rule string
		want []string
	}{
		{`{"is": {"albumplaycount": 3}}`, []string{"blue", "sowhat"}},
		{`{"gt": {"albumrating": 3}}`, []string{"paranoid"}},
		{`{"is": {"artistloved": true}}`, []string{"paranoid"}},
		{`{"is": {"albumloved": true}}`, nil},
		{`{"gt": {"rating": 4}}`, []string{"blue"}},
		// Everyone's ratings, a 0 being none.
		{`{"is": {"averagerating": 3.5}}`, []string{"blue"}},
		{`{"gt": {"averagerating": 0}}`, []string{"blue", "sowhat"}},
		{`{"is": {"averagerating": 4}}`, []string{"sowhat"}}, // my 0 beside another's 4
		{`{"inTheLast": {"dateloved": 1}}`, []string{"sowhat"}},
		{`{"is": {"albumartist": "miles davis"}}`, []string{"blue", "sowhat"}},
		{`{"is": {"album": "PARANOID"}}`, []string{"paranoid"}},
		{`{"contains": {"mood": "calm"}}`, []string{"blue"}},
		{`{"is": {"releasetype": "Live"}}`, []string{"paranoid"}},
		{`{"is": {"label": "columbia"}}`, []string{"sowhat"}},
		// One value within both ends, not one per end; case ignored.
		{`{"inTheRange": {"label": ["B", "Y"]}}`, []string{"sowhat"}},
		{`{"inTheRange": {"label": ["y", "zz"]}}`, []string{"paranoid"}},
		{`{"isPresent": {"rgtrackgain": true}}`, []string{"paranoid"}},
		{`{"is": {"filetype": "FLAC"}}`, []string{"blue"}},
		{`{"after": {"dateadded": "2020-01-01"}}`, []string{"paranoid"}},
		{`{"before": {"dateadded": "2020-01-01"}}`, []string{"blue", "sowhat"}},
		{`{"inTheRange": {"dateadded": ["2020-05-01", "2020-07-01"]}}`, []string{"paranoid"}},
		{`{"isMissing": {"genre": false}}`, all},
		{`{"isPresent": {"mood": false}}`, []string{"paranoid", "sowhat"}},
		{`{"startsWith": {"title": "so"}}`, []string{"sowhat"}},
		{`{"endsWith": {"title": "GREEN"}}`, []string{"blue"}},
		{`{"notContains": {"title": "a"}}`, []string{"blue"}},
		{`{"isNot": {"title": "paranoid"}}`, []string{"blue", "sowhat"}},
		// Never played is not "not on that day", as on Navidrome.
		{`{"isNot": {"lastplayed": "2000-01-01"}}`, []string{"paranoid", "sowhat"}},
		{`{"isNot": {"playcount": 5}}`, []string{"blue", "paranoid"}},
		{`{"any": []}`, nil},
		{`{"all": []}`, all},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			got := e.songs(e.me, `{"all": [`+tc.rule+`], "sort": "title"}`)
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// The album's figures and dates, the dates in the tags, sort names and
// MusicBrainz ids: Navidrome's fields Beacon's own editor does not offer.
func TestSmartFieldsForRulesWrittenElsewhere(t *testing.T) {
	e := newSmartEnv(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.st.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	at := func(y int) int64 { return time.Date(y, 6, 1, 12, 0, 0, 0, time.Local).Unix() }
	exec(`INSERT INTO album (id, library_id, key, name, order_name, duration, song_count, size, created_at, updated_at)
		SELECT 'kob', id, 'kob', 'Kind of Blue', 'kind of blue', 2700.5, 5, 700, ?, 0 FROM library`, at(2020))
	exec(`INSERT INTO album (id, library_id, key, name, order_name, duration, song_count, size, created_at, updated_at)
		SELECT 'par', id, 'par', 'Paranoid', 'paranoid', 2500, 8, 600, ?, 0 FROM library`, at(2021))
	exec(`UPDATE song SET album_id = 'kob' WHERE id IN ('blue', 'sowhat')`)
	exec(`UPDATE song SET album_id = 'par' WHERE id = 'paranoid'`)
	exec(`INSERT INTO album_artist (album_id, artist_id, position) VALUES ('kob', 'miles', 0), ('par', 'sabbath', 0)`)
	exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES ('blue', 'sabbath', 1)`)
	exec(`UPDATE artist SET mbz_artist_id = 'mb-' || id WHERE id = 'sabbath'`)
	exec(`UPDATE song SET date = '1959-08-17', original_date = '1959', release_date = '1997-03' WHERE id = 'blue'`)
	exec(`UPDATE song SET date = '1970', original_date = '1970-09-18', release_date = '2009' WHERE id = 'paranoid'`)
	exec(`UPDATE song SET artists = '[{"name":"Miles Davis","sort":"Davis, Miles"},{"name":"X","sort":"Second"}]',
		album_artists = '[{"name":"Various","sort":"Several"}]' WHERE id = 'sowhat'`)
	exec(`UPDATE song SET artists = '[{"name":"Black Sabbath"}]' WHERE id = 'paranoid'`)
	exec(`UPDATE song SET mtime = ? WHERE id = 'sowhat'`, at(2022))
	today := time.Now().Format(time.DateOnly)
	all := []string{"blue", "paranoid", "sowhat"}
	for _, tc := range []struct {
		rule string
		want []string
	}{
		{`{"gt": {"albumduration": 2600}}`, []string{"blue", "sowhat"}},
		{`{"is": {"albumsongcount": 8}}`, []string{"paranoid"}},
		{`{"lt": {"albumsize": 650}}`, []string{"paranoid"}},
		{`{"before": {"albumdateadded": "2021-01-01"}}`, []string{"blue", "sowhat"}},
		{`{"after": {"albumdatemodified": "2022"}}`, []string{"blue", "sowhat"}},
		{`{"before": {"albumdatemodified": "2022"}}`, []string{"paranoid"}},
		// Dates as text, whole or in part: a day is after its year, and no
		// date is before every other.
		{`{"is": {"date": "1959"}}`, nil},
		{`{"is": {"date": 1970}}`, []string{"paranoid"}},
		{`{"isNot": {"date": "1970"}}`, []string{"blue", "sowhat"}},
		{`{"after": {"date": "1959"}}`, []string{"blue", "paranoid"}},
		{`{"before": {"date": "1960"}}`, []string{"blue", "sowhat"}},
		{`{"startsWith": {"recordingdate": "1959-08"}}`, []string{"blue"}},
		{`{"inTheRange": {"originaldate": ["1959", "1970-01-01"]}}`, []string{"blue"}},
		{`{"gt": {"originaldate": "1970"}}`, []string{"paranoid"}},
		{`{"contains": {"releasedate": "-03"}}`, []string{"blue"}},
		{`{"inTheLast": {"releasedate": 3}}`, nil},
		{`{"notInTheLast": {"releasedate": 3}}`, all},
		{`{"is": {"sortartist": "davis, miles"}}`, []string{"sowhat"}},
		{`{"is": {"sortartist": "second"}}`, nil},
		{`{"isMissing": {"sortartist": true}}`, []string{"blue", "paranoid"}},
		{`{"startsWith": {"sortalbumartist": "sev"}}`, []string{"sowhat"}},
		// Any artist of the song, not only the first.
		{`{"is": {"mbz_artist_id": "MB-sabbath"}}`, []string{"blue", "paranoid"}},
		{`{"isPresent": {"mbz_artist_id": true}}`, []string{"blue", "paranoid"}},
		{`{"is": {"mbz_album_artist_id": "mb-sabbath"}}`, []string{"paranoid"}},
		{`{"isMissing": {"mbz_album_artist_id": true}}`, []string{"blue", "sowhat"}},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			got := e.songs(e.me, `{"all": [`+tc.rule+`]}`)
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	exec(`UPDATE song SET release_date = ? WHERE id = 'sowhat'`, today)
	// Sorted by the first id there is, though the first artist has none.
	exec(`UPDATE artist SET mbz_artist_id = 'mb-z' WHERE id = 'sabbath'`)
	exec(`INSERT INTO artist (id, key, name, order_name, mbz_artist_id, created_at, updated_at) VALUES
		('a', 'a', 'A', 'a', 'mb-a', 0, 0), ('zz', 'zz', 'Zz', 'zz', 'mb-zz', 0, 0)`)
	exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES ('sowhat', 'a', 5)`)
	exec(`INSERT INTO album_artist (album_id, artist_id, position) VALUES ('kob', 'zz', 5)`)
	for field, want := range map[string][]string{"mbz_artist_id": {"sowhat", "blue", "paranoid"}, "mbz_album_artist_id": {"paranoid", "blue", "sowhat"}} {
		if got := e.songs(e.me, `{"all": [{"isPresent": {"`+field+`": true}}], "sort": "`+field+`"}`); !slices.Equal(got, want) {
			t.Errorf("sorted by %s: %v, want %v", field, got, want)
		}
	}
	if got := e.songs(e.me, `{"all": [{"inTheLast": {"releasedate": 3}}]}`); !slices.Equal(got, []string{"sowhat"}) {
		t.Errorf("released today: %v", got)
	}
}

// Missing songs are chosen only by rules that ask about them, wherever in
// the rules; one deleted or set aside in Beacon is none of them.
func TestOnlyRulesNamingMissingChooseMissingSongs(t *testing.T) {
	e := newSmartEnv(t)
	for id, change := range map[string]string{"deleted": `deleted_at = 1`, "aside": `path = '` + DuplicatesFolder + `/a.flac'`} {
		if _, err := e.st.db.Exec(`INSERT INTO song (id, library_id, path, missing, mtime, size, title, order_title, created_at, updated_at)
			SELECT ?, id, ?, 1, 0, 1, 'x', 'x', 0, 0 FROM library`, id, id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.db.Exec(`UPDATE song SET `+change+` WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
	}
	for rules, want := range map[string][]string{
		`{"all": [{"is": {"missing": true}}]}`:  {"gone"},
		`{"all": [{"is": {"missing": false}}]}`: {"blue", "paranoid", "sowhat"},
		`{"all": [{"is": {"genre": "Jazz"}}, {"any": [{"is": {"Missing": "true"}}, {"gt": {"bpm": 100}}]}]}`: {"gone", "sowhat"},
		`{"all": [{"is": {"genre": "Jazz"}}], "sort": "missing"}`:                                            {"blue", "sowhat"},
	} {
		got := e.songs(e.me, rules)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", rules, got, want)
		}
	}
}

// Sorting by artist, album artist, album or title gives the order of
// Navidrome's song lists, not the plain names.
func TestSmartPlaylistsAreSortedLikeSongLists(t *testing.T) {
	e := newSmartEnv(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.st.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DELETE FROM song`)
	exec(`INSERT INTO artist (id, key, name, order_name, created_at, updated_at) VALUES
		('beatles', 'b', 'The Beatles', 'beatles', 0, 0), ('cure', 'c', 'The Cure', 'cure', 0, 0), ('abba', 'a', 'ABBA', 'abba', 0, 0)`)
	album := func(id, name, order, artist, orderArtist string) {
		exec(`INSERT INTO album (id, library_id, key, name, order_name, album_artist, order_album_artist, created_at, updated_at)
			SELECT ?, id, ?, ?, ?, ?, ?, 0, 0 FROM library`, id, id, name, order, artist, orderArtist)
	}
	// Ids against the order wanted, so none of it comes from them.
	album("z-help", "Help!", "help!", "The Beatles", "beatles")
	album("y-white", "The White Album", "white album", "The Beatles", "beatles")
	album("x-dis", "Disintegration", "disintegration", "The Cure", "cure")
	song := func(id, title, order, artist, album string, disc, track int, release string) {
		exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, album_id, disc, track, release_date, year, created_at, updated_at)
			SELECT ?, id, ?, 0, 1, ?, ?, ?, ?, ?, ?, 1970, 0, 0 FROM library`, id, id, title, order, album, disc, track, release)
		exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES (?, ?, 0)`, id, artist)
	}
	song("w3", "The End", "end", "beatles", "y-white", 2, 1, "1968")
	song("w1", "Élan", "elan", "beatles", "y-white", 1, 2, "1968")
	song("w2", "Zoo", "zoo", "beatles", "y-white", 1, 1, "1968")
	song("h1", "Help!", "help!", "beatles", "z-help", 1, 2, "1965")
	song("h2", "Act", "act", "abba", "z-help", 1, 1, "1965")
	song("d1", "Lullaby", "lullaby", "cure", "x-dis", 1, 1, "1989")
	// Not grouped yet: no album, no artist but the tags'.
	exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, artist, album, album_artist, created_at, updated_at)
		SELECT 'new', id, 'new', 0, 1, 'New', 'new', 'The Blur', 'The Mix', 'The Blur', 0, 0 FROM library`)

	for _, tc := range []struct {
		name, sort string
		want       []string
	}{
		// Release dates come after the album's name: they tell editions apart.
		{"artist", `"sort": "artist"`, []string{"h2", "h1", "w2", "w1", "w3", "new", "d1"}},
		{"album artist", `"sort": "albumartist"`, []string{"h2", "h1", "w2", "w1", "w3", "new", "d1"}},
		{"album", `"sort": "album"`, []string{"d1", "h2", "h1", "new", "w2", "w1", "w3"}},
		{"descending turns every column round", `"sort": "-album"`, []string{"w3", "w1", "w2", "new", "h1", "h2", "d1"}},
		{"and so does order", `"sort": "album", "order": "desc"`, []string{"w3", "w1", "w2", "new", "h1", "h2", "d1"}},
		{"a title keeps its article", `"sort": "title"`, []string{"h2", "w1", "h1", "d1", "new", "w3", "w2"}},
		{"no sort is by title", `"limit": 2`, []string{"h2", "w1"}},
		{"another field after it decides first", `"sort": "albumartist,title"`, []string{"h2", "w1", "h1", "w3", "w2", "new", "d1"}},
		{"only the last field goes on", `"sort": "year,artist"`, []string{"new", "h2", "h1", "w2", "w1", "w3", "d1"}},
		{"an unknown last field does not count", `"sort": "album,nonsense"`, []string{"d1", "h2", "h1", "new", "w2", "w1", "w3"}},
		{"the limit cuts the order", `"sort": "album", "limit": 2, "offset": 1`, []string{"h2", "h1"}},
		{"a percentage too", `"sort": "-album", "limitPercent": 30`, []string{"w3", "w1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := e.songs(e.me, `{"all": [{"all": []}], `+tc.sort+`}`); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	// Two editions of an album follow each other by their release dates.
	exec(`UPDATE album SET order_name = 'help!' WHERE id = 'y-white'`)
	if got := e.songs(e.me, `{"all": [{"is": {"artist": "The Beatles"}}], "sort": "artist"}`); !slices.Equal(got, []string{"h1", "w2", "w1", "w3"}) {
		t.Errorf("editions: %v", got)
	}
	// A sort tag stands for the whole title, article and all.
	exec(`UPDATE song SET sort_title = 'End' WHERE id = 'w3'`)
	if got := e.songs(e.me, `{"all": [{"all": []}], "sort": "title", "limit": 3}`); !slices.Equal(got, []string{"h2", "w1", "w3"}) {
		t.Errorf("sort tag: %v", got)
	}
}

func TestOffsetSkipsTheFirstSongs(t *testing.T) {
	e := newSmartEnv(t)
	if got := e.songs(e.me, `{"all": [{"all": []}], "sort": "title", "offset": 1, "limit": 1}`); !slices.Equal(got, []string{"paranoid"}) {
		t.Errorf("offset and limit: %v", got)
	}
	if got := e.songs(e.me, `{"all": [{"all": []}], "sort": "title", "offset": 5}`); len(got) != 0 {
		t.Errorf("offset past the end: %v", got)
	}
}

func TestARefreshDelayOfTheRulesIsKept(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	libs, _ := e.st.UserLibraries(ctx, e.me)
	id := e.make(e.me, `{"all": [{"is": {"loved": true}}], "refreshDelay": "1h"}`)
	if err := e.st.Star(ctx, e.me, "song", []string{"blue"}, true); err != nil {
		t.Fatal(err)
	}
	evaluated := time.Now().Add(-30 * time.Minute)
	if _, err := e.st.db.Exec(`UPDATE playlist SET evaluated_at = ?, updated_at = 1`, evaluated.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	p, songs, err := e.st.Playlist(ctx, id, e.me, libs)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 1 || !p.ValidUntil.Equal(time.UnixMilli(evaluated.UnixMilli()).Add(time.Hour)) {
		t.Errorf("worked out before its hour: %d songs, valid until %v", len(songs), p.ValidUntil)
	}
	// Due, and the same songs: worked out, not changed.
	if err := e.st.Star(ctx, e.me, "song", []string{"blue"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.db.Exec(`UPDATE playlist SET evaluated_at = ?`, time.Now().Add(-2*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if p, songs, _ = e.st.Playlist(ctx, id, e.me, libs); len(songs) != 1 || p.Updated != 1 {
		t.Errorf("the same songs count as a change: %d songs, updated %d", len(songs), p.Updated)
	}
	if time.Until(p.ValidUntil) < 50*time.Minute {
		t.Errorf("not worked out again: valid until %v", p.ValidUntil)
	}
	// Different songs: changed.
	if err := e.st.Star(ctx, e.me, "song", []string{"blue"}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.st.RefreshSmartPlaylist(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if p, songs, _ = e.st.Playlist(ctx, id, e.me, libs); len(songs) != 2 || p.Updated == 1 {
		t.Errorf("new songs are no change: %d songs, updated %d", len(songs), p.Updated)
	}
}

func TestASmartPlaylistNeverWorkedOutStillReadsAsSmart(t *testing.T) {
	e := newSmartEnv(t)
	ctx := context.Background()
	libs, _ := e.st.UserLibraries(ctx, e.me)
	id := e.make(e.me, `{"all": [{"all": []}]}`)
	if _, err := e.st.db.Exec(`UPDATE playlist SET evaluated_at = NULL, public = 1`); err != nil {
		t.Fatal(err)
	}
	// Someone else's look does not work it out.
	p, _, err := e.st.Playlist(ctx, id, e.other, libs)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Smart || p.ValidUntil.IsZero() {
		t.Errorf("reads as a playlist of chosen songs: %+v", p)
	}
}
