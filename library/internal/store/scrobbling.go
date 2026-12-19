package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// The kinds of scrobble target.
const (
	ScrobbleListenBrainz = "listenbrainz"
	// ScrobbleCustom is another service with ListenBrainz's API, at an
	// address of the account's choosing.
	ScrobbleCustom = "custom"
)

// ScrobbleTarget is a service an account's plays are scrobbled to.
type ScrobbleTarget struct {
	ID, UserID, Kind, URL, RemoteUser string
	Created, LastSent, LastErrorAt    int64 // Unix seconds; 0 for never
	LastError                         string
	// Waiting is how many plays it has not taken yet.
	Waiting int
	// Token is filled in only where it is sent with (ScrobbleTargetsToSend).
	Token string
	// Sealed says its token was sealed with another key (a database moved
	// without library-secret.key): it has to be entered again.
	Sealed bool
}

// SaveScrobbleTarget adds a target to an account, or gives the one it has
// at that address a new token, which starts its sending again.
func (s *Store) SaveScrobbleTarget(ctx context.Context, userID, kind, url, token, remoteUser string) (*ScrobbleTarget, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t := &ScrobbleTarget{UserID: userID, Kind: kind, URL: url, RemoteUser: remoteUser}
	err = tx.QueryRowContext(ctx, `SELECT id, created_at FROM scrobble_target WHERE user_id = ? AND url = ?`,
		userID, url).Scan(&t.ID, &t.Created)
	isNew := errors.Is(err, sql.ErrNoRows)
	if err != nil && !isNew {
		return nil, err
	}
	if isNew {
		t.ID, t.Created = NewID(), time.Now().Unix()
	}
	// The id as additional data, as for app passwords: the id stays, so
	// the token is sealed after it is known.
	sealed, err := s.sealSecret(token, t.ID)
	if err != nil {
		return nil, err
	}
	if isNew {
		_, err = tx.ExecContext(ctx, `INSERT INTO scrobble_target (id, user_id, kind, url, sealed_token,
			remote_user, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, t.ID, userID, kind, url, sealed, remoteUser, t.Created)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE scrobble_target SET kind = ?, sealed_token = ?, remote_user = ?,
			last_error = '', last_error_at = 0 WHERE id = ?`, kind, sealed, remoteUser, t.ID)
	}
	if err != nil {
		return nil, err
	}
	return t, tx.Commit()
}

const scrobbleTargetColumns = `t.id, t.user_id, t.kind, t.url, t.remote_user, t.created_at, t.last_sent_at,
	t.last_error, t.last_error_at, (SELECT count(*) FROM scrobble_queue q WHERE q.target_id = t.id), t.sealed_token`

