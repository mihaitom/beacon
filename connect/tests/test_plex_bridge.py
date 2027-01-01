"""Tests for media/plex_bridge.py and routes/proxy.py's dispatch to it."""

import asyncio
import time
from unittest.mock import AsyncMock, MagicMock

import httpx
import pytest
from starlette.datastructures import QueryParams

from core.session import DEFAULT_SESSION_ID, SessionState
from core.session import registry as session_registry
from media import PlexClient, bridge, plex_bridge


@pytest.fixture
def plex_session(reset_state) -> SessionState:
    """Direct equivalent of test_jellyfin_bridge.py's jellyfin_session, but
    with a PlexClient."""
    session = SessionState(DEFAULT_SESSION_ID)
    session.media = PlexClient("http://plex:32400", token="tok", internal_url="http://plex:32400")
    session.authenticated = True
    session_registry._sessions[DEFAULT_SESSION_ID] = session
    return session


def _fake_px_client(json_by_path: dict[str, dict] | None = None):
    """Mocks plex_bridge._get_client() so _px_request() resolves against a
    canned {path: json} table instead of a real Plex server — same shape
    as test_jellyfin_bridge.py's own _fake_jf_client()."""
    json_by_path = json_by_path or {}
    calls: list[tuple] = []

    async def fake_request(method, url, headers=None, params=None):
        calls.append((method, url, params))
        for path, payload in json_by_path.items():
            # A key may carry a literal "?type=N" suffix to disambiguate
            # two calls hitting the exact same path with a different
            # `type` param (get_artists() does this: one call for
            # artists, one for albums, both against .../all) — the real
            # URL passed here never carries query params itself (see
            # _px_request, which sends them separately), so this has to
            # match against the params dict instead.
            base_path, _, type_suffix = path.partition("?type=")
            if not url.endswith(base_path):
                continue
            if type_suffix and (params or {}).get("type") != type_suffix:
                continue
            response = MagicMock()
            response.raise_for_status = MagicMock()
            response.content = b"1"
            response.json = MagicMock(return_value=payload)
            return response
        response = MagicMock()
        response.raise_for_status = MagicMock()
        response.content = b""
        return response

    mock_client = MagicMock()
    mock_client.request = fake_request
    return mock_client, calls


# ── Shared httpx client lifecycle ────────────────────────────────────────────


def test_get_client_creates_once_and_reuses(monkeypatch):
    monkeypatch.setattr(plex_bridge, "_client", None)

    first = plex_bridge._get_client()
    second = plex_bridge._get_client()

    assert first is second


async def test_close_closes_and_clears_the_shared_client(monkeypatch):
    fake_client = AsyncMock()
    monkeypatch.setattr(plex_bridge, "_client", fake_client)

    await plex_bridge.close()

    fake_client.aclose.assert_awaited_once()
    assert plex_bridge._client is None


async def test_close_is_a_noop_when_never_initialized(monkeypatch):
    monkeypatch.setattr(plex_bridge, "_client", None)

    await plex_bridge.close()  # must not raise


# ── _music_sections ───────────────────────────────────────────────────────────


async def test_music_sections_reuses_already_resolved_sections(plex_session, monkeypatch):
    plex_session.media.music_sections = [("5", "Music")]
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    sections = await plex_bridge._music_sections(plex_session.media)

    assert sections == [("5", "Music")]
    assert calls == []  # never hit the network — the cached sections won


