"""Tests for media/jellyfin_bridge.py and routes/proxy.py's dispatch to it."""

import time
from unittest.mock import AsyncMock, MagicMock

import httpx
import pytest

from core import radio_stations
from core.session import DEFAULT_SESSION_ID, SessionState
from core.session import registry as session_registry
from media import JellyfinClient, SubsonicClient, bridge, jellyfin_bridge

ACCOUNT = ("jellyfin", "http://proxy:9180", "alice")


@pytest.fixture
def jellyfin_session(reset_state) -> SessionState:
    """Direct equivalent of conftest.py's default_session, but with a
    JellyfinClient — installed under DEFAULT_SESSION_ID since the `client`
    fixture sends no X-Connect-Session header (see stores/auth.ts's
    SubsonicClient, which never did before this session — see
    services/subsonic/client.ts's sessionId comment)."""
    session = SessionState(DEFAULT_SESSION_ID)
    session.media = JellyfinClient(
        "http://proxy:9180", token="tok", user_id="u1", internal_url="http://jf:8096"
    )
    session.media.account = ACCOUNT
    session.authenticated = True
    session_registry._sessions[DEFAULT_SESSION_ID] = session
    return session


def _fake_jf_client(json_by_path: dict[str, dict] | None = None):
    """Mocks jellyfin_bridge._get_client() so _jf_request() (used by every
    JSON handler via _jf_get()) resolves against a canned {path: json} table
    instead of a real Jellyfin server. Any request not matching the table
    (typically a POST/DELETE mutation, which handlers don't parse a body
    from — see _jf_request's comment) succeeds with an empty body. Returns
    (mock_client, calls) — calls is a list of (method, url, params, json)
    tuples, for asserting what a mutation actually sent. A key may end in
    "?Param=Value" to tell apart two calls to the same path, which the real
    URL can't do: params travel separately."""
    json_by_path = json_by_path or {}
    calls: list[tuple] = []

    async def fake_request(method, url, headers=None, params=None, json=None):
        calls.append((method, url, params, json))
        for path, payload in json_by_path.items():
            base_path, _, condition = path.partition("?")
            name, _, value = condition.partition("=")
            if condition and (params or {}).get(name) != value:
                continue
            if url.endswith(base_path):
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


# ── Field mapping (pure functions, no I/O) ──────────────────────────────────


def test_map_song_basic_fields():
    item = {
        "Id": "song-1",
        "Name": "Track Title",
        "Artists": ["Artist A"],
        "Album": "The Album",
        "AlbumId": "album-1",
        "RunTimeTicks": 200 * 10_000_000,
        "IndexNumber": 3,
        "ParentIndexNumber": 1,
        "ProductionYear": 2020,
        "Genres": ["Rock"],
        "ArtistItems": [{"Id": "artist-1"}],
        "MediaSources": [{"Container": "flac", "Bitrate": 320_000}],
        "UserData": {"PlayCount": 5, "IsFavorite": True},
    }
    song = jellyfin_bridge._map_song(item)
    assert song["id"] == "song-1"
    assert song["title"] == "Track Title"
    assert song["artist"] == "Artist A"
    assert song["album"] == "The Album"
    assert song["albumId"] == "album-1"
    assert song["duration"] == 200
    assert song["track"] == 3
    assert song["discNumber"] == 1
    assert song["year"] == 2020
    assert song["genre"] == "Rock"
    assert song["artistId"] == "artist-1"
    assert song["coverArt"] == "song-1"
    assert song["suffix"] == "flac"
    assert song["bitRate"] == 320
    assert song["playCount"] == 5
    assert song["starred"] == "true"


def test_map_song_carries_the_image_version_on_the_cover_art_id():
    # Replacing the artwork in Jellyfin changes ImageTags.Primary but not
    # the item id, so without this a cover would keep the key every cache in
    # the path is built on and the old picture would go on being served
    # until it expired (see media/base.py's artwork_id).
    item = {"Id": "song-1", "Name": "T", "RunTimeTicks": 0, "ImageTags": {"Primary": "abc123"}}
    assert jellyfin_bridge._map_song(item)["coverArt"] == "song-1_abc123"


def test_map_album_and_artist_carry_the_image_version_too():
    tagged = {"Id": "album-1", "Name": "A", "ImageTags": {"Primary": "def456"}}
    assert jellyfin_bridge._map_album(tagged)["coverArt"] == "album-1_def456"
    assert jellyfin_bridge._map_artist(tagged)["coverArt"] == "album-1_def456"


def test_map_song_leaves_the_id_alone_when_there_is_no_image():
    # An item with no artwork at all sends no ImageTags - the bare id still
    # has to be a usable cover art id.
    item = {"Id": "song-1", "Name": "T", "RunTimeTicks": 0}
    assert jellyfin_bridge._map_song(item)["coverArt"] == "song-1"


def test_map_song_omits_starred_when_not_favorite():
    item = {"Id": "s", "Name": "T", "RunTimeTicks": 0}
    song = jellyfin_bridge._map_song(item)
    assert "starred" not in song


def test_map_song_replay_gain_from_normalization_gain():
    item = {
        "Id": "s",
        "Name": "T",
        "RunTimeTicks": 0,
        "NormalizationGain": -3.5,
        "AlbumNormalizationGain": -2.1,
    }
    song = jellyfin_bridge._map_song(item)
    assert song["replayGain"] == {"trackGain": -3.5, "albumGain": -2.1}


def test_map_song_replay_gain_falls_back_to_lufs():
    # -18 LUFS reference target — a file scanned at -20 LUFS reads as +2dB
    # gain.
    item = {"Id": "s", "Name": "T", "RunTimeTicks": 0, "LUFS": -20}
    song = jellyfin_bridge._map_song(item)
    assert song["replayGain"] == {"trackGain": 2}


def test_map_song_omits_replay_gain_when_absent():
    item = {"Id": "s", "Name": "T", "RunTimeTicks": 0}
    song = jellyfin_bridge._map_song(item)
    assert "replayGain" not in song


def test_map_album_and_artist_favorite_presence():
    fav_album = jellyfin_bridge._map_album(
        {"Id": "a1", "Name": "Album", "UserData": {"IsFavorite": True}}
    )
    not_fav_album = jellyfin_bridge._map_album({"Id": "a2", "Name": "Album 2"})
    assert fav_album["starred"] == "true"
    assert "starred" not in not_fav_album

    fav_artist = jellyfin_bridge._map_artist(
        {"Id": "ar1", "Name": "Artist", "UserData": {"IsFavorite": True}}
    )
    assert fav_artist["starred"] == "true"


def test_map_album_includes_artist_id_year_and_genre_when_present():
    album = jellyfin_bridge._map_album(
        {
            "Id": "a1",
            "Name": "Album",
            "AlbumArtists": [{"Id": "artist-1"}],
            "ProductionYear": 2010,
            "Genres": ["Electronic", "Ambient"],
        }
    )
    assert album["artistId"] == "artist-1"
    assert album["year"] == 2010
    # First genre only — Subsonic's own shape has room for just one.
    assert album["genre"] == "Electronic"


def test_map_album_omits_artist_id_year_and_genre_when_absent():
    album = jellyfin_bridge._map_album({"Id": "a2", "Name": "Album 2"})
    assert "artistId" not in album
    assert "year" not in album
    assert "genre" not in album
    assert "created" not in album


def test_map_album_carries_when_it_was_added():
    # The album list's "recently added" order sorts by this.
    album = jellyfin_bridge._map_album(
        {"Id": "a3", "Name": "Album 3", "DateCreated": "2026-04-25T18:51:26.4738000Z"}
    )
    assert album["created"] == "2026-04-25T18:51:26.4738000Z"


def test_map_album_carries_the_album_page_extras():
    """Every genre, the record label (Jellyfin files it among Studios) and
    the MusicBrainz release - what the album page's header shows, in
    OpenSubsonic's own shape."""
    album = jellyfin_bridge._map_album(
        {
            "Id": "a1",
            "Name": "Album",
            "Genres": ["Electronic", "Ambient"],
            "Studios": [{"Name": "Armada Music"}],
            "ProviderIds": {"MusicBrainzAlbum": "rel-1", "MusicBrainzReleaseGroup": "rg-1"},
        }
    )
    assert album["genres"] == [{"name": "Electronic"}, {"name": "Ambient"}]
    assert album["recordLabels"] == [{"name": "Armada Music"}]
    assert album["musicBrainzId"] == "rel-1"


def test_map_album_splits_a_genre_list_jellyfin_left_as_one_string():
    album = jellyfin_bridge._map_album({"Id": "a1", "Name": "A", "Genres": ["Trance;Dance; Pop"]})
    assert album["genres"] == [{"name": "Trance"}, {"name": "Dance"}, {"name": "Pop"}]


def test_map_song_carries_every_genre_in_lists_too():
    """The Genres page is built from the song list alone: with only the
    first genre there, the others were missing from it (#138)."""
    song = jellyfin_bridge._map_song({"Id": "s1", "Genres": ["Electronic", "Trance; Psytrance"]})
    assert song["genre"] == "Electronic"
    assert song["genres"] == [{"name": "Electronic"}, {"name": "Trance"}, {"name": "Psytrance"}]


def test_map_album_omits_the_extras_it_does_not_have():
    album = jellyfin_bridge._map_album({"Id": "a1", "Name": "Album", "Studios": []})
    assert not {"genres", "recordLabels", "musicBrainzId"} & set(album)


def test_map_album_carries_the_sort_name():
    # The key get_album_list2 sorts by, so the A-Z jump bar can file the
    # album where it actually sits.
    album = jellyfin_bridge._map_album({"Id": "a3", "Name": "The Wall", "SortName": "wall"})
    assert album["sortName"] == "wall"


def test_map_album_omits_sort_name_when_absent():
    album = jellyfin_bridge._map_album({"Id": "a4", "Name": "Wall"})
    assert "sortName" not in album


# ── Shared httpx client lifecycle ────────────────────────────────────────────


def test_get_client_creates_once_and_reuses(monkeypatch):
    monkeypatch.setattr(jellyfin_bridge, "_client", None)

    first = jellyfin_bridge._get_client()
    second = jellyfin_bridge._get_client()

    assert first is second


