"""core/party_library.py: guests' library lookups answered by the media
server itself while the host casts - Navidrome directly, Jellyfin and Plex
through their bridges - in the shape the host's window answers them in."""

from unittest.mock import AsyncMock

import httpx
import pytest

from core import party_library
from media import jellyfin_bridge, plex_bridge
from media.base import Track
from media.jellyfin import JellyfinClient
from media.login_errors import SubsonicError
from media.plex import PlexClient
from media.subsonic import SubsonicClient

SEARCH_RESULT = {
    "searchResult3": {
        "song": [
            {
                "id": "s1",
                "title": "Harbor Lights",
                "artist": "The Tide",
                "album": "Low Water",
                "duration": 201,
                "coverArt": "al-1",
            }
        ],
        "album": [
            {
                "id": "al-1",
                "name": "Low Water",
                "artist": "The Tide",
                "year": 2019,
                "coverArt": "al-1",
            }
        ],
    }
}


@pytest.fixture
def navidrome(monkeypatch):
    media = SubsonicClient("http://navidrome:4533", user="u", password="p")
    asked = []

    def fake_get(endpoint, **params):
        asked.append((endpoint, params))
        if endpoint == "getAlbum.view":
            return {
                "album": {
                    **SEARCH_RESULT["searchResult3"]["album"][0],
                    "song": SEARCH_RESULT["searchResult3"]["song"],
                }
            }
        return SEARCH_RESULT

    monkeypatch.setattr(media, "_get", fake_get)
    return media, asked


async def test_songs_come_back_as_the_window_would_answer(navidrome):
    media, asked = navidrome
    result = await party_library.search_songs(media, "harbor", 30, 10)
    assert result["items"] == [
        {
            "id": "s1",
            "title": "Harbor Lights",
            "artist": "The Tide",
            "album": "Low Water",
            "duration": 201,
            "cover_art_id": "al-1",
        }
    ]
    endpoint, params = asked[0]
    assert endpoint == "search3.view"
    assert params["query"] == "harbor"
    assert (params["songCount"], params["songOffset"]) == ("10", "30")
    # Only songs: an album or artist list nobody shows is work for nothing.
    assert (params["albumCount"], params["artistCount"]) == ("0", "0")


async def test_albums_come_back_as_the_window_would_answer(navidrome):
    media, asked = navidrome
    result = await party_library.search_albums(media, "low", 0, 20)
    assert result["items"] == [
        {
            "id": "al-1",
            "name": "Low Water",
            "artist": "The Tide",
            "year": 2019,
            "cover_art_id": "al-1",
        }
    ]
    assert asked[0][1]["songCount"] == "0"


async def test_an_album_comes_with_its_songs(navidrome):
    media, _ = navidrome
    result = await party_library.get_album(media, "al-1")
    assert result["album"]["name"] == "Low Water"
    assert [s["title"] for s in result["songs"]] == ["Harbor Lights"]


@pytest.mark.parametrize(
    ("bridge", "media"),
    [
        (jellyfin_bridge, JellyfinClient("http://jf:8096", token="t", user_id="u")),
        (plex_bridge, PlexClient("http://plex:32400", token="t")),
    ],
)
async def test_jellyfin_and_plex_answer_through_their_bridges(monkeypatch, bridge, media):
    asked = []

    async def fake_search3(params, client):
        asked.append((params, client))
        return SEARCH_RESULT

    monkeypatch.setitem(bridge._HANDLERS, "search3.view", fake_search3)
    result = await party_library.search_songs(media, "harbor", 0, 10)
    assert [s["title"] for s in result["items"]] == ["Harbor Lights"]
    assert asked[0][1] is media
    assert asked[0][0]["query"] == "harbor"


async def test_a_song_is_looked_up_by_id(monkeypatch):
    media = SubsonicClient("http://navidrome:4533", user="u", password="p")
    monkeypatch.setattr(
        media, "get_track", lambda song_id: Track(id=song_id, title="T", artist="A", duration=3)
    )
    song = await party_library.get_song(media, "z")
    assert (song["id"], song["title"], song["artist"]) == ("z", "T", "A")


# ── Libraries guests may use (#108) ──────────────────────────────────────────


