package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrNotOwner is a change to a playlist by someone other than its owner.
var ErrNotOwner = errors.New("not the playlist's owner")

// Playlist is a playlist as one account sees it: its songs are those this
// account may see and that are there, and their count and length are of
// those.
type Playlist struct {
	ID, OwnerID, Owner, Name, Comment string
	Public                            bool
	Created, Updated                  int64 // Unix seconds
	SongCount                         int
	Duration                          float64
	CoverArt                          string
	// Smart is a playlist whose rules choose its songs; ValidUntil is when
	// they are worked out again, zero before the first time.
	Smart      bool
	ValidUntil time.Time
}

const playlistColumns = `p.id, p.owner_id, u.username, p.name, p.comment, p.public, p.created_at, p.updated_at, p.rules, p.evaluated_at`

// visibleSongs are the songs of playlist_song rows a user may see, as a
// condition on ps.song_id.
func visibleSongs(libs Libraries) (string, []any) {
	in, args := libs.clause("s.library_id")
	return `s.missing = 0 AND ` + in, args
}

// Playlists are the account's own playlists and everyone's public ones.
func (s *Store) Playlists(ctx context.Context, userID string, libs Libraries) ([]*Playlist, error) {
	return s.playlists(ctx, `p.owner_id = ? OR p.public = 1`, []any{userID}, libs)
}

func (s *Store) playlists(ctx context.Context, where string, whereArgs []any, libs Libraries) ([]*Playlist, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+playlistColumns+` FROM playlist p JOIN user u ON u.id = p.owner_id
		WHERE `+where+` ORDER BY p.name COLLATE NOCASE, p.id`, whereArgs...)
	if err != nil {
		return nil, err
	}
	var out []*Playlist
	for rows.Next() {
		var p Playlist
		var rules sql.NullString
		var evaluated sql.NullInt64
		if err := rows.Scan(&p.ID, &p.OwnerID, &p.Owner, &p.Name, &p.Comment, &p.Public, &p.Created, &p.Updated,
			&rules, &evaluated); err != nil {
			rows.Close()
			return nil, err
		}
		p.Smart = rules.Valid
		p.ValidUntil = smartValidUntil(rules, evaluated)
		out = append(out, &p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cond, args := visibleSongs(libs)
	for _, p := range out {
		pargs := append([]any{p.ID}, args...)
		if err := s.db.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(s.duration), 0)
			FROM playlist_song ps JOIN song s ON s.id = ps.song_id WHERE ps.playlist_id = ? AND `+cond,
			pargs...).Scan(&p.SongCount, &p.Duration); err != nil {
			return nil, err
		}
		// The first song's cover stands for the playlist.
		var album, version string
		err := s.db.QueryRowContext(ctx, `SELECT s.album_id, COALESCE(al.cover_version, '')
			FROM playlist_song ps JOIN song s ON s.id = ps.song_id LEFT JOIN album al ON al.id = s.album_id
			WHERE ps.playlist_id = ? AND `+cond+` ORDER BY ps.position LIMIT 1`, pargs...).Scan(&album, &version)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if album != "" {
			p.CoverArt = albumCoverID(album, version)
		}
	}
	return out, nil
}

// Playlist is one playlist the account may see (its own, or a public
// one), with its songs in order. The owner opening a smart playlist works
// its songs out again when they are due, as on Navidrome; anyone else sees
// what the owner's last look left.
func (s *Store) Playlist(ctx context.Context, id, userID string, libs Libraries) (*Playlist, []*Song, error) {
	var owner string
	if err := s.db.QueryRowContext(ctx, `SELECT owner_id FROM playlist WHERE id = ?`, id).Scan(&owner); err == nil && owner == userID {
		if err := s.RefreshSmartPlaylist(ctx, id, false); err != nil {
			return nil, nil, err
		}
	}
	lists, err := s.playlists(ctx, `p.id = ? AND (p.owner_id = ? OR p.public = 1)`, []any{id, userID}, libs)
	if err != nil {
		return nil, nil, err
	}
	if len(lists) == 0 {
		return nil, nil, ErrNotFound
	}
	songs, err := s.PlaylistSongs(ctx, id, libs)
	return lists[0], songs, err
}

func (s *Store) playlistSongs(ctx context.Context, id string, libs Libraries) ([]*Song, error) {
	cond, args := visibleSongs(libs)
	return s.songs(ctx, `s.id IN (SELECT song_id FROM playlist_song WHERE playlist_id = ?) AND `+cond, append([]any{id}, args...)...)
}

// PlaylistSongs are a playlist's songs the account may see, in the
// playlist's order, a song in it twice twice.
func (s *Store) PlaylistSongs(ctx context.Context, id string, libs Libraries) ([]*Song, error) {
	byID := map[string]*Song{}
	songs, err := s.playlistSongs(ctx, id, libs)
	if err != nil {
		return nil, err
	}
	for _, sg := range songs {
		byID[sg.ID] = sg
	}
	ids, err := playlistSongIDs(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	var out []*Song
	for _, sid := range ids {
		if sg, ok := byID[sid]; ok {
			out = append(out, sg)
		}
	}
	return out, nil
}

func playlistSongIDs(ctx context.Context, q querier, id string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT song_id FROM playlist_song WHERE playlist_id = ? ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var sid string
		if err := rows.Scan(&sid); err != nil {
			return nil, err
		}
		out = append(out, sid)
	}
	return out, rows.Err()
}

// CheckSongs makes sure every id is a song the account may see.
func (s *Store) CheckSongs(ctx context.Context, ids []string, libs Libraries) error {
	seen := map[string]bool{}
	cond, args := visibleSongs(libs)
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM song s WHERE s.id = ? AND `+cond,
			append([]any{id}, args...)...).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
	}
	return nil
}