async def test_close_closes_and_clears_the_shared_client(monkeypatch):
    fake_client = AsyncMock()
    monkeypatch.setattr(jellyfin_bridge, "_client", fake_client)

    await jellyfin_bridge.close()

    fake_client.aclose.assert_awaited_once()
    assert jellyfin_bridge._client is None


async def test_close_is_a_noop_when_never_initialized(monkeypatch):
    monkeypatch.setattr(jellyfin_bridge, "_client", None)

    await jellyfin_bridge.close()  # must not raise


async def test_jf_request_logs_when_a_call_takes_over_a_second(
    jellyfin_session, monkeypatch, caplog
):
    """Not every request — just the ones worth knowing about when something
    "feels slow" without actually erroring, see _jf_request()'s own
    comment. Times faked out rather than actually sleeping a second."""
    import logging
    import time as time_mod

    fake_client, _ = _fake_jf_client({"/Items/song-1": {"Id": "song-1"}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)
    # Only the two calls _jf_request() itself makes are faked — anything
    # else touching time.monotonic() (asyncio/pytest internals during
    # teardown, in particular) falls through to the real one, or a bare
    # iterator here would raise StopIteration well after this test's body
    # already finished.
    real_monotonic = time_mod.monotonic
    _exhausted = object()
    times = iter([0.0, 1.5])

    def _fake_monotonic():
        v = next(times, _exhausted)
        return real_monotonic() if v is _exhausted else v

    monkeypatch.setattr(time_mod, "monotonic", _fake_monotonic)

    with caplog.at_level(logging.INFO, logger="connect.jellyfin_bridge"):
        await jellyfin_bridge._jf_get(jellyfin_session.media, "/Items/song-1")

    assert "took 1.50s" in caplog.text


# ── routes/proxy.py dispatch ─────────────────────────────────────────────────


def test_proxy_dispatches_jellyfin_session_to_bridge(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(
        {
            "/Items/song-1": {
                "Id": "song-1",
                "Name": "T",
                "RunTimeTicks": 0,
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getSong.view?id=song-1")
    assert r.status_code == 200
    body = r.json()
    assert body["subsonic-response"]["status"] == "ok"
    assert body["subsonic-response"]["song"]["id"] == "song-1"


def test_proxy_dispatches_subsonic_session_to_passthrough(client, default_session, monkeypatch):
    # default_session (conftest.py) is an unconfigured SubsonicClient: this
    # only needs to prove the passthrough ran (its own "not configured" 503),
    # not a real Navidrome round-trip.
    assert isinstance(default_session.media, SubsonicClient)
    r = client.get("/rest/getSong.view?id=1")
    assert r.status_code == 503
    assert "subsonic-response" not in r.json()


# ── Unmatched / unbridged endpoints ──────────────────────────────────────────


def test_unbridged_endpoint_returns_failed_envelope(client, jellyfin_session):
    r = client.get("/rest/setRating.view?id=1&rating=5")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "failed"
    assert "error" in body


def test_handler_exception_returns_failed_envelope_not_500(client, jellyfin_session, monkeypatch):
    async def broken_request(method, url, headers=None, params=None, json=None):
        raise RuntimeError("boom")

    fake_client = MagicMock()
    fake_client.request = broken_request
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getSong.view?id=1")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


# ── search3 (also the engine behind fetchAllTracks()'s bulk-load / Genres) ──


def test_search3_empty_query_omits_search_term(client, jellyfin_session, monkeypatch):
    # Regression test: fetchAllTracks() (stores/library.ts) bulk-loads the
    # whole track catalog via search3('', 3000, 0, 0, offset) — an empty
    # query must NOT be sent to Jellyfin as searchTerm="" (which returns
    # nothing), unlike Subsonic where an empty query means "match everything".
    fake_client, calls = _fake_jf_client({"/Items": {"Items": []}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get(
        "/rest/search3.view?query=&songCount=3000&albumCount=0&artistCount=0&songOffset=0"
    )
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    params = calls[0][2]
    assert "searchTerm" not in params


def test_search3_nonempty_query_sends_search_term(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client({"/Items": {"Items": []}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/search3.view?query=beatles&songCount=25&albumCount=25&artistCount=25")
    assert calls[0][2]["searchTerm"] == "beatles"


def test_search3_maps_song_offset_to_start_index(client, jellyfin_session, monkeypatch):
    # Regression test: without this, every "page" of a paginated bulk load
    # re-fetched the exact same items — pagination never actually advanced.
    fake_client, calls = _fake_jf_client({"/Items": {"Items": []}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get(
        "/rest/search3.view?query=&songCount=3000&albumCount=0&artistCount=0&songOffset=3000"
    )
    assert calls[0][2]["StartIndex"] == "3000"


def test_search3_pages_albums_searched_alone(client, jellyfin_session, monkeypatch):
    # The app API pages an album search by albumOffset (core/app_library.py).
    fake_client, calls = _fake_jf_client({"/Items": {"Items": []}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/search3.view?query=x&songCount=0&albumCount=50&artistCount=0&albumOffset=50")
    assert calls[0][2]["StartIndex"] == "50"


def test_search3_only_requests_nonzero_count_types(client, jellyfin_session, monkeypatch):
    # Regression test: fetchAllTracks() sets albumCount=artistCount=0 — Jellyfin
    # must not be asked for those types too, since they'd otherwise crowd
    # unwanted results into the one shared Limit meant entirely for songs.
    fake_client, calls = _fake_jf_client({"/Items": {"Items": []}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/search3.view?query=&songCount=3000&albumCount=0&artistCount=0")
    assert calls[0][2]["IncludeItemTypes"] == "Audio"
    assert calls[0][2]["Limit"] == "3000"


def test_search3_all_zero_counts_skips_request_entirely(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/search3.view?query=&songCount=0&albumCount=0&artistCount=0")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]["searchResult3"]
    assert body == {"song": [], "album": [], "artist": []}
    assert calls == []


def test_item_calls_use_the_query_parameter_form_not_the_user_scoped_paths(
    client, jellyfin_session, monkeypatch
):
    """Jellyfin 10.9 marked /Users/{userId}/Items and /Users/{userId}/
    FavoriteItems obsolete and 12 removed them outright, so every call has
    to go to /Items?userId= and /UserFavoriteItems?userId=. The path mocks
    elsewhere in this file match on a suffix, which a reverted /Users/u1/
    Items would still satisfy — this is what actually pins the shape."""
    fake_client, calls = _fake_jf_client({"/Items": {"Items": []}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/getAlbumList2.view?type=alphabeticalByName")
    client.get("/rest/getAlbum.view?id=album-1")
    client.get("/rest/star.view?id=song-1")

    assert calls, "no request was made"
    for method, url, params, _body in calls:
        assert "/Users/" not in url, f"{method} {url} still uses a user-scoped path"
        assert (params or {}).get("userId") == "u1", f"{method} {url} sent no userId"


def test_search3_buckets_results_by_type(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(
        {
            "/Items": {
                "Items": [
                    {"Id": "s1", "Name": "Song", "Type": "Audio", "RunTimeTicks": 0},
                    {"Id": "a1", "Name": "Album", "Type": "MusicAlbum"},
                    {"Id": "ar1", "Name": "Artist", "Type": "MusicArtist"},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/search3.view?query=x&songCount=25&albumCount=25&artistCount=25")
    body = r.json()["subsonic-response"]["searchResult3"]
    assert [s["id"] for s in body["song"]] == ["s1"]
    assert [a["id"] for a in body["album"]] == ["a1"]
    assert [ar["id"] for ar in body["artist"]] == ["ar1"]


def test_search3_surfaces_total_record_count(client, jellyfin_session, monkeypatch):
    # Extra, non-Subsonic-standard field — lets stores/library.ts's bulk
    # track load show real progress ("6000 / 20147") for Jellyfin.
    fake_client, _calls = _fake_jf_client({"/Items": {"Items": [], "TotalRecordCount": 20147}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/search3.view?query=&songCount=200&albumCount=0&artistCount=0")
    body = r.json()["subsonic-response"]["searchResult3"]
    assert body["totalRecordCount"] == 20147


def test_search3_skips_malformed_item_instead_of_failing_whole_page(
    client, jellyfin_session, monkeypatch
):
    fake_client, _calls = _fake_jf_client(
        {
            "/Items": {
                "Items": [
                    {"Name": "Missing Id", "Type": "Audio"},  # no "Id" -> KeyError in _map_song
                    {"Id": "s2", "Name": "Good Song", "Type": "Audio", "RunTimeTicks": 0},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/search3.view?query=x&songCount=25&albumCount=0&artistCount=0")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]["searchResult3"]
    assert [s["id"] for s in body["song"]] == ["s2"]


# ── Library browsing (getAlbumList2 / getAlbum / getArtists / getArtist) ────


def test_get_album_list2_maps_albums_and_forwards_sort_params(
    client, jellyfin_session, monkeypatch
):
    fake_client, calls = _fake_jf_client(
        {"/Items": {"Items": [{"Id": "album-1", "Name": "Album", "RunTimeTicks": 0}]}}
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getAlbumList2.view?type=alphabeticalByName")

    assert r.status_code == 200
    albums = r.json()["subsonic-response"]["albumList2"]["album"]
    assert [a["id"] for a in albums] == ["album-1"]
    assert calls[0][2]["SortBy"] == "SortName"


def test_get_album_list2_uses_random_sort_when_requested(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client({"/Items": {"Items": []}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/getAlbumList2.view?type=random")

    assert calls[0][2]["SortBy"] == "Random"


def test_get_album_includes_its_songs(client, jellyfin_session, monkeypatch):
    fake_client, _ = _fake_jf_client(
        {
            "/Items/album-1": {"Id": "album-1", "Name": "Album", "RunTimeTicks": 0},
            "/Items": {"Items": [{"Id": "song-1", "Name": "Song", "RunTimeTicks": 0}]},
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getAlbum.view?id=album-1")

    assert r.status_code == 200
    album = r.json()["subsonic-response"]["album"]
    assert album["id"] == "album-1"
    assert [s["id"] for s in album["song"]] == ["song-1"]


def test_get_album_orders_songs_by_disc_before_track(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client(
        {
            "/Items/album-1": {"Id": "album-1", "Name": "Album", "RunTimeTicks": 0},
            "/Items": {"Items": []},
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/getAlbum.view?id=album-1")

    song_query = next(c[2] for c in calls if c[2].get("IncludeItemTypes") == "Audio")
    sort_keys = song_query["SortBy"].split(",")
    assert sort_keys[:2] == ["ParentIndexNumber", "IndexNumber"]


def test_every_song_list_asks_for_the_same_fields(client, jellyfin_session, monkeypatch):
    """Jellyfin leaves Genres, ArtistItems and DateCreated out of its default
    response, so a list that forgets to ask loses the genre column, the
    artist link and the added date without any error to notice — this is the
    guard that they all ask. See _SONG_LIST_FIELDS."""
    fake_client, calls = _fake_jf_client(
        {
            "/Items/album-1": {"Id": "album-1", "Name": "Album", "RunTimeTicks": 0},
            "/Items/playlist-1": {"Id": "playlist-1", "Name": "Playlist"},
            "/Items": {"Items": []},
            "/InstantMix": {"Items": []},
            "/Playlists/playlist-1/Items": {"Items": []},
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    for url in (
        "/rest/getAlbum.view?id=album-1",
        "/rest/search3.view?query=a",
        "/rest/getStarred2.view",
        "/rest/getPlaylist.view?id=playlist-1",
        "/rest/getSimilarSongs2.view?id=song-1",
    ):
        calls.clear()
        assert client.get(url).status_code == 200
        asked = [call[2].get("Fields") or "" for call in calls if call[2]]
        assert any(f.startswith(jellyfin_bridge._SONG_LIST_FIELDS) for f in asked), url


def test_get_artists_buckets_by_first_letter(client, jellyfin_session, monkeypatch):
    """Jellyfin has no native indexed-by-letter grouping — see get_artists()'s
    own comment — bucketed client-side to match Subsonic's shape."""
    fake_client, _ = _fake_jf_client(
        {
            "/Items": {
                "Items": [
                    {"Id": "a1", "Name": "ABBA"},
                    {"Id": "b1", "Name": "Beatles"},
                    {"Id": "a2", "Name": "Air"},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getArtists.view")

    assert r.status_code == 200
    index = r.json()["subsonic-response"]["artists"]["index"]
    assert [entry["name"] for entry in index] == ["A", "B"]
    a_names = {a["name"] for a in index[0]["artist"]}
    assert a_names == {"ABBA", "Air"}


def test_artist_album_counts_come_from_their_albums(client, jellyfin_session, monkeypatch):
    """An artist's own ChildCount is albums plus songs on the item itself and
    absent from a listing (#93): the cards showed 0 albums, the artist page
    16 for 3. Albums count by album artist or track artist, like getArtist's
    own album list, and once each."""
    albums = {
        "Items": [
            {"Id": "al1", "AlbumArtists": [{"Id": "a1"}], "ArtistItems": [{"Id": "a1"}]},
            {"Id": "al2", "AlbumArtists": [{"Id": "a1"}], "ArtistItems": []},
            {"Id": "al3", "AlbumArtists": [{"Id": "va"}], "ArtistItems": [{"Id": "a1"}]},
        ]
    }
    artists = {
        "Items": [
            {"Id": "a1", "Name": "ABBA", "Type": "MusicArtist", "ChildCount": 16},
            {"Id": "b1", "Name": "B", "Type": "MusicArtist"},
        ]
    }
    fake_client, calls = _fake_jf_client(
        {"/Items?IncludeItemTypes=MusicAlbum": albums, "/Items": artists}
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    def album_counts(url: str, key: str) -> dict[str, int]:
        body = client.get(url).json()["subsonic-response"][key]
        found = (
            [a for entry in body["index"] for a in entry["artist"]]
            if "index" in body
            else body["artist"]
        )
        return {a["id"]: a["albumCount"] for a in found}

    assert album_counts("/rest/getArtists.view", "artists") == {"a1": 3, "b1": 0}
    # One listing for the whole library, not one per artist.
    album_calls = [c for c in calls if (c[2] or {}).get("IncludeItemTypes") == "MusicAlbum"]
    assert len(album_calls) == 1 and "ArtistIds" not in album_calls[0][2]

    for url, key in (
        ("/rest/search3.view?query=a", "searchResult3"),
        ("/rest/getStarred2.view", "starred2"),
    ):
        calls.clear()
        assert album_counts(url, key) == {"a1": 3, "b1": 0}, url
        # One listing scoped to just these artists.
        scoped = [c[2]["ArtistIds"] for c in calls if "ArtistIds" in (c[2] or {})]
        assert scoped == ["a1,b1"], url


def test_many_artists_are_counted_in_batches_jellyfin_accepts(
    client, jellyfin_session, monkeypatch
):
    """250 favourite artists in one URL came back 414 URI Too Long, which
    also stopped moving in from Jellyfin."""
    ids = [f"a{n:03}" for n in range(250)]
    artists = {"Items": [{"Id": i, "Name": i, "Type": "MusicArtist"} for i in ids]}
    # Every batch answers with it: credited to artists of two batches.
    albums = {
        "Items": [{"Id": "al1", "AlbumArtists": [{"Id": "a000"}], "ArtistItems": [{"Id": "a150"}]}]
    }
    fake_client, calls = _fake_jf_client(
        {"/Items?IncludeItemTypes=MusicAlbum": albums, "/Items": artists}
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    body = client.get("/rest/getStarred2.view").json()["subsonic-response"]["starred2"]

    batches = [c[2]["ArtistIds"].split(",") for c in calls if "ArtistIds" in (c[2] or {})]
    assert max(len(b) for b in batches) <= 100
    assert sorted(i for b in batches for i in b) == ids
    counts = {a["id"]: a["albumCount"] for a in body["artist"]}
    assert (counts["a000"], counts["a150"], counts["a001"]) == (1, 1, 0)


def test_get_artist_counts_the_albums_it_lists(client, jellyfin_session, monkeypatch):
    fake_client, _ = _fake_jf_client(
        {
            "/Items/artist-1": {"Id": "artist-1", "Name": "Radiohead", "ChildCount": 16},
            "/Items": {"Items": [{"Id": "album-1", "Name": "OK Computer", "RunTimeTicks": 0}]},
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    artist = client.get("/rest/getArtist.view?id=artist-1").json()["subsonic-response"]["artist"]

    assert artist["albumCount"] == 1


def test_get_artist_includes_its_albums(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client(
        {
            "/Items/artist-1": {"Id": "artist-1", "Name": "Radiohead"},
            "/Items": {"Items": [{"Id": "album-1", "Name": "OK Computer", "RunTimeTicks": 0}]},
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getArtist.view?id=artist-1")

    assert r.status_code == 200
    artist = r.json()["subsonic-response"]["artist"]
    assert artist["id"] == "artist-1"
    assert [a["id"] for a in artist["album"]] == ["album-1"]
    # Scoped to this specific artist, not a generic album listing.
    assert calls[-1][2]["ArtistIds"] == "artist-1"


# ── Favorites ─────────────────────────────────────────────────────────────────


def test_star_uses_id_over_album_and_artist_id(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/star.view?id=song-1&albumId=album-1&artistId=artist-1")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    method, url, _params, _json = calls[0]
    assert method == "POST"
    assert url.endswith("/UserFavoriteItems/song-1")


def test_star_falls_back_to_album_id(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/star.view?albumId=album-1")
    assert calls[0][1].endswith("/UserFavoriteItems/album-1")


def test_unstar_sends_delete(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/unstar.view?id=song-1")
    assert r.status_code == 200
    assert calls[0][0] == "DELETE"


def test_star_without_any_id_fails_cleanly(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/star.view")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_get_starred2_issues_three_type_scoped_calls(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client(
        {"/Items": {"Items": []}},
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getStarred2.view")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]["starred2"]
    assert body == {"song": [], "album": [], "artist": []}
    item_types = [c[2]["IncludeItemTypes"] for c in calls]
    assert set(item_types) == {"Audio", "MusicAlbum", "MusicArtist"}
    assert all(c[2]["Filters"] == "IsFavorite" for c in calls)


# ── Playlists ─────────────────────────────────────────────────────────────────


def test_get_playlists_maps_items(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(
        {
            "/Items": {
                "Items": [{"Id": "p1", "Name": "Road Trip", "ChildCount": 12, "RunTimeTicks": 0}]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getPlaylists.view")
    playlists = r.json()["subsonic-response"]["playlists"]["playlist"]
    assert playlists == [
        {
            "id": "p1",
            "name": "Road Trip",
            "songCount": 12,
            "duration": 0,
            "coverArt": "p1",
            "public": False,
        }
    ]


def test_get_playlists_reports_the_later_of_created_and_last_added(
    client, jellyfin_session, monkeypatch
):
    fake_client, calls = _fake_jf_client(
        {
            "/Items": {
                "Items": [
                    {
                        "Id": "p1",
                        "Name": "Grown",
                        "DateCreated": "2026-01-01T10:00:00.0000000Z",
                        "DateLastMediaAdded": "2026-03-05T08:30:00.0000000Z",
                    },
                    {"Id": "p2", "Name": "Fresh", "DateCreated": "2026-02-01T10:00:00.0000000Z"},
                    {"Id": "p3", "Name": "Undated"},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getPlaylists.view")
    playlists = r.json()["subsonic-response"]["playlists"]["playlist"]
    assert [p.get("changed") for p in playlists] == [
        "2026-03-05T08:30:00.0000000Z",
        "2026-02-01T10:00:00.0000000Z",
        None,
    ]
    assert "DateLastMediaAdded" in calls[0][2]["Fields"]


def test_get_playlist_includes_entries(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(
        {
            "/Items/p1": {
                "Id": "p1",
                "Name": "Road Trip",
                "ChildCount": 1,
                "RunTimeTicks": 0,
            },
            "/Playlists/p1/Items": {"Items": [{"Id": "s1", "Name": "Song", "RunTimeTicks": 0}]},
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getPlaylist.view?id=p1")
    playlist = r.json()["subsonic-response"]["playlist"]
    assert playlist["id"] == "p1"
    assert playlist["entry"] == [
        {
            "id": "s1",
            "title": "Song",
            "artist": "Unknown",
            "album": "",
            "duration": 0,
            "coverArt": "s1",
            "playCount": 0,
        }
    ]


def test_create_playlist_sends_name_and_ids(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/createPlaylist.view?name=My+Mix&songId=s1&songId=s2")
    assert r.status_code == 200
    method, url, _params, json_body = calls[0]
    assert method == "POST"
    assert url.endswith("/Playlists")
    assert json_body == {"Name": "My Mix", "UserId": "u1", "Ids": ["s1", "s2"]}


def test_add_to_playlist_via_update_playlist(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/updatePlaylist.view?playlistId=p1&songIdToAdd=s1&songIdToAdd=s2")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    method, url, params, _json = calls[0]
    assert method == "POST"
    assert url.endswith("/Playlists/p1/Items")
    assert params["Ids"] == "s1,s2"


def test_many_songs_are_added_to_a_playlist_in_batches_and_in_order(
    client, jellyfin_session, monkeypatch
):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)
    songs = [f"s{n:03}" for n in range(250)]

    query = "&".join(f"songIdToAdd={song}" for song in songs)
    r = client.get(f"/rest/updatePlaylist.view?playlistId=p1&{query}")

    assert r.json()["subsonic-response"]["status"] == "ok"
    batches = [c[2]["Ids"].split(",") for c in calls if c[0] == "POST"]
    assert max(len(b) for b in batches) <= 100
    assert [i for b in batches for i in b] == songs


def test_remove_from_playlist_translates_index_to_playlist_item_id(
    client, jellyfin_session, monkeypatch
):
    fake_client, calls = _fake_jf_client(
        {
            "/Playlists/p1/Items": {
                "Items": [
                    {"Id": "s1", "PlaylistItemId": "pi-1"},
                    {"Id": "s2", "PlaylistItemId": "pi-2"},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/updatePlaylist.view?playlistId=p1&songIndexToRemove=1")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    delete_call = next(c for c in calls if c[0] == "DELETE")
    assert delete_call[2]["EntryIds"] == "pi-2"


def test_remove_from_playlist_takes_several_indexes_at_once(client, jellyfin_session, monkeypatch):
    """Removing a multi-song selection is one call with several positions.

    The positions are resolved against the playlist's own order, not
    against the order they arrive in — the client sends them highest-first
    so that a backend applying them one by one can't shift the later ones,
    and this bridge must land on the same entries either way.
    """
    fake_client, calls = _fake_jf_client(
        {
            "/Playlists/p1/Items": {
                "Items": [
                    {"Id": "s1", "PlaylistItemId": "pi-1"},
                    {"Id": "s2", "PlaylistItemId": "pi-2"},
                    {"Id": "s3", "PlaylistItemId": "pi-3"},
                    {"Id": "s4", "PlaylistItemId": "pi-4"},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get(
        "/rest/updatePlaylist.view?playlistId=p1"
        "&songIndexToRemove=3&songIndexToRemove=1&songIndexToRemove=0"
    )
    assert r.status_code == 200
    delete_calls = [c for c in calls if c[0] == "DELETE"]
    # One request, not one per entry — Jellyfin deletes by a list of ids.
    assert len(delete_calls) == 1
    assert delete_calls[0][2]["EntryIds"] == "pi-4,pi-2,pi-1"


def test_remove_from_playlist_ignores_positions_the_playlist_does_not_have(
    client, jellyfin_session, monkeypatch
):
    """A stale index (the playlist shrank since the client last read it)
    drops out instead of raising or, worse, wrapping round to another
    entry."""
    fake_client, calls = _fake_jf_client(
        {"/Playlists/p1/Items": {"Items": [{"Id": "s1", "PlaylistItemId": "pi-1"}]}}
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get(
        "/rest/updatePlaylist.view?playlistId=p1&songIndexToRemove=7&songIndexToRemove=0"
    )
    assert r.status_code == 200
    delete_calls = [c for c in calls if c[0] == "DELETE"]
    assert len(delete_calls) == 1
    assert delete_calls[0][2]["EntryIds"] == "pi-1"


def test_update_playlist_renames_without_touching_visibility(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    # The edit dialog always sends `public` along; the playlist reads as
    # private here, so passing it on would withdraw OpenAccess set in Jellyfin.
    r = client.get("/rest/updatePlaylist.view?playlistId=p1&name=New+Name&public=false")
    assert r.json()["subsonic-response"]["status"] == "ok"
    method, url, _params, body = calls[0]
    assert method == "POST"
    assert url.endswith("/Playlists/p1")
    assert body == {"Name": "New Name"}


def test_update_playlist_with_nothing_to_do_fails_cleanly(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/updatePlaylist.view?playlistId=p1&public=true")
    assert r.json()["subsonic-response"]["status"] == "failed"
    assert calls == []


def test_get_playlists_says_whose_playlist_it_is(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client(
        {
            "/Items": {
                "Items": [
                    {"Id": "mine", "Name": "Mine", "CanDelete": True},
                    {"Id": "shared", "Name": "Shared with me", "CanDelete": False},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getPlaylists.view")
    mine, shared = r.json()["subsonic-response"]["playlists"]["playlist"]
    # Jellyfin only sends CanDelete when asked for it in a list.
    assert "CanDelete" in calls[0][2]["Fields"].split(",")
    assert mine["owned"] is True
    assert "readonly" not in mine
    assert shared["owned"] is False
    assert shared["readonly"] is True


def test_delete_playlist_hits_items_endpoint(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/deletePlaylist.view?id=p1")
    assert r.status_code == 200
    method, url, _params, _json = calls[0]
    assert method == "DELETE"
    assert url.endswith("/Items/p1")


# ── Internet radio stations (self-hosted, not a Jellyfin API call) ──────────


def test_get_internet_radio_stations_maps_stored_list(client, jellyfin_session):
    radio_stations.create(ACCOUNT, "KEXP", "https://stream.kexp.org", "https://kexp.org")
    r = client.get("/rest/getInternetRadioStations.view")
    assert r.status_code == 200
    stations = r.json()["subsonic-response"]["internetRadioStations"]["internetRadioStation"]
    assert len(stations) == 1
    assert stations[0]["name"] == "KEXP"
    assert stations[0]["streamUrl"] == "https://stream.kexp.org"
    assert stations[0]["homePageUrl"] == "https://kexp.org"


def test_create_internet_radio_station_persists(client, jellyfin_session):
    r = client.get(
        "/rest/createInternetRadioStation.view"
        "?name=KEXP&streamUrl=https://stream.kexp.org&homepageUrl=https://kexp.org"
    )
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    stored = radio_stations.list_stations(ACCOUNT)
    assert len(stored) == 1
    assert stored[0]["name"] == "KEXP"
    assert stored[0]["homePageUrl"] == "https://kexp.org"


def test_update_internet_radio_station(client, jellyfin_session):
    station = radio_stations.create(ACCOUNT, "Old", "https://old.example")
    r = client.get(
        f"/rest/updateInternetRadioStation.view?id={station['id']}"
        "&name=New&streamUrl=https://new.example&homepageUrl=https://new.example/home"
    )
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    stored = radio_stations.list_stations(ACCOUNT)
    assert stored[0]["name"] == "New"
    assert stored[0]["streamUrl"] == "https://new.example"


def test_update_unknown_radio_station_fails_cleanly(client, jellyfin_session):
    r = client.get(
        "/rest/updateInternetRadioStation.view?id=no-such&name=X&streamUrl=https://x.example"
    )
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_delete_internet_radio_station(client, jellyfin_session):
    station = radio_stations.create(ACCOUNT, "Gone Soon", "https://gone.example")
    r = client.get(f"/rest/deleteInternetRadioStation.view?id={station['id']}")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    assert radio_stations.list_stations(ACCOUNT) == []


def test_delete_unknown_radio_station_fails_cleanly(client, jellyfin_session):
    r = client.get("/rest/deleteInternetRadioStation.view?id=does-not-exist")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


# ── Track/Artist Radio (InstantMix) ─────────────────────────────────────────


def test_get_similar_songs2_maps_instant_mix_results(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client(
        {
            "/Items/song-1/InstantMix": {
                "Items": [
                    {"Id": "s2", "Name": "Similar Song", "RunTimeTicks": 0},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getSimilarSongs2.view?id=song-1&count=50")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]["similarSongs2"]
    assert [s["id"] for s in body["song"]] == ["s2"]
    params = calls[0][2]
    assert params["userId"] == "u1"
    assert params["Limit"] == "50"


def test_get_similar_songs2_requires_id(client, jellyfin_session):
    r = client.get("/rest/getSimilarSongs2.view")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


# ── scrobble / play tracking ─────────────────────────────────────────────────


def test_scrobble_submission_true_reports_playback_stopped(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client({"/Items/song-1": {"RunTimeTicks": 1_800_000_000}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/scrobble.view?id=song-1&submission=true")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    # submission=true reports Jellyfin's own session-based
    # playback-stopped event, with PositionTicks set to the track's full
    # duration (Subsonic gives no real position) so it reads as a
    # completed listen — see scrobble()'s comment.
    get_calls = [c for c in calls if c[0] == "GET"]
    assert len(get_calls) == 1
    assert get_calls[0][1].endswith("/Items/song-1")
    post_calls = [c for c in calls if c[0] == "POST"]
    assert len(post_calls) == 1
    _method, url, _params, json_body = post_calls[0]
    assert url.endswith("/Sessions/Playing/Stopped")
    assert json_body == {"ItemId": "song-1", "PositionTicks": 1_800_000_000, "IsPaused": True}


def test_scrobble_submission_false_reports_now_playing(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/scrobble.view?id=song-1&submission=false")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"
    assert len(calls) == 1
    method, url, _params, json_body = calls[0]
    assert method == "POST"
    assert url.endswith("/Sessions/Playing")
    assert json_body == {"ItemId": "song-1"}


def test_scrobble_requires_id_on_submission(client, jellyfin_session):
    r = client.get("/rest/scrobble.view?submission=true")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


# ── Binary passthrough (getCoverArt.view / stream.view) ─────────────────────


def _mock_binary_httpx_client(extra_response_headers: dict | None = None):
    captured: dict = {}
    fake_response = MagicMock()
    fake_response.status_code = 200
    fake_response.headers = {"content-type": "audio/mpeg", **(extra_response_headers or {})}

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


def test_stream_view_forwards_range_header(client, jellyfin_session, monkeypatch):
    fake_client, captured = _mock_binary_httpx_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/stream.view?id=song-1", headers={"Range": "bytes=0-100"})
    assert r.status_code == 200
    assert captured["headers"]["Range"] == "bytes=0-100"
    assert captured["url"] == "http://jf:8096/Items/song-1/Download?api_key=tok&ApiKey=tok"


def test_cover_art_view_builds_jellyfin_image_url(client, jellyfin_session, monkeypatch):
    fake_client, captured = _mock_binary_httpx_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getCoverArt.view?id=item-1&size=600")
    assert r.status_code == 200
    assert captured["url"] == "http://jf:8096/Items/item-1/Images/Primary?maxHeight=600"


def test_binary_passthrough_drops_jellyfins_date_header(client, jellyfin_session, monkeypatch):
    """Same reason as routes/proxy.py's own: uvicorn writes a Date, and a
    forwarded one makes it two."""
    upstream_date = "Mon, 01 Jan 1990 00:00:00 GMT"
    fake_client, _ = _mock_binary_httpx_client({"date": upstream_date})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/stream.view?id=song-1")

    assert r.status_code == 200
    assert r.headers.get("date") != upstream_date


def test_cover_art_view_requires_id(client, jellyfin_session):
    r = client.get("/rest/getCoverArt.view")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_stream_view_requires_id(client, jellyfin_session):
    r = client.get("/rest/stream.view")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_binary_handler_exception_returns_failed_envelope_not_500(
    client, jellyfin_session, monkeypatch
):
    """Unlike every JSON handler, the binary passthrough had no
    try/except of their own — a Jellyfin connectivity blip mid cover-art-
    load or mid-stream used to propagate as a raw 500 instead of degrading
    like every other endpoint here."""

    async def broken_stream_binary(*args, **kwargs):
        raise RuntimeError("connection reset")

    monkeypatch.setattr(bridge, "stream_binary", broken_stream_binary)

    r = client.get("/rest/getCoverArt.view?id=item-1")

    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "failed"


def test_create_playlist_with_id_reorders_by_moving_the_song_that_moved(
    client, jellyfin_session, monkeypatch
):
    """createPlaylist with a playlistId is Subsonic's update form — the
    playlist's songs become exactly the list sent, in that order (see
    client.ts's setPlaylistSongs). Jellyfin has no such call, so the bridge
    moves entries instead."""
    fake_client, calls = _fake_jf_client(
        {
            "/Playlists/p1/Items": {
                "Items": [
                    {"Id": "s1", "PlaylistItemId": "pi-1"},
                    {"Id": "s2", "PlaylistItemId": "pi-2"},
                    {"Id": "s3", "PlaylistItemId": "pi-3"},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    # s1 dragged to the end.
    r = client.get("/rest/createPlaylist.view?playlistId=p1&songId=s2&songId=s3&songId=s1")
    assert r.status_code == 200
    assert r.json()["subsonic-response"]["status"] == "ok"

    # Nothing added or removed — the same songs, in a different order.
    assert not [c for c in calls if c[0] == "DELETE"]
    moves = [c for c in calls if c[0] == "POST"]
    assert len(moves) == 1
    assert moves[0][1].endswith("/Playlists/p1/Items/pi-1/Move/2")


def test_create_playlist_with_id_adds_and_drops_songs_to_match_the_list(
    client, jellyfin_session, monkeypatch
):
    fake_client, calls = _fake_jf_client(
        {
            "/Playlists/p1/Items": {
                "Items": [
                    {"Id": "s1", "PlaylistItemId": "pi-1"},
                    {"Id": "s2", "PlaylistItemId": "pi-2"},
                ]
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    # s2 gone, s9 new.
    r = client.get("/rest/createPlaylist.view?playlistId=p1&songId=s1&songId=s9")
    assert r.status_code == 200
    delete_call = next(c for c in calls if c[0] == "DELETE")
    assert delete_call[2]["EntryIds"] == "pi-2"
    add_call = next(c for c in calls if c[0] == "POST" and c[1].endswith("/Playlists/p1/Items"))
    assert add_call[2]["Ids"] == "s9"


def test_create_playlist_without_id_still_creates_one(client, jellyfin_session, monkeypatch):
    # The playlistId branch must not swallow the create case — a playlist
    # created with the same songs would otherwise silently do nothing.
    fake_client, calls = _fake_jf_client()
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/createPlaylist.view?name=Fresh&songId=s1")
    assert r.status_code == 200
    method, url, _params, json_body = calls[0]
    assert (method, json_body["Name"]) == ("POST", "Fresh")
    assert url.endswith("/Playlists")


def test_get_lyrics_returns_the_files_own_synced_lyrics(client, jellyfin_session, monkeypatch):
    """Jellyfin times lyric lines in ticks from the start of the track; the
    Subsonic extension the frontend speaks wants milliseconds."""
    fake_client, _calls = _fake_jf_client(
        {
            "/Audio/song-1/Lyrics": {
                "Metadata": {"IsSynced": True},
                "Lyrics": [
                    {"Start": 0, "Text": "First line"},
                    {"Start": 12_300_000, "Text": "Second line"},
                ],
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getLyricsBySongId.view?id=song-1")
    assert r.status_code == 200
    lyrics = r.json()["subsonic-response"]["lyricsList"]["structuredLyrics"]
    assert len(lyrics) == 1
    assert lyrics[0]["synced"] is True
    assert lyrics[0]["line"] == [
        {"start": 0, "value": "First line"},
        {"start": 1230, "value": "Second line"},
    ]


def test_get_lyrics_marks_untimed_lyrics_as_unsynced(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(
        {
            "/Audio/song-1/Lyrics": {
                "Metadata": {"IsSynced": False},
                "Lyrics": [{"Text": "Just words"}],
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getLyricsBySongId.view?id=song-1")
    lyrics = r.json()["subsonic-response"]["lyricsList"]["structuredLyrics"]
    assert lyrics[0]["synced"] is False
    # No start key at all rather than a made-up 0, which would read as
    # "every line begins at the top of the track".
    assert lyrics[0]["line"] == [{"value": "Just words"}]


def test_get_lyrics_treats_a_track_without_lyrics_as_an_empty_answer(
    client, jellyfin_session, monkeypatch
):
    """Jellyfin answers 404 for a track with no lyrics — the common case,
    not a failure. Surfacing it as an error would log a warning per track
    played, for nothing."""
    fake_client, _calls = _fake_jf_client()
    original_request = fake_client.request

    async def not_found(method, url, headers=None, params=None, json=None):
        response = await original_request(method, url, headers=headers, params=params, json=json)
        if url.endswith("/Lyrics"):
            response.status_code = 404
            request = httpx.Request(method, url)
            response.raise_for_status = MagicMock(
                side_effect=httpx.HTTPStatusError(
                    "404", request=request, response=httpx.Response(404, request=request)
                )
            )
        return response

    fake_client.request = not_found
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getLyricsBySongId.view?id=song-1")
    assert r.status_code == 200
    body = r.json()["subsonic-response"]
    assert body["status"] == "ok"
    assert body["lyricsList"] == {}


def test_get_lyrics_drops_the_terminator_line_an_id3_tag_leaves_behind(
    client, jellyfin_session, monkeypatch
):
    """Reading lyrics out of a file's tags leaves Jellyfin's last line as a
    lone NUL byte, and it reports no Metadata at all for them — both seen
    live (2026-08-27). The line would otherwise show up as a blank the
    lyric view scrolls to and sits on, and the missing metadata must not
    make timed lyrics look untimed."""
    fake_client, _calls = _fake_jf_client(
        {
            "/Audio/song-1/Lyrics": {
                "Metadata": {},
                "Lyrics": [
                    {"Start": 130_000_000, "Text": "Common love isn't for us"},
                    {"Start": 1_878_600_000, "Text": "\x00"},
                ],
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getLyricsBySongId.view?id=song-1")
    lyrics = r.json()["subsonic-response"]["lyricsList"]["structuredLyrics"]
    assert lyrics[0]["synced"] is True
    # The byte is gone; its line stays, because a timed line with no text
    # is how LRC ends the previous line's highlight.
    assert lyrics[0]["line"] == [
        {"start": 13000, "value": "Common love isn't for us"},
        {"start": 187860, "value": ""},
    ]


def test_get_lyrics_is_empty_when_every_line_turns_out_blank(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(
        {"/Audio/song-1/Lyrics": {"Lyrics": [{"Start": 0, "Text": "\x00"}]}}
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getLyricsBySongId.view?id=song-1")
    assert r.json()["subsonic-response"]["lyricsList"] == {}


# A server's libraries as Jellyfin reports them — music is one of several,
# which is the whole point of the tests below.
_LIBRARIES = [
    {"CollectionType": "movies", "ItemId": "lib-movies", "Name": "Filme"},
    {"CollectionType": "music", "ItemId": "lib-music", "Name": "Musik", "RefreshStatus": "Idle"},
    {"CollectionType": "tvshows", "ItemId": "lib-tv", "Name": "Serien"},
]


def test_start_scan_refreshes_music_libraries_only(client, jellyfin_session, monkeypatch):
    """A server almost always holds films and series too. Jellyfin's own
    "scan everything" call would drag all of them through a scan because
    someone pressed a button in a music app."""
    fake_client, calls = _fake_jf_client({"/Library/VirtualFolders": _LIBRARIES})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/startScan.view")
    assert r.json()["subsonic-response"]["scanStatus"] == {"scanning": True}

    refreshes = [c[1] for c in calls if c[0] == "POST" and c[1].endswith("/Refresh")]
    assert refreshes == ["http://jf:8096/Items/lib-music/Refresh"]
    assert not any("/Library/Refresh" in c[1] for c in calls), "must not scan the whole server"


def test_start_scan_covers_every_music_library(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client(
        {
            "/Library/VirtualFolders": [
                {"CollectionType": "music", "ItemId": "lib-a"},
                {"CollectionType": "music", "ItemId": "lib-b"},
            ]
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/startScan.view")

    refreshes = sorted(c[1] for c in calls if c[0] == "POST" and c[1].endswith("/Refresh"))
    assert refreshes == [
        "http://jf:8096/Items/lib-a/Refresh",
        "http://jf:8096/Items/lib-b/Refresh",
    ]


def test_start_scan_of_one_library_leaves_the_others_alone(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client(
        {
            "/Library/VirtualFolders": [
                {"CollectionType": "music", "ItemId": "lib-a"},
                {"CollectionType": "music", "ItemId": "lib-b"},
            ]
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    client.get("/rest/startScan.view", params={"target": "lib-b:"})

    refreshes = [c[1] for c in calls if c[0] == "POST" and c[1].endswith("/Refresh")]
    assert refreshes == ["http://jf:8096/Items/lib-b/Refresh"]


def test_start_scan_of_an_unknown_library_scans_nothing(client, jellyfin_session, monkeypatch):
    fake_client, calls = _fake_jf_client(
        {"/Library/VirtualFolders": [{"CollectionType": "music", "ItemId": "lib-a"}]}
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    body = client.get("/rest/startScan.view", params={"target": "lib-z:"}).json()
    assert body["subsonic-response"]["error"]["code"] == 70
    assert not [c for c in calls if c[0] == "POST"]


def test_start_scan_says_so_when_there_is_no_music_library(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(
        {"/Library/VirtualFolders": [{"CollectionType": "movies", "ItemId": "lib-movies"}]}
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    body = client.get("/rest/startScan.view").json()["subsonic-response"]
    assert body["status"] == "failed"
    assert "music library" in body["error"]["message"]


def test_scan_status_reads_the_music_librarys_own_progress(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(
        {
            "/Library/VirtualFolders": [
                {"CollectionType": "movies", "ItemId": "lib-movies", "RefreshStatus": "Active"},
                {
                    "CollectionType": "music",
                    "ItemId": "lib-music",
                    "RefreshStatus": "Active",
                    "RefreshProgress": 33.6,
                },
            ]
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    status = client.get("/rest/getScanStatus.view").json()["subsonic-response"]["scanStatus"]
    assert status["scanning"] is True
    # A percentage, since Jellyfin has no count of processed items — and
    # rounded, because a button reading "33.6%" is noise.
    assert status["progress"] == 34
    assert "count" not in status


def test_scan_status_averages_across_several_music_libraries(client, jellyfin_session, monkeypatch):
    # Two libraries, one finished: halfway, not done.
    fake_client, _calls = _fake_jf_client(
        {
            "/Library/VirtualFolders": [
                {
                    "CollectionType": "music",
                    "ItemId": "a",
                    "RefreshStatus": "Idle",
                    "RefreshProgress": 100,
                },
                {
                    "CollectionType": "music",
                    "ItemId": "b",
                    "RefreshStatus": "Active",
                    "RefreshProgress": 20,
                },
            ]
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    status = client.get("/rest/getScanStatus.view").json()["subsonic-response"]["scanStatus"]
    assert status == {"scanning": True, "progress": 60}


def test_scan_status_ignores_a_scan_of_some_other_library(client, jellyfin_session, monkeypatch):
    """The films library being scanned by someone else is not this scan
    finishing — nor is it this scan running."""
    fake_client, _calls = _fake_jf_client(
        {
            "/Library/VirtualFolders": [
                {"CollectionType": "movies", "ItemId": "lib-movies", "RefreshStatus": "Active"},
                {"CollectionType": "music", "ItemId": "lib-music", "RefreshStatus": "Idle"},
            ]
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    status = client.get("/rest/getScanStatus.view").json()["subsonic-response"]["scanStatus"]
    assert status == {"scanning": False}


def test_get_user_reports_whether_the_account_may_scan(client, jellyfin_session, monkeypatch):
    """Jellyfin has no Subsonic-style role list — what Beacon needs from
    getUser.view is the one bit deciding whether Settings offers a library
    rescan, and Jellyfin keeps that in the user's policy."""
    fake_client, calls = _fake_jf_client(
        {
            "/Users/Me": {
                "Name": "thomas",
                "Policy": {"IsAdministrator": True, "EnableContentDownloading": True},
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getUser.view?username=thomas")
    assert r.json()["subsonic-response"]["user"] == {
        "username": "thomas",
        "adminRole": True,
        "downloadRole": True,
    }
    # /Users/Me, not /Users/{id}: it answers for whoever the token belongs
    # to and needs no elevation.
    assert calls[0][1].endswith("/Users/Me")


def test_get_user_reports_an_ordinary_listener_as_such(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client({"/Users/Me": {"Name": "rita", "Policy": {}}})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getUser.view?username=rita")
    user = r.json()["subsonic-response"]["user"]
    # Downloading is a policy of its own, off unless granted.
    assert user["adminRole"] is False and user["downloadRole"] is False


def test_get_users_lists_the_servers_accounts(client, jellyfin_session, monkeypatch):
    """getUsers.view backs the cast-permissions admin UI's account picker
    (see docs/plans/cast-permissions.md). /Users is admin-only, so a non-admin
    would get Jellyfin's own refusal through instead."""
    fake_client, calls = _fake_jf_client(
        {
            "/Users": [
                {"Name": "thomas", "Policy": {"IsAdministrator": True}},
                {"Name": "rita", "Policy": {}},
            ]
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getUsers.view")

    assert r.json()["subsonic-response"]["users"]["user"] == [
        {"username": "thomas", "adminRole": True},
        {"username": "rita", "adminRole": False},
    ]
    assert calls[0][1].endswith("/Users")


def test_map_song_detail_carries_what_the_track_info_sheet_needs():
    """The single-track lookup answers with everything Jellyfin holds, in
    OpenSubsonic's own field names — see _map_song_detail()."""
    item = {
        "Id": "song-1",
        "Name": "Song",
        "Artists": ["A", "B"],
        "AlbumArtist": "A",
        "ArtistItems": [{"Id": "a1", "Name": "A"}],
        "AlbumArtists": [{"Id": "a1", "Name": "A"}],
        "Genres": ["Rock", "Pop"],
        "SortName": "song",
        "DateCreated": "2026-01-02T03:04:05.000Z",
        "UserData": {"LastPlayedDate": "2026-02-03T04:05:06.000Z", "PlayCount": 3},
        "ProviderIds": {"MusicBrainzTrack": "mb-1"},
        "MediaSources": [
            {
                "Path": "/music/a/song.flac",
                "Size": 12345,
                "Container": "flac",
                "Bitrate": 900000,
                "MediaStreams": [
                    # The audio stream is picked out by type, not by
                    # position: a file with embedded artwork carries a
                    # video stream first.
                    {"Type": "Video", "BitDepth": 8},
                    {"Type": "Audio", "BitDepth": 24, "SampleRate": 96000, "Channels": 2},
                ],
            }
        ],
    }

    song = jellyfin_bridge._map_song_detail(item)

    assert song["path"] == "/music/a/song.flac"
    assert song["size"] == 12345
    assert song["bitDepth"] == 24
    assert song["samplingRate"] == 96000
    assert song["channelCount"] == 2
    assert song["created"] == "2026-01-02T03:04:05.000Z"
    assert song["played"] == "2026-02-03T04:05:06.000Z"
    assert song["sortName"] == "song"
    assert song["musicBrainzId"] == "mb-1"
    assert song["genres"] == [{"name": "Rock"}, {"name": "Pop"}]
    assert song["artists"] == [{"id": "a1", "name": "A"}]
    assert song["albumArtists"] == [{"id": "a1", "name": "A"}]
    assert song["displayArtist"] == "A, B"
    assert song["displayAlbumArtist"] == "A"
    # Everything a row already needed is still there.
    assert song["title"] == "Song"
    assert song["bitRate"] == 900


def test_map_song_detail_omits_what_the_server_did_not_report():
    """An empty row reads as "this track has no sample rate", which is a
    different statement from "this server does not report one"."""
    song = jellyfin_bridge._map_song_detail({"Id": "song-1", "Name": "Song"})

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
        "artists",
        "albumArtists",
        "displayArtist",
        "displayAlbumArtist",
    ):
        assert field not in song


def test_song_lists_carry_the_files_own_figures():
    """The bitrate is what the local quality setting decides on - without it
    every lossy Jellyfin track played untouched - and size, sample rate and
    path back a song-table column each. See _SONG_LIST_FIELDS."""
    item = {
        "Id": "song-1",
        "Name": "Song",
        "MediaSources": [
            {
                "Path": "/music/a/song.flac",
                "Size": 12345,
                "Container": "flac",
                "Bitrate": 900000,
                "MediaStreams": [
                    {"Type": "Video", "BitDepth": 8},
                    {"Type": "Audio", "BitDepth": 24, "SampleRate": 96000, "Channels": 2},
                ],
            }
        ],
    }

    song = jellyfin_bridge._map_song(item)

    assert song["bitRate"] == 900
    assert song["size"] == 12345
    assert song["path"] == "/music/a/song.flac"
    assert song["samplingRate"] == 96000
    assert song["bitDepth"] == 24
    assert "channelCount" not in song


def test_song_lists_ask_jellyfin_for_the_media_sources():
    assert "MediaSources" in jellyfin_bridge._SONG_LIST_FIELDS.split(",")


def test_song_lists_carry_the_two_column_fields_that_cost_nothing():
    """Added and last played back a song-table column each and are already
    in hand: DateCreated is one scalar asked for with the list (see
    _SONG_LIST_FIELDS), LastPlayedDate rides along in UserData."""
    item = {
        "Id": "song-1",
        "Name": "Song",
        "DateCreated": "2026-04-25T18:51:26.4738000Z",
        "UserData": {"PlayCount": 3, "LastPlayedDate": "2026-09-10T16:45:53.0472277Z"},
    }

    song = jellyfin_bridge._map_song(item)

    assert song["created"] == "2026-04-25T18:51:26.4738000Z"
    assert song["played"] == "2026-09-10T16:45:53.0472277Z"


def test_song_lists_omit_a_last_played_the_server_never_recorded():
    """Jellyfin leaves LastPlayedDate out entirely for a track that has
    never been played — the column reads blank, not 1970."""
    song = jellyfin_bridge._map_song(
        {"Id": "song-1", "Name": "Song", "UserData": {"PlayCount": 0, "Played": False}}
    )

    assert "played" not in song
    assert "created" not in song


def test_song_lists_keep_the_format_without_asking_for_media_sources():
    """A response without MediaSources still has the container on the item
    itself - without this the format column was blank for every Jellyfin
    library, back when the lists did not ask for them."""
    song = jellyfin_bridge._map_song({"Id": "song-1", "Name": "Song", "Container": "flac"})

    assert song["suffix"] == "flac"


def test_get_song_answers_with_the_detailed_mapping(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(
        {
            "/Items/song-1": {
                "Id": "song-1",
                "Name": "Song",
                "MediaSources": [{"Path": "/music/a/song.flac"}],
            }
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getSong.view?id=song-1")

    assert r.json()["subsonic-response"]["song"]["path"] == "/music/a/song.flac"


def test_stream_view_forwards_the_files_length(client, jellyfin_session, monkeypatch):
    """Safari plays a media response through only when it knows its length -
    see docs/investigations/phone-and-browser/safari-transcode-jumps-to-start.md."""
    fake_client, _ = _mock_binary_httpx_client({"content-length": "3"})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/stream.view?id=9001")

    assert r.headers["content-length"] == "3"


def test_stream_view_drops_the_length_of_a_compressed_body(client, jellyfin_session, monkeypatch):
    """httpx hands the body over decompressed, so the upstream length no
    longer matches it."""
    fake_client, _ = _mock_binary_httpx_client({"content-length": "2", "content-encoding": "gzip"})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/stream.view?id=9001")

    assert r.headers.get("content-length") != "2"
    assert r.content == b"abc"


def test_cover_art_never_forwards_a_length(client, jellyfin_session, monkeypatch):
    """The reason content-length is skipped at all: an image endpoint whose
    length and body disagreed crashed the response (see bridge.py's SKIP_RESP_HEADERS)."""
    fake_client, _ = _mock_binary_httpx_client({"content-length": "999"})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    r = client.get("/rest/getCoverArt.view?id=2001")

    assert r.headers.get("content-length") != "999"


# ── Libraries (musicFolderId) ────────────────────────────────────────────────

_VIEWS = {
    "Items": [
        {"Id": "lib1", "Name": "Music", "CollectionType": "music"},
        {"Id": "films", "Name": "Films", "CollectionType": "movies"},
        {"Id": "lib2", "Name": "Audiophile", "CollectionType": "music"},
        {"Id": "mixed", "Name": "Mixed"},
    ]
}


def _library_client(libraries: dict[tuple, list[dict]]):
    """A Jellyfin that answers /UserViews with _VIEWS, and an /Items or
    /Artists listing from `libraries`, keyed by (path, parent id) or
    (path, parent id, IncludeItemTypes) - "" as parent for the unscoped
    listing. Listings honour StartIndex/Limit and report their
    TotalRecordCount, so paging across libraries is checked against real
    slices rather than canned pages."""
    calls: list[tuple[str, dict]] = []

    async def fake_request(method, url, headers=None, params=None, json=None):
        params = params or {}
        path = url.removeprefix("http://jf:8096")
        calls.append((path, params))
        if path == "/UserViews":
            payload = _VIEWS
        else:
            parent = params.get("ParentId") or params.get("parentId") or ""
            kind = params.get("IncludeItemTypes", "")
            items = libraries.get((path, parent, kind), libraries.get((path, parent), []))
            start = int(params.get("StartIndex", 0))
            limit = int(params.get("Limit", len(items)))
            payload = {"Items": items[start : start + limit], "TotalRecordCount": len(items)}
        response = MagicMock()
        response.raise_for_status = MagicMock()
        response.content = b"1"
        response.json = MagicMock(return_value=payload)
        return response

    fake = MagicMock()
    fake.request = fake_request
    return fake, calls


def _albums(*names: str) -> list[dict]:
    return [{"Id": n, "Name": n.upper(), "SortName": n, "Type": "MusicAlbum"} for n in names]


def test_get_music_folders_lists_only_the_users_music_libraries(
    client, jellyfin_session, monkeypatch
):
    fake, calls = _library_client({})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    body = client.get("/rest/getMusicFolders.view").json()["subsonic-response"]

    assert body["musicFolders"]["musicFolder"] == [
        {"id": "lib1", "name": "Music"},
        {"id": "lib2", "name": "Audiophile"},
    ]
    # The user's own views, not the admin-only library list.
    assert calls == [("/UserViews", {"userId": "u1"})]


def test_scoped_handlers_without_an_id_send_todays_request(client, jellyfin_session, monkeypatch):
    fake, calls = _library_client({})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    for url in (
        "/rest/getAlbumList2.view?type=newest",
        "/rest/getArtists.view",
        "/rest/search3.view?query=&songCount=10&albumCount=0&artistCount=0",
        "/rest/getStarred2.view",
    ):
        calls.clear()
        assert client.get(url).json()["subsonic-response"]["status"] == "ok", url
        assert calls, url
        for path, params in calls:
            assert path == "/Items", url
            assert "ParentId" not in params, url


def test_one_folder_scopes_the_album_list_with_parent_id(client, jellyfin_session, monkeypatch):
    fake, calls = _library_client({("/Items", "lib2"): _albums("x", "y", "z")})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    r = client.get("/rest/getAlbumList2.view?type=newest&size=2&offset=1&musicFolderId=lib2")

    albums = r.json()["subsonic-response"]["albumList2"]["album"]
    assert [a["id"] for a in albums] == ["y", "z"]
    listing = [params for path, params in calls if path == "/Items"]
    assert len(listing) == 1
    assert listing[0]["ParentId"] == "lib2"
    assert (listing[0]["StartIndex"], listing[0]["Limit"]) == ("1", "2")
    assert listing[0]["SortBy"] == "DateCreated"


def test_two_folders_merge_the_album_list_in_sort_order(client, jellyfin_session, monkeypatch):
    fake, calls = _library_client(
        {
            ("/Items", "lib1"): _albums("a", "c", "e", "g"),
            ("/Items", "lib2"): _albums("b", "d", "f"),
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    r = client.get(
        "/rest/getAlbumList2.view?type=alphabeticalByName&size=3&offset=2"
        "&musicFolderId=lib1&musicFolderId=lib2"
    )

    albums = r.json()["subsonic-response"]["albumList2"]["album"]
    assert [a["id"] for a in albums] == ["c", "d", "e"]
    # Every library from the top, as far as the page reaches.
    listing = [params for path, params in calls if path == "/Items"]
    assert sorted(p["ParentId"] for p in listing) == ["lib1", "lib2"]
    assert all((p["StartIndex"], p["Limit"]) == ("0", "5") for p in listing)


def test_paging_the_album_list_across_folders_loses_nothing(client, jellyfin_session, monkeypatch):
    """Jellyfin's own sort order can disagree with the merge's key (here
    lib1 lists "z" before "a"); paged one album at a time, every album still
    turns up exactly once."""
    fake, _ = _library_client(
        {
            ("/Items", "lib1"): _albums("z", "a", "m"),
            ("/Items", "lib2"): _albums("k", "l"),
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    seen = []
    for offset in range(5):
        r = client.get(
            "/rest/getAlbumList2.view?type=alphabeticalByName&size=1"
            f"&offset={offset}&musicFolderId=lib1&musicFolderId=lib2"
        )
        seen += [a["id"] for a in r.json()["subsonic-response"]["albumList2"]["album"]]

    assert sorted(seen) == ["a", "k", "l", "m", "z"]


def test_two_folders_merge_newest_first(client, jellyfin_session, monkeypatch):
    def dated(name: str, date: str) -> dict:
        return {"Id": name, "Name": name, "DateCreated": date}

    fake, _ = _library_client(
        {
            ("/Items", "lib1"): [dated("old", "2020-01-01"), dated("older", "2019-01-01")],
            ("/Items", "lib2"): [dated("new", "2024-01-01"), dated("mid", "2021-01-01")],
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    r = client.get(
        "/rest/getAlbumList2.view?type=newest&size=3&musicFolderId=lib1&musicFolderId=lib2"
    )

    albums = r.json()["subsonic-response"]["albumList2"]["album"]
    assert [a["id"] for a in albums] == ["new", "mid", "old"]


def test_two_folders_draw_random_albums_from_both(client, jellyfin_session, monkeypatch):
    fake, calls = _library_client(
        {("/Items", "lib1"): _albums("a", "b", "c"), ("/Items", "lib2"): _albums("x", "y", "z")}
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    r = client.get(
        "/rest/getAlbumList2.view?type=random&size=4&musicFolderId=lib1&musicFolderId=lib2"
    )

    albums = r.json()["subsonic-response"]["albumList2"]["album"]
    assert len(albums) == 4
    assert {a["id"] for a in albums} <= {"a", "b", "c", "x", "y", "z"}
    listing = [params for path, params in calls if path == "/Items"]
    assert sorted(p["ParentId"] for p in listing) == ["lib1", "lib2"]
    assert all(p["SortBy"] == "Random" and p["Limit"] == "4" for p in listing)


def test_a_library_the_user_cannot_see_fails_the_request_with_70(
    client, jellyfin_session, monkeypatch
):
    fake, calls = _library_client({})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    for url in (
        "/rest/getAlbumList2.view?musicFolderId=lib1&musicFolderId=films",
        "/rest/getArtists.view?musicFolderId=nope",
        "/rest/search3.view?query=a&musicFolderId=nope",
        "/rest/getStarred2.view?musicFolderId=nope",
    ):
        calls.clear()
        body = client.get(url).json()["subsonic-response"]
        assert body["status"] == "failed", url
        assert body["error"]["code"] == 70, url
        assert "not found or not accessible" in body["error"]["message"]
        # Refused before anything was listed.
        assert all(path == "/UserViews" for path, _ in calls), url


def test_the_library_list_is_asked_once_per_session(client, jellyfin_session, monkeypatch):
    fake, calls = _library_client({})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    client.get("/rest/getAlbumList2.view?musicFolderId=lib1")
    client.get("/rest/getStarred2.view?musicFolderId=lib2")

    assert [path for path, _ in calls].count("/UserViews") == 1


def test_a_library_added_since_the_list_was_cached_is_found(client, jellyfin_session, monkeypatch):
    fake, _ = _library_client({})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)
    jellyfin_session.media.music_folders = [{"id": "lib1", "name": "Music"}]

    body = client.get("/rest/getAlbumList2.view?musicFolderId=lib2").json()["subsonic-response"]

    assert body["status"] == "ok"


def test_two_folders_merge_their_artists(client, jellyfin_session, monkeypatch):
    shared = {"Id": "both", "Name": "Both", "SortName": "both"}
    fake, calls = _library_client(
        {
            ("/Artists", "lib1"): [
                {"Id": "zed", "Name": "Zed", "SortName": "zed"},
                shared,
                {"Id": "air", "Name": "Air", "SortName": "air"},
            ],
            ("/Artists", "lib2"): [shared, {"Id": "abba", "Name": "ABBA", "SortName": "abba"}],
            ("/Items", "lib1", "MusicAlbum"): [
                {"Id": "al1", "AlbumArtists": [{"Id": "both"}]},
                {"Id": "al2", "AlbumArtists": [{"Id": "zed"}]},
            ],
            ("/Items", "lib2", "MusicAlbum"): [{"Id": "al3", "AlbumArtists": [{"Id": "both"}]}],
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    r = client.get("/rest/getArtists.view?musicFolderId=lib1&musicFolderId=lib2")

    index = r.json()["subsonic-response"]["artists"]["index"]
    artists = [a for entry in index for a in entry["artist"]]
    # One alphabet across both libraries, not one library after the other.
    assert [a["id"] for a in artists] == ["abba", "air", "both", "zed"]
    counts = {a["id"]: a["albumCount"] for a in artists}
    assert counts == {"abba": 0, "air": 0, "both": 2, "zed": 1}
    # Artists sit outside the library folders: /Artists, never /Items.
    artist_calls = [params for path, params in calls if path == "/Artists"]
    assert sorted(p["parentId"] for p in artist_calls) == ["lib1", "lib2"]
    assert not any(p.get("IncludeItemTypes") == "MusicArtist" for _, p in calls)


def test_two_folders_page_search_results_through_both(client, jellyfin_session, monkeypatch):
    def songs(*ids: str) -> list[dict]:
        return [{"Id": i, "Name": i, "Type": "Audio"} for i in ids]

    fake, calls = _library_client(
        {("/Items", "lib1"): songs("s1", "s2", "s3"), ("/Items", "lib2"): songs("t1", "t2")}
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    def page(offset: int) -> dict:
        return client.get(
            f"/rest/search3.view?query=&songCount=2&albumCount=0&artistCount=0"
            f"&songOffset={offset}&musicFolderId=lib1&musicFolderId=lib2"
        ).json()["subsonic-response"]["searchResult3"]

    pages = [page(offset) for offset in (0, 2, 4)]

    assert [[s["id"] for s in p["song"]] for p in pages] == [["s1", "s2"], ["s3", "t1"], ["t2"]]
    # The bulk load's progress bar counts against every library's songs.
    assert {p["totalRecordCount"] for p in pages} == {5}
    assert all(p.get("ParentId") in ("lib1", "lib2") for path, p in calls if path == "/Items")


def test_scoped_search_finds_artists_through_the_artists_endpoint(
    client, jellyfin_session, monkeypatch
):
    fake, calls = _library_client({("/Artists", "lib1"): [{"Id": "a1", "Name": "Air"}]})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    r = client.get(
        "/rest/search3.view?query=air&songCount=0&albumCount=0&artistCount=5&musicFolderId=lib1"
    )

    result = r.json()["subsonic-response"]["searchResult3"]
    assert [a["id"] for a in result["artist"]] == ["a1"]
    artist_call = next(params for path, params in calls if path == "/Artists")
    assert artist_call["searchTerm"] == "air" and artist_call["parentId"] == "lib1"


def test_two_folders_merge_starred_items(client, jellyfin_session, monkeypatch):
    fake, calls = _library_client(
        {
            ("/Items", "lib1", "Audio"): [{"Id": "s1", "Name": "S", "Type": "Audio"}],
            ("/Items", "lib2", "Audio"): [{"Id": "s2", "Name": "T", "Type": "Audio"}],
            ("/Items", "lib2", "MusicAlbum"): _albums("b"),
            ("/Artists", "lib1"): [{"Id": "a1", "Name": "A"}],
            ("/Artists", "lib2"): [{"Id": "a1", "Name": "A"}],
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    r = client.get("/rest/getStarred2.view?musicFolderId=lib1&musicFolderId=lib2")

    starred = r.json()["subsonic-response"]["starred2"]
    assert [s["id"] for s in starred["song"]] == ["s1", "s2"]
    assert [a["id"] for a in starred["album"]] == ["b"]
    assert [a["id"] for a in starred["artist"]] == ["a1"]
    listings = [p for path, p in calls if "Filters" in p]
    assert all(p["Filters"] == "IsFavorite" for p in listings)
    parents = sorted(p.get("ParentId") or p.get("parentId") for p in listings)
    # Songs, albums, track artists and album artists, in each library.
    assert parents == ["lib1"] * 4 + ["lib2"] * 4


def test_a_librarys_artists_include_those_only_credited_on_albums(
    client, jellyfin_session, monkeypatch
):
    # /Artists alone left out every artist that only appears as an album's
    # artist - over a thousand on the live test library.
    fake, _ = _library_client(
        {
            ("/Artists", "lib1"): [
                {"Id": "air", "Name": "Air", "SortName": "air"},
                {"Id": "cat", "Name": "Cat", "SortName": "cat"},
            ],
            ("/Artists/AlbumArtists", "lib1"): [
                {"Id": "bjork", "Name": "Björk", "SortName": "bjork"},
                {"Id": "cat", "Name": "Cat", "SortName": "cat"},
            ],
        }
    )
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    r = client.get("/rest/getArtists.view?musicFolderId=lib1")
    index = r.json()["subsonic-response"]["artists"]["index"]
    assert [a["id"] for i in index for a in i["artist"]] == ["air", "bjork", "cat"]

    r = client.get(
        "/rest/search3.view?query=a&musicFolderId=lib1"
        "&songCount=0&albumCount=0&artistCount=2&artistOffset=1"
    )
    found = r.json()["subsonic-response"]["searchResult3"]
    assert [a["id"] for a in found["artist"]] == ["bjork", "cat"]


async def test_party_library_dict_params_carry_several_folders(jellyfin_session, monkeypatch):
    """core/party_library.py calls the bridge with a plain dict, where
    several ids arrive as a list rather than as repeated query keys."""
    fake, _ = _library_client({("/Items", "lib1"): _albums("a"), ("/Items", "lib2"): _albums("b")})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)
    media = jellyfin_session.media

    both = await jellyfin_bridge.call(
        "getAlbumList2.view", {"musicFolderId": ["lib1", "lib2"]}, media
    )
    one = await jellyfin_bridge.call("getAlbumList2.view", {"musicFolderId": "lib2"}, media)

    assert [a["id"] for a in both["albumList2"]["album"]] == ["a", "b"]
    assert [a["id"] for a in one["albumList2"]["album"]] == ["b"]


def test_folder_ids_reads_query_params_and_plain_dicts():
    from starlette.datastructures import QueryParams

    assert bridge.folder_ids(QueryParams("musicFolderId=1&musicFolderId=2")) == ["1", "2"]
    assert bridge.folder_ids(QueryParams("type=random")) == []
    assert bridge.folder_ids({"musicFolderId": ["1", "2"]}) == ["1", "2"]
    assert bridge.folder_ids({"musicFolderId": "3"}) == ["3"]
    assert bridge.folder_ids({"musicFolderId": ""}) == []
    assert bridge.folder_ids({}) == []


def test_the_musicbrainz_ids_are_the_recordings_and_the_artists():
    # Since 10.9 MusicBrainzTrack is the release track; the recording, which
    # Subsonic's musicBrainzId means, is MusicBrainzRecording.
    ids = {"MusicBrainzRecording": "rec-1", "MusicBrainzTrack": "track-1"}
    song = jellyfin_bridge._map_song({"Id": "s", "ProviderIds": ids})
    assert song["musicBrainzId"] == "rec-1"
    artist = jellyfin_bridge._map_artist({"Id": "a", "ProviderIds": {"MusicBrainzArtist": "art-1"}})
    assert artist["musicBrainzId"] == "art-1"
    assert "ProviderIds" in jellyfin_bridge._SONG_LIST_FIELDS.split(",")


# ── Fields of album queries, scans and kept listings ─────────────────────────


@pytest.mark.parametrize(
    "path",
    [
        "getAlbumList2.view?type=newest",
        "getArtist.view?id=artist-1",
        "getStarred2.view",
        "getStarred2.view?musicFolderId=lib1",
        "search3.view?query=x",
        "search3.view?query=x&musicFolderId=lib1",
    ],
)
def test_every_album_query_asks_for_what_an_album_needs(
    client, jellyfin_session, monkeypatch, path
):
    # Jellyfin leaves these out unless asked, and an album without ChildCount
    # read "0 songs".
    fake, calls = _library_client({})
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake)

    client.get(f"/rest/{path}")

    asked = [p["Fields"] for _, p in calls if "MusicAlbum" in p.get("IncludeItemTypes", "")]
    assert asked
    for fields in asked:
        assert {"Genres", "DateCreated", "ChildCount", "SortName"} <= set(fields.split(","))


def _music_library(status: str) -> dict:
    return {
        "/Library/VirtualFolders": [
            {"CollectionType": "music", "ItemId": "lib-music", "RefreshStatus": status}
        ]
    }


def test_a_queued_scan_counts_as_running(client, jellyfin_session, monkeypatch):
    fake_client, _calls = _fake_jf_client(_music_library("Queued"))
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)

    status = client.get("/rest/getScanStatus.view").json()["subsonic-response"]["scanStatus"]
    assert status == {"scanning": True}


@pytest.mark.parametrize(
    "endpoint, status, kept",
    [("startScan", "Idle", False), ("getScanStatus", "Active", True)]
    + [("getScanStatus", "Idle", False)],
)
def test_a_scan_drops_the_kept_listings(
    client, jellyfin_session, monkeypatch, endpoint, status, kept
):
    fake_client, _calls = _fake_jf_client(_music_library(status))
    monkeypatch.setattr(jellyfin_bridge, "_get_client", lambda: fake_client)
    monkeypatch.setitem(bridge._prefixes, ("listing",), (time.monotonic(), ["old"], True))

    client.get(f"/rest/{endpoint}.view")

    assert (("listing",) in bridge._prefixes) is kept
