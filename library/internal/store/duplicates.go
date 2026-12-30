package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/tags"
)

// DuplicateCandidate is a present song as the duplicate search sees it.
type DuplicateCandidate struct {
	ID          string
	LibraryID   int64
	LibraryPath string
	Path        string
	Suffix      string
	Bitrate     int
	Size        int64
	Mtime       int64
	Duration    float64
	Artist      string
	Title       string
	// MusicBrainz recording id, "" when the tags have none.
	Recording string
	// AcoustID's id of what was heard in it, "" where that is not sure.
	Sound string
}

// DuplicateCandidates lists the present songs of these libraries, of all
// with none.
func (s *Store) DuplicateCandidates(ctx context.Context, libraries []int64) ([]DuplicateCandidate, error) {
	if len(libraries) == 0 {
		return s.candidates(ctx, `s.missing = 0`)
	}
	ids, _ := json.Marshal(libraries)
	return s.candidates(ctx, `s.missing = 0 AND s.library_id IN (SELECT value FROM json_each(?))`, string(ids))
}

// DuplicateScope is what a search takes in: these libraries, all with
// none, and copies compared across them or only within each one.
type DuplicateScope struct {
	Libraries []int64
	Within    bool
	// Read back only: the search took in every library. Libraries empty
	// without it means the ones it took in were deleted since.
	All bool
}

// DuplicateGroup is a group as a search stores it: the copy it would keep
// first among SongIDs.
type DuplicateGroup struct {
	ID        string
	Kind      string
	Suggested string
	SongIDs   []string
}

// ReplaceDuplicates stores what a search found in place of the last one's,
// and what it took in.
func (s *Store) ReplaceDuplicates(ctx context.Context, groups []DuplicateGroup, scope DuplicateScope, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM duplicate_group`); err != nil {
		return err
	}
	// Marks of songs gone with their library would keep "kept apart" true
	// with nothing left to show again. A missing song keeps its marks: it
	// may come back.
	if _, err := tx.ExecContext(ctx, `DELETE FROM duplicate_apart
		WHERE song_a NOT IN (SELECT id FROM song) OR song_b NOT IN (SELECT id FROM song)`); err != nil {
		return err
	}
	// Read in this transaction, so a group kept apart while the search ran
	// does not come back with it.
	apart, err := apartPairs(ctx, tx)
	if err != nil {
		return err
	}
	i := 0
	for _, g := range groups {
		if allApart(apart, g.SongIDs) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO duplicate_group (id, position, kind, suggested)
			VALUES (?, ?, ?, ?)`, g.ID, i, g.Kind, g.Suggested); err != nil {
			return err
		}
		i++
		for j, id := range g.SongIDs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO duplicate_song (group_id, song_id, position)
				VALUES (?, ?, ?)`, g.ID, id, j); err != nil {
				return err
			}
		}
	}
	libraries, _ := json.Marshal(scope.Libraries)
	if scope.Libraries == nil {
		libraries = []byte("[]")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO duplicate_search (id, finished_at, libraries, within) VALUES (1, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET finished_at = excluded.finished_at, libraries = excluded.libraries,
			within = excluded.within`, at.Unix(), string(libraries), scope.Within); err != nil {
		return err
	}
	return tx.Commit()
}

type songPair struct{ a, b string }

func pairOf(x, y string) songPair {
	if x > y {
		x, y = y, x
	}
	return songPair{x, y}
}

func apartPairs(ctx context.Context, q querier) (map[songPair]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT song_a, song_b FROM duplicate_apart`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pairs := map[songPair]bool{}
	for rows.Next() {
		var p songPair
		if err := rows.Scan(&p.a, &p.b); err != nil {
			return nil, err
		}
		pairs[p] = true
	}
	return pairs, rows.Err()
}

func allApart(apart map[songPair]bool, ids []string) bool {
	for i, x := range ids {
		for _, y := range ids[i+1:] {
			if !apart[pairOf(x, y)] {
				return false
			}
		}
	}
	return true
}

// KeepApart says a group's copies that are there are not duplicates of each
// other: the group leaves the listing, and no search finds them together
// again. A copy missing now was not seen, so it is not marked: back, it
// shows the group again. ErrNotFound when the group is gone.
func (s *Store) KeepApart(ctx context.Context, groupID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ids, err := presentCopies(ctx, tx, groupID)
	if err != nil {
		return err
	}
	for i, x := range ids {
		for _, y := range ids[i+1:] {
			p := pairOf(x, y)
			if _, err := tx.ExecContext(ctx, `INSERT INTO duplicate_apart (song_a, song_b) VALUES (?, ?)
				ON CONFLICT DO NOTHING`, p.a, p.b); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM duplicate_group WHERE id = ?`, groupID); err != nil {
		return err
	}
	return tx.Commit()
}

