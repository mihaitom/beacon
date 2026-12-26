package store

import (
	"context"
	"math"
	"slices"
	"strings"
)

// sameLength is how many seconds two copies of a recording may be apart.
const sameLength = 3

// HeardAs is what a song sounds like, whatever its tags say.
type HeardAs struct {
	ID         string   `json:"id"`
	AcoustID   string   `json:"acoustid"`
	Recordings []string `json:"recordings"` // their ids at MusicBrainz
	Duration   float64  `json:"duration"`
}

// SongThere is another file of what was heard.
type SongThere struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Path   string `json:"path"`
}

// HeardThere finds for songs with wrong tags the files that have the right ones
// already, by the songs' ids. A file counts when it was found to be the same
// sound, or names the recording and does not sound like another one.
func (s *Store) HeardThere(ctx context.Context, songs []HeardAs) (map[string][]SongThere, error) {
	sounds, recordings := map[string][]HeardAs{}, map[string][]HeardAs{}
	asked := map[string]bool{}
	for _, song := range songs {
		asked[song.ID] = true
		if song.AcoustID != "" {
			sounds[song.AcoustID] = append(sounds[song.AcoustID], song)
		}
		for _, id := range song.Recordings {
			if id == "" {
				continue
			}
			recordings[strings.ToLower(id)] = append(recordings[strings.ToLower(id)], song)
		}
	}
	out := map[string][]SongThere{}
	if len(sounds)+len(recordings) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.title, s.artist, s.album, s.path, s.duration, lower(s.mbz_recording_id),
			CASE WHEN h.sure AND c.verdict = 'same' AND `+judged+` THEN h.acoustid ELSE '' END
		FROM song s LEFT JOIN sound_check c ON c.song_id = s.id LEFT JOIN song_sound h ON h.song_id = s.id
		WHERE s.missing = 0 AND NOT coalesce(`+soundsOther+`, 0) ORDER BY s.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var there SongThere
		var duration float64
		var recording string
		var sound *string // null for one never checked
		if err := rows.Scan(&there.ID, &there.Title, &there.Artist, &there.Album, &there.Path, &duration, &recording, &sound); err != nil {
			return nil, err
		}
		if asked[there.ID] {
			continue
		}
		same := recordings[recording]
		if sound != nil && *sound != "" {
			same = append(same[:len(same):len(same)], sounds[*sound]...)
		}
		for _, song := range same {
			if math.Abs(song.Duration-duration) <= sameLength && !slices.Contains(out[song.ID], there) {
				out[song.ID] = append(out[song.ID], there)
			}
		}
	}
	return out, rows.Err()
}
