package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// Moving an account's marks in from another server (Navidrome, Jellyfin,
// Plex), as connect read them there through Subsonic. The songs are matched
// by what identifies them, never by the other server's ids. It only ever
// adds: what the account has here stays, and what an earlier move brought
// from that server (move_in_taken, by that server's ids) is not taken twice.

// MoveInSong is a song as the other server describes it. Ref is its id
// there, by which playlists, bookmarks and the queue name it.
type MoveInSong struct {
	Ref       string   `json:"ref"`
	Title     string   `json:"title"`
	Artist    string   `json:"artist"`
	Album     string   `json:"album"`
	Disc      int      `json:"disc"`
	Track     int      `json:"track"`
	Duration  float64  `json:"duration"` // seconds; 0 when not known
	Recording string   `json:"musicBrainzId"`
	ISRC      []string `json:"isrc"`
	// Path as the server sent it: the real one, or one made up from the
	// tags (Navidrome unless "Report Real Path" is on).
	Path string `json:"path"`
	MoveInMarks
}

// MoveInMarks are an item's marks on the other server.
type MoveInMarks struct {
	StarredAt int64 `json:"starredAt"` // Unix milliseconds; 0 when not a favourite
	Rating    int   `json:"rating"`
	PlayCount int   `json:"playCount"`
	PlayedAt  int64 `json:"playedAt"` // Unix milliseconds; 0 when not known
}

// MoveInAlbum is an album as the other server describes it.
type MoveInAlbum struct {
	Ref    string `json:"ref"`
	Name   string `json:"name"`
	Artist string `json:"artist"`
	MBID   string `json:"musicBrainzId"`
	MoveInMarks
}

// MoveInArtist is an artist as the other server describes it.
type MoveInArtist struct {
	Ref  string `json:"ref"`
	Name string `json:"name"`
	MBID string `json:"musicBrainzId"`
	MoveInMarks
}

// MoveInPlaylist is one of the account's playlists there. Rules are a
// Navidrome smart playlist's, as its own API gives them; null otherwise.
type MoveInPlaylist struct {
	Ref     string          `json:"ref"`
	Name    string          `json:"name"`
	Comment string          `json:"comment"`
	Public  bool            `json:"public"`
	Rules   json.RawMessage `json:"rules"`
	Songs   []string        `json:"songs"`
}

// MoveInBookmark is a place kept in a song.
type MoveInBookmark struct {
	Song     string `json:"song"`
	Position int64  `json:"position"` // milliseconds
	Comment  string `json:"comment"`
	Created  int64  `json:"createdAt"` // Unix milliseconds
	Changed  int64  `json:"changedAt"`
}

// MoveInQueue is the play queue there.
type MoveInQueue struct {
	Songs    []string `json:"songs"`
	Current  string   `json:"current"`
	Position int64    `json:"position"` // milliseconds
}

// MoveIn is everything an account brings along. Songs need only be those
// with marks or named by a playlist, a bookmark or the queue.
type MoveIn struct {
	// Server is connect's key for where it comes from.
	Server string `json:"server"`
	// MovedBefore says that connect knows of an earlier move from there. One
	// from before what came was kept (migration 0026) took all plays up to
	// then, so those there now are the start to count from.
	MovedBefore bool `json:"movedBefore"`
	// Take is what to bring; everything when not given.
	Take      *MoveInChoice    `json:"take"`
	Songs     []MoveInSong     `json:"songs"`
	Albums    []MoveInAlbum    `json:"albums"`
	Artists   []MoveInArtist   `json:"artists"`
	Playlists []MoveInPlaylist `json:"playlists"`
	Bookmarks []MoveInBookmark `json:"bookmarks"`
	Queue     *MoveInQueue     `json:"queue"`
	// Taken only from an administrator: they are everyone's.
	RadioStations []RadioStation `json:"radioStations"`
}

