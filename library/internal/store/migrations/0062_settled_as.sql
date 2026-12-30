-- What a song was when somebody decided which one it is, in place of its track
-- alone (0061): with another title, artist or length it is a new question.
ALTER TABLE sound_check ADD COLUMN settled_as TEXT NOT NULL DEFAULT '';
ALTER TABLE sound_check ADD COLUMN settled_length REAL NOT NULL DEFAULT 0;
UPDATE sound_check SET settled_length = s.duration,
	settled_as = json_array(lower(s.mbz_release_track_id), lower(s.mbz_recording_id), s.title, s.artist)
FROM song s
WHERE s.id = sound_check.song_id AND settled_track <> '' AND settled_track = lower(s.mbz_release_track_id);
ALTER TABLE sound_check DROP COLUMN settled_track;