// KeepAllApart does so with every group there is.
func (s *Store) KeepAllApart(ctx context.Context) error {
	groups, err := s.strings(ctx, `SELECT g.id FROM duplicate_group g WHERE `+liveGroup)
	if err != nil {
		return err
	}
	for _, id := range groups {
		if err := s.KeepApart(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}

func presentCopies(ctx context.Context, tx *sql.Tx, groupID string) ([]string, error) {
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM duplicate_group WHERE id = ?`, groupID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT ds.song_id FROM duplicate_song ds
		JOIN song s ON s.id = ds.song_id WHERE ds.group_id = ? AND s.missing = 0`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// AnyApart tells whether songs were kept apart, which ForgetApart undoes.
func (s *Store) AnyApart(ctx context.Context) (bool, error) {
	var any bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM duplicate_apart)`).Scan(&any)
	return any, err
}

// ForgetApart lets the next search find every group again.
func (s *Store) ForgetApart(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM duplicate_apart`)
	return err
}

// DuplicateSearchedAt is when the last search ended; zero before the first,
// which starts from every library.
func (s *Store) DuplicateSearchedAt(ctx context.Context) (time.Time, DuplicateScope, error) {
	var at int64
	var libraries string
	var scope DuplicateScope
	err := s.db.QueryRowContext(ctx, `SELECT finished_at, libraries, within FROM duplicate_search WHERE id = 1`).
		Scan(&at, &libraries, &scope.Within)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, DuplicateScope{All: true}, nil
	}
	if err != nil {
		return time.Time{}, scope, err
	}
	if err := json.Unmarshal([]byte(libraries), &scope.Libraries); err != nil {
		return time.Time{}, scope, err
	}
	scope.All = len(scope.Libraries) == 0
	// A library deleted since is no longer part of it.
	kept := scope.Libraries[:0]
	for _, id := range scope.Libraries {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM library WHERE id = ?`, id).Scan(&n); err != nil {
			return time.Time{}, scope, err
		}
		if n > 0 {
			kept = append(kept, id)
		}
	}
	scope.Libraries = kept
	// Within one library or none is no choice.
	if !scope.All && len(kept) < 2 {
		scope.Within = false
	}
	return time.Unix(at, 0), scope, nil
}

// DuplicateSong is a copy in a group as the tools page shows it, with
// what every account keeps about it.
type DuplicateSong struct {
	ID          string
	LibraryID   int64
	LibraryName string
	LibraryPath string
	Path        string
	Suffix      string
	Bitrate     int
	SampleRate  int
	BitDepth    int
	Size        int64
	Mtime       int64
	Duration    float64
	Title       string
	Artist      string
	Album       string
	AlbumID     string
	// Over every account.
	Favourites int
	Ratings    int
	Plays      int
	Playlists  int
	// The tags are surely another song's than the one heard.
	Misnamed bool
}

// DuplicateListing is a page of groups.
type DuplicateListing struct {
	Groups []DuplicateGroupSongs
	// Every group that matches, not only this page's.
	Total int
}

// DuplicateGroupSongs is a group with its present copies.
type DuplicateGroupSongs struct {
	ID        string
	Kind      string
	Suggested string
	Songs     []DuplicateSong
}

// DuplicateFilter narrows the listing: by kind ("" for any) and by words,
// each found in a copy's title, artist, album or path.
type DuplicateFilter struct {
	Kind  string
	Words []string
	// Groups with a copy in this library; 0 for all.
	Library int64
	Offset  int
	Limit   int
}

// A group counts while two of its copies are still there: a scan may have
// lost one since the search. One found across libraries does not while those
// are kept apart (LibrariesApart).
const liveGroup = `(SELECT count(*) >= 2 AND (count(DISTINCT s.library_id) = 1
		OR EXISTS (SELECT 1 FROM setting WHERE key = '` + SettingLibrariesApart + `' AND value = 'off'))
	FROM duplicate_song ds JOIN song s ON s.id = ds.song_id WHERE ds.group_id = g.id AND s.missing = 0)`

// HiddenDuplicates says whether a group left out for spanning libraries
// (liveGroup) also has two copies in one of them: only a new search finds
// those by themselves.
func (s *Store) HiddenDuplicates(ctx context.Context) (hidden bool, err error) {
	if !s.LibrariesApart(ctx) {
		return false, nil
	}
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM duplicate_song ds JOIN song s ON s.id = ds.song_id
		WHERE s.missing = 0 GROUP BY ds.group_id
		HAVING count(DISTINCT s.library_id) > 1 AND count(*) > count(DISTINCT s.library_id))`).Scan(&hidden)
	return hidden, err
}

