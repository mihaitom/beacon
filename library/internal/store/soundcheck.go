package store

import (
	"context"
	"encoding/json"
	"time"
)

// The verdicts of a SoundCheck.
const (
	SoundSame       = "same"
	SoundOther      = "other"
	SoundUnknown    = "unknown"    // AcoustID does not know it
	SoundUnsure     = "unsure"     // or the tags name no song to compare it with
	SoundUnreadable = "unreadable" // or AcoustID takes nothing of it
)

// SoundSong is a song to be heard.
type SoundSong struct {
	ID          string
	LibraryPath string
	Path        string
	Title       string // "" without a title tag
	Artist      string
	Artists     []string
	Recording   string // its id at MusicBrainz
	Duration    float64
	// Known is what was heard in it before, if anything.
	Known Sound

	shownTitle  string
	credits     string
	mtime, size int64
}

// SoundCheck is what was heard in a song.
type SoundCheck struct {
	Song        SoundSong
	Verdict     string
	HeardTitle  string
	HeardArtist string
	Sound       Sound
}

// judged: the verdict c is about the song s as it is now. Only for a file that
// could not be read it has to be the same file still: measuring writes into
// the others, and leaves their verdicts right.
const judged = `(c.title = s.title AND c.artist = s.artist AND c.artists = s.artists
	AND c.recording = s.mbz_recording_id AND abs(c.duration - s.duration) < 1
	AND (c.verdict <> 'unreadable' OR (c.mtime = s.mtime AND c.size = s.size)))`

// soundsOther: the song s sounds like another one, or has the tags of another
// file, and nobody has said that they are right.
const soundsOther = `(` + heardAsOther + ` OR ` + hasRival + `)`

const heardAsOther = `(c.verdict = 'other' AND NOT c.accepted AND NOT ` + settled + ` AND ` + judged + `)`

// settled: somebody decided that the song s is what its tags name, and it is
// still that.
const settled = `(c.settled_as = ` + songNow + ` AND abs(c.settled_length - s.duration) < 1)`

const songNow = `json_array(lower(s.mbz_release_track_id), lower(s.mbz_recording_id), s.title, s.artist)`

// needsSomebody: of those, the ones there is something to decide about.
const needsSomebody = `(` + heardAsOther + ` OR (` + hasRival + ` AND c.rival_asks))`

// SongsToHear are the songs without a verdict on what they are now, those of
// a folder together.
func (s *Store) SongsToHear(ctx context.Context) ([]SoundSong, error) {
	return s.soundSongs(ctx, `c.song_id IS NULL OR c.again OR NOT `+judged)
}

// SongsToJudge are those tagged anew whose sound is known: that it is held
// against the new tags is enough.
func (s *Store) SongsToJudge(ctx context.Context) ([]SoundSong, error) {
	return s.soundSongs(ctx, `NOT c.again AND c.verdict != 'unreadable' AND NOT `+judged+` AND `+surelyHeard)
}

// surelyHeard: what AcoustID heard in the song s is known for sure.
const surelyHeard = `(h.sure AND abs(h.duration - s.duration) < 1 AND json_valid(h.songs))`

func (s *Store) soundSongs(ctx context.Context, which string) ([]SoundSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, l.path, s.path, s.title, s.untitled, s.artist, s.artists,
		s.mbz_recording_id, s.duration, s.mtime, s.size,
		coalesce(h.acoustid, ''), coalesce(h.sure, 0), coalesce(h.songs, '')
		FROM song s JOIN library l ON l.id = s.library_id LEFT JOIN sound_check c ON c.song_id = s.id
			LEFT JOIN song_sound h ON h.song_id = s.id
		WHERE s.missing = 0 AND (`+which+`)
		ORDER BY s.library_id, s.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SoundSong
	for rows.Next() {
		var song SoundSong
		var untitled bool
		var recordings string
		if err := rows.Scan(&song.ID, &song.LibraryPath, &song.Path, &song.shownTitle, &untitled, &song.Artist, &song.credits,
			&song.Recording, &song.Duration, &song.mtime, &song.size,
			&song.Known.ID, &song.Known.Sure, &recordings); err != nil {
			return nil, err
		}
		song.Known.Songs = json.RawMessage(recordings)
		if !untitled {
			song.Title = song.shownTitle
		}
		var credits []storedCredit
		if err := json.Unmarshal([]byte(song.credits), &credits); err != nil {
			return nil, err
		}
		for _, c := range credits {
			song.Artists = append(song.Artists, c.Name)
		}
		out = append(out, song)
	}
	return out, rows.Err()
}

