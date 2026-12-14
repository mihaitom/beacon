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
		{"most played first, at most two", `{"all": [], "sort": "-playcount", "limit": 2}`,
			[]string{"sowhat", "paranoid"}},
		{"order desc flips every field", `{"all": [], "sort": "title", "order": "desc"}`,
			[]string{"sowhat", "paranoid", "blue"}},
		{"a percentage is at least one", `{"all": [], "sort": "title", "limitPercent": 10}`, []string{"blue"}},
		{"an unknown sort field is skipped", `{"all": [], "sort": "nonsense,-year,title"}`,
			[]string{"paranoid", "blue", "sowhat"}},
		{"like signs are taken as they are", `{"all": [{"contains": {"title": "%"}}]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := e.songs(e.me, tc.rules); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	if got := e.songs(e.other, `{"all": []}`); len(got) != 0 {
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
	id := e.make(e.me, `{"all": []}`)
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
	if err := e.st.ChangePlaylist(ctx, plain, e.me, nil, PlaylistChange{Rules: []byte(`{"all": []}`)}); !errors.Is(err, ErrSmartSongs) {
		t.Errorf("rules for a playlist of chosen songs: %v", err)
	}
	if err := e.st.ChangePlaylist(ctx, id, e.other, nil, PlaylistChange{Rules: []byte(`{"all": []}`)}); !errors.Is(err, ErrNotFound) {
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