// Duplicates lists a page of the last search's groups.
func (s *Store) Duplicates(ctx context.Context, f DuplicateFilter) (DuplicateListing, error) {
	where := []string{liveGroup}
	var args []any
	if f.Kind != "" {
		where = append(where, `g.kind = ?`)
		args = append(args, f.Kind)
	}
	if f.Library != 0 {
		where = append(where, `EXISTS (SELECT 1 FROM duplicate_song ds JOIN song s ON s.id = ds.song_id
			WHERE ds.group_id = g.id AND s.missing = 0 AND s.library_id = ?)`)
		args = append(args, f.Library)
	}
	for _, w := range f.Words {
		where = append(where, `EXISTS (SELECT 1 FROM duplicate_song ds JOIN song s ON s.id = ds.song_id
			WHERE ds.group_id = g.id AND (s.title LIKE ? ESCAPE '\' OR s.artist LIKE ? ESCAPE '\'
				OR s.album LIKE ? ESCAPE '\' OR s.path LIKE ? ESCAPE '\'))`)
		like := "%" + likeEscape(w) + "%"
		args = append(args, like, like, like, like)
	}
	cond := strings.Join(where, " AND ")

	var out DuplicateListing
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM duplicate_group g WHERE `+cond, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT g.id, g.kind, g.suggested FROM duplicate_group g
		WHERE `+cond+` ORDER BY g.position LIMIT ? OFFSET ?`, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var g DuplicateGroupSongs
		if err := rows.Scan(&g.ID, &g.Kind, &g.Suggested); err != nil {
			rows.Close()
			return out, err
		}
		out.Groups = append(out.Groups, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	for i := range out.Groups {
		songs, err := s.duplicateSongs(ctx, s.db, out.Groups[i].ID)
		if err != nil {
			return out, err
		}
		out.Groups[i].Songs = songs
		out.Groups[i].suggestPresent()
	}
	return out, nil
}

// DuplicateGroupByID is one group with its present copies, or ErrNotFound.
func (s *Store) DuplicateGroupByID(ctx context.Context, id string) (DuplicateGroupSongs, error) {
	g := DuplicateGroupSongs{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT kind, suggested FROM duplicate_group WHERE id = ?`, id).
		Scan(&g.Kind, &g.Suggested)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, err
	}
	g.Songs, err = s.duplicateSongs(ctx, s.db, id)
	g.suggestPresent()
	return g, err
}

// suggestPresent falls back to the best copy still there when the one
// suggested went with another group (a song can be in more than one): the
// copies are kept best first.
func (g *DuplicateGroupSongs) suggestPresent() {
	for _, s := range g.Songs {
		if s.ID == g.Suggested {
			return
		}
	}
	if len(g.Songs) > 0 {
		g.Suggested = g.Songs[0].ID
	}
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) duplicateSongs(ctx context.Context, q querier, groupID string) ([]DuplicateSong, error) {
	return scanDuplicateSongs(q.QueryContext(ctx, `SELECT `+duplicateSongColumns+`
		FROM duplicate_song ds JOIN song s ON s.id = ds.song_id JOIN library l ON l.id = s.library_id
		WHERE ds.group_id = ? AND s.missing = 0 ORDER BY ds.position`, groupID))
}

// What every account keeps about song s, over all of them.
const (
	songFavourites = `(SELECT count(*) FROM annotation a WHERE a.item_type = 'song' AND a.item_id = s.id AND a.starred_at IS NOT NULL)`
	songRatings    = `(SELECT count(*) FROM annotation a WHERE a.item_type = 'song' AND a.item_id = s.id AND a.rating > 0)`
	songPlays      = `(SELECT COALESCE(sum(a.play_count), 0) FROM annotation a WHERE a.item_type = 'song' AND a.item_id = s.id)`
	songPlaylists  = `(SELECT count(DISTINCT ps.playlist_id) FROM playlist_song ps WHERE ps.song_id = s.id)`
)

// duplicateSongColumns are a DuplicateSong of song s in library l.
const duplicateSongColumns = `s.id, s.library_id, l.name, l.path, s.path, s.suffix,
	s.bitrate, s.sample_rate, s.bit_depth, s.size, s.mtime, s.duration, s.title, s.artist, s.album, s.album_id,
	` + songFavourites + `, ` + songRatings + `, ` + songPlays + `, ` + songPlaylists + `,
	EXISTS (SELECT 1 FROM sound_check c WHERE c.song_id = s.id AND ` + strangeTags + `)`

func scanDuplicateSongs(rows *sql.Rows, err error) ([]DuplicateSong, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DuplicateSong
	for rows.Next() {
		var d DuplicateSong
		if err := rows.Scan(&d.ID, &d.LibraryID, &d.LibraryName, &d.LibraryPath, &d.Path, &d.Suffix,
			&d.Bitrate, &d.SampleRate, &d.BitDepth, &d.Size, &d.Mtime, &d.Duration, &d.Title, &d.Artist, &d.Album, &d.AlbumID,
			&d.Favourites, &d.Ratings, &d.Plays, &d.Playlists, &d.Misnamed); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DuplicateMove is a copy's file about to be moved, as the journal keeps
// it: both paths on disk, in full.
type DuplicateMove struct {
	SongID string
	From   string
	To     string
}

// PlanDuplicateMoves writes the moves down before any is made, so a crash
// between a move and the commit of ResolveDuplicates can be undone at the
// next start (PendingDuplicateMoves).
func (s *Store) PlanDuplicateMoves(ctx context.Context, moves []DuplicateMove) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range moves {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO duplicate_move (song_id, from_path, to_path)
			VALUES (?, ?, ?)`, m.SongID, m.From, m.To); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PendingDuplicateMoves are the moves of decisions that never committed.
func (s *Store) PendingDuplicateMoves(ctx context.Context) ([]DuplicateMove, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT song_id, from_path, to_path FROM duplicate_move`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DuplicateMove
	for rows.Next() {
		var m DuplicateMove
		if err := rows.Scan(&m.SongID, &m.From, &m.To); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ForgetDuplicateMoves removes moves undone, or never made.
func (s *Store) ForgetDuplicateMoves(ctx context.Context, songIDs []string) error {
	for _, id := range songIDs {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM duplicate_move WHERE song_id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

// DuplicateResolution is a decision whose plays connect has not carried.
type DuplicateResolution struct {
	ID          string
	KeptID      string
	KeptAlbumID string
	Title       string
	Artist      string
	Album       string
	Duration    float64
	CoverArtID  string
	ArtistID    string
	Genre       string
	Moved       []string
}

// ResolveDuplicates keeps one copy of a group, once the others' files are
// moved (their journal rows written by PlanDuplicateMoves). In one
// transaction: every account's favourites, ratings, plays, playlist and
// queue entries of the others go to it, and the marks of an album that loses its
// last song to this go to the kept copy's album, where it has one. The
// others are marked missing, the group, and the moves' journal rows, are
// removed, and the decision is kept for connect to carry its plays.
//
// The files moved are recorded as put aside (trash_file), so they are
// deleted 30 days later.
func (s *Store) ResolveDuplicates(ctx context.Context, groupID string, keep DuplicateSong, moves []DuplicateMove) error {
	others := make([]string, len(moves))
	for i, m := range moves {
		others[i] = m.SongID
	}
	// Read before the transaction, which holds the writer.
	shown, err := s.resolutionTags(ctx, keep.ID)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var missing bool
	if err := tx.QueryRowContext(ctx, `SELECT missing FROM song WHERE id = ?`, keep.ID).Scan(&missing); err != nil || missing {
		if errors.Is(err, sql.ErrNoRows) || missing {
			return ErrNotFound
		}
		return err
	}
	// Albums the others leave empty, read before they are marked missing.
	// Without an album to go to, their marks stay with them, as with any
	// song gone missing.
	var emptied []string
	if keep.AlbumID != "" {
		if emptied, err = albumsLeftEmpty(ctx, tx, others, keep.AlbumID); err != nil {
			return err
		}
	}
	for i, id := range others {
		if err := carrySong(ctx, tx, id, keep.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE song SET missing = 1, missing_since = ? WHERE id = ?`,
			time.Now().Unix(), id); err != nil {
			return err
		}
		if err := setAside(ctx, tx, moves[i]); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM duplicate_move WHERE song_id = ?`, id); err != nil {
			return err
		}
	}
	for _, album := range emptied {
		if err := carryAnnotations(ctx, tx, "album", album, keep.AlbumID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM duplicate_group WHERE id = ?`, groupID); err != nil {
		return err
	}
	if err := recordResolution(ctx, tx, keep, shown, others); err != nil {
		return err
	}
	batch, at := NewID(), time.Now()
	files := make([]TrashFile, len(moves))
	for i, m := range moves {
		files[i] = TrashFile{Path: m.To, From: m.From, Kind: TrashDuplicate, Batch: batch, SongID: m.SongID, Main: true}
		if err := tx.QueryRowContext(ctx, `SELECT library_id FROM song WHERE id = ?`, m.SongID).Scan(&files[i].LibraryID); err != nil {
			return err
		}
	}
	if err := recordTrashFiles(ctx, tx, files, at); err != nil {
		return err
	}
	return tx.Commit()
}