// MoveInChoice is what of it the account wants.
type MoveInChoice struct {
	Favourites    bool `json:"favourites"`
	Ratings       bool `json:"ratings"`
	Plays         bool `json:"plays"`
	Bookmarks     bool `json:"bookmarks"`
	Queue         bool `json:"queue"`
	RadioStations bool `json:"radioStations"`
	// By their id there; null for all.
	Playlists []string `json:"playlists"`
}

func (c *MoveInChoice) playlist(ref string) bool {
	return c.Playlists == nil || slices.Contains(c.Playlists, ref)
}

// MoveInCount is how many of a kind came, and how many were found here.
type MoveInCount struct {
	Sent    int `json:"sent"`
	Matched int `json:"matched"`
}

// MoveInMiss is something not found here, as the other server named it.
type MoveInMiss struct {
	Kind   string `json:"kind"` // song, album, artist
	Title  string `json:"title"`
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
}

// MoveInReport says what moving in does, or did. Everything counted is what
// is new: what an earlier move brought, or the account has here, is not.
type MoveInReport struct {
	Songs   MoveInCount `json:"songs"`
	Albums  MoveInCount `json:"albums"`
	Artists MoveInCount `json:"artists"`
	// Something came from this server before.
	Again bool `json:"again"`
	// It did before what came was kept: its plays count from now on.
	PlaysFromNow bool `json:"playsFromNow"`

	Favourites int `json:"favourites"`
	Ratings    int `json:"ratings"`
	// Plays of songs, and how many songs they are of.
	Plays       int              `json:"plays"`
	PlayedSongs int              `json:"playedSongs"`
	Playlists   []MoveInListDone `json:"playlists"`
	Bookmarks   int              `json:"bookmarks"`
	// Songs of the queue; 0 with QueueKept, when there is one here.
	Queue         int  `json:"queue"`
	QueueKept     bool `json:"queueKept"`
	RadioStations int  `json:"radioStations"`

	// The first maxMisses things not found.
	Missing     []MoveInMiss `json:"missing"`
	MissingMore int          `json:"missingMore"`
	// Unix milliseconds; 0 for a dry run.
	DoneAt int64 `json:"doneAt"`
	// The other server's song ids and the songs here they became, for
	// what connect keeps by song; only answered, never kept.
	SongIDs map[string]string `json:"songIds,omitempty"`
	// Those songs by their id here, as connect's play history shows them.
	SongsHere map[string]MoveInSongHere `json:"songsHere,omitempty"`
}

