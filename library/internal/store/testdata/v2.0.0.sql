-- A library as Beacon 2.0.0 (schema 27) leaves it, with a row in every
-- table. Released, so it is not changed; app passwords are added by the
-- test, which has to seal them.
INSERT INTO library (id, name, path, last_scan_at, read_version, created_at) VALUES (1, 'Music', '/music', 1700000000, 2, 1690000000);
INSERT INTO user (id, username, password_hash, is_admin, created_at, can_download) VALUES
    ('u1', 'boss', 'hash-1', 1, 1690000000, 1), ('u2', 'guest', 'hash-2', 0, 1690000001, 0);
INSERT INTO user_library VALUES ('u1', 1), ('u2', 1);
INSERT INTO artist (id, key, name, order_name, created_at, updated_at) VALUES
    ('ar1', 'alpha', 'Alpha', 'alpha', 1, 1), ('ar2', 'beta', 'Beta', 'beta', 1, 1);
INSERT INTO album (id, library_id, key, name, order_name, album_artist, order_album_artist, year, song_count, duration, created_at, updated_at, search_text)
    VALUES ('al1', 1, 'alpha one', 'One', 'one', 'Alpha', 'alpha', 1999, 2, 400, 5, 5, 'alpha beta');
INSERT INTO album_artist VALUES ('al1', 'ar1', 0);
INSERT INTO song (id, library_id, path, mtime, size, album_id, title, order_title, artist, album, album_artist, track, genres, duration, suffix, rg_track_gain, created_at, updated_at) VALUES
    ('s1', 1, 'Alpha/One/1.mp3', 10, 100, 'al1', 'First', 'first', 'Alpha', 'One', 'Alpha', 1, '["Rock"]', 200, 'mp3', -6.5, 5, 5),
    ('s2', 1, 'Alpha/One/2.mp3', 11, 101, 'al1', 'Second', 'second', 'Alpha feat. Beta', 'One', 'Alpha', 2, '["Rock"]', 200, 'mp3', NULL, 6, 6);
INSERT INTO song_artist VALUES ('s1', 'ar1', 0), ('s2', 'ar1', 0), ('s2', 'ar2', 1);
INSERT INTO genre VALUES (1, 'Rock');
INSERT INTO song_genre VALUES ('s1', 1, 0), ('s2', 1, 0);
INSERT INTO song_fts (rowid, title, artist, album) SELECT rowid, title, artist, album FROM song;
INSERT INTO album_fts (rowid, name, artist) SELECT rowid, name, album_artist FROM album;
INSERT INTO artist_fts (rowid, name) SELECT rowid, name FROM artist;
INSERT INTO write_journal VALUES (1, '/music/Alpha/One/1.mp3', x'0102', '');
INSERT INTO annotation VALUES
    ('u1', 'song', 's1', 1700000001, 5, 12, 1700000002), ('u1', 'album', 'al1', NULL, 4, 3, NULL),
    ('u2', 'artist', 'ar1', 1700000003, 0, 0, NULL);
INSERT INTO playlist (id, owner_id, name, comment, public, created_at, updated_at, rules, evaluated_at) VALUES
    ('p1', 'u1', 'Road trip', 'loud', 1, 7, 8, NULL, NULL),
    ('p2', 'u2', 'Rock', '', 0, 7, 8, '{"all":[{"is":{"genre":"Rock"}}]}', 9);
INSERT INTO playlist_song VALUES ('p1', 0, 's2'), ('p1', 1, 's1'), ('p2', 0, 's1');
INSERT INTO play_queue VALUES ('u1', 1, 42000, 'Beacon', 9);
INSERT INTO play_queue_song VALUES ('u1', 0, 's1'), ('u1', 1, 's2');
INSERT INTO radio_station VALUES ('r1', 'Station', 'http://radio.example/stream', '', 1);
INSERT INTO setup_code VALUES (1, 'reset', 'code-hash', 1700000900);
INSERT INTO duplicate_group VALUES ('g1', 0, 'tags', 's1');
INSERT INTO duplicate_song VALUES ('g1', 's1', 0), ('g1', 's2', 1);
INSERT INTO duplicate_search VALUES (1, 1700000000, '[1]', 1);
INSERT INTO duplicate_move VALUES ('s2', '/music/a', '/music/b');
INSERT INTO duplicate_resolution (id, kept_id, kept_album_id, title, artist, album, duration, moved, created_at)
    VALUES ('d1', 's1', 'al1', 'First', 'Alpha', 'One', 200, '["old"]', 1);
INSERT INTO duplicate_apart VALUES ('s1', 's2');
INSERT INTO play VALUES ('pl1', 'u1', 's1', 1700000002, 'Amperfy', 1);
INSERT INTO scrobble_target (id, user_id, kind, url, sealed_token, created_at) VALUES ('t1', 'u1', 'listenbrainz', 'https://scrobble.example', 'sealed', 1);
INSERT INTO scrobble_queue VALUES ('t1', 'pl1');
INSERT INTO setting VALUES ('external_info', 'off');
INSERT INTO artist_info VALUES ('ar1', 42, 'https://pictures.example/1.jpg', '[]', 1700000000);
INSERT INTO bookmark VALUES ('u1', 's2', 61000, 'here', 'Amperfy', 1, 2);
INSERT INTO trash_move VALUES ('/music/c', '/music/d');
INSERT INTO trash_file (path, from_path, library_id, kind, batch, moved_at) VALUES ('/music/.beacon-deleted/x.jpg', '/music/x.jpg', 1, 'deleted', 'b1', 1);
INSERT INTO move_in VALUES ('u1', '{}', 1);
INSERT INTO move_in_source VALUES ('u1', 'navidrome', 1);
INSERT INTO move_in_taken VALUES ('u1', 'navidrome', 'song', 'nd-1', 's1', 4, 1, 5, 0);
