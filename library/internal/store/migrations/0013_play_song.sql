-- Resolving duplicates moves a song's plays to the copy kept, by song.
CREATE INDEX play_song ON play(song_id);