@pytest.fixture
def two_libraries(monkeypatch):
    """Album al-1 is in library 1, al-2 in library 2; song s1 is on al-1."""
    party_library.forget_allowed()
    media = SubsonicClient("http://navidrome:4533", user="u", password="p")
    asked = []
    albums = {"1": [{"id": "al-1"}], "2": [{"id": "al-2"}]}

    def fake_get(endpoint, **params):
        asked.append((endpoint, params))
        if endpoint == "getAlbumList2.view":
            folders = params.get("musicFolderId") or ["1", "2"]
            every = [a for f in folders for a in albums[f]]
            offset, size = int(params["offset"]), int(params["size"])
            return {"albumList2": {"album": every[offset : offset + size]}}
        if endpoint == "getSong.view":
            return {"song": {"id": params["id"], "albumId": "al-1"}}
        if endpoint == "getAlbum.view":
            return {"album": {"id": params["id"], "name": "Low Water", "song": []}}
        return SEARCH_RESULT

    monkeypatch.setattr(media, "_get", fake_get)
    yield media, asked
    party_library.forget_allowed()


async def test_guests_search_only_the_allowed_libraries(two_libraries):
    media, asked = two_libraries
    await party_library.search_songs(media, "harbor", 0, 10, ["2", "3"])
    await party_library.search_albums(media, "harbor", 0, 10, [])
    assert asked[0][1]["musicFolderId"] == ["2", "3"]
    assert "musicFolderId" not in asked[1][1]


async def test_an_album_outside_the_allowed_libraries_is_not_there(two_libraries):
    media, _ = two_libraries
    assert (await party_library.get_album(media, "al-1", ["2"]))["album"] is None
    assert (await party_library.get_album(media, "al-2", ["2"]))["album"] is not None
    assert (await party_library.get_album(media, "al-1", []))["album"] is not None


async def test_a_song_may_be_wished_for_only_from_an_allowed_library(two_libraries):
    media, asked = two_libraries
    assert await party_library.song_allowed(media, "s1", []) is True
    assert [endpoint for endpoint, _ in asked] == ["getSong.view"]
    assert await party_library.song_allowed(media, "s1", ["2"]) is False
    assert await party_library.song_allowed(media, "s1", ["1"]) is True


def _http_error(status):
    request = httpx.Request("GET", "http://media")
    return httpx.HTTPStatusError("", request=request, response=httpx.Response(status))


@pytest.mark.parametrize(
    "error",
    [SubsonicError(70, "data not found"), _http_error(404), _http_error(400), ValueError("gone")],
)
async def test_a_song_the_server_does_not_have_cannot_be_wished_for(monkeypatch, error):
    monkeypatch.setattr(party_library, "subsonic_call", AsyncMock(side_effect=error))
    assert await party_library.song_allowed(object(), "gone", []) is False


@pytest.mark.parametrize(
    "error", [SubsonicError(40, "wrong login"), _http_error(502), httpx.ConnectError("down")]
)
async def test_a_server_that_does_not_answer_is_not_a_missing_song(monkeypatch, error):
    monkeypatch.setattr(party_library, "subsonic_call", AsyncMock(side_effect=error))
    with pytest.raises(type(error)):
        await party_library.song_allowed(object(), "s1", [])


async def test_no_library_left_for_guests_opens_nothing(two_libraries):
    """None of the guests' libraries shown by the host: nothing, rather than
    the empty list's every library of the main server."""
    media, asked = two_libraries
    none = [party_library.NO_LIBRARY]
    assert (await party_library.search_songs(media, "harbor", 0, 10, none))["items"] == []
    assert (await party_library.search_albums(media, "harbor", 0, 10, none))["items"] == []
    assert (await party_library.get_album(media, "al-1", none))["album"] is None
    assert await party_library.song_allowed(media, "s1", none) is False
    assert party_library.server_released("al-1", none) is False
    assert asked == []


async def test_the_allowed_albums_are_asked_for_once_until_forgotten(two_libraries):
    media, asked = two_libraries
    await party_library.allowed_albums(media, ["2"])
    await party_library.allowed_albums(media, ["2"])
    assert sum(1 for endpoint, _ in asked if endpoint == "getAlbumList2.view") == 1
    party_library.forget_allowed()
    await party_library.allowed_albums(media, ["2"])
    assert sum(1 for endpoint, _ in asked if endpoint == "getAlbumList2.view") == 2


async def test_the_allowed_albums_are_read_page_by_page(two_libraries, monkeypatch):
    media, _ = two_libraries
    monkeypatch.setattr(party_library, "_ALBUM_PAGE", 1)
    assert await party_library.allowed_albums(media, ["1", "2"]) == {"al-1", "al-2"}