// carrySong gives one song's history to another: every account's
// favourite, rating and plays, its playlist and queue places and its
// bookmarks.
func carrySong(ctx context.Context, tx *sql.Tx, from, to string) error {
	if err := carryAnnotations(ctx, tx, "song", from, to); err != nil {
		return err
	}
	if err := carryPlaylistEntries(ctx, tx, from, to); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE play SET song_id = ? WHERE song_id = ?`, to, from); err != nil {
		return err
	}
	// A bookmark goes over unless the account has one in the other song.
	if _, err := tx.ExecContext(ctx, `UPDATE OR IGNORE bookmark SET song_id = ? WHERE song_id = ?`, to, from); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM bookmark WHERE song_id = ?`, from); err != nil {
		return err
	}
	// A queue is an order of play, not a set: both songs queued are the
	// song twice, as it was.
	if _, err := tx.ExecContext(ctx, `UPDATE play_queue SET changed_at = ? WHERE user_id IN
		(SELECT user_id FROM play_queue_song WHERE song_id = ?)`, time.Now().UnixMilli(), from); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE play_queue_song SET song_id = ? WHERE song_id = ?`, to, from)
	return err
}

// shownTags are what connect's plays carry of a song besides its tags.
type shownTags struct{ cover, artistID, genre string }

// resolutionTags reads the song kept as the API shows it.
func (s *Store) resolutionTags(ctx context.Context, id string) (shownTags, error) {
	var out shownTags
	kept, err := s.songs(ctx, `s.id = ?`, id)
	if err != nil || len(kept) != 1 {
		return out, err
	}
	return shownOf(kept[0]), nil
}

func shownOf(song *Song) shownTags {
	out := shownTags{cover: song.CoverArt}
	if len(song.Artists) > 0 {
		out.artistID = song.Artists[0].ID
	}
	if len(song.Genres) > 0 {
		out.genre = song.Genres[0]
	}
	return out
}

// recordResolution keeps a decision for connect, which carries the plays
// it holds of moved to keep.
func recordResolution(ctx context.Context, tx *sql.Tx, keep DuplicateSong, shown shownTags, moved []string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO duplicate_resolution (id, kept_id, kept_album_id, title,
		artist, album, duration, cover_art_id, artist_id, genre, moved, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		NewID(), keep.ID, keep.AlbumID, keep.Title, keep.Artist, keep.Album, keep.Duration,
		shown.cover, shown.artistID, shown.genre, mustJSON(moved), time.Now().Unix())
	return err
}

// carryPlaylistEntries puts the kept copy in the other's place in every
// playlist. A playlist that holds both already loses the other's entries
// instead: it held the song twice only because it held two files. Each
// playlist changed is marked changed, which clients cache by.
func carryPlaylistEntries(ctx context.Context, tx *sql.Tx, other, keep string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE playlist SET updated_at = ? WHERE id IN
		(SELECT playlist_id FROM playlist_song WHERE song_id = ?)`, time.Now().Unix(), other); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM playlist_song WHERE song_id = ?1 AND playlist_id IN
		(SELECT playlist_id FROM playlist_song WHERE song_id = ?2)`, other, keep); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE playlist_song SET song_id = ? WHERE song_id = ?`, keep, other)
	return err
}