async def test_music_sections_raises_when_no_music_library_exists(plex_session, monkeypatch):
    fake_client, _ = _fake_px_client(
        {"/library/sections": {"MediaContainer": {"Directory": [{"key": "1", "type": "movie"}]}}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    with pytest.raises(ValueError, match="No music library section"):
        await plex_bridge._music_sections(plex_session.media)


# ── Field mapping (pure functions, no I/O) ──────────────────────────────────


def test_map_song_basic_fields():
    item = {
        "ratingKey": "1001",
        "title": "Track Title",
        "grandparentTitle": "Artist A",
        "parentTitle": "The Album",
        "parentRatingKey": "2001",
        "grandparentRatingKey": "3001",
        "duration": 200_000,
        "index": 3,
        "parentIndex": 1,
        "year": 2020,
        "Genre": [{"tag": "Rock"}],
        "Media": [{"container": "flac", "bitrate": 900}],
        "viewCount": 5,
    }
    song = plex_bridge._map_song(item)
    assert song["id"] == "1001"
    assert song["title"] == "Track Title"
    assert song["artist"] == "Artist A"
    assert song["album"] == "The Album"
    assert song["duration"] == 200
    assert song["track"] == 3
    assert song["discNumber"] == 1
    assert song["year"] == 2020
    assert song["genre"] == "Rock"
    assert song["albumId"] == "2001"
    assert song["artistId"] == "3001"
    assert song["coverArt"] == "2001"  # falls back to the album's id
    assert song["suffix"] == "flac"
    assert song["bitRate"] == 900
    assert song["playCount"] == 5


def test_map_song_cover_art_falls_back_to_own_id_without_album():
    item = {"ratingKey": "1001", "title": "T", "duration": 0}
    song = plex_bridge._map_song(item)
    assert song["coverArt"] == "1001"


def test_map_song_takes_the_artwork_version_from_the_album_s_thumb():
    # Plex writes /thumb/<changed-at>, and a track's cover art is its
    # album's - so the version has to come from the path belonging to the
    # album's own rating key, not from whatever the track carries.
    item = {
        "ratingKey": "1001",
        "title": "T",
        "duration": 0,
        "parentRatingKey": "2001",
        "parentThumb": "/library/metadata/2001/thumb/1699999999",
    }
    assert plex_bridge._map_song(item)["coverArt"] == "2001_1699999999"


def test_map_album_and_artist_take_the_version_from_their_own_thumb():
    album = {"ratingKey": "2001", "title": "A", "thumb": "/library/metadata/2001/thumb/1712345678"}
    assert plex_bridge._map_album(album)["coverArt"] == "2001_1712345678"
    assert plex_bridge._map_artist(album)["coverArt"] == "2001_1712345678"


def test_map_album_ignores_a_thumb_belonging_to_a_different_item():
    # A track's own `thumb` points at its album, and vice versa - taking a
    # version off a path for another rating key would version the wrong item.
    item = {"ratingKey": "2001", "title": "A", "thumb": "/library/metadata/9999/thumb/1699999999"}
    assert plex_bridge._map_album(item)["coverArt"] == "2001"


def test_map_album_ignores_a_thumb_with_no_version_in_it():
    item = {"ratingKey": "2001", "title": "A", "thumb": "/library/metadata/2001/thumb"}
    assert plex_bridge._map_album(item)["coverArt"] == "2001"


def test_map_album_basic_fields():
    item = {
        "ratingKey": "2001",
        "title": "The Album",
        "parentTitle": "Artist A",
        "parentRatingKey": "3001",
        "leafCount": 12,
        "duration": 2_400_000,
        "year": 2019,
        "Genre": [{"tag": "Jazz"}],
    }
    album = plex_bridge._map_album(item)
    assert album["id"] == "2001"
    assert album["name"] == "The Album"
    assert album["artist"] == "Artist A"
    assert album["artistId"] == "3001"
    assert album["songCount"] == 12
    assert album["duration"] == 2400
    assert album["year"] == 2019
    assert album["genre"] == "Jazz"


def test_map_album_carries_the_album_page_extras():
    """Plex's record label (`studio`), release type (a Format tag) and
    MusicBrainz id (an mbid:// Guid), in OpenSubsonic's own shape."""
    album = plex_bridge._map_album(
        {
            "ratingKey": "2001",
            "title": "A",
            "studio": "Palm Pictures",
            "Format": [{"tag": "Single"}],
            "Genre": [{"tag": "Reggae"}, {"tag": "Dub"}],
            "Guid": [{"id": "plex://album/5d07"}, {"id": "mbid://23022-abc"}],
        }
    )
    assert album["recordLabels"] == [{"name": "Palm Pictures"}]
    assert album["releaseTypes"] == ["single"]
    assert album["genres"] == [{"name": "Reggae"}, {"name": "Dub"}]
    assert album["musicBrainzId"] == "23022-abc"


def test_map_song_carries_every_genre_in_lists_too():
    """The Genres page is built from the song list alone: with only the
    first genre there, the others were missing from it (#138)."""
    song = plex_bridge._map_song(
        {"ratingKey": "1", "Genre": [{"tag": "Electronic"}, {"tag": "Psytrance"}]}
    )
    assert song["genre"] == "Electronic"
    assert song["genres"] == [{"name": "Electronic"}, {"name": "Psytrance"}]


def test_map_album_omits_the_extras_it_does_not_have():
    album = plex_bridge._map_album(
        {"ratingKey": "2001", "title": "A", "Guid": [{"id": "plex://x"}]}
    )
    assert not {"genres", "recordLabels", "releaseTypes", "musicBrainzId"} & set(album)


def test_map_album_carries_the_sort_name():
    # The key get_album_list2 sorts by, so the A-Z jump bar can file the
    # album where it actually sits.
    item = {"ratingKey": "2002", "title": "The Wall", "titleSort": "wall"}
    assert plex_bridge._map_album(item)["sortName"] == "wall"


def test_map_album_omits_sort_name_when_absent():
    item = {"ratingKey": "2003", "title": "Wall"}
    assert "sortName" not in plex_bridge._map_album(item)


def test_map_album_carries_when_it_was_added():
    # The album list's "recently added" order sorts by this.
    item = {"ratingKey": "2004", "title": "Wall", "addedAt": 1700000000}
    assert plex_bridge._map_album(item)["created"] == "2023-11-14T22:13:20+00:00"


def test_map_album_omits_created_when_plex_has_no_date():
    assert "created" not in plex_bridge._map_album({"ratingKey": "2005", "title": "Wall"})


def test_map_artist_basic_fields():
    item = {"ratingKey": "3001", "title": "Artist A", "childCount": 4}
    artist = plex_bridge._map_artist(item)
    assert artist == {
        "id": "3001",
        "name": "Artist A",
        "coverArt": "3001",
        "albumCount": 4,
    }


def test_map_song_includes_user_rating_converted_from_plex_scale():
    # Plex stores 0-10 (2 units/star); Subsonic's userRating is plain 1-5.
    item = {"ratingKey": "1001", "title": "T", "duration": 0, "userRating": 8}
    assert plex_bridge._map_song(item)["userRating"] == 4


def test_map_song_omits_user_rating_when_unset():
    item = {"ratingKey": "1001", "title": "T", "duration": 0}
    assert "userRating" not in plex_bridge._map_song(item)


def test_map_album_includes_user_rating_converted_from_plex_scale():
    item = {"ratingKey": "2001", "title": "T", "duration": 0, "userRating": 6}
    assert plex_bridge._map_album(item)["userRating"] == 3


def test_map_artist_includes_user_rating_converted_from_plex_scale():
    item = {"ratingKey": "3001", "title": "T", "userRating": 10}
    assert plex_bridge._map_artist(item)["userRating"] == 5


def test_map_all_skips_a_malformed_item_instead_of_failing_the_whole_page():
    # No "ratingKey" at all — every mapper indexes item["ratingKey"]
    # directly, so this one item must be skipped, not abort the batch.
    items = [{"title": "Broken, no ratingKey"}, {"ratingKey": "1001", "title": "Fine"}]
    result = plex_bridge._map_all(plex_bridge._map_song, items)
    assert [s["id"] for s in result] == ["1001"]


# ── JSON handlers ─────────────────────────────────────────────────────────────


def test_get_album_uses_album_id_for_track_cover_art(client, plex_session, monkeypatch):
    # Regression test: /children's per-track Metadata entries don't
    # reliably carry parentRatingKey (confirmed live 2026-08-17) — without
    # this, _map_song()'s own fallback lands on the track's own ratingKey,
    # which has no thumb of its own, so cover art silently went missing
    # for every track in an album's song list.
    fake_client, _calls = _fake_px_client(
        {
            "/library/metadata/2001": {
                "MediaContainer": {"Metadata": [{"ratingKey": "2001", "title": "Album A"}]}
            },
            "/library/metadata/2001/children": {
                "MediaContainer": {
                    "Metadata": [{"ratingKey": "9001", "title": "Track 1", "duration": 0}]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getAlbum.view?id=2001")
    assert r.status_code == 200
    song = r.json()["subsonic-response"]["album"]["song"][0]
    assert song["coverArt"] == "2001"
    assert song["albumId"] == "2001"


def test_get_album_list2_returns_mapped_albums(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client(
        {
            "/library/sections": {
                "MediaContainer": {"Directory": [{"key": "5", "type": "artist"}]}
            },
            "/library/sections/5/all": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "2001", "title": "Album A", "parentTitle": "Artist A"}
                    ]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getAlbumList2.view")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "ok"
    assert body["albumList2"]["album"] == [
        {
            "id": "2001",
            "name": "Album A",
            "artist": "Artist A",
            "coverArt": "2001",
            "songCount": 0,
            "duration": 0,
        }
    ]
    # Music section resolved once and reused — not re-fetched.
    assert sum(1 for _method, url, _params in calls if url.endswith("/library/sections")) == 1


def test_get_similar_songs2_returns_mapped_songs(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client(
        {
            "/library/metadata/9001/nearest": {
                "MediaContainer": {
                    "Metadata": [
                        {
                            "ratingKey": "9002",
                            "title": "Similar Song",
                            "grandparentTitle": "Artist B",
                            "parentTitle": "Album B",
                            "duration": 200_000,
                        }
                    ]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getSimilarSongs2.view", params={"id": "9001", "count": "10"})
    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "ok"
    songs = body["similarSongs2"]["song"]
    assert len(songs) == 1
    assert songs[0]["id"] == "9002"
    assert songs[0]["artist"] == "Artist B"
    assert "plexPassRequired" not in body["similarSongs2"]
    assert calls[0][2]["limit"] == "10"


def test_get_similar_songs2_flags_plex_pass_required_on_403(client, plex_session, monkeypatch):
    """Regression for a real live-server finding (2026-08-20): Plex's Sonic
    Analysis feature this endpoint bridges onto is Plex Pass-gated, and a
    non-Pass account gets a clean 403 back — surfaced to the frontend as
    plexPassRequired rather than a thrown error, so stores/playback.ts can
    tell the listener why instead of that just silently doing nothing (Song/
    Artist Radio) or logging a warning forever (Autoplay)."""

    async def fake_request(method, url, headers=None, params=None):
        return httpx.Response(403, request=httpx.Request(method, url))

    fake_client = MagicMock()
    fake_client.request = fake_request
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getSimilarSongs2.view", params={"id": "9001"})
    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "ok"
    assert body["similarSongs2"]["song"] == []
    assert body["similarSongs2"]["plexPassRequired"] is True


def test_get_similar_songs2_requires_id(client, plex_session):
    r = client.get("/rest/getSimilarSongs2.view")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_get_similar_songs2_reraises_a_non_403_http_error(client, plex_session, monkeypatch):
    """Only a 403 (no Plex Pass) is a recognized, graceful case — any other
    HTTP failure (500, connectivity blip, ...) must still surface as a
    real error, not be silently swallowed the same way."""

    async def fake_request(method, url, headers=None, params=None):
        return httpx.Response(500, request=httpx.Request(method, url))

    fake_client = MagicMock()
    fake_client.request = fake_request
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getSimilarSongs2.view", params={"id": "9001"})
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_get_song_returns_mapped_song(client, plex_session, monkeypatch):
    fake_client, _ = _fake_px_client(
        {
            "/library/metadata/1001": {
                "MediaContainer": {"Metadata": [{"ratingKey": "1001", "title": "T", "duration": 0}]}
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getSong.view?id=1001")

    assert r.status_code == 200
    assert r.json()["subsonic-response"]["song"]["id"] == "1001"


def test_get_song_raises_when_not_found(client, plex_session, monkeypatch):
    fake_client, _ = _fake_px_client(
        {"/library/metadata/9999": {"MediaContainer": {"Metadata": []}}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getSong.view?id=9999")

    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "failed"
    assert "9999" in body["error"]["message"]


def test_get_album_raises_when_not_found(client, plex_session, monkeypatch):
    fake_client, _ = _fake_px_client(
        {"/library/metadata/9999": {"MediaContainer": {"Metadata": []}}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getAlbum.view?id=9999")

    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "failed"
    assert "9999" in body["error"]["message"]


def test_get_artist_derives_counts_instead_of_trusting_summary_fields(
    client, plex_session, monkeypatch
):
    # Regression test: Plex's own childCount/leafCount summary fields came
    # back unreliable in practice (every artist showed "0 albums · 0
    # tracks" despite a real library) — album count and each album's song
    # count must be derived from data actually fetched, not from those
    # fields, even when the raw response *does* include them (as here,
    # deliberately wrong, to prove they're ignored).
    fake_client, _calls = _fake_px_client(
        {
            "/library/metadata/3001": {
                "MediaContainer": {
                    "Metadata": [{"ratingKey": "3001", "title": "Artist A", "childCount": 99}]
                }
            },
            "/library/metadata/3001/children": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "2001", "title": "Album A", "leafCount": 99},
                        {"ratingKey": "2002", "title": "Album B", "leafCount": 99},
                    ]
                }
            },
            "/library/metadata/3001/allLeaves": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "1", "parentRatingKey": "2001"},
                        {"ratingKey": "2", "parentRatingKey": "2001"},
                        {"ratingKey": "3", "parentRatingKey": "2002"},
                    ]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getArtist.view?id=3001")
    assert r.status_code == 200
    artist = r.json()["subsonic-response"]["artist"]
    assert artist["albumCount"] == 2
    albums = {a["id"]: a for a in artist["album"]}
    assert albums["2001"]["songCount"] == 2
    assert albums["2002"]["songCount"] == 1


def test_get_artists_buckets_by_first_letter(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {
            "/library/sections": {
                "MediaContainer": {"Directory": [{"key": "5", "type": "artist"}]}
            },
            "/library/sections/5/all?type=8": {
                "MediaContainer": {
                    "Metadata": [
                        # childCount deliberately wrong/high — must be
                        # ignored (see test_get_artists_derives_album_count
                        # below for the actual regression coverage).
                        {"ratingKey": "1", "title": "Beatles", "childCount": 99},
                        {"ratingKey": "2", "title": "ABBA", "childCount": 99},
                    ]
                }
            },
            "/library/sections/5/all?type=9": {"MediaContainer": {"Metadata": []}},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getArtists.view")
    assert r.status_code == 200
    index = r.json()["subsonic-response"]["artists"]["index"]
    assert [entry["name"] for entry in index] == ["A", "B"]
    assert index[0]["artist"][0]["name"] == "ABBA"
    assert index[1]["artist"][0]["name"] == "Beatles"


def test_get_artists_derives_album_count_from_bulk_album_listing(client, plex_session, monkeypatch):
    # Regression test: Plex's own childCount came back unreliable in
    # practice (every artist card showed "0 albums" — confirmed live
    # 2026-08-17) — album count must come from a real tally over the
    # bulk album listing instead.
    fake_client, calls = _fake_px_client(
        {
            "/library/sections": {
                "MediaContainer": {"Directory": [{"key": "5", "type": "artist"}]}
            },
            "/library/sections/5/all?type=8": {
                "MediaContainer": {
                    "Metadata": [{"ratingKey": "3001", "title": "Artist A", "childCount": 0}]
                }
            },
            "/library/sections/5/all?type=9": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "2001", "title": "Album A", "parentRatingKey": "3001"},
                        {"ratingKey": "2002", "title": "Album B", "parentRatingKey": "3001"},
                        {
                            "ratingKey": "2003",
                            "title": "Other Artist's Album",
                            "parentRatingKey": "9999",
                        },
                    ]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getArtists.view")
    assert r.status_code == 200
    index = r.json()["subsonic-response"]["artists"]["index"]
    assert index[0]["artist"][0]["albumCount"] == 2
    # Both the artist (type=8) and album (type=9) listings were fetched,
    # against the same section, one call each — not one call per artist.
    all_calls = [c for c in calls if c[1].endswith("/library/sections/5/all")]
    assert len(all_calls) == 2


def test_get_artist_raises_when_not_found(client, plex_session, monkeypatch):
    fake_client, _ = _fake_px_client(
        {"/library/metadata/9999": {"MediaContainer": {"Metadata": []}}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getArtist.view?id=9999")

    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "failed"
    assert "9999" in body["error"]["message"]


def test_search3_empty_query_omits_title_filter(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client(
        {
            "/library/sections": {
                "MediaContainer": {"Directory": [{"key": "5", "type": "artist"}]}
            },
            "/library/sections/5/all": {"MediaContainer": {"Metadata": []}},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/search3.view?songCount=10&albumCount=0&artistCount=0")
    assert r.status_code == 200
    all_calls = [c for c in calls if c[1].endswith("/library/sections/5/all")]
    assert len(all_calls) == 1
    assert "title" not in (all_calls[0][2] or {})


def test_search3_with_query_sets_title_filter(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client(
        {
            "/library/sections": {
                "MediaContainer": {"Directory": [{"key": "5", "type": "artist"}]}
            },
            "/library/sections/5/all": {"MediaContainer": {"Metadata": []}},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/search3.view?query=beatles&songCount=10&albumCount=0&artistCount=0")
    assert r.status_code == 200
    all_calls = [c for c in calls if c[1].endswith("/library/sections/5/all")]
    assert all_calls[0][2]["title"] == "beatles"


def test_search3_pages_albums(client, plex_session, monkeypatch):
    # The app API pages an album search by albumOffset (core/app_library.py).
    fake_client, calls = _fake_px_client(
        {
            "/library/sections": {
                "MediaContainer": {"Directory": [{"key": "5", "type": "artist"}]}
            },
            "/library/sections/5/all": {"MediaContainer": {"Metadata": []}},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/search3.view?query=x&songCount=0&albumCount=50&artistCount=0&albumOffset=50")
    [albums] = [c for c in calls if c[1].endswith("/library/sections/5/all")]
    assert albums[2]["X-Plex-Container-Start"] == "50"


# ── Ratings ───────────────────────────────────────────────────────────────────


def test_set_rating_converts_star_scale_to_plex_scale(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/setRating.view?id=1001&rating=4")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    method, url, params = calls[0]
    assert method == "PUT"
    assert url.endswith("/:/rate")
    assert params == {"key": "1001", "identifier": "com.plexapp.plugins.library", "rating": "8"}


def test_set_rating_zero_clears_rating(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/setRating.view?id=1001&rating=0")
    assert r.status_code == 200
    assert calls[0][2]["rating"] == "-1"


def test_set_rating_requires_id(client, plex_session):
    r = client.get("/rest/setRating.view?rating=3")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_set_rating_rejects_out_of_range(client, plex_session):
    r = client.get("/rest/setRating.view?id=1001&rating=9")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


# ── Favorites (five stars) ──────────────────────────────────────────────────


@pytest.mark.parametrize(
    "query", ["id=1001", "albumId=1001", "artistId=1001"], ids=["song", "album", "artist"]
)
def test_star_rates_five_stars(client, plex_session, monkeypatch, query):
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get(f"/rest/star.view?{query}")

    assert r.json()["subsonic-response"]["status"] == "ok"
    method, url, params = calls[0]
    assert (method, params["key"], params["rating"]) == ("PUT", "1001", "10")
    assert url.endswith("/:/rate")


def test_unstar_clears_the_rating(client, plex_session, monkeypatch):
    """Not back to four stars: the favorite was the rating."""
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/unstar.view?id=1001")

    assert calls[0][2]["rating"] == "-1"


def test_star_requires_something_to_star(client, plex_session):
    r = client.get("/rest/star.view")
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_get_starred2_lists_five_star_items_only(client, plex_session, monkeypatch):
    """The rating filter is also checked on what comes back: a server that
    ignored it would otherwise make the whole library a favorite."""
    sections = {"MediaContainer": {"Directory": [{"key": "1", "type": "artist"}]}}

    def items(*metadata):
        return {"MediaContainer": {"Metadata": list(metadata)}}

    fake_client, calls = _fake_px_client(
        {
            "/library/sections": sections,
            "/library/sections/1/all?type=10": items(
                {"ratingKey": "1001", "title": "Loved", "duration": 0, "userRating": 10},
                {"ratingKey": "1002", "title": "Liked", "duration": 0, "userRating": 8},
            ),
            "/library/sections/1/all?type=9": items(
                {"ratingKey": "2001", "title": "Album", "duration": 0, "userRating": 10}
            ),
            "/library/sections/1/all?type=8": items(),
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    starred = client.get("/rest/getStarred2.view").json()["subsonic-response"]["starred2"]

    assert [song["id"] for song in starred["song"]] == ["1001"]
    assert [album["id"] for album in starred["album"]] == ["2001"]
    assert starred["artist"] == []
    assert all(c[2].get("userRating") == "10" for c in calls if c[1].endswith("/all"))


def test_map_song_marks_five_stars_as_a_favorite():
    loved = {"ratingKey": "1", "title": "T", "duration": 0, "userRating": 10}
    liked = {"ratingKey": "2", "title": "T", "duration": 0, "userRating": 8}
    assert "starred" in plex_bridge._map_song(loved)
    assert "starred" not in plex_bridge._map_song(liked)
    assert "starred" in plex_bridge._map_album({**loved, "duration": 0})
    assert "starred" in plex_bridge._map_artist(loved)


# ── Play tracking ────────────────────────────────────────────────────────────


def test_scrobble_submission_true_marks_played(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/scrobble.view?id=9001&submission=true")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    method, url, params = calls[0]
    assert method == "PUT"
    assert url.endswith("/:/scrobble")
    assert params == {"key": "9001", "identifier": "com.plexapp.plugins.library"}


def test_scrobble_submission_false_is_a_noop(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/scrobble.view?id=9001&submission=false")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    assert calls == []


def test_scrobble_requires_id(client, plex_session):
    r = client.get("/rest/scrobble.view?submission=true")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


# ── Playlists ─────────────────────────────────────────────────────────────────


def test_get_playlists_returns_mapped_list(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {
            "/playlists": {
                "MediaContainer": {
                    "Metadata": [{"ratingKey": "5001", "title": "Road Trip", "leafCount": 10}]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getPlaylists.view")
    assert r.status_code == 200
    playlist = r.json()["subsonic-response"]["playlists"]["playlist"][0]
    assert playlist["id"] == "5001"
    assert playlist["name"] == "Road Trip"
    assert playlist["songCount"] == 10


def test_get_playlists_reports_when_a_playlist_last_changed(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {
            "/playlists": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "1", "title": "Edited", "addedAt": 100, "updatedAt": 86400},
                        {"ratingKey": "2", "title": "Untouched", "addedAt": 3600},
                        {"ratingKey": "3", "title": "Undated"},
                    ]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getPlaylists.view")
    playlists = r.json()["subsonic-response"]["playlists"]["playlist"]
    assert [p.get("changed") for p in playlists] == [
        "1970-01-02T00:00:00+00:00",
        "1970-01-01T01:00:00+00:00",
        None,
    ]


def test_get_playlists_marks_smart_playlists_read_only(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {
            "/playlists": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "1", "title": "Recently Added", "smart": True},
                        {"ratingKey": "2", "title": "Road Trip", "smart": False},
                    ]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getPlaylists.view")
    smart, regular = r.json()["subsonic-response"]["playlists"]["playlist"]
    # Smart or not, every playlist Plex lists is the account's own.
    assert smart["owned"] is True
    assert regular["owned"] is True
    assert smart["readonly"] is True
    assert "validUntil" in smart
    # Absent rather than false: a regular one keeps whatever the frontend
    # decides from ownership, as before.
    assert "readonly" not in regular
    assert "validUntil" not in regular


def test_get_playlist_includes_entries(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {
            "/playlists/5001": {
                "MediaContainer": {"Metadata": [{"ratingKey": "5001", "title": "Road Trip"}]}
            },
            "/playlists/5001/items": {
                "MediaContainer": {
                    "Metadata": [{"ratingKey": "9001", "title": "Track 1", "duration": 0}]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getPlaylist.view?id=5001")
    assert r.status_code == 200
    playlist = r.json()["subsonic-response"]["playlist"]
    assert playlist["id"] == "5001"
    assert playlist["entry"][0]["id"] == "9001"


def test_get_playlist_raises_when_not_found(client, plex_session, monkeypatch):
    fake_client, _ = _fake_px_client({"/playlists/9999": {"MediaContainer": {"Metadata": []}}})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getPlaylist.view?id=9999")

    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "failed"
    assert "9999" in body["error"]["message"]


def test_create_playlist_builds_server_uri(client, plex_session, monkeypatch):
    plex_session.media.machine_identifier = "machine-abc"
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/createPlaylist.view?name=Road+Trip&songId=1&songId=2")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    method, url, params = calls[0]
    assert method == "POST"
    assert url.endswith("/playlists")
    assert params["title"] == "Road Trip"
    assert params["uri"] == (
        "server://machine-abc/com.plexapp.plugins.library/library/metadata/1,2"
    )


def test_create_playlist_requires_at_least_one_song(client, plex_session):
    r = client.get("/rest/createPlaylist.view?name=Empty")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_create_playlist_requires_machine_identifier(client, plex_session, monkeypatch):
    plex_session.media.machine_identifier = ""
    fake_client, _calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/createPlaylist.view?name=X&songId=1")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "failed"
    assert "identifier" in body["error"]["message"]


def test_update_playlist_adds_songs(client, plex_session, monkeypatch):
    plex_session.media.machine_identifier = "machine-abc"
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/updatePlaylist.view?playlistId=5001&songIdToAdd=1")
    assert r.status_code == 200
    method, url, params = calls[0]
    assert method == "PUT"
    assert url.endswith("/playlists/5001/items")
    assert "metadata/1" in params["uri"]


def test_update_playlist_removes_by_index(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client(
        {
            "/playlists/5001/items": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "9001", "playlistItemID": 111},
                        {"ratingKey": "9002", "playlistItemID": 112},
                    ]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/updatePlaylist.view?playlistId=5001&songIndexToRemove=1")
    assert r.status_code == 200
    delete_calls = [c for c in calls if c[0] == "DELETE"]
    assert len(delete_calls) == 1
    assert delete_calls[0][1].endswith("/playlists/5001/items/112")


def test_update_playlist_removes_several_indexes_at_once(client, plex_session, monkeypatch):
    """Removing a multi-song selection. Plex has no bulk delete, so this is
    one DELETE per entry — but every position is resolved to its entry id
    from a single listing first, so the deletes can't shift each other.
    """
    fake_client, calls = _fake_px_client(
        {
            "/playlists/5001/items": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "9001", "playlistItemID": 111},
                        {"ratingKey": "9002", "playlistItemID": 112},
                        {"ratingKey": "9003", "playlistItemID": 113},
                        {"ratingKey": "9004", "playlistItemID": 114},
                    ]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get(
        "/rest/updatePlaylist.view?playlistId=5001"
        "&songIndexToRemove=3&songIndexToRemove=1&songIndexToRemove=0"
    )
    assert r.status_code == 200
    delete_calls = [c for c in calls if c[0] == "DELETE"]
    assert len(delete_calls) == 3
    assert [c[1].rsplit("/", 1)[-1] for c in delete_calls] == ["114", "112", "111"]
    # The listing is read once, before any of them — re-reading between
    # deletes would resolve later positions against an already-shortened
    # playlist.
    assert calls.index(delete_calls[0]) == 1


def test_update_playlist_ignores_positions_the_playlist_does_not_have(
    client, plex_session, monkeypatch
):
    """A stale index drops out rather than raising or hitting another
    entry — see the Jellyfin bridge's identical case."""
    fake_client, calls = _fake_px_client(
        {
            "/playlists/5001/items": {
                "MediaContainer": {"Metadata": [{"ratingKey": "9001", "playlistItemID": 111}]}
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get(
        "/rest/updatePlaylist.view?playlistId=5001&songIndexToRemove=7&songIndexToRemove=0"
    )
    assert r.status_code == 200
    delete_calls = [c for c in calls if c[0] == "DELETE"]
    assert len(delete_calls) == 1
    assert delete_calls[0][1].endswith("/playlists/5001/items/111")


def test_update_playlist_renames(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/updatePlaylist.view?playlistId=5001&name=New+Name")
    assert r.status_code == 200
    method, url, params = calls[0]
    assert method == "PUT"
    assert url.endswith("/playlists/5001")
    assert params["title"] == "New Name"


def test_update_playlist_requires_some_change(client, plex_session):
    r = client.get("/rest/updatePlaylist.view?playlistId=5001")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_delete_playlist(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/deletePlaylist.view?id=5001")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    assert calls[0] == ("DELETE", "http://plex:32400/playlists/5001", {})


def test_unhandled_path_returns_not_supported_envelope(client, plex_session):
    r = client.get("/rest/getNowPlaying.view")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "failed"
    assert "not supported on Plex yet" in body["error"]["message"]


def test_stream_view_streams_binary(client, plex_session, monkeypatch):
    monkeypatch.setattr(
        plex_session.media,
        "get_stream_url",
        lambda track_id: "http://plex:32400/library/parts/999/file.mp3?X-Plex-Token=tok",
    )
    mock_client, captured = _mock_binary_httpx_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: mock_client)

    r = client.get("/rest/stream.view?id=9001")
    assert r.status_code == 200
    assert r.content == b"abc"
    assert captured["url"] == "http://plex:32400/library/parts/999/file.mp3?X-Plex-Token=tok"


def test_stream_view_requires_id(client, plex_session):
    r = client.get("/rest/stream.view")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


# ── Binary passthrough (getCoverArt.view) ────────────────────────────────────


def _mock_binary_httpx_client(extra_response_headers: dict | None = None):
    captured: dict = {}
    fake_response = MagicMock()
    fake_response.status_code = 200
    fake_response.headers = {"content-type": "image/jpeg", **(extra_response_headers or {})}

    async def aiter_bytes():
        yield b"abc"

    fake_response.aiter_bytes = aiter_bytes
    fake_response.aclose = AsyncMock()

    mock_client = MagicMock()

    def build_request(method, url, headers=None):
        captured["method"] = method
        captured["url"] = url
        captured["headers"] = headers
        return MagicMock()

    mock_client.build_request = build_request
    mock_client.send = AsyncMock(return_value=fake_response)
    return mock_client, captured


def test_binary_passthrough_drops_plexs_date_header(client, plex_session, monkeypatch):
    """Same reason as routes/proxy.py's own: uvicorn writes a Date, and a
    forwarded one makes it two."""
    upstream_date = "Mon, 01 Jan 1990 00:00:00 GMT"
    mock_client, _ = _mock_binary_httpx_client({"date": upstream_date})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: mock_client)

    r = client.get("/rest/getCoverArt.view?id=2001")

    assert r.status_code == 200
    assert r.headers.get("date") != upstream_date


def test_get_cover_art_streams_binary(client, plex_session, monkeypatch):
    mock_client, captured = _mock_binary_httpx_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: mock_client)

    r = client.get("/rest/getCoverArt.view?id=2001")
    assert r.status_code == 200
    assert r.content == b"abc"
    assert "/library/metadata/2001/thumb" in captured["url"]


def test_get_cover_art_requires_id(client, plex_session):
    r = client.get("/rest/getCoverArt.view")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_get_cover_art_fails_cleanly_when_no_art_url_is_available(
    client, plex_session, monkeypatch
):
    monkeypatch.setattr(plex_session.media, "get_cover_art_url", lambda *a, **k: None)

    r = client.get("/rest/getCoverArt.view?id=2001")

    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_stream_view_forwards_range_header(client, plex_session, monkeypatch):
    monkeypatch.setattr(
        plex_session.media, "get_stream_url", lambda track_id: "http://plex/file.mp3"
    )
    mock_client, captured = _mock_binary_httpx_client()
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: mock_client)

    r = client.get("/rest/stream.view?id=9001", headers={"Range": "bytes=0-100"})

    assert r.status_code == 200
    assert captured["headers"]["Range"] == "bytes=0-100"


def test_binary_handler_exception_returns_failed_envelope_not_500(
    client, plex_session, monkeypatch
):
    """Same guard as for Jellyfin — a Plex connectivity
    blip mid cover-art-load or mid-stream must degrade like every other
    endpoint here instead of surfacing as a raw 500."""

    async def broken_stream_binary(*args, **kwargs):
        raise RuntimeError("connection reset")

    monkeypatch.setattr(bridge, "stream_binary", broken_stream_binary)

    r = client.get("/rest/getCoverArt.view?id=2001")

    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_create_playlist_with_id_reorders_by_moving_after_another_entry(
    client, plex_session, monkeypatch
):
    """The Plex half of the same "replace the song list" call the Jellyfin
    bridge implements — Plex places an entry by naming the one it should
    follow rather than by index."""
    fake_client, calls = _fake_px_client(
        {
            "/playlists/5001/items": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "1", "playlistItemID": 11},
                        {"ratingKey": "2", "playlistItemID": 12},
                        {"ratingKey": "3", "playlistItemID": 13},
                    ]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    # Track 1 dragged to the end.
    r = client.get("/rest/createPlaylist.view?playlistId=5001&songId=2&songId=3&songId=1")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"

    assert not [c for c in calls if c[0] == "DELETE"]
    moves = [c for c in calls if c[0] == "PUT"]
    assert len(moves) == 1
    _method, url, params = moves[0]
    assert url.endswith("/playlists/5001/items/11/move")
    assert params == {"after": "13"}


def test_create_playlist_with_id_moving_to_the_front_sends_no_anchor(
    client, plex_session, monkeypatch
):
    # Plex's own way of saying "first": no `after` at all. Sending one
    # would put the track second instead.
    fake_client, calls = _fake_px_client(
        {
            "/playlists/5001/items": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "1", "playlistItemID": 11},
                        {"ratingKey": "2", "playlistItemID": 12},
                    ]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/createPlaylist.view?playlistId=5001&songId=2&songId=1")
    assert r.status_code == 200
    move = next(c for c in calls if c[0] == "PUT")
    assert move[1].endswith("/playlists/5001/items/12/move")
    assert move[2] == {}


def test_create_playlist_with_id_removes_one_entry_at_a_time(client, plex_session, monkeypatch):
    # Unlike Jellyfin, Plex has no bulk delete — one request per dropped
    # entry.
    fake_client, calls = _fake_px_client(
        {
            "/playlists/5001/items": {
                "MediaContainer": {
                    "Metadata": [
                        {"ratingKey": "1", "playlistItemID": 11},
                        {"ratingKey": "2", "playlistItemID": 12},
                        {"ratingKey": "3", "playlistItemID": 13},
                    ]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/createPlaylist.view?playlistId=5001&songId=2")
    assert r.status_code == 200
    deleted = [c[1] for c in calls if c[0] == "DELETE"]
    assert len(deleted) == 2
    assert deleted[0].endswith("/playlists/5001/items/11")
    assert deleted[1].endswith("/playlists/5001/items/13")


# The shape of a real Plex lyric stream, taken verbatim from a live server
# (2026-08-27): lines already timed in milliseconds, each split into spans
# that Plex uses for per-word timing.
_LYRIC_STREAM = {
    "MediaContainer": {
        "size": 1,
        "Lyrics": [
            {
                "provider": "com.plexapp.agents.localmedia",
                "timed": True,
                "Line": [
                    {
                        "startOffset": 13000,
                        "endOffset": 16310,
                        "Span": [{"text": "Common love isn't for us", "startOffset": 13000}],
                    },
                    {
                        "startOffset": 16310,
                        "Span": [{"text": "We created something "}, {"text": "phenomenal"}],
                    },
                ],
            }
        ],
    }
}


def _track_with_lyric_stream(stream_key: str = "/library/streams/21182") -> dict:
    return {
        "MediaContainer": {
            "Metadata": [
                {
                    "ratingKey": "2978",
                    "Media": [
                        {
                            "Part": [
                                {
                                    "Stream": [
                                        {"id": 1744, "streamType": 2, "codec": "mp3"},
                                        {"id": 21182, "streamType": 4, "key": stream_key},
                                    ]
                                }
                            ]
                        }
                    ],
                }
            ]
        }
    }


def test_get_lyrics_reads_the_tracks_own_lyric_stream(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {
            "/library/metadata/2978": _track_with_lyric_stream(),
            "/library/streams/21182": _LYRIC_STREAM,
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getLyricsBySongId.view?id=2978")
    assert r.status_code == 200
    lyrics = r.json()["subsonic-response"]["lyricsList"]["structuredLyrics"]
    assert lyrics[0]["synced"] is True
    # Plex times lines in milliseconds already, and a line's spans join back
    # into the one string per line the Subsonic extension expects.
    assert lyrics[0]["line"] == [
        {"start": 13000, "value": "Common love isn't for us"},
        {"start": 16310, "value": "We created something phenomenal"},
    ]


def test_get_lyrics_is_empty_for_a_track_without_a_lyric_stream(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {
            "/library/metadata/21929": {
                "MediaContainer": {
                    "Metadata": [{"Media": [{"Part": [{"Stream": [{"id": 1, "streamType": 2}]}]}]}]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getLyricsBySongId.view?id=21929")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "ok"
    assert body["lyricsList"] == {}


def test_get_lyrics_survives_a_stream_whose_file_is_gone(client, plex_session, monkeypatch):
    """Deleting the .lrc leaves the stream listed on the track, serving
    nothing, until Plex re-examines it (seen live 2026-08-27). That must
    read as "no lyrics", not as a failure."""
    fake_client, _calls = _fake_px_client(
        {
            "/library/metadata/2978": _track_with_lyric_stream(),
            "/library/streams/21182": {"MediaContainer": {"size": 0}},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getLyricsBySongId.view?id=2978")
    assert r.json()["subsonic-response"]["lyricsList"] == {}


def test_get_lyrics_marks_untimed_lyrics_as_unsynced(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {
            "/library/metadata/2978": _track_with_lyric_stream(),
            "/library/streams/21182": {
                "MediaContainer": {
                    "Lyrics": [{"timed": False, "Line": [{"Span": [{"text": "Just words"}]}]}]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    lyrics = client.get("/rest/getLyricsBySongId.view?id=2978").json()["subsonic-response"][
        "lyricsList"
    ]["structuredLyrics"]
    assert lyrics[0]["synced"] is False
    # No start key at all rather than a made-up 0.
    assert lyrics[0]["line"] == [{"value": "Just words"}]


def test_get_user_reads_admin_from_what_the_server_allows(client, plex_session, monkeypatch):
    """Plex has no role to read: a server has exactly one owner and
    everyone else is a shared user. What separates them is what the server
    lets them call, so asking for its own settings *is* the test."""
    fake_client, calls = _fake_px_client({"/:/prefs": {"MediaContainer": {"Setting": []}}})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getUser.view?username=thomas")
    # The owner downloads from their own server, asked no further.
    assert r.json()["subsonic-response"]["user"] == {
        "username": "thomas",
        "adminRole": True,
        "downloadRole": True,
    }
    assert [c[1] for c in calls] == [calls[0][1]] and calls[0][1].endswith("/:/prefs")


def test_machine_identifier_is_asked_of_the_server(plex_session, monkeypatch):
    fake_client, calls = _fake_px_client(
        {"/identity": {"MediaContainer": {"machineIdentifier": "machine-abc"}}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    assert asyncio.run(plex_bridge.machine_identifier(plex_session.media)) == "machine-abc"
    assert calls[0][1].endswith("/identity")


def test_get_user_treats_a_refused_settings_call_as_not_admin(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client()
    original = fake_client.request

    async def forbidden(method, url, headers=None, params=None):
        response = await original(method, url, headers=headers, params=params)
        if url.endswith("/:/prefs"):
            request = httpx.Request(method, url)
            response.raise_for_status = MagicMock(
                side_effect=httpx.HTTPStatusError(
                    "403", request=request, response=httpx.Response(403, request=request)
                )
            )
        return response

    fake_client.request = forbidden
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getUser.view?username=shared")
    # A clean answer, not an error: the frontend uses this to decide whether
    # to offer a rescan at all.
    user = r.json()["subsonic-response"]["user"]
    assert user["adminRole"] is False
    # Downloads only where the owner allowed them (allowSync); not said here.
    assert user["downloadRole"] is False


@pytest.mark.parametrize("allow_sync", [True, 1, "1"])
def test_a_shared_user_downloads_where_the_owner_allows_it(
    client, plex_session, monkeypatch, allow_sync
):
    fake_client, _calls = _fake_px_client({"/": {"MediaContainer": {"allowSync": allow_sync}}})
    original = fake_client.request

    async def forbidden(method, url, headers=None, params=None):
        response = await original(method, url, headers=headers, params=params)
        if url.endswith("/:/prefs"):
            request = httpx.Request(method, url)
            response.raise_for_status = MagicMock(
                side_effect=httpx.HTTPStatusError(
                    "403", request=request, response=httpx.Response(403, request=request)
                )
            )
        return response

    fake_client.request = forbidden
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    user = client.get("/rest/getUser.view?username=shared").json()["subsonic-response"]["user"]
    assert (user["adminRole"], user["downloadRole"]) == (False, True)


def test_start_scan_refreshes_the_music_section_only(client, plex_session, monkeypatch):
    """Everything else in a Plex library (films, series) is none of
    Beacon's business."""
    fake_client, calls = _fake_px_client(
        {"/library/sections": {"MediaContainer": {"Directory": [{"key": "5", "type": "artist"}]}}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/startScan.view")
    assert r.json()["subsonic-response"]["scanStatus"] == {"scanning": True}
    assert any(c[1].endswith("/library/sections/5/refresh") for c in calls)


_TWO_SECTIONS = {
    "MediaContainer": {
        "Directory": [{"key": "5", "type": "artist"}, {"key": "9", "type": "artist"}]
    }
}


def test_start_scan_of_one_library_leaves_the_others_alone(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client({"/library/sections": _TWO_SECTIONS})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/startScan.view", params={"target": "9:"})

    refreshes = [c[1] for c in calls if c[1].endswith("/refresh")]
    assert [r.rsplit("/sections/", 1)[1] for r in refreshes] == ["9/refresh"]


def test_start_scan_of_an_unknown_library_scans_nothing(client, plex_session, monkeypatch):
    fake_client, calls = _fake_px_client({"/library/sections": _TWO_SECTIONS})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    body = client.get("/rest/startScan.view", params={"target": "3:"}).json()
    assert body["subsonic-response"]["error"]["code"] == 70
    assert not [c for c in calls if c[1].endswith("/refresh")]


_MUSIC_SECTION = {"MediaContainer": {"Directory": [{"key": "5", "type": "artist"}]}}


def test_scan_status_reports_a_running_section_scan(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {
            "/library/sections": _MUSIC_SECTION,
            "/activities": {
                "MediaContainer": {
                    "Activity": [
                        {"type": "library.update.item.metadata", "progress": -1},
                        {
                            "type": "library.update.section",
                            "progress": 42,
                            "Context": {"librarySectionID": "5"},
                        },
                    ]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    status = client.get("/rest/getScanStatus.view").json()["subsonic-response"]["scanStatus"]
    assert status == {"scanning": True, "progress": 42}


def test_scan_status_omits_a_progress_plex_cannot_state(client, plex_session, monkeypatch):
    # -1 is Plex's own "no idea how far along this is".
    fake_client, _calls = _fake_px_client(
        {
            "/library/sections": _MUSIC_SECTION,
            "/activities": {
                "MediaContainer": {"Activity": [{"type": "library.update.section", "progress": -1}]}
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    status = client.get("/rest/getScanStatus.view").json()["subsonic-response"]["scanStatus"]
    assert status == {"scanning": True}


def test_scan_status_ignores_a_scan_of_another_library(client, plex_session, monkeypatch):
    """A film library being scanned is not this scan — Beacon would
    otherwise report a scan it never started and poll until that one ends."""
    fake_client, _calls = _fake_px_client(
        {
            "/library/sections": _MUSIC_SECTION,
            "/activities": {
                "MediaContainer": {
                    "Activity": [
                        {
                            "type": "library.update.section",
                            "progress": 10,
                            "Context": {"librarySectionID": "9"},
                        }
                    ]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    status = client.get("/rest/getScanStatus.view").json()["subsonic-response"]["scanStatus"]
    assert status == {"scanning": False}


def test_scan_status_reports_an_idle_server_as_finished(client, plex_session, monkeypatch):
    fake_client, _calls = _fake_px_client(
        {"/library/sections": _MUSIC_SECTION, "/activities": {"MediaContainer": {}}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    status = client.get("/rest/getScanStatus.view").json()["subsonic-response"]["scanStatus"]
    assert status == {"scanning": False}


def test_map_song_detail_carries_what_the_track_info_sheet_needs():
    """The single-track lookup answers with everything Plex holds, in
    OpenSubsonic's own field names — see _map_song_detail()."""
    item = {
        "ratingKey": 1,
        "title": "Song",
        "grandparentTitle": "A",
        "grandparentRatingKey": 9,
        "originalTitle": "A feat. B",
        "titleSort": "song",
        "addedAt": 1700000000,
        "lastViewedAt": 1700003600,
        "Genre": [{"tag": "Rock"}, {"tag": "Pop"}],
        "Mood": [{"tag": "Chill"}],
        "Guid": [{"id": "imdb://nope"}, {"id": "mbid://mb-1"}],
        "Media": [
            {
                "audioChannels": 2,
                "Part": [
                    {
                        "file": "/music/song.flac",
                        "size": 12345,
                        "Stream": [
                            # streamType 1 is video (embedded artwork);
                            # the audio one is picked out by type.
                            {"streamType": 1, "bitDepth": 8},
                            {"streamType": 2, "bitDepth": 24, "samplingRate": 96000},
                        ],
                    }
                ],
            }
        ],
    }

    song = plex_bridge._map_song_detail(item)

    assert song["path"] == "/music/song.flac"
    assert song["size"] == 12345
    assert song["bitDepth"] == 24
    assert song["samplingRate"] == 96000
    assert song["channelCount"] == 2
    # Plex counts in Unix seconds; the frontend reads ISO 8601.
    assert song["created"] == "2023-11-14T22:13:20+00:00"
    assert song["played"] == "2023-11-14T23:13:20+00:00"
    assert song["sortName"] == "song"
    assert song["musicBrainzId"] == "mb-1"
    assert song["genres"] == [{"name": "Rock"}, {"name": "Pop"}]
    assert song["moods"] == ["Chill"]
    assert song["displayArtist"] == "A feat. B"
    assert song["displayAlbumArtist"] == "A"
    assert song["albumArtists"] == [{"id": "9", "name": "A"}]
    # Everything a row already needed is still there.
    assert song["title"] == "Song"


def test_map_song_detail_falls_back_to_the_album_artist_for_the_display_name():
    """originalTitle is only set where a track's own artist differs from the
    album's — most tracks leave it out."""
    item = {"ratingKey": 1, "title": "Song", "grandparentTitle": "A"}

    assert plex_bridge._map_song_detail(item)["displayArtist"] == "A"


def test_map_song_detail_omits_what_the_server_did_not_report():
    song = plex_bridge._map_song_detail({"ratingKey": 1, "title": "Song"})

    for field in (
        "path",
        "size",
        "bitDepth",
        "samplingRate",
        "channelCount",
        "created",
        "played",
        "sortName",
        "musicBrainzId",
        "moods",
        "albumArtists",
    ):
        assert field not in song


def test_song_lists_stay_free_of_the_detail_fields():
    """The line between the two mappings: a listed track carries what a
    column can show and costs nothing extra to send, and stops there. The
    path and the audio stream's own figures are a lot of bytes on every
    entry of a 20000-track response for fields only the track-info sheet
    reads."""
    item = {
        "ratingKey": 1,
        "title": "Song",
        "addedAt": 1700000000,
        "lastViewedAt": 1700003600,
        "Media": [
            {
                "audioChannels": 2,
                "Part": [{"file": "/music/song.flac", "size": 1}],
            }
        ],
    }

    song = plex_bridge._map_song(item)

    assert song["size"] == 1
    assert song["created"] == "2023-11-14T22:13:20+00:00"
    assert song["played"] == "2023-11-14T23:13:20+00:00"
    for field in ("path", "bitDepth", "samplingRate", "channelCount"):
        assert field not in song


def test_song_lists_omit_the_column_fields_the_server_did_not_report():
    """A track Plex has never played, and one whose Part it did not send:
    the columns behind them stay absent rather than arriving as a zero or an
    epoch date."""
    song = plex_bridge._map_song({"ratingKey": 1, "title": "Song"})

    for field in ("size", "created", "played"):
        assert field not in song


def test_stream_view_forwards_the_files_length(client, plex_session, monkeypatch):
    """Safari plays a media response through only when it knows its length -
    see docs/investigations/phone-and-browser/safari-transcode-jumps-to-start.md."""
    monkeypatch.setattr(
        plex_session.media,
        "get_stream_url",
        lambda track_id: "http://plex:32400/library/parts/999/file.mp3?X-Plex-Token=tok",
    )
    fake_client, _ = _mock_binary_httpx_client({"content-length": "3"})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/stream.view?id=9001")

    assert r.headers["content-length"] == "3"


def test_stream_view_drops_the_length_of_a_compressed_body(client, plex_session, monkeypatch):
    """httpx hands the body over decompressed, so the upstream length no
    longer matches it."""
    monkeypatch.setattr(
        plex_session.media,
        "get_stream_url",
        lambda track_id: "http://plex:32400/library/parts/999/file.mp3?X-Plex-Token=tok",
    )
    fake_client, _ = _mock_binary_httpx_client({"content-length": "2", "content-encoding": "gzip"})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/stream.view?id=9001")

    assert r.headers.get("content-length") != "2"
    assert r.content == b"abc"


def test_cover_art_never_forwards_a_length(client, plex_session, monkeypatch):
    """The reason content-length is skipped at all: an image endpoint whose
    length and body disagreed crashed the response (see bridge.py's SKIP_RESP_HEADERS)."""
    fake_client, _ = _mock_binary_httpx_client({"content-length": "999"})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getCoverArt.view?id=2001")

    assert r.headers.get("content-length") != "999"


# ── Several music sections (musicFolderId) ───────────────────────────────────
# Navidrome is the reference: no musicFolderId means every library the user
# may see, several mean their union, and one the user cannot see fails the
# whole request with error 70.


def _library_px_client(sections: dict[str, dict[str, list[dict]]], *, report_total=True):
    """A Plex server holding `sections` ({key: {type: items in Plex's own
    order}}) that pages its /all listings the way Plex does, and reports
    each listing's totalSize unless told not to."""
    calls: list[tuple] = []

    async def fake_request(method, url, headers=None, params=None):
        params = params or {}
        calls.append((method, url, params))
        path = url.removeprefix("http://plex:32400")
        payload: dict = {}
        if path == "/library/sections":
            directory = [{"key": "1", "title": "Films", "type": "movie"}] + [
                {"key": key, "title": f"Library {key}", "type": "artist"} for key in sections
            ]
            payload = {"MediaContainer": {"Directory": directory}}
        elif path.startswith("/library/sections/") and path.endswith("/all"):
            items = sections[path.split("/")[3]].get(params.get("type"), [])
            start = int(params.get("X-Plex-Container-Start", 0))
            size = params.get("X-Plex-Container-Size")
            container = {"Metadata": items[start : start + int(size)] if size else items[start:]}
            if report_total:
                container["totalSize"] = len(items)
            payload = {"MediaContainer": container}
        response = MagicMock()
        response.raise_for_status = MagicMock()
        response.content = b"1"
        response.json = MagicMock(return_value=payload)
        return response

    mock_client = MagicMock()
    mock_client.request = fake_request
    return mock_client, calls


def _items(prefix: str, *titles: str, **fields) -> list[dict]:
    return [
        {"ratingKey": f"{prefix}{n}", "title": title, "duration": 0, **fields}
        for n, title in enumerate(titles)
    ]


def _listings(calls) -> list[tuple]:
    return [c for c in calls if c[1].endswith("/all")]


def _listed_sections(calls) -> list[str]:
    return [c[1].split("/")[-2] for c in _listings(calls)]


def _ok(r) -> dict:
    body = r.json()["subsonic-response"]
    assert body["status"] == "ok", body
    return body


def test_get_music_folders_lists_the_music_sections_only(client, plex_session, monkeypatch):
    fake_client, _ = _fake_px_client(
        {
            "/library/sections": {
                "MediaContainer": {
                    "Directory": [
                        {"key": 1, "title": "Films", "type": "movie"},
                        {"key": 5, "title": "Music", "type": "artist"},
                        {"key": 7, "title": "Series", "type": "show"},
                        {"key": 9, "title": "Live", "type": "artist"},
                    ]
                }
            }
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    folders = _ok(client.get("/rest/getMusicFolders.view"))["musicFolders"]["musicFolder"]

    assert folders == [{"id": "5", "name": "Music"}, {"id": "9", "name": "Live"}]


def test_get_album_list2_covers_a_second_music_section(client, plex_session, monkeypatch):
    """Only the first music section used to be seen at all."""
    fake_client, _ = _library_px_client(
        {"5": {"9": _items("a", "Alpha")}, "7": {"9": _items("b", "Beta")}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    albums = _ok(client.get("/rest/getAlbumList2.view"))["albumList2"]["album"]

    assert [album["name"] for album in albums] == ["Alpha", "Beta"]


def test_get_album_list2_with_one_folder_asks_only_that_section_for_the_page(
    client, plex_session, monkeypatch
):
    fake_client, calls = _library_px_client(
        {"5": {"9": _items("a", "Alpha", "Gamma")}, "7": {"9": _items("b", "Beta", "Delta")}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getAlbumList2.view?musicFolderId=7&offset=1&size=1")

    assert [album["name"] for album in _ok(r)["albumList2"]["album"]] == ["Delta"]
    [listing] = _listings(calls)
    assert listing[1].endswith("/library/sections/7/all")
    assert listing[2]["X-Plex-Container-Start"] == "1"
    assert listing[2]["X-Plex-Container-Size"] == "1"


def test_get_album_list2_merges_a_page_across_sections_by_name(client, plex_session, monkeypatch):
    fake_client, calls = _library_px_client(
        {
            "5": {"9": _items("a", "Alpha", "Charlie", "Echo")},
            "7": {"9": _items("b", "bravo", "Delta", "Foxtrot")},
            "8": {"9": _items("c", "Able")},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getAlbumList2.view?musicFolderId=5&musicFolderId=7&offset=2&size=3")

    # Lower case "bravo" still sorts second, as it does in Plex's own sort.
    assert [album["name"] for album in _ok(r)["albumList2"]["album"]] == [
        "Charlie",
        "Delta",
        "Echo",
    ]
    assert sorted(_listed_sections(calls)) == ["5", "7"]
    assert {c[2]["X-Plex-Container-Start"] for c in _listings(calls)} == {"0"}
    assert {c[2]["X-Plex-Container-Size"] for c in _listings(calls)} == {"5"}


# Plex's own order can disagree with the merge's key: section 5 lists
# "Zebra" before "Apple", which the key puts first.
_OWN_ORDER = {
    "5": {"9": _items("a", "Zebra", "Apple", "Mango"), "10": _items("s", "Zulu", "Alpha")},
    "7": {"9": _items("b", "Kiwi", "Lime"), "10": _items("t", "Kilo", "Lima")},
}


def test_paging_the_album_list_across_sections_loses_nothing(client, plex_session, monkeypatch):
    """Paged through one album at a time, every album turns up once - the
    whole catalogue loads this way. A merge that re-sorted the union by a
    key of its own moved the page boundaries whenever Plex's order differed
    from that key, and on a live two-library server lost 146 albums."""
    fake_client, _ = _library_px_client(_OWN_ORDER)
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    seen = []
    for offset in range(5):
        r = client.get(f"/rest/getAlbumList2.view?type=alphabeticalByName&size=1&offset={offset}")
        seen += [album["id"] for album in _ok(r)["albumList2"]["album"]]

    assert sorted(seen) == ["a0", "a1", "a2", "b0", "b1"]


def test_paging_a_search_across_sections_loses_nothing(client, plex_session, monkeypatch):
    fake_client, _ = _library_px_client(_OWN_ORDER)
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    seen = []
    for offset in range(4):
        r = client.get(
            f"/rest/search3.view?query=o&songCount=1&songOffset={offset}&albumCount=0&artistCount=0"
        )
        seen += [song["id"] for song in _ok(r)["searchResult3"]["song"]]

    assert sorted(seen) == ["s0", "s1", "t0", "t1"]


def test_paging_across_sections_asks_each_only_for_what_it_has_not_sent(
    client, plex_session, monkeypatch
):
    """Read from the top for every page, a catalogue loaded page by page
    cost the square of its length: 31 s instead of 3 s live."""
    fake_client, calls = _library_px_client(_OWN_ORDER)
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    for offset in range(0, 6, 2):
        client.get(f"/rest/getAlbumList2.view?type=alphabeticalByName&size=2&offset={offset}")

    asked = sorted(
        (c[1].split("/")[-2], c[2]["X-Plex-Container-Start"], c[2]["X-Plex-Container-Size"])
        for c in _listings(calls)
    )
    # Each section is asked for its next albums only, and not at all once
    # it has run out - the third page is made from what is already there.
    assert asked == [("5", "0", "2"), ("5", "2", "2"), ("7", "0", "2"), ("7", "2", "2")]


def test_get_album_list2_merges_newest_first_across_sections(client, plex_session, monkeypatch):
    fake_client, calls = _library_px_client(
        {
            "5": {"9": _items("a", "Old", addedAt=100)},
            "7": {"9": _items("b", "New", addedAt=300)},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getAlbumList2.view?type=newest")

    assert [album["name"] for album in _ok(r)["albumList2"]["album"]] == ["New", "Old"]
    assert {c[2]["sort"] for c in _listings(calls)} == {"addedAt:desc"}


def test_get_album_list2_random_samples_every_section(client, plex_session, monkeypatch):
    fake_client, calls = _library_px_client(
        {"5": {"9": _items("a", "A1", "A2", "A3")}, "7": {"9": _items("b", "B1", "B2", "B3")}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getAlbumList2.view?type=random&size=3&offset=30")

    albums = _ok(r)["albumList2"]["album"]
    assert len(albums) == 3
    assert {album["name"] for album in albums} <= {"A1", "A2", "A3", "B1", "B2", "B3"}
    assert sorted(_listed_sections(calls)) == ["5", "7"]
    assert {c[2]["X-Plex-Container-Size"] for c in _listings(calls)} == {"3"}


@pytest.mark.parametrize(
    "path",
    ["getAlbumList2.view?", "getArtists.view?", "search3.view?query=x&", "getStarred2.view?"],
)
def test_an_unknown_folder_fails_the_whole_request(client, plex_session, monkeypatch, path):
    fake_client, calls = _library_px_client({"5": {}, "7": {}})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    # A known id next to it does not rescue the request, as on Navidrome.
    # "1" is a section, just not a music one.
    r = client.get(f"/rest/{path}musicFolderId=5&musicFolderId=1")

    body = r.json()["subsonic-response"]
    assert body["status"] == "failed"
    assert body["error"]["code"] == 70
    assert body["error"]["message"] == "Library 1 not found or not accessible"
    assert _listings(calls) == []


def test_get_artists_joins_sections_and_counts_their_albums(client, plex_session, monkeypatch):
    fake_client, _ = _library_px_client(
        {
            "5": {
                "8": _items("a", "Air", "Zappa"),
                "9": [{"ratingKey": "x1", "title": "Moon Safari", "parentRatingKey": "a0"}],
            },
            "7": {
                "8": _items("b", "Abba", "Beatles"),
                "9": [
                    {"ratingKey": "y1", "title": "Help!", "parentRatingKey": "b1"},
                    {"ratingKey": "y2", "title": "Abbey Road", "parentRatingKey": "b1"},
                ],
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    index = _ok(client.get("/rest/getArtists.view"))["artists"]["index"]

    artists = {a["name"]: a for entry in index for a in entry["artist"]}
    assert [entry["name"] for entry in index] == ["A", "B", "Z"]
    assert [a["name"] for a in index[0]["artist"]] == ["Abba", "Air"]
    assert artists["Beatles"]["albumCount"] == 2
    assert artists["Air"]["albumCount"] == 1


@pytest.mark.parametrize(
    ("query", "names"),
    [
        ("musicFolderId=7", {"Beatles"}),
        ("musicFolderId=5&musicFolderId=7", {"Abba", "Beatles"}),
        ("", {"Abba", "Beatles", "Cream"}),
    ],
)
def test_get_artists_follows_the_folder_selection(client, plex_session, monkeypatch, query, names):
    fake_client, _ = _library_px_client(
        {
            "5": {"8": _items("a", "Abba")},
            "7": {"8": _items("b", "Beatles")},
            "8": {"8": _items("c", "Cream")},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    index = _ok(client.get(f"/rest/getArtists.view?{query}"))["artists"]["index"]

    assert {a["name"] for entry in index for a in entry["artist"]} == names


def test_a_folder_named_twice_is_read_once(client, plex_session, monkeypatch):
    fake_client, calls = _library_px_client({"5": {"8": _items("a", "Abba")}, "7": {}})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getArtists.view?musicFolderId=5&musicFolderId=5")

    assert [a["id"] for entry in _ok(r)["artists"]["index"] for a in entry["artist"]] == ["a0"]
    assert _listed_sections(calls) == ["5", "5"]  # artists, then albums


def test_search3_merges_matches_from_every_section_by_title(client, plex_session, monkeypatch):
    """Otherwise a first library with a page's worth of matches would hide
    every match in the second."""
    fake_client, calls = _library_px_client(
        {
            "5": {"10": _items("a", "Hello", "Help", "Helter Skelter")},
            "7": {"10": _items("b", "Hell's Bells", "Hey Jude")},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get(
        "/rest/search3.view?query=he&songCount=3&songOffset=1&albumCount=0&artistCount=0"
    )

    songs = _ok(r)["searchResult3"]["song"]
    assert [song["title"] for song in songs] == ["Hello", "Help", "Helter Skelter"]
    listings = [c[2] for c in _listings(calls)]
    assert {p["title"] for p in listings} == {"he"}
    assert {p["sort"] for p in listings} == {"titleSort"}
    assert {p["X-Plex-Container-Size"] for p in listings} == {"4"}


@pytest.mark.parametrize("report_total", [True, False])
@pytest.mark.parametrize(
    ("offset", "count", "expected"),
    [
        (0, 2, ["a0", "a1"]),
        (2, 3, ["a2", "b0", "b1"]),
        (3, 10, ["b0", "b1", "b2", "c0"]),
        (5, 2, ["b2", "c0"]),
        (7, 2, []),
    ],
)
def test_search3_pages_the_whole_catalog_section_after_section(
    client, plex_session, monkeypatch, report_total, offset, count, expected
):
    """The empty query is the bulk load: every song exactly once over all
    pages, without re-reading everything before each page."""
    fake_client, calls = _library_px_client(
        {
            "5": {"10": _items("a", "s", "s", "s")},
            "6": {"10": []},
            "7": {"10": _items("b", "s", "s", "s")},
            "8": {"10": _items("c", "s")},
        },
        report_total=report_total,
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get(
        f"/rest/search3.view?songCount={count}&songOffset={offset}&albumCount=0&artistCount=0"
    )

    assert [song["id"] for song in _ok(r)["searchResult3"]["song"]] == expected
    if report_total:
        sections = _listed_sections(calls)
        assert len(sections) == len(set(sections))  # each section asked once at most


def test_search3_with_one_folder_keeps_the_single_section_request(
    client, plex_session, monkeypatch
):
    fake_client, calls = _library_px_client(
        {"5": {"9": _items("a", "Alpha")}, "7": {"9": _items("b", "Beta", "Bravo")}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    r = client.get(
        "/rest/search3.view?musicFolderId=7&songCount=0&albumCount=1&albumOffset=1&artistCount=0"
    )

    assert [album["name"] for album in _ok(r)["searchResult3"]["album"]] == ["Bravo"]
    [listing] = _listings(calls)
    assert listing[1].endswith("/library/sections/7/all")
    assert listing[2]["X-Plex-Container-Start"] == "1"
    assert "sort" not in listing[2]


@pytest.mark.parametrize(
    ("query", "song_ids"),
    [
        ("", ["a0", "b0"]),
        ("musicFolderId=7", ["b0"]),
        ("musicFolderId=7&musicFolderId=5", ["a0", "b0"]),
    ],
)
def test_get_starred2_follows_the_folder_selection(
    client, plex_session, monkeypatch, query, song_ids
):
    fake_client, _ = _library_px_client(
        {
            "5": {"10": _items("a", "Loved", userRating=10)},
            "7": {"10": _items("b", "Loved too", userRating=10)},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    starred = _ok(client.get(f"/rest/getStarred2.view?{query}"))["starred2"]

    assert [song["id"] for song in starred["song"]] == song_ids


def test_start_scan_refreshes_every_music_section(client, plex_session, monkeypatch):
    fake_client, calls = _library_px_client({"5": {}, "7": {}})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/startScan.view")

    refreshed = sorted(c[1].split("/")[-2] for c in calls if c[1].endswith("/refresh"))
    assert refreshed == ["5", "7"]


def test_scan_status_sees_a_scan_of_the_second_music_section(client, plex_session, monkeypatch):
    fake_client, _ = _fake_px_client(
        {
            "/library/sections": {
                "MediaContainer": {
                    "Directory": [
                        {"key": "5", "type": "artist"},
                        {"key": "7", "type": "artist"},
                    ]
                }
            },
            "/activities": {
                "MediaContainer": {
                    "Activity": [
                        {
                            "type": "library.update.section",
                            "progress": 10,
                            "Context": {"librarySectionID": "7"},
                        }
                    ]
                }
            },
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    status = _ok(client.get("/rest/getScanStatus.view"))["scanStatus"]
    assert status == {"scanning": True, "progress": 10}


@pytest.mark.parametrize(
    ("folder", "names"), [(["7"], ["Beta"]), ("7", ["Beta"]), (["5", "7"], ["Alpha", "Beta"])]
)
async def test_call_reads_folders_from_a_plain_dict(plex_session, monkeypatch, folder, names):
    """core/party_library.py's path: no QueryParams, a list for several."""
    fake_client, _ = _library_px_client(
        {"5": {"9": _items("a", "Alpha")}, "7": {"9": _items("b", "Beta")}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    result = await plex_bridge.call(
        "getAlbumList2.view", {"musicFolderId": folder}, plex_session.media
    )

    assert [album["name"] for album in result["albumList2"]["album"]] == names


async def test_call_raises_the_folder_error_with_its_code(plex_session, monkeypatch):
    fake_client, _ = _library_px_client({"5": {}})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    with pytest.raises(bridge.SubsonicError) as failure:
        await plex_bridge.call("getArtists.view", {"musicFolderId": "9"}, plex_session.media)
    assert failure.value.code == 70


async def test_a_library_added_mid_session_is_not_an_unknown_one(plex_session, monkeypatch):
    plex_session.media.music_sections = [("5", "Library 5")]
    fake_client, _ = _library_px_client(
        {"5": {"9": _items("a", "Alpha")}, "7": {"9": _items("b", "Beta")}}
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    result = await plex_bridge.call(
        "getAlbumList2.view", {"musicFolderId": "7"}, plex_session.media
    )

    assert [album["name"] for album in result["albumList2"]["album"]] == ["Beta"]


def test_get_music_folders_reads_the_sections_afresh(client, plex_session, monkeypatch):
    plex_session.media.music_sections = [("5", "Library 5")]
    fake_client, _ = _library_px_client({"5": {}, "7": {}})
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)

    folders = _ok(client.get("/rest/getMusicFolders.view"))["musicFolders"]["musicFolder"]

    assert [folder["id"] for folder in folders] == ["5", "7"]


@pytest.mark.parametrize(
    ("params", "expected"),
    [
        ({}, []),
        ({"musicFolderId": ""}, []),
        ({"musicFolderId": "5"}, ["5"]),
        ({"musicFolderId": 5}, ["5"]),
        ({"musicFolderId": ["5", "7"]}, ["5", "7"]),
    ],
)
def test_folder_ids_from_a_plain_dict(params, expected):
    assert bridge.folder_ids(params) == expected


def test_folder_ids_from_query_params():
    params = QueryParams("musicFolderId=5&musicFolderId=7&size=3")
    assert bridge.folder_ids(params) == ["5", "7"]


@pytest.mark.parametrize(
    "endpoint, running, kept",
    [("startScan", False, False), ("getScanStatus", True, True), ("getScanStatus", False, False)],
)
def test_a_scan_drops_the_kept_listings(client, plex_session, monkeypatch, endpoint, running, kept):
    activity = [{"type": "library.update.section", "progress": 1}] if running else []
    fake_client, _calls = _fake_px_client(
        {
            "/library/sections": _MUSIC_SECTION,
            "/activities": {"MediaContainer": {"Activity": activity}},
        }
    )
    monkeypatch.setattr(plex_bridge, "_get_client", lambda: fake_client)
    monkeypatch.setitem(bridge._prefixes, ("listing",), (time.monotonic(), ["old"], True))

    client.get(f"/rest/{endpoint}.view")

    assert (("listing",) in bridge._prefixes) is kept


def test_a_compilation_track_names_its_own_artist():
    item = {
        "ratingKey": 1,
        "title": "Song",
        "grandparentTitle": "Various Artists",
        "grandparentRatingKey": 9,
    }
    assert plex_bridge._map_song(item)["artistId"] == "9"

    song = plex_bridge._map_song({**item, "originalTitle": "Performer"})
    assert song["artist"] == "Performer"
    # Would link the performer's name to "Various Artists".
    assert "artistId" not in song
