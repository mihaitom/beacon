-- The track somebody decided a song is, by its MusicBrainz id: while its tags
-- name it, nobody is asked about its sound again.
ALTER TABLE sound_check ADD COLUMN settled_track TEXT NOT NULL DEFAULT '';
-- Chosen before, for songs that have those tags already.
UPDATE sound_check SET settled_track = lower(s.mbz_release_track_id)
FROM song s
WHERE s.id = sound_check.song_id AND s.mbz_release_track_id <> ''
	AND CASE WHEN json_valid(sound_check.choice)
		THEN lower(sound_check.choice ->> '$.option.track') = lower(s.mbz_release_track_id) ELSE 0 END;