// SaveSoundChecks keeps verdicts and sounds. What was accepted stays so for the same song
// under the same name, whatever AcoustID calls it by now.
func (s *Store) SaveSoundChecks(ctx context.Context, checks []SoundCheck) error {
	return s.saveSoundChecks(ctx, checks, true)
}

// SaveVerdicts keeps those reached with what was heard before. A song to be
// heard anew stays one.
func (s *Store) SaveVerdicts(ctx context.Context, checks []SoundCheck) error {
	return s.saveSoundChecks(ctx, checks, false)
}

// sameAsAccepted: a song that sounds like its tags was accepted for having them
// rightly (soundrivals.go), which holds for the recording they name.
const sameAsAccepted = `(verdict = 'same' AND lower(recording) = lower(excluded.recording))`

func (s *Store) saveSoundChecks(ctx context.Context, checks []SoundCheck, heard bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range checks {
		// From the song, which may have been deleted meanwhile.
		if _, err := tx.ExecContext(ctx, `INSERT INTO sound_check
			(song_id, title, artist, artists, recording, duration, mtime, size,
				verdict, heard_title, heard_artist, checked_at)
			SELECT id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM song WHERE id = ?
			ON CONFLICT (song_id) DO UPDATE SET
				accepted = accepted AND title = excluded.title AND artist = excluded.artist
					AND abs(duration - excluded.duration) < 1 AND (? OR excluded.verdict <> 'same' OR `+sameAsAccepted+`),
				choice = CASE WHEN title = excluded.title AND artist = excluded.artist
					AND abs(duration - excluded.duration) < 1 THEN choice ELSE '' END,
				title = excluded.title, artist = excluded.artist, artists = excluded.artists,
				recording = excluded.recording, duration = excluded.duration,
				mtime = excluded.mtime, size = excluded.size,
				verdict = excluded.verdict, heard_title = excluded.heard_title,
				heard_artist = excluded.heard_artist, checked_at = excluded.checked_at, again = again AND NOT ?`,
			c.Song.shownTitle, c.Song.Artist, c.Song.credits, c.Song.Recording, c.Song.Duration,
			c.Song.mtime, c.Song.size, c.Verdict, c.HeardTitle, c.HeardArtist, time.Now().Unix(), c.Song.ID, heard, heard); err != nil {
			return err
		}
		if !heard {
			continue
		}
		if err := saveSound(ctx, tx, HeardSong{c.Song.ID, c.Song.Duration, c.Sound}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// KeepTagsHeard says that the tags songs have just been given are right,
// whatever they sound like: that was decided before they were written. Those
// not judged yet get their verdict all the same, and one of "same" needs no
// saying so.
func (s *Store) KeepTagsHeard(ctx context.Context, songs []string) error {
	if len(songs) == 0 {
		return nil
	}
	// What was accepted holds for a title and artist (saveSoundChecks), and no
	// recording is called "?", so that the verdict is still to come.
	_, err := s.db.ExecContext(ctx, `UPDATE sound_check SET accepted = 1, title = n.title, artist = n.artist,
			recording = CASE WHEN n.judged THEN recording ELSE '?' END
		FROM (SELECT s.id, s.title, s.artist, `+judged+` AS judged, c.verdict
			FROM song s JOIN sound_check c ON c.song_id = s.id
			WHERE s.id IN (SELECT value FROM json_each(?))) n
		WHERE song_id = n.id AND (NOT n.judged OR n.verdict = 'other')`, jsonList(songs))
	return err
}

// SettleTracks keeps that somebody decided songs are what their tags name now.
// It is for tags that are written: those only asked for may be refused. An album
// of a shop has no ids, and a song whose tags were taken away is nothing yet.
func (s *Store) SettleTracks(ctx context.Context, songs []string) error {
	// One never listened to still is to be: no recording is called "?".
	_, err := s.db.ExecContext(ctx, `INSERT INTO sound_check
			(song_id, title, artist, duration, recording, verdict, checked_at, settled_as, settled_length)
		SELECT s.id, s.title, s.artist, s.duration, '?', 'unknown', 0, `+songNow+`, s.duration FROM song s
			WHERE s.untitled = 0 AND s.id IN (SELECT value FROM json_each(?))
		ON CONFLICT (song_id) DO UPDATE SET settled_as = excluded.settled_as, settled_length = excluded.settled_length`, jsonList(songs))
	return err
}

// SettleSounds gives songs tagged anew their verdict without hearing them
// again, where that takes no comparing of names (SongsToJudge): the tags name a
// recording that was surely heard in the file, which is "same" to connect too
// (heard_against_tags in song_sound.py), or AcoustID does not know the sound or
// is not sure of it, which no tag changes.
func (s *Store) SettleSounds(ctx context.Context) error {
	if err := s.keepUnsure(ctx); err != nil {
		return err
	}
	const anew = `s.missing = 0 AND s.untitled = 0 AND s.mbz_recording_id != '' AND NOT c.again AND NOT ` + judged + `
		AND ` + surelyHeard + `
		AND EXISTS (SELECT 1 FROM json_each(h.songs) heard
			WHERE lower(heard.value ->> 'id') = lower(s.mbz_recording_id))`
	const from = ` FROM sound_check c JOIN song s ON s.id = c.song_id JOIN song_sound h ON h.song_id = s.id WHERE ` + anew
	// Mostly there is none, and then nothing is written.
	var any bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1`+from+`)`).Scan(&any); err != nil || !any {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sound_check (song_id, title, artist, artists, recording, duration,
			mtime, size, verdict, heard_title, heard_artist, checked_at)
		SELECT s.id, s.title, s.artist, s.artists, s.mbz_recording_id, s.duration,
			s.mtime, s.size, 'same', s.title, s.artist, h.heard_at`+from+`
		ON CONFLICT (song_id) DO UPDATE SET title = excluded.title, artist = excluded.artist,
			artists = excluded.artists, recording = excluded.recording, duration = excluded.duration,
			mtime = excluded.mtime, size = excluded.size, verdict = excluded.verdict,
			heard_title = excluded.heard_title, heard_artist = excluded.heard_artist,
			accepted = accepted AND title = excluded.title AND artist = excluded.artist
				AND abs(duration - excluded.duration) < 1 AND `+sameAsAccepted+`, choice = ''`)
	return err
}

func (s *Store) keepUnsure(ctx context.Context) error {
	const from = ` FROM song s JOIN sound_check c ON c.song_id = s.id LEFT JOIN song_sound h ON h.song_id = s.id
		WHERE s.missing = 0 AND c.verdict IN ('unknown', 'unsure') AND NOT c.again AND NOT ` + judged + `
			AND abs(c.duration - s.duration) < 1 AND NOT coalesce(` + surelyHeard + `, 0)`
	var any bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1`+from+`)`).Scan(&any); err != nil || !any {
		return err
	}
	// The length stays the one it was heard with, not to drift away from it.
	_, err := s.db.ExecContext(ctx, `UPDATE sound_check SET (title, artist, artists, recording) =
			(SELECT title, artist, artists, mbz_recording_id FROM song WHERE id = song_id)
		WHERE song_id IN (SELECT s.id`+from+`)`)
	return err
}

// HearAgain has every song heard anew, or only those that could not be read.
// Until then the old verdicts hold.
func (s *Store) HearAgain(ctx context.Context, all bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sound_check SET again = 1 WHERE ? OR verdict = 'unreadable'`, all)
	return err
}