func (s *Store) scrobbleTargets(ctx context.Context, where string, args ...any) ([]ScrobbleTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+scrobbleTargetColumns+` FROM scrobble_target t WHERE `+where+
		` ORDER BY t.created_at, t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScrobbleTarget
	for rows.Next() {
		var t ScrobbleTarget
		if err := rows.Scan(&t.ID, &t.UserID, &t.Kind, &t.URL, &t.RemoteUser, &t.Created, &t.LastSent,
			&t.LastError, &t.LastErrorAt, &t.Waiting, &t.Token); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ScrobbleTargets are an account's targets, without their tokens.
func (s *Store) ScrobbleTargets(ctx context.Context, userID string) ([]ScrobbleTarget, error) {
	out, err := s.scrobbleTargets(ctx, `t.user_id = ?`, userID)
	out = s.withTokens(out)
	for i := range out {
		out[i].Token = ""
	}
	return out, err
}

// withTokens opens the targets' tokens. One that does not open is marked
// Sealed, so the settings can ask for it again.
func (s *Store) withTokens(targets []ScrobbleTarget) []ScrobbleTarget {
	for i, t := range targets {
		token, err := s.openSecret(t.Token, t.ID)
		targets[i].Token = token
		targets[i].Sealed = err != nil
	}
	return targets
}

// ScrobbleTargetsToSend are the targets with plays waiting, with their
// tokens.
func (s *Store) ScrobbleTargetsToSend(ctx context.Context) ([]ScrobbleTarget, error) {
	targets, err := s.scrobbleTargets(ctx, `EXISTS (SELECT 1 FROM scrobble_queue q WHERE q.target_id = t.id)`)
	return s.withTokens(targets), err
}

// UserScrobbleTargets are an account's targets with their tokens, for
// saying what it is playing.
func (s *Store) UserScrobbleTargets(ctx context.Context, userID string) ([]ScrobbleTarget, error) {
	targets, err := s.scrobbleTargets(ctx, `t.user_id = ?`, userID)
	return s.withTokens(targets), err
}

// DeleteScrobbleTarget removes an account's target and what waited for it.
func (s *Store) DeleteScrobbleTarget(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM scrobble_target WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ScrobbleListen is a waiting play with what a scrobble says of its song.
type ScrobbleListen struct {
	PlayID                     string
	PlayedAt                   int64 // Unix milliseconds
	Title, Artist, Album       string
	Track                      int
	Duration                   float64
	RecordingMBID, ReleaseMBID string
	ReleaseGroupMBID           string
	ArtistNames, ArtistMBIDs   []string
}

// ScrobbleQueue is what waits for a target, oldest first, at most limit.
// A play whose song is no longer known at all comes without a title.
func (s *Store) ScrobbleQueue(ctx context.Context, targetID string, limit int) ([]ScrobbleListen, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.played_at, COALESCE(s.id, ''), COALESCE(s.title, ''),
		COALESCE(s.artist, ''), COALESCE(al.name, s.album, ''), COALESCE(s.track, 0), COALESCE(s.duration, 0),
		COALESCE(s.mbz_recording_id, ''), COALESCE(s.mbz_album_id, ''), COALESCE(s.mbz_release_group_id, '')
		FROM scrobble_queue q JOIN play p ON p.id = q.play_id
		LEFT JOIN song s ON s.id = p.song_id LEFT JOIN album al ON al.id = s.album_id
		WHERE q.target_id = ? ORDER BY p.played_at, p.id LIMIT ?`, targetID, limit)
	if err != nil {
		return nil, err
	}
	var out []ScrobbleListen
	songOf := map[int]string{}
	for rows.Next() {
		var l ScrobbleListen
		var songID string
		if err := rows.Scan(&l.PlayID, &l.PlayedAt, &songID, &l.Title, &l.Artist, &l.Album, &l.Track, &l.Duration,
			&l.RecordingMBID, &l.ReleaseMBID, &l.ReleaseGroupMBID); err != nil {
			rows.Close()
			return nil, err
		}
		songOf[len(out)] = songID
		out = append(out, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if songOf[i] == "" {
			continue
		}
		if out[i].ArtistNames, out[i].ArtistMBIDs, err = s.songArtistCredits(ctx, songOf[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) songArtistCredits(ctx context.Context, songID string) (names, mbids []string, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT ar.name, ar.mbz_artist_id FROM song_artist sa
		JOIN artist ar ON ar.id = sa.artist_id WHERE sa.song_id = ? ORDER BY sa.position`, songID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, mbid string
		if err := rows.Scan(&name, &mbid); err != nil {
			return nil, nil, err
		}
		names = append(names, name)
		if mbid != "" {
			mbids = append(mbids, mbid)
		}
	}
	return names, mbids, rows.Err()
}

// ScrobblesTaken removes plays a target has taken, or refused for good,
// and answers how many it removed.
func (s *Store) ScrobblesTaken(ctx context.Context, targetID string, playIDs []string) (int, error) {
	removed := 0
	for start := 0; start < len(playIDs); start += 500 {
		end := min(start+500, len(playIDs))
		args := []any{targetID}
		for _, id := range playIDs[start:end] {
			args = append(args, id)
		}
		res, err := s.db.ExecContext(ctx, `DELETE FROM scrobble_queue WHERE target_id = ?
			AND play_id IN (`+placeholders(end-start)+`)`, args...)
		if err != nil {
			return removed, err
		}
		n, _ := res.RowsAffected()
		removed += int(n)
	}
	return removed, nil
}

// NoteScrobbleResult notes a delivery: problem is "" when it worked.
func (s *Store) NoteScrobbleResult(ctx context.Context, targetID, problem string) error {
	now := time.Now().Unix()
	var err error
	if problem == "" {
		_, err = s.db.ExecContext(ctx, `UPDATE scrobble_target SET last_sent_at = ?, last_error = '',
			last_error_at = 0 WHERE id = ?`, now, targetID)
	} else {
		_, err = s.db.ExecContext(ctx, `UPDATE scrobble_target SET last_error = ?, last_error_at = ?
			WHERE id = ?`, problem, now, targetID)
	}
	return err
}

// ScrobbleSong is what a scrobble says of one song, for "playing now".
func (s *Store) ScrobbleSong(ctx context.Context, songID string) (*ScrobbleListen, error) {
	l := &ScrobbleListen{}
	err := s.db.QueryRowContext(ctx, `SELECT s.title, s.artist, COALESCE(al.name, s.album), s.track, s.duration,
		s.mbz_recording_id, s.mbz_album_id, s.mbz_release_group_id
		FROM song s LEFT JOIN album al ON al.id = s.album_id WHERE s.id = ?`, songID).Scan(&l.Title, &l.Artist,
		&l.Album, &l.Track, &l.Duration, &l.RecordingMBID, &l.ReleaseMBID, &l.ReleaseGroupMBID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	l.ArtistNames, l.ArtistMBIDs, err = s.songArtistCredits(ctx, songID)
	return l, err
}
