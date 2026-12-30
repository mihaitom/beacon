package store

import (
	"context"
	"encoding/json"
	"slices"
)

// Two files that sound different cannot both be the recording their tags
// name, though AcoustID may file each under it: a remix or a radio edit is
// there with the song. One of them has the tags of the other.

// Of 81 such pairs of a library 66 had less than a fifth in common, and two
// were the same after all.
const (
	rivalsUnder = 0.2
	sameFrom    = 0.8
)

// RivalPair are two songs with tags of one recording, sounding different to
// AcoustID.
type RivalPair struct {
	Song, Other         string
	AcoustID, OtherAcID string
	// Likeness is how much of the shorter is in the longer, 0 to 1, or
	// negative where that is not known.
	Likeness float64
}

// Differ says that they are two recordings.
func (p RivalPair) Differ() bool { return p.Likeness >= 0 && p.Likeness < rivalsUnder }

// taggedAsHeard are the songs surely heard to be what their tags name.
const taggedAsHeard = `tagged AS MATERIALIZED (
	SELECT s.id, lower(s.mbz_recording_id) AS recording, lower(s.mbz_release_track_id) AS track, h.acoustid,
		s.duration, c.accepted, s.title, s.artist, h.heard_at
	FROM song s JOIN sound_check c ON c.song_id = s.id JOIN song_sound h ON h.song_id = s.id
	WHERE s.missing = 0 AND s.mbz_recording_id <> '' AND c.verdict = 'same' AND ` + judged + ` AND ` + surelyHeard + `)`

// RivalsToCompare are the pairs not held against each other yet.
func (s *Store) RivalsToCompare(ctx context.Context) ([]RivalPair, error) {
	rows, err := s.db.QueryContext(ctx, `WITH `+taggedAsHeard+`
		SELECT a.id, b.id, a.acoustid, b.acoustid FROM tagged a JOIN tagged b
			ON b.recording = a.recording AND a.id < b.id AND a.acoustid <> b.acoustid
		WHERE NOT EXISTS (SELECT 1 FROM sound_rival r WHERE r.song_id = a.id AND r.other_id = b.id
			AND r.acoustid = a.acoustid AND r.other_acoustid = b.acoustid)
		ORDER BY a.recording, a.id, b.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RivalPair
	for rows.Next() {
		var p RivalPair
		if err := rows.Scan(&p.Song, &p.Other, &p.AcoustID, &p.OtherAcID); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveRivalPair keeps how alike two songs are, unless one is gone.
func (s *Store) SaveRivalPair(ctx context.Context, p RivalPair) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO sound_rival (song_id, other_id, acoustid, other_acoustid, likeness)
		SELECT a.id, b.id, ?, ?, ? FROM song a, song b WHERE a.id = ? AND b.id = ?`,
		p.AcoustID, p.OtherAcID, p.Likeness, p.Song, p.Other)
	return err
}

// Rival is a song whose tags name the recording of another file too.
type Rival struct {
	ID        string
	Recording string
	// Track is that of the release, "" for none.
	Track    string
	Duration float64
	Title    string
	Artist   string
	// Accepted: somebody said that its tags are right.
	Accepted bool
	// HeardAt is when AcoustID was asked: it may know more by now.
	HeardAt int64
	// Pairs are those with the others. Alike ones are only among them if
	// both are to be the same track of a release: on two albums a recording
	// may well be mastered anew.
	Pairs []RivalPair
}

// Rivals are the songs of each recording that more than one sound has the
// tags of.
func (s *Store) Rivals(ctx context.Context) ([][]Rival, error) {
	rows, err := s.db.QueryContext(ctx, `WITH `+taggedAsHeard+`
		SELECT a.recording, r.likeness, a.id, a.track, a.duration, a.accepted, a.title, a.artist, a.heard_at,
			b.id, b.track, b.duration, b.accepted, b.title, b.artist, b.heard_at
		FROM sound_rival r JOIN tagged a ON a.id = r.song_id JOIN tagged b ON b.id = r.other_id
		WHERE a.recording = b.recording AND r.acoustid = a.acoustid AND r.other_acoustid = b.acoustid
			AND r.likeness >= 0 AND (r.likeness < ? OR (r.likeness < ? AND a.track <> '' AND a.track = b.track))
		ORDER BY a.recording, a.id, b.id`, rivalsUnder, sameFrom)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]Rival
	for rows.Next() {
		var a, b Rival
		var likeness float64
		if err := rows.Scan(&a.Recording, &likeness, &a.ID, &a.Track, &a.Duration, &a.Accepted, &a.Title, &a.Artist, &a.HeardAt,
			&b.ID, &b.Track, &b.Duration, &b.Accepted, &b.Title, &b.Artist, &b.HeardAt); err != nil {
			return nil, err
		}
		b.Recording = a.Recording
		if len(out) == 0 || out[len(out)-1][0].Recording != a.Recording {
			out = append(out, nil)
		}
		group := &out[len(out)-1]
		for _, pair := range [][2]Rival{{a, b}, {b, a}} {
			at := slices.IndexFunc(*group, func(r Rival) bool { return r.ID == pair[0].ID })
			if at < 0 {
				at = len(*group)
				*group = append(*group, pair[0])
			}
			(*group)[at].Pairs = append((*group)[at].Pairs, RivalPair{Song: pair[0].ID, Other: pair[1].ID, Likeness: likeness})
		}
	}
	return out, rows.Err()
}

