package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/mihaitom/beacon/library/internal/smart"
)

// ErrSmartSongs is a change to the songs of a smart playlist: its rules
// choose them.
var ErrSmartSongs = errors.New("a smart playlist's songs come from its rules")

// SmartRefreshDelay is how long a smart playlist's songs are kept before
// its owner opening it works them out again, unless its rules say
// otherwise. Navidrome's default.
const SmartRefreshDelay = 5 * time.Second

// SmartPlaylist is a playlist as the editor reads it.
type SmartPlaylist struct {
	ID, OwnerID, Name, Comment string
	Public                     bool
	// Rules is nil for a playlist of chosen songs.
	Rules []byte
}

// GetSmartPlaylist is a playlist the account may see, with its rules.
func (s *Store) GetSmartPlaylist(ctx context.Context, id, userID string) (*SmartPlaylist, error) {
	var p SmartPlaylist
	var rules sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT id, owner_id, name, comment, public, rules FROM playlist
		WHERE id = ? AND (owner_id = ? OR public = 1)`, id, userID).
		Scan(&p.ID, &p.OwnerID, &p.Name, &p.Comment, &p.Public, &rules)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if rules.Valid {
		p.Rules = []byte(rules.String)
	}
	return &p, nil
}

// CreateSmartPlaylist makes a smart playlist of the account's and works
// out its songs. The rules must have passed smart.Parse.
func (s *Store) CreateSmartPlaylist(ctx context.Context, ownerID, name, comment string, public bool, rules []byte) (string, error) {
	id := NewID()
	now := time.Now().Unix()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO playlist (id, owner_id, name, comment, public, rules, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, ownerID, name, comment, public, string(rules), now, now); err != nil {
		return "", err
	}
	if err := s.RefreshSmartPlaylist(ctx, id, true); err != nil {
		// Not left behind half made: a smart playlist never worked out.
		s.db.ExecContext(context.WithoutCancel(ctx), `DELETE FROM playlist WHERE id = ?`, id)
		return "", err
	}
	return id, nil
}

// RefreshSmartPlaylist works out a smart playlist's songs from its rules
// when they are due (or always, with force), against its owner's
// favourites, plays and libraries. A playlist its rules name is worked
// out first. One that is not smart is left alone.
func (s *Store) RefreshSmartPlaylist(ctx context.Context, id string, force bool) error {
	return s.refreshSmart(ctx, id, force, map[string]bool{})
}

func (s *Store) refreshSmart(ctx context.Context, id string, force bool, visited map[string]bool) error {
	if visited[id] {
		return nil
	}
	visited[id] = true
	var owner string
	var rules sql.NullString
	var evaluated sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT owner_id, rules, evaluated_at FROM playlist WHERE id = ?`, id).
		Scan(&owner, &rules, &evaluated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || !rules.Valid {
		return err
	}
	c, err := smart.Parse([]byte(rules.String))
	if err != nil {
		// Rules are checked when they are saved; a playlist whose rules
		// stopped parsing keeps the songs it had.
		return nil
	}
	now := time.Now()
	if !force && evaluated.Valid && now.Sub(time.UnixMilli(evaluated.Int64)) < refreshDelay(c) {
		return nil
	}
	for _, child := range c.Playlists() {
		// Only the owner's own: the songs of someone else's public one are
		// worked out when that someone opens it.
		var childOwner string
		if err := s.db.QueryRowContext(ctx, `SELECT owner_id FROM playlist WHERE id = ?`, child).Scan(&childOwner); err == nil && childOwner == owner {
			if err := s.refreshSmart(ctx, child, false, visited); err != nil {
				return err
			}
		}
	}
	ids, err := s.smartSongs(ctx, c, owner, now)
	if err != nil {
		return err
	}
	return s.writeSmartSongs(ctx, id, ids)
}

func refreshDelay(c *smart.Criteria) time.Duration {
	if c.RefreshDelay > 0 {
		return c.RefreshDelay
	}
	return SmartRefreshDelay
}

// smartSongs are the ids of the songs the rules choose, in their order.
func (s *Store) smartSongs(ctx context.Context, c *smart.Criteria, owner string, now time.Time) ([]string, error) {
	where, err := c.Where(owner, now)
	if err != nil {
		return nil, err
	}
	libs, err := s.UserLibraries(ctx, owner)
	if err != nil {
		return nil, err
	}
	in, libArgs := libs.clause("s.library_id")
	present := `s.missing = 0`
	if c.NamesMissing() {
		// Missing ones as Tools > Missing files lists them, none deleted here.
		present = `(s.missing = 0 OR ` + lostSong + `)`
	}
	args := []any{owner, owner, owner}
	args = append(args, libArgs...)
	args = append(args, where.Args...)
	rows, err := s.db.QueryContext(ctx, `SELECT s.id FROM song s
		LEFT JOIN album al ON al.id = s.album_id
		LEFT JOIN annotation an_s ON an_s.user_id = ? AND an_s.item_type = 'song' AND an_s.item_id = s.id
		LEFT JOIN annotation an_al ON an_al.user_id = ? AND an_al.item_type = 'album' AND an_al.item_id = s.album_id
		LEFT JOIN annotation an_ar ON an_ar.user_id = ? AND an_ar.item_type = 'artist'
			AND an_ar.item_id = (SELECT sa.artist_id FROM song_artist sa WHERE sa.song_id = s.id ORDER BY sa.position LIMIT 1)
		WHERE `+present+` AND `+in+` AND (`+where.Where+`)
		ORDER BY `+c.OrderBy(), args...)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	limit, offset := c.Limit(len(ids))
	ids = ids[min(offset, len(ids)):]
	if limit > 0 && limit < len(ids) {
		ids = ids[:limit]
	}
	return ids, nil
}

// writeSmartSongs keeps the songs worked out; the playlist counts as
// changed only when they are not the ones it had.
func (s *Store) writeSmartSongs(ctx context.Context, id string, ids []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// When they were written, not when the working out began: a slow one
	// is not due again the moment it is done.
	now := time.Now()
	before, err := playlistSongIDs(ctx, tx, id)
	if err != nil {
		return err
	}
	if !slices.Equal(before, ids) {
		if err := setPlaylistSongs(ctx, tx, id, ids); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE playlist SET updated_at = ? WHERE id = ?`, now.Unix(), id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE playlist SET evaluated_at = ? WHERE id = ?`, now.UnixMilli(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// smartValidUntil is when a smart playlist's songs are due again, for
// OpenSubsonic's validUntil; now for one never worked out. Zero only for
// a playlist that is not smart: apps (Beacon among them) tell a smart one
// by it.
func smartValidUntil(rules sql.NullString, evaluated sql.NullInt64) time.Time {
	if !rules.Valid {
		return time.Time{}
	}
	if !evaluated.Valid {
		return time.Now()
	}
	delay := SmartRefreshDelay
	if c, err := smart.Parse([]byte(rules.String)); err == nil {
		delay = refreshDelay(c)
	}
	return time.UnixMilli(evaluated.Int64).Add(delay)
}