// CreatePlaylist makes a playlist of the songs, the account's own.
func (s *Store) CreatePlaylist(ctx context.Context, ownerID, name string, songIDs []string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	id := NewID()
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `INSERT INTO playlist (id, owner_id, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		id, ownerID, name, now, now); err != nil {
		return "", err
	}
	if err := setPlaylistSongs(ctx, tx, id, songIDs); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

func setPlaylistSongs(ctx context.Context, tx *sql.Tx, id string, songIDs []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM playlist_song WHERE playlist_id = ?`, id); err != nil {
		return err
	}
	for i, sid := range songIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO playlist_song (playlist_id, position, song_id) VALUES (?, ?, ?)`, id, i, sid); err != nil {
			return err
		}
	}
	return nil
}

// PlaylistChange is what updatePlaylist (and createPlaylist with an id)
// changes; nil leaves a field as it is.
type PlaylistChange struct {
	Name, Comment *string
	Public        *bool
	// Songs replaces every song; otherwise Remove takes out songs by their
	// index in the playlist as the account sees it, then Add appends.
	Songs  []string
	Remove []int
	Add    []string
	// Rules replace a smart playlist's rules (checked by smart.Parse);
	// its songs are worked out again.
	Rules []byte
}

// ChangePlaylist changes the account's own playlist.
func (s *Store) ChangePlaylist(ctx context.Context, id, userID string, libs Libraries, c PlaylistChange) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var owner string
	var rules sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT owner_id, rules FROM playlist WHERE id = ?`, id).Scan(&owner, &rules)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if owner != userID {
		// A public playlist of someone else is seen, not changed; one not
		// seen at all is not there.
		var public bool
		tx.QueryRowContext(ctx, `SELECT public FROM playlist WHERE id = ?`, id).Scan(&public)
		if !public {
			return ErrNotFound
		}
		return ErrNotOwner
	}
	songsChange := c.Songs != nil || len(c.Remove) > 0 || len(c.Add) > 0
	if songsChange && rules.Valid {
		return ErrSmartSongs
	}
	if c.Rules != nil && !rules.Valid {
		// A playlist of chosen songs stays one: its songs would be lost.
		return ErrSmartSongs
	}
	set := func(column string, v any) error {
		_, err := tx.ExecContext(ctx, `UPDATE playlist SET `+column+` = ? WHERE id = ?`, v, id)
		return err
	}
	if c.Name != nil {
		if err := set("name", *c.Name); err != nil {
			return err
		}
	}
	if c.Comment != nil {
		if err := set("comment", *c.Comment); err != nil {
			return err
		}
	}
	if c.Public != nil {
		if err := set("public", *c.Public); err != nil {
			return err
		}
	}
	if c.Rules != nil {
		if err := set("rules", string(c.Rules)); err != nil {
			return err
		}
	}
	if songsChange {
		songs := c.Songs
		if songs == nil {
			if songs, err = s.keptAfterRemoving(ctx, tx, id, libs, c.Remove); err != nil {
				return err
			}
			songs = append(songs, c.Add...)
		}
		if err := setPlaylistSongs(ctx, tx, id, songs); err != nil {
			return err
		}
	}
	if err := set("updated_at", time.Now().Unix()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if c.Rules != nil {
		return s.RefreshSmartPlaylist(ctx, id, true)
	}
	return nil
}

// keptAfterRemoving is the playlist's songs without those at the indexes,
// which count the songs the account sees; the songs it does not see (in
// another library, gone missing) stay where they are.
func (s *Store) keptAfterRemoving(ctx context.Context, tx *sql.Tx, id string, libs Libraries, remove []int) ([]string, error) {
	cond, args := visibleSongs(libs)
	rows, err := tx.QueryContext(ctx, `SELECT ps.song_id, EXISTS (SELECT 1 FROM song s WHERE s.id = ps.song_id AND `+cond+`)
		FROM playlist_song ps WHERE ps.playlist_id = ? ORDER BY ps.position`, append(args, id)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	drop := map[int]bool{}
	for _, i := range remove {
		drop[i] = true
	}
	var out []string
	visible := 0
	for rows.Next() {
		var sid string
		var seen bool
		if err := rows.Scan(&sid, &seen); err != nil {
			return nil, err
		}
		if seen {
			gone := drop[visible]
			visible++
			if gone {
				continue
			}
		}
		out = append(out, sid)
	}
	return out, rows.Err()
}

// DeletePlaylist deletes the account's own playlist.
func (s *Store) DeletePlaylist(ctx context.Context, id, userID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM playlist WHERE id = ? AND owner_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var public bool
		err := s.db.QueryRowContext(ctx, `SELECT public FROM playlist WHERE id = ?`, id).Scan(&public)
		if err == nil && public {
			return ErrNotOwner
		}
		return ErrNotFound
	}
	return nil
}