// MoveInSongHere is what a play in connect's history carries of a song.
type MoveInSongHere struct {
	AlbumID    string  `json:"albumId"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	Album      string  `json:"album"`
	Duration   float64 `json:"duration"`
	CoverArtID string  `json:"coverArtId"`
	ArtistID   string  `json:"artistId"`
	Genre      string  `json:"genre"`
}

// MoveInListDone is a playlist that comes along.
type MoveInListDone struct {
	Ref   string `json:"ref"`
	Name  string `json:"name"`
	Songs int    `json:"songs"`
	Smart bool   `json:"smart"`
	// A smart one whose rules cannot run here: it comes as the songs it has.
	AsSongs bool `json:"asSongs"`
}

const maxMisses = 500

// A song this much longer or shorter is another recording, whatever the
// tags say: a radio edit, a live take.
const moveInDurationSlack = 3.0

// MoveInAccount matches what came and, unless dryRun, adds to the account's
// marks, playlists, bookmarks and queue what is new in it, all at once.
// Radio stations come only with admin, added where their address is new.
func (s *Store) MoveInAccount(ctx context.Context, userID string, libs Libraries, admin bool, in MoveIn, dryRun bool) (*MoveInReport, error) {
	m, err := s.moveInMatcher(ctx, libs)
	if err != nil {
		return nil, err
	}
	take := in.Take
	if take == nil {
		take = &MoveInChoice{Favourites: true, Ratings: true, Plays: true, Bookmarks: true, Queue: true, RadioStations: true}
	}
	rep := &MoveInReport{Playlists: []MoveInListDone{}, Missing: []MoveInMiss{}}
	songs := map[string]string{} // ref -> id here
	items := matchMoveIn(m, in, rep, songs)

	// Before anything is written: a move done must not fail on it.
	var here map[string]MoveInSongHere
	if !dryRun {
		if here, err = s.songsHere(ctx, songs); err != nil {
			return nil, err
		}
	}

	// What is here and what was taken is read in the transaction that adds
	// to it, so a second move at the same time cannot add the same twice.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	taken, err := takenFrom(ctx, tx, userID, in.Server)
	if err != nil {
		return nil, err
	}
	rep.Again = taken.before || in.MovedBefore
	rep.PlaysFromNow = in.MovedBefore && !taken.before

	marks, err := newMarks(ctx, tx, userID, items, taken, take, rep)
	if err != nil {
		return nil, err
	}
	lists, err := newPlaylists(ctx, tx, userID, in.Playlists, songs, taken, take, rep)
	if err != nil {
		return nil, err
	}
	bookmarks, err := newBookmarks(ctx, tx, userID, in.Bookmarks, songs, taken, take, rep)
	if err != nil {
		return nil, err
	}
	queue, err := newQueue(ctx, tx, userID, in.Queue, songs, take, rep)
	if err != nil {
		return nil, err
	}
	var stations []RadioStation
	if admin && take.RadioStations && len(in.RadioStations) > 0 {
		if stations, err = newStations(ctx, tx, in.RadioStations); err != nil {
			return nil, err
		}
	}
	rep.RadioStations = len(stations)
	if dryRun {
		rep.SongIDs = songs
		return rep, nil
	}

	for key, mk := range marks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating, play_count, played_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)
			ON CONFLICT DO UPDATE SET starred_at = coalesce(starred_at, excluded.starred_at),
				rating = CASE WHEN ?5 > 0 THEN ?5 ELSE rating END,
				play_count = play_count + excluded.play_count,
				played_at = nullif(max(coalesce(played_at, 0), coalesce(excluded.played_at, 0)), 0)`,
			userID, key[0], key[1], nullMillis(mk.StarredAt), mk.Rating, mk.PlayCount, nullMillis(mk.PlayedAt)); err != nil {
			return nil, err
		}
	}
	now := time.Now().Unix()
	for _, p := range lists {
		var rules any
		if p.rules != nil {
			rules = string(p.rules)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO playlist (id, owner_id, name, comment, public, rules, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, p.id, userID, p.Name, p.Comment, p.Public, rules, now, now); err != nil {
			return nil, err
		}
		if err := setPlaylistSongs(ctx, tx, p.id, p.songs); err != nil {
			return nil, err
		}
	}
	for _, b := range bookmarks {
		created, changed := b.Created, b.Changed
		if created == 0 {
			created = time.Now().UnixMilli()
		}
		if changed == 0 {
			changed = created
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO bookmark (user_id, song_id, position, comment, changed_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, '', ?, ?) ON CONFLICT DO UPDATE SET position = excluded.position,
			comment = excluded.comment, created_at = min(created_at, excluded.created_at),
			updated_at = excluded.updated_at`,
			userID, b.Song, max(b.Position, 0), b.Comment, created, changed); err != nil {
			return nil, err
		}
	}
	if len(queue.songs) > 0 {
		// A queue saved empty has its row all the same.
		if _, err := tx.ExecContext(ctx, `INSERT INTO play_queue (user_id, current, position, changed_by, changed_at)
			VALUES (?, ?, ?, '', ?) ON CONFLICT DO UPDATE SET current = excluded.current, position = excluded.position,
			changed_by = excluded.changed_by, changed_at = excluded.changed_at`,
			userID, queue.current, max(queue.position, 0), time.Now().UnixMilli()); err != nil {
			return nil, err
		}
		for i, id := range queue.songs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO play_queue_song (user_id, position, song_id) VALUES (?, ?, ?)`,
				userID, i, id); err != nil {
				return nil, err
			}
		}
	}
	for _, r := range stations {
		if _, err := tx.ExecContext(ctx, `INSERT INTO radio_station (id, name, stream_url, homepage_url, created_at)
			VALUES (?, ?, ?, ?, ?)`, NewID(), r.Name, r.StreamURL, r.HomepageURL, now); err != nil {
			return nil, err
		}
	}
	rep.DoneAt = time.Now().UnixMilli()
	if err := taken.save(ctx, tx, userID, in.Server, rep.DoneAt); err != nil {
		return nil, err
	}
	saved, err := json.Marshal(rep)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO move_in (user_id, report, done_at) VALUES (?, ?, ?)
		ON CONFLICT DO UPDATE SET report = excluded.report, done_at = excluded.done_at`, userID, string(saved), rep.DoneAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rep.SongIDs = songs
	rep.SongsHere = here
	// Worked out once the favourites and plays they read are in. One that
	// fails keeps the songs it came with and is worked out when opened (it
	// has never been evaluated); the move itself is done either way.
	for _, p := range lists {
		if p.rules != nil {
			_ = s.RefreshSmartPlaylist(context.WithoutCancel(ctx), p.id, true)
		}
	}
	return rep, nil
}

// songsHere describes the songs matched, by their id here.
func (s *Store) songsHere(ctx context.Context, matched map[string]string) (map[string]MoveInSongHere, error) {
	out := make(map[string]MoveInSongHere, len(matched))
	seen := map[string]bool{}
	var ids []any
	for _, id := range matched {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for part := range slices.Chunk(ids, 500) {
		songs, err := s.songs(ctx, `s.id IN (?`+strings.Repeat(`, ?`, len(part)-1)+`)`, part...)
		if err != nil {
			return nil, err
		}
		for _, sg := range songs {
			shown := shownOf(sg)
			out[sg.ID] = MoveInSongHere{AlbumID: sg.AlbumID, Title: sg.Title, Artist: sg.Artist, Album: sg.Album,
				Duration: sg.Duration, CoverArtID: shown.cover, ArtistID: shown.artistID, Genre: shown.genre}
		}
	}
	return out, nil
}

// LastMoveIn is the report of the account's last moving in, or ErrNotFound.
func (s *Store) LastMoveIn(ctx context.Context, userID string) (*MoveInReport, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT report FROM move_in WHERE user_id = ?`, userID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var rep MoveInReport
	return &rep, json.Unmarshal([]byte(raw), &rep)
}