// RivalFound is a song whose tags are, or may be, another file's.
type RivalFound struct {
	ID        string `json:"id"`
	Recording string `json:"recording"`
	Sure      bool   `json:"sure"`
	// Owner is the file whose tags they are, "" where nobody can say.
	Owner string `json:"owner"`
	// Asks: there is something to decide about it. The others are only kept
	// from being taken for the recording their tags name.
	Asks bool `json:"asks"`
}

// SaveRivals has these songs listed, and no others. Accepted ones keep what was
// found, to be back at once when that is taken back. Before it is `looked` up
// which of them ask, those known already stay as they are.
func (s *Store) SaveRivals(ctx context.Context, found []RivalFound, looked bool) error {
	if found == nil {
		found = []RivalFound{}
	}
	list, err := json.Marshal(found)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE sound_check SET rival_for = '', rival_sure = 0, rival_owner = '', rival_asks = 1
		WHERE rival_for <> '' AND NOT accepted AND song_id NOT IN (SELECT value ->> 'id' FROM json_each(?))`, string(list)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sound_check SET rival_for = n.recording, rival_sure = n.sure, rival_owner = n.owner, rival_asks = n.asks
		FROM (SELECT k.song_id AS id, f.value ->> 'recording' AS recording, f.value ->> 'sure' AS sure, f.value ->> 'owner' AS owner,
				f.value ->> 'asks' AND (?2 OR k.rival_asks OR k.rival_for <> f.value ->> 'recording') AS asks
			FROM json_each(?1) f JOIN sound_check k ON k.song_id = f.value ->> 'id') n
		WHERE song_id = n.id AND (rival_for <> n.recording OR rival_sure <> n.sure OR rival_owner <> n.owner OR rival_asks <> n.asks)`, string(list), looked); err != nil {
		return err
	}
	return tx.Commit()
}

// rivalOf finds the other files with the tags of the song s that do not sound
// like it. They may be gone or tagged anew since it was listed.
const rivalOf = `FROM song o JOIN sound_rival r ON (r.song_id = s.id AND r.other_id = o.id) OR (r.other_id = s.id AND r.song_id = o.id)
	WHERE o.missing = 0 AND r.likeness >= 0 AND r.likeness < 0.8 AND lower(o.mbz_recording_id) = lower(s.mbz_recording_id)`

// hasRival: the tags of the song s are, or may be, another file's.
const hasRival = `(c.rival_for <> '' AND c.rival_for = lower(s.mbz_recording_id) AND NOT c.accepted AND NOT ` + settled + ` AND ` + judged + `
	AND EXISTS (SELECT 1 ` + rivalOf + `))`

// otherVersion: the song s has the tags of another file too, and nothing better
// is known for it.
const otherVersion = `(` + hasRival + ` AND NOT c.rival_asks AND NOT ` + heardAsOther + `)`

// saidRight: somebody said that the tags of the song s are right, against what
// was found.
const saidRight = `(c.accepted AND ` + judged + ` AND (c.verdict = 'other'
	OR (c.verdict = 'same' AND s.mbz_recording_id <> '' AND EXISTS (SELECT 1 ` + rivalOf + `))))`

// strangeTags: the tags of the song s are surely not its own.
const strangeTags = `(` + heardAsOther + ` OR (c.rival_sure AND ` + hasRival + `))`

// HaveRivals answers which of the songs have, or may have, another file's tags.
func (s *Store) HaveRivals(ctx context.Context, songs []string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id FROM song s JOIN sound_check c ON c.song_id = s.id
		WHERE s.id IN (SELECT value FROM json_each(?)) AND `+hasRival, jsonList(songs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// SoundRival is the other file with a song's tags.
type SoundRival struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	// Sure: the tags are that file's. Otherwise nobody can say whose.
	Sure bool `json:"sure"`
	// Alike: the two sound nearly the same, and may be one song after all.
	Alike bool `json:"alike"`
}