// SoundCheckRunning says whether a check was under way.
func (s *Store) SoundCheckRunning(ctx context.Context) (bool, error) {
	var on bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sound_check_run)`).Scan(&on)
	return on, err
}

// SetSoundCheckRunning records it.
func (s *Store) SetSoundCheckRunning(ctx context.Context, on bool) error {
	query := `DELETE FROM sound_check_run`
	if on {
		query = `INSERT OR IGNORE INTO sound_check_run (id) VALUES (1)`
	}
	_, err := s.db.ExecContext(ctx, query)
	return err
}

// SoundCounts are the present songs by what was heard in them.
type SoundCounts struct {
	Songs   int
	Checked int
	// Other are those there is something to decide about.
	Other      int
	Unknown    int
	Unreadable int
}

// SoundCounts counts them.
func (s *Store) SoundCounts(ctx context.Context) (SoundCounts, error) {
	var n SoundCounts
	err := s.db.QueryRowContext(ctx, `SELECT count(*),
		count(*) FILTER (WHERE `+judged+` AND NOT c.again),
		count(*) FILTER (WHERE `+needsSomebody+`),
		count(*) FILTER (WHERE `+judged+` AND c.verdict = 'unknown'),
		count(*) FILTER (WHERE `+judged+` AND c.verdict = 'unreadable')
		FROM song s LEFT JOIN sound_check c ON c.song_id = s.id WHERE s.missing = 0`).
		Scan(&n.Songs, &n.Checked, &n.Other, &n.Unknown, &n.Unreadable)
	return n, err
}

// OtherSong is a song that sounds like another one than its tags say.
type OtherSong struct {
	ID          string
	Title       string
	Artist      string
	AlbumID     string
	Album       string
	Path        string
	Duration    float64
	HeardTitle  string
	HeardArtist string
	CoverArt    string // its album's
	Choice      json.RawMessage
	Rival       *SoundRival // nil for one that sounds like another song
}

// OtherSongs lists those there is something to decide about, the songs of an album together, up to
// limit.
func (s *Store) OtherSongs(ctx context.Context, limit int) ([]OtherSong, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.title, s.artist, s.album_id, s.album, s.path, s.duration,
		c.heard_title, c.heard_artist, coalesce(al.cover_version, ''), c.choice,
		CASE WHEN `+hasRival+` THEN (SELECT json_object('id', o.id, 'path', o.path,
			'sure', json(iif(c.rival_sure AND o.id = c.rival_owner, 'true', 'false')), 'alike', json(iif(r.likeness >= 0.2, 'true', 'false')))
			`+rivalOf+` ORDER BY o.id = c.rival_owner DESC, r.likeness >= 0.2, o.path LIMIT 1) ELSE '' END
		FROM sound_check c JOIN song s ON s.id = c.song_id LEFT JOIN album al ON al.id = s.album_id
		WHERE s.missing = 0 AND `+needsSomebody+`
		ORDER BY s.album_artist COLLATE NOCASE, s.album COLLATE NOCASE, s.album_id, s.disc, s.track, s.path LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OtherSong{}
	for rows.Next() {
		var o OtherSong
		var version, choice, rival string
		if err := rows.Scan(&o.ID, &o.Title, &o.Artist, &o.AlbumID, &o.Album, &o.Path, &o.Duration,
			&o.HeardTitle, &o.HeardArtist, &version, &choice, &rival); err != nil {
			return nil, err
		}
		o.CoverArt = albumCoverID(o.AlbumID, version)
		if choice != "" {
			o.Choice = json.RawMessage(choice)
		}
		if rival != "" {
			if err := json.Unmarshal([]byte(rival), &o.Rival); err != nil {
				return nil, err
			}
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// SoundsToDecide are the ids of all of them.
func (s *Store) SoundsToDecide(ctx context.Context) ([]string, error) {
	return s.strings(ctx, `SELECT s.id FROM sound_check c JOIN song s ON s.id = c.song_id WHERE s.missing = 0 AND `+needsSomebody)
}

// ChooseForSound keeps what is to be done with a song, "" for nothing yet.
func (s *Store) ChooseForSound(ctx context.Context, song, choice string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sound_check SET choice = ? WHERE song_id = ?`, choice, song)
	return err
}

// AcceptSound says that the tags of songs are right, or takes that back, and
// with it what was decided about them otherwise (SettleTracks).
func (s *Store) AcceptSound(ctx context.Context, songs []string, accepted bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sound_check SET accepted = ?1, settled_as = iif(?1, settled_as, '')
		WHERE song_id IN (SELECT value FROM json_each(?2))`, accepted, jsonList(songs))
	return err
}
