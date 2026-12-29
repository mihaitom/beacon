package store

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
)

// sameLength is how many seconds two copies of a recording may be apart: as
// many as a file and its track (_LENGTH_TOLERANCE in connect/core/tag_match.py),
// or a song would be there twice on its album and not here. MP3s of one
// recording were 4 to 6 apart by the silence around it.
const sameLength = 7

// HeardAs is what a song sounds like, whatever its tags say.
type HeardAs struct {
	ID         string   `json:"id"`
	AcoustID   string   `json:"acoustid"`
	Recordings []string `json:"recordings"` // their ids at MusicBrainz
	Duration   float64  `json:"duration"`
}

// What is known of the tags of another file of a song.
const (
	TagsRight  = "right"  // it was heard to be what they say
	TagsUnsure = "unsure" // nobody can say
	TagsWrong  = "wrong"  // they name another song
)

// SongThere is another file of what was heard.
type SongThere struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Path   string `json:"path"`
	Tags   string `json:"tags"`
	// Library is its library's name.
	Library string `json:"library"`
}

// HeardThere finds for songs with wrong tags the other files of the same
// recording, by the songs' ids: those found to be the same sound, whatever
// their tags say, and those whose tags name it. Only in the song's own library
// while those are kept apart.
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
	others, err := s.otherSounds(ctx, slices.Collect(maps.Keys(asked)))
	if err != nil {
		return nil, err
	}
	apart := s.LibrariesApart(ctx)
	libraries, err := s.LibrariesOf(ctx, slices.Collect(maps.Keys(asked)))
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.title, s.artist, s.album, s.path, l.id, l.name, s.duration, lower(s.mbz_recording_id),
			coalesce(`+soundsOther+`, 0), coalesce(c.verdict = 'same' AND `+judged+`, 0),
			CASE WHEN h.sure AND abs(h.duration - s.duration) < 1 THEN h.acoustid ELSE '' END, coalesce(h.songs, '')
		FROM song s JOIN library l ON l.id = s.library_id LEFT JOIN sound_check c ON c.song_id = s.id LEFT JOIN song_sound h ON h.song_id = s.id
		WHERE s.missing = 0 ORDER BY s.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var there SongThere
		var library int64
		var duration float64
		var recording, sound, heard string
		var other, right bool
		if err := rows.Scan(&there.ID, &there.Title, &there.Artist, &there.Album, &there.Path, &library, &there.Library, &duration, &recording,
			&other, &right, &sound, &heard); err != nil {
			return nil, err
		}
		var same []HeardAs
		switch {
		case other || asked[there.ID]:
			there.Tags = TagsWrong
		case right:
			there.Tags = TagsRight
		default:
			there.Tags = TagsUnsure
		}
		if there.Tags != TagsWrong { // else what they name says nothing
			same = append(same, recordings[recording]...)
		}
		if sound != "" {
			same = append(append(same, sounds[sound]...), mostlyHeard(heard, recordings)...)
		}
		for _, song := range same {
			if apart && libraries[song.ID] != library {
				continue
			}
			if others[song.ID][there.ID] || (sound != "" && others[song.ID][sound]) {
				continue
			}
			if song.ID != there.ID && math.Abs(song.Duration-duration) <= sameLength && !slices.Contains(out[song.ID], there) {
				out[song.ID] = append(out[song.ID], there)
			}
		}
	}
	return out, rows.Err()
}

// otherSounds are the files compared with songs and found to be another
// recording, by the songs' ids: each by its own and by what it sounds as. Both
// may be filed under the recordings of one song.
func (s *Store) otherSounds(ctx context.Context, songs []string) (map[string]map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `WITH asked AS (SELECT value AS id FROM json_each(?))
		SELECT song_id, other_id, other_acoustid FROM sound_rival JOIN asked ON id = song_id WHERE likeness >= 0 AND likeness < ?
		UNION ALL
		SELECT other_id, song_id, acoustid FROM sound_rival JOIN asked ON id = other_id WHERE likeness >= 0 AND likeness < ?`,
		jsonList(songs), rivalsUnder, rivalsUnder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var song, other, sound string
		if err := rows.Scan(&song, &other, &sound); err != nil {
			return nil, err
		}
		if out[song] == nil {
			out[song] = map[string]bool{}
		}
		out[song][other], out[song][sound] = true, true
	}
	return out, rows.Err()
}

// mostlyHeard are the songs that most of the recordings filed under a sound
// are of: a stray among them is another song.
func mostlyHeard(heard string, recordings map[string][]HeardAs) []HeardAs {
	var filed []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal([]byte(heard), &filed) != nil {
		return nil
	}
	ids := map[string]bool{}
	for _, one := range filed {
		if one.ID != "" {
			ids[strings.ToLower(one.ID)] = true
		}
	}
	count := map[string]int{}
	var out []HeardAs
	for id := range ids {
		for _, song := range recordings[id] {
			if count[song.ID]++; count[song.ID] == len(ids)/2+1 {
				out = append(out, song)
			}
		}
	}
	return out
}