// newStations are the stations sent whose address is not here yet.
func newStations(ctx context.Context, q querier, sent []RadioStation) ([]RadioStation, error) {
	rows, err := q.QueryContext(ctx, `SELECT stream_url FROM radio_station`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := map[string]bool{}
	for rows.Next() {
		var url string
		if err := rows.Scan(&url); err != nil {
			return nil, err
		}
		known[strings.TrimSpace(url)] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []RadioStation
	for _, r := range sent {
		url := strings.TrimSpace(r.StreamURL)
		if url == "" || known[url] {
			continue
		}
		known[url] = true
		out = append(out, RadioStation{Name: r.Name, StreamURL: url, HomepageURL: r.HomepageURL})
	}
	return out, nil
}

func nullMillis(ms int64) any {
	if ms <= 0 {
		return nil
	}
	return ms
}

func clampRating(r int) int { return min(max(r, 0), 5) }

// moveInMatcher holds every song, album and artist the account sees,
// indexed by what another server can name them by.
type moveInMatcher struct {
	songs      []moveInCandidate
	byID       map[string]int
	recording  map[string][]int
	isrc       map[string][]int
	file       map[string][]int // by file name, folded
	artistSong map[string][]int // folded artist and title
	albumSong  map[string][]int // folded album and title
	albumByMB  map[string]string
	albumByKey map[string][]string // folded album artist and name
	albumByNam map[string][]string // folded name
	artistByMB map[string]string
	artistBy   map[string][]string // folded name
}

type moveInCandidate struct {
	id, path, album string
	disc, track     int
	duration        float64
	missing         bool
}

func newMoveInMatcher() *moveInMatcher {
	return &moveInMatcher{
		byID:      map[string]int{},
		recording: map[string][]int{}, isrc: map[string][]int{}, file: map[string][]int{},
		artistSong: map[string][]int{}, albumSong: map[string][]int{},
		albumByMB: map[string]string{}, albumByKey: map[string][]string{}, albumByNam: map[string][]string{},
		artistByMB: map[string]string{}, artistBy: map[string][]string{},
	}
}

func (s *Store) moveInMatcher(ctx context.Context, libs Libraries) (*moveInMatcher, error) {
	m := newMoveInMatcher()
	if err := s.loadMoveInSongs(ctx, m, libs, false); err != nil {
		return nil, err
	}
	where, args := libs.clause("library_id")
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, album_artist, mbz_album_id FROM album
		WHERE `+where+` ORDER BY missing, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, artist, mbid string
		if err := rows.Scan(&id, &name, &artist, &mbid); err != nil {
			return nil, err
		}
		if mbid = normMBID(mbid); mbid != "" {
			if _, ok := m.albumByMB[mbid]; !ok {
				m.albumByMB[mbid] = id
			}
		}
		m.albumByKey[pair(artist, name)] = append(m.albumByKey[pair(artist, name)], id)
		m.albumByNam[tags.Fold(name)] = append(m.albumByNam[tags.Fold(name)], id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	songWhere, songArgs := libs.clause("s.library_id")
	albumWhere, albumArgs := libs.clause("al.library_id")
	rows, err = s.db.QueryContext(ctx, `SELECT id, name, mbz_artist_id FROM artist WHERE id IN (
		SELECT sa.artist_id FROM song_artist sa JOIN song s ON s.id = sa.song_id WHERE `+songWhere+`
		UNION SELECT aa.artist_id FROM album_artist aa JOIN album al ON al.id = aa.album_id WHERE `+albumWhere+`)
		ORDER BY id`, append(songArgs, albumArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, mbid string
		if err := rows.Scan(&id, &name, &mbid); err != nil {
			return nil, err
		}
		if mbid = normMBID(mbid); mbid != "" {
			if _, ok := m.artistByMB[mbid]; !ok {
				m.artistByMB[mbid] = id
			}
		}
		m.artistBy[tags.Fold(name)] = append(m.artistBy[tags.Fold(name)], id)
	}
	return m, rows.Err()
}

// normMBID is a MusicBrainz id as both sides compare it.
func normMBID(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

func pair(a, b string) string { return tags.Fold(a) + "\x00" + tags.Fold(b) }

// song finds the song here, "" when there is none or no telling which.
// The strongest evidence first: a MusicBrainz recording or an ISRC, then
// the file itself, then the tags; each narrowed by length and album.
func (m *moveInMatcher) song(x MoveInSong) string {
	if r := normMBID(x.Recording); r != "" {
		if id := m.pick(x, m.recording[r], false); id != "" {
			return id
		}
	}
	for _, code := range x.ISRC {
		if id := m.pick(x, m.isrc[strings.ToUpper(strings.TrimSpace(code))], false); id != "" {
			return id
		}
	}
	if x.Path != "" {
		// A real path ends in the path here; a made-up one rarely does,
		// and then by the same tags.
		// Without case: the same file read off a case-insensitive disk.
		src := strings.ToLower(tags.NFC(strings.ReplaceAll(x.Path, `\`, "/")))
		var byPath []int
		for _, i := range m.file[tags.Fold(path.Base(src))] {
			p := strings.ToLower(tags.NFC(m.songs[i].path))
			if src == p || strings.HasSuffix(src, "/"+p) {
				byPath = append(byPath, i)
			}
		}
		if id := m.pick(x, byPath, false); id != "" {
			return id
		}
	}
	if id := m.pick(x, m.artistSong[pair(x.Artist, x.Title)], true); id != "" {
		return id
	}
	// The artist written another way ("feat." in or out), on the same album.
	if x.Album != "" {
		return m.pick(x, m.albumSong[pair(x.Album, x.Title)], true)
	}
	return ""
}

// pick narrows candidates by length, then album, then disc and track.
// Tags alone (byTags) must leave one, or several on the same album: the
// same song kept twice, either is right. Stronger evidence may leave
// several and takes the first.
func (m *moveInMatcher) pick(x MoveInSong, cands []int, byTags bool) string {
	if x.Duration > 0 {
		cands = filter(cands, func(i int) bool {
			d := m.songs[i].duration
			return d == 0 || math.Abs(d-x.Duration) <= moveInDurationSlack
		})
	}
	if len(cands) == 0 {
		return ""
	}
	if x.Album != "" {
		if same := filter(cands, func(i int) bool { return tags.Fold(m.songs[i].album) == tags.Fold(x.Album) }); len(same) > 0 {
			cands = same
		}
	}
	if x.Track > 0 {
		if same := filter(cands, func(i int) bool {
			c := m.songs[i]
			return c.track == x.Track && (x.Disc == 0 || c.disc == 0 || c.disc == x.Disc)
		}); len(same) > 0 {
			cands = same
		}
	}
	if byTags && len(cands) > 1 {
		album := tags.Fold(m.songs[cands[0]].album)
		for _, i := range cands[1:] {
			if tags.Fold(m.songs[i].album) != album {
				return ""
			}
		}
	}
	return m.songs[cands[0]].id
}

func filter(in []int, keep func(int) bool) []int {
	var out []int
	for _, i := range in {
		if keep(i) {
			out = append(out, i)
		}
	}
	return out
}

func (m *moveInMatcher) album(x MoveInAlbum) string {
	if id, ok := m.albumByMB[normMBID(x.MBID)]; ok && x.MBID != "" {
		return id
	}
	if ids := m.albumByKey[pair(x.Artist, x.Name)]; len(ids) > 0 {
		return ids[0]
	}
	if ids := m.albumByNam[tags.Fold(x.Name)]; len(ids) == 1 {
		return ids[0]
	}
	return ""
}

func (m *moveInMatcher) artist(x MoveInArtist) string {
	if id, ok := m.artistByMB[normMBID(x.MBID)]; ok && x.MBID != "" {
		return id
	}
	// Read in id order: the first is the same on every move.
	if ids := m.artistBy[tags.Fold(x.Name)]; len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// loadMoveInSongs adds the libraries' songs, the missing ones too unless
// presentOnly. Present songs first, so a match among equals lands on one
// that plays.
func (s *Store) loadMoveInSongs(ctx context.Context, m *moveInMatcher, libs Libraries, presentOnly bool) error {
	where, args := libs.clause("library_id")
	if presentOnly {
		where += " AND missing = 0"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, path, title, artist, album, disc, track, duration,
		mbz_recording_id, isrc, missing FROM song WHERE deleted_at = 0 AND `+where+` ORDER BY missing, id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c moveInCandidate
		var title, artist, recording, isrc string
		if err := rows.Scan(&c.id, &c.path, &title, &artist, &c.album, &c.disc, &c.track, &c.duration,
			&recording, &isrc, &c.missing); err != nil {
			return err
		}
		var codes []string
		json.Unmarshal([]byte(isrc), &codes)
		m.addSong(c, title, artist, recording, codes)
	}
	return rows.Err()
}

// addSong makes a song findable by everything song() looks at.
func (m *moveInMatcher) addSong(c moveInCandidate, title, artist, recording string, codes []string) {
	i := len(m.songs)
	m.songs = append(m.songs, c)
	m.byID[c.id] = i
	if recording = normMBID(recording); recording != "" {
		m.recording[recording] = append(m.recording[recording], i)
	}
	for _, code := range codes {
		if code = strings.ToUpper(strings.TrimSpace(code)); code != "" {
			m.isrc[code] = append(m.isrc[code], i)
		}
	}
	m.file[tags.Fold(path.Base(c.path))] = append(m.file[tags.Fold(path.Base(c.path))], i)
	m.artistSong[pair(artist, title)] = append(m.artistSong[pair(artist, title)], i)
	m.albumSong[pair(c.album, title)] = append(m.albumSong[pair(c.album, title)], i)
}