// DuplicateResolutions are the decisions connect has not acknowledged.
func (s *Store) DuplicateResolutions(ctx context.Context) ([]DuplicateResolution, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kept_id, kept_album_id, title, artist, album, duration,
		cover_art_id, artist_id, genre, moved FROM duplicate_resolution ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DuplicateResolution
	for rows.Next() {
		var r DuplicateResolution
		var moved string
		if err := rows.Scan(&r.ID, &r.KeptID, &r.KeptAlbumID, &r.Title, &r.Artist, &r.Album, &r.Duration,
			&r.CoverArtID, &r.ArtistID, &r.Genre, &moved); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(moved), &r.Moved); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AcknowledgeDuplicateResolution forgets a decision connect has carried.
func (s *Store) AcknowledgeDuplicateResolution(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM duplicate_resolution WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// albumsLeftEmpty are the others' albums, apart from keepAlbum, with no
// present song outside others.
func albumsLeftEmpty(ctx context.Context, tx *sql.Tx, others []string, keepAlbum string) ([]string, error) {
	args := make([]any, 0, 2*len(others)+1)
	for _, id := range others {
		args = append(args, id)
	}
	args = append(args, keepAlbum)
	for _, id := range others {
		args = append(args, id)
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT a.album_id FROM song a
		WHERE a.id IN (`+placeholders(len(others))+`) AND a.album_id != '' AND a.album_id != ?
		AND NOT EXISTS (SELECT 1 FROM song b WHERE b.album_id = a.album_id AND b.missing = 0
			AND b.id NOT IN (`+placeholders(len(others))+`))`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// carryAnnotations moves every account's mark on one item to another. Where
// the account marked both, the earlier favourite and the target's rating
// (the source's where the target has none) are kept, the plays add up and
// the later of the latest plays stays.
func carryAnnotations(ctx context.Context, tx *sql.Tx, itemType, from, to string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO annotation (user_id, item_type, item_id, starred_at, rating,
			play_count, played_at)
		SELECT user_id, item_type, ?3, starred_at, rating, play_count, played_at FROM annotation
		WHERE item_type = ?1 AND item_id = ?2
		ON CONFLICT (user_id, item_type, item_id) DO UPDATE SET
			starred_at = CASE
				WHEN annotation.starred_at IS NULL THEN excluded.starred_at
				WHEN excluded.starred_at IS NULL THEN annotation.starred_at
				ELSE min(annotation.starred_at, excluded.starred_at) END,
			rating = CASE WHEN annotation.rating > 0 THEN annotation.rating ELSE excluded.rating END,
			play_count = annotation.play_count + excluded.play_count,
			played_at = CASE
				WHEN annotation.played_at IS NULL THEN excluded.played_at
				WHEN excluded.played_at IS NULL THEN annotation.played_at
				ELSE max(annotation.played_at, excluded.played_at) END`,
		itemType, from, to); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM annotation WHERE item_type = ? AND item_id = ?`, itemType, from)
	return err
}

// likeEscape keeps a word's % and _ literal under ESCAPE '\'.
func likeEscape(w string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(w)
}

// DuplicatesFolder is where a library's resolved copies go, at its top.
const DuplicatesFolder = ".beacon-duplicates"

// setAside has a copy's song be where its file went, so that its old path
// is free for the one kept. A scan never looks there, so it stays missing.
func setAside(ctx context.Context, tx *sql.Tx, m DuplicateMove) error {
	var library int64
	var root, old string
	if err := tx.QueryRowContext(ctx, `SELECT l.id, l.path, s.path FROM song s JOIN library l ON l.id = s.library_id
		WHERE s.id = ?`, m.SongID).Scan(&library, &root, &old); err != nil {
		return err
	}
	to := DuplicatesFolder + "/" + old
	if rel, err := filepath.Rel(root, m.To); err == nil {
		to = tags.NFC(filepath.ToSlash(rel))
	}
	// An earlier copy had the name, and its file is gone from the trash.
	var taken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM song WHERE library_id = ? AND path = ? AND id != ?)`,
		library, to, m.SongID).Scan(&taken); err != nil {
		return err
	}
	if taken {
		to = DuplicatesFolder + "/" + m.SongID + "/" + old
	}
	_, err := tx.ExecContext(ctx, `UPDATE song SET path = ? WHERE id = ?`, to, m.SongID)
	return err
}
