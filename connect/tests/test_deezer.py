"""Tests for core/deezer.py and routes/deezer.py — parsing Deezer's track
and genre objects, picking the right artist, its in-body errors, and the
route's mapping of failures onto status codes."""

from unittest.mock import AsyncMock, patch

import httpx
import pytest

from core import deezer


@pytest.fixture(autouse=True)
def _deezer_answers(monkeypatch):
    monkeypatch.setattr(deezer, "_status", {"available": True, "previews": True})
    monkeypatch.setattr(deezer, "_status_until", float("inf"))


def _response(payload: object, status: int = 200) -> httpx.Response:
    return httpx.Response(status, json=payload, request=httpx.Request("GET", deezer._BASE_URL))


def _patch_get(*payloads: object):
    return patch.object(
        deezer._client, "get", AsyncMock(side_effect=[_response(p) for p in payloads])
    )


def _track(title: str, artist: str, **extra) -> dict:
    return {"title": title, "artist": {"name": artist}, **extra}


# ── parsing ──────────────────────────────────────────────────────────────────


async def test_chart_tracks_use_the_short_title_and_carry_display_fields():
    entry = _track(
        "Get Lucky (Radio Edit)",
        "Daft Punk",
        title_short="Get Lucky",
        duration=248,
        album={"title": "Random Access Memories", "cover_medium": "https://img/250.jpg"},
    )
    with _patch_get({"data": [entry]}):
        tracks = await deezer.get_chart(0, 10)

    assert tracks == [
        {
            "title": "Get Lucky",
            "artist": "Daft Punk",
            "mbid": "",
            "album": "Random Access Memories",
            "coverArtUrl": "https://img/250.jpg",
            "duration": 248,
            "previewId": "",
        }
    ]


async def test_chart_drops_entries_without_a_title_or_artist():
    data = {
        "data": [
            _track("Teardrop", "Massive Attack"),
            _track("", "Massive Attack"),
            _track("Angel", "  "),
            {"title": "Risingson"},
            "not a dict",
        ]
    }
    with _patch_get(data):
        tracks = await deezer.get_chart(0, 10)
    assert [t["title"] for t in tracks] == ["Teardrop"]


async def test_chart_asks_for_the_genre_and_caps_the_limit():
    with _patch_get({"data": []}) as get:
        await deezer.get_chart(116, 5000)
    url = get.call_args.args[0]
    assert url.endswith("/chart/116/tracks")
    assert get.call_args.kwargs["params"] == {"limit": deezer._MAX_LIMIT}


async def test_genres_leave_out_audiobooks_and_pass_the_language():
    data = {
        "data": [
            {"id": 0, "name": "All"},
            {"id": 132, "name": "Pop"},
            {"id": 457, "name": "Audiobooks"},
            {"id": "x", "name": "Broken"},
        ]
    }
    with _patch_get(data) as get:
        genres = await deezer.get_genres("de")
    assert genres == [{"id": 0, "name": "All"}, {"id": 132, "name": "Pop"}]
    assert get.call_args.kwargs["headers"] == {"Accept-Language": "de"}


# ── artist ───────────────────────────────────────────────────────────────────


async def test_artist_prefers_the_exact_name_with_the_most_fans():
    # Deezer's own order put an obscure namesake first (see _find_artist).
    search = {
        "data": [
            {"id": 1, "name": "Radiohead Tribute", "nb_fan": 9_000_000},
            {"id": 2, "name": "Radiohead", "nb_fan": 484},
            {"id": 3, "name": "radiohead", "nb_fan": 4_000_000},
        ]
    }
    with _patch_get(search, {"data": [_track("Creep", "Radiohead")]}) as get:
        tracks = await deezer.get_artist_top("Radiohead", 10)
    assert get.call_args_list[1].args[0].endswith("/artist/3/top")
    assert [t["title"] for t in tracks] == ["Creep"]


async def test_artist_falls_back_to_the_top_hit_without_an_exact_match():
    search = {"data": [{"id": 7, "name": "Beyoncé"}, {"id": 8, "name": "Beyonce Tribute"}]}
    with _patch_get(search, {"data": []}) as get:
        await deezer.get_artist_top("beyonce", 10)
    assert get.call_args_list[1].args[0].endswith("/artist/7/top")


async def test_artist_top_keeps_one_version_of_each_song_and_still_fills_the_limit():
    search = {"data": [{"id": 3, "name": "Martin Garrix"}]}
    top = {
        "data": [
            _track("Animals", "Martin Garrix", id=1),
            _track("Scared to Be Lonely", "Martin Garrix", id=2),
            _track("Animals (Extended Mix)", "Martin Garrix", title_short="Animals", id=3),
            _track("Scared To Be Lonely", "Martin Garrix", id=4),
            _track("Tremor", "Martin Garrix", id=5),
            _track("Bouncybob", "Martin Garrix", id=6),
        ]
    }
    with _patch_get(search, top) as get:
        tracks = await deezer.get_artist_top("Martin Garrix", 3)
    assert get.call_args_list[1].kwargs["params"]["limit"] == 6
    assert [t["previewId"] for t in tracks] == ["deezer:1", "deezer:2", "deezer:5"]


async def test_unknown_artist_is_a_not_found_error():
    with _patch_get({"data": [], "total": 0}), pytest.raises(deezer.DeezerError) as e:
        await deezer.get_artist_top("nobody at all", 10)
    assert e.value.not_found


# ── errors ───────────────────────────────────────────────────────────────────


async def test_an_error_object_in_a_200_is_a_failure():
    quota = {"error": {"type": "Exception", "message": "Quota limit exceeded", "code": 4}}
    with _patch_get(quota), pytest.raises(deezer.DeezerError) as e:
        await deezer.get_chart(0, 10)
    assert not e.value.not_found
    assert "Quota" in str(e.value)


async def test_a_network_failure_is_a_deezer_error():
    down = AsyncMock(side_effect=httpx.ConnectError("down"))
    with patch.object(deezer._client, "get", down), pytest.raises(deezer.DeezerError) as e:
        await deezer.get_chart(0, 10)
    assert not e.value.not_found


# ── route ────────────────────────────────────────────────────────────────────


def test_songs_route_returns_the_chart(client):
    with _patch_get({"data": [_track("Believe", "Cher")]}):
        resp = client.get("/deezer/songs", params={"op": "charts", "genre": 132, "limit": 5})
    assert resp.status_code == 200
    assert resp.json()["tracks"][0]["title"] == "Believe"


def test_songs_route_needs_an_artist_for_the_artist_op(client):
    assert client.get("/deezer/songs", params={"op": "artist"}).status_code == 422


def test_songs_route_maps_an_unknown_artist_to_404_and_upstream_to_502(client):
    with _patch_get({"data": []}):
        resp = client.get("/deezer/songs", params={"op": "artist", "artist": "nobody"})
    assert resp.status_code == 404

    with patch.object(deezer._client, "get", AsyncMock(side_effect=httpx.ConnectError("x"))):
        resp = client.get("/deezer/songs", params={"op": "charts"})
    assert resp.status_code == 502


def test_genres_route(client):
    with _patch_get({"data": [{"id": 0, "name": "Alle"}]}):
        resp = client.get("/deezer/genres", params={"lang": "de"})
    assert resp.json() == {"genres": [{"id": 0, "name": "Alle"}]}


# ── radio and playlists ──────────────────────────────────────────────────────


async def test_radio_resolves_the_artist_and_asks_for_its_radio():
    search = {"data": [{"id": 27, "name": "Daft Punk", "nb_fan": 1}]}
    with _patch_get(search, {"data": [_track("Chase", "Giorgio Moroder")]}) as get:
        tracks = await deezer.get_artist_radio("Daft Punk", 30)
    assert get.call_args_list[1].args[0].endswith("/artist/27/radio")
    assert tracks[0]["artist"] == "Giorgio Moroder"


async def test_an_unknown_id_is_not_found_rather_than_upstream():
    no_data = {"error": {"type": "DataException", "message": "no data", "code": 800}}
    with _patch_get(no_data), pytest.raises(deezer.DeezerError) as e:
        await deezer.get_playlist_tracks(1)
    assert e.value.not_found


async def test_playlist_is_fetched_whole_not_cut_to_the_track_count():
    with _patch_get({"data": []}) as get:
        await deezer.get_playlist_tracks(42)
    assert get.call_args.args[0].endswith("/playlist/42/tracks")
    assert get.call_args.kwargs["params"] == {"limit": deezer._MAX_PLAYLIST_TRACKS}


def _playlist_entry(playlist_id: int, title: str, owner_key: str = "user") -> dict:
    return {
        "id": playlist_id,
        "title": title,
        "nb_tracks": 50,
        "picture_medium": "https://img/p.jpg",
        owner_key: {"name": "Deezer Editor"},
    }


async def test_empty_query_lists_the_popular_playlists():
    with _patch_get({"data": [_playlist_entry(1, "Hits"), {"id": 2, "title": ""}]}) as get:
        found = await deezer.search_playlists("")
    assert get.call_args.args[0].endswith("/chart/0/playlists")
    assert found == [
        {
            "id": 1,
            "title": "Hits",
            "owner": "Deezer Editor",
            "trackCount": 50,
            "pictureUrl": "https://img/p.jpg",
        }
    ]


async def test_a_query_searches_playlists():
    with _patch_get({"data": [_playlist_entry(3, "Deep House")]}) as get:
        found = await deezer.search_playlists("deep house")
    assert get.call_args.args[0].endswith("/search/playlist")
    assert get.call_args.kwargs["params"]["q"] == "deep house"
    assert [p["title"] for p in found] == ["Deep House"]


async def test_a_pasted_link_finds_that_one_playlist():
    with _patch_get(_playlist_entry(5648610682, "Chill House", owner_key="creator")) as get:
        found = await deezer.search_playlists("https://www.deezer.com/de/playlist/5648610682?x=1")
    assert get.call_args.args[0].endswith("/playlist/5648610682")
    assert found[0]["owner"] == "Deezer Editor"


async def test_a_share_link_is_followed_to_the_playlist():
    redirect = httpx.Response(
        302,
        headers={"location": "https://www.deezer.com/en/playlist/77?utm_source=share"},
        request=httpx.Request("GET", "https://link.deezer.com/s/abc"),
    )
    responses = [redirect, _response(_playlist_entry(77, "Shared"))]
    with patch.object(deezer._client, "get", AsyncMock(side_effect=responses)) as get:
        found = await deezer.search_playlists("https://link.deezer.com/s/abc")
    assert get.call_args_list[0].kwargs == {"follow_redirects": False}
    assert [p["id"] for p in found] == [77]


async def test_a_link_elsewhere_is_never_fetched():
    with patch.object(deezer._client, "get", AsyncMock()) as get:
        found = await deezer.search_playlists("http://192.168.1.1/playlist/5")
    assert found == []
    get.assert_not_called()


async def test_a_share_link_redirecting_off_deezer_is_not_followed_further():
    redirect = httpx.Response(
        302,
        headers={"location": "https://evil.example/playlist/5"},
        request=httpx.Request("GET", "https://link.deezer.com/s/abc"),
    )
    with patch.object(deezer._client, "get", AsyncMock(return_value=redirect)) as get:
        found = await deezer.search_playlists("https://link.deezer.com/s/abc")
    assert found == []
    assert get.call_count == 1


async def test_a_deezer_link_that_is_not_a_playlist_says_so():
    with pytest.raises(deezer.DeezerError) as e:
        await deezer.search_playlists("https://www.deezer.com/de/album/123")
    assert e.value.not_found


def test_songs_route_radio_and_playlist(client):
    search = {"data": [{"id": 27, "name": "Daft Punk"}]}
    with _patch_get(search, {"data": [_track("Chase", "Giorgio Moroder")]}):
        resp = client.get("/deezer/songs", params={"op": "radio", "artist": "Daft Punk"})
    assert resp.json()["tracks"][0]["title"] == "Chase"

    assert client.get("/deezer/songs", params={"op": "playlist"}).status_code == 422
    with _patch_get({"data": [_track("Believe", "Cher")]}):
        resp = client.get("/deezer/songs", params={"op": "playlist", "playlist": 9})
    assert resp.json()["tracks"][0]["artist"] == "Cher"


def test_playlists_route(client):
    with _patch_get({"data": [_playlist_entry(1, "Hits")]}):
        resp = client.get("/deezer/playlists")
    assert resp.json()["playlists"][0]["title"] == "Hits"


# ── previews ─────────────────────────────────────────────────────────────────


def _hit(artist: str, title: str, short: str | None = None, rank: int = 0, **extra) -> dict:
    return {
        "id": rank,
        "title": title,
        "title_short": short or title,
        "artist": {"name": artist},
        "rank": rank,
        "preview": f"https://cdn/preview-{rank}.mp3",
        "link": f"https://www.deezer.com/track/{rank}",
        **extra,
    }


def test_deezer_tracks_carry_their_id_for_a_later_preview():
    assert deezer._tracks({"data": [_hit("Cher", "Believe", rank=5)]})[0]["previewId"] == "deezer:5"


def test_preview_prefers_the_plain_version_over_a_more_popular_remix():
    hits = [
        _hit("Massive Attack", "Teardrop (Dub)", short="Teardrop", rank=900),
        _hit("Massive Attack", "Teardrop", rank=100),
    ]
    assert deezer.pick_preview(hits, "Massive Attack", "Teardrop")["rank"] == 100


def test_preview_falls_back_to_another_version_then_a_longer_title():
    remix = _hit("Cher", "Believe (Club Mix)", short="Believe", rank=2)
    longer = _hit("Cher", "Believe In Me", rank=9)
    assert deezer.pick_preview([longer, remix], "Cher", "Believe") is remix
    assert deezer.pick_preview([longer], "Cher", "Believe") is longer


def test_preview_needs_the_same_artist_and_a_preview():
    hits = [
        _hit("Sandstorm", "Teardrop", rank=999),
        _hit("Massive Attack", "Teardrop", rank=5, preview=""),
    ]
    assert deezer.pick_preview(hits, "Massive Attack", "Teardrop") is None


def test_preview_matching_ignores_case_accents_and_punctuation():
    hit = _hit("Sigur Rós", "Hoppípolla", rank=1)
    assert deezer.pick_preview([hit], "sigur ros", "Hoppipolla") is hit
    hyphen = _hit("Ne‐Yo", "So Sick", rank=1)
    assert deezer.pick_preview([hyphen], "Ne-Yo", "So Sick") is hyphen


async def test_preview_by_id_checks_that_track_and_hands_out_no_url():
    with _patch_get(_hit("Daft Punk", "Around the World", rank=3)) as get:
        found = await deezer.get_preview("", "", "deezer:3")
    assert get.call_args.args[0].endswith("/track/3")
    # The signed URL expires, so it is fetched again when it plays.
    assert found == "deezer:3"


async def test_a_preview_id_is_played_from_a_freshly_signed_url():
    with _patch_get(_hit("Cher", "Believe", rank=42)) as get:
        url = await deezer.preview_stream_url("deezer:42")
    assert get.call_args.args[0].endswith("/track/42")
    assert url == "https://cdn/preview-42.mp3"


async def test_a_broken_preview_id_has_no_audio_rather_than_failing():
    assert await deezer.preview_stream_url("deezer:nope") is None
    down = AsyncMock(side_effect=httpx.ConnectError("down"))
    with patch.object(deezer._client, "get", down):
        assert await deezer.preview_stream_url("deezer:42") is None


def test_preview_ids_are_told_from_library_ids():
    assert deezer.is_preview_id("deezer:42")
    assert not deezer.is_preview_id("42")
    assert not deezer.is_preview_id(None)


def test_preview_route(client):
    with _patch_get({"data": [_hit("Cher", "Believe", rank=7)]}) as get:
        resp = client.get("/previews/song", params={"artist": "Cher", "title": "Believe"})
    assert resp.json() == {"id": "deezer:7"}
    assert get.call_args.kwargs["params"]["q"] == "Cher Believe"

    with _patch_get({"data": []}):
        resp = client.get("/previews/song", params={"artist": "Nobody", "title": "Nothing"})
    assert resp.json() == {"id": ""}

    no_data = {"error": {"type": "DataException", "message": "no data", "code": 800}}
    with _patch_get(no_data):
        resp = client.get("/previews/song", params={"id": "deezer:1"})
    assert resp.json()["id"] == ""

    assert client.get("/previews/song", params={"artist": "Cher"}).status_code == 422


def test_the_waveform_of_a_preview_is_drawn_from_deezer_not_the_server(client, default_session):
    with (
        patch.object(deezer, "preview_stream_url", AsyncMock(return_value="https://cdn/p.mp3")),
        patch("core.waveform.get_waveform", AsyncMock(return_value=[0.5])) as get,
        patch.object(default_session.media, "get_stream_url") as server,
    ):
        resp = client.get("/waveform/deezer:42")
    assert resp.json() == {"peaks": [0.5]}
    get.assert_awaited_once_with("deezer:42", "https://cdn/p.mp3")
    server.assert_not_called()


# ── album (the album page's missing tracks) ──────────────────────────────────


def _album(album_id: int, title: str, artist: str, tracks: int) -> dict:
    return {
        "id": album_id,
        "title": title,
        "artist": {"name": artist},
        "nb_tracks": tracks,
        "link": f"https://www.deezer.com/album/{album_id}",
    }


def _album_track(track_id: int, title: str, position: int, disc: int = 1, **extra) -> dict:
    return {
        "id": track_id,
        "title": title,
        "artist": {"name": "Daft Punk"},
        "duration": 200,
        "track_position": position,
        "disk_number": disc,
        "preview": "https://cdn/p.mp3",
        **extra,
    }


@pytest.mark.parametrize(
    ("title", "base"),
    [
        ("Random Access Memories (10th Anniversary Edition)", "random access memories"),
        ("1989 (Deluxe)", "1989"),
        ("Abbey Road [Remastered]", "abbey road"),
        ("Rumours - Super Deluxe", "rumours"),
        ("1989 (Taylor's Version) (Deluxe)", "1989 taylors version"),
        ("1989 (Big Machine Radio Release Special)", "1989 big machine radio release special"),
        ("Live (at Wembley)", "live at wembley"),
        ("Song ()", "song"),
    ],
)
def test_album_base_drops_edition_suffixes_and_nothing_else(title, base):
    assert deezer.album_base(title) == base


async def test_album_takes_the_largest_edition_of_this_artists_album():
    search = {
        "data": [
            _album(1, "Random Access Memories", "Daft Punk", 13),
            _album(2, "Random Access Memories (10th Anniversary Edition)", "Daft Punk", 22),
            _album(3, "Random Access Memories", "Vitamin String Quartet", 30),
            _album(4, "Random Access Memories Reimagined", "Daft Punk", 40),
        ]
    }
    with _patch_get(search, {"data": [_album_track(10, "Horizon", 14)]}) as get:
        album = await deezer.get_album("Daft Punk", "Random Access Memories")

    assert album["id"] == 2
    assert get.call_args.args[0].endswith("/album/2/tracks")
    assert album["tracks"] == [
        {
            "title": "Horizon",
            "titleShort": "Horizon",
            "artist": "Daft Punk",
            "duration": 200,
            "discNumber": 1,
            "trackNumber": 14,
            "previewId": "deezer:10",
            "album": "Random Access Memories (10th Anniversary Edition)",
        }
    ]


async def test_album_prefers_the_exact_title_between_editions_of_one_size():
    search = {
        "data": [
            _album(5, "Random Access Memories (Drumless Edition)", "Daft Punk", 13),
            _album(6, "Random Access Memories", "Daft Punk", 13),
        ]
    }
    with _patch_get(search, {"data": []}):
        album = await deezer.get_album("Daft Punk", "Random Access Memories")
    assert album["id"] == 6


async def test_album_never_settles_for_a_different_album():
    search = {"data": [_album(7, "1989 (Taylor's Version)", "Taylor Swift", 21)]}
    with _patch_get(search) as get:
        assert await deezer.get_album("Taylor Swift", "1989") is None
    get.assert_called_once()


async def test_album_tracks_keep_the_version_and_mark_tracks_without_a_preview():
    tracks = {
        "data": [
            _album_track(1, "Song (Reprise)", 2, disc=2, title_short="Song"),
            _album_track(2, "Locked", 3, preview=""),
            {"id": 3, "title": ""},
            "not a dict",
        ]
    }
    with _patch_get({"data": [_album(1, "X", "Daft Punk", 2)]}, tracks):
        album = await deezer.get_album("Daft Punk", "X")
    first, second = album["tracks"]
    assert (first["title"], first["titleShort"], first["discNumber"]) == (
        "Song (Reprise)",
        "Song",
        2,
    )
    assert second["previewId"] == ""


def test_album_route(client):
    search = {"data": [_album(1, "Discovery", "Daft Punk", 1)]}
    with _patch_get(search, {"data": [_album_track(9, "Aerodynamic", 2)]}):
        resp = client.get("/deezer/album", params={"artist": "Daft Punk", "title": "Discovery"})
    assert resp.json()["album"]["tracks"][0]["previewId"] == "deezer:9"

    with _patch_get({"data": []}):
        resp = client.get("/deezer/album", params={"artist": "Nobody", "title": "Nothing"})
    assert resp.json() == {"album": None}

    with patch.object(deezer._client, "get", AsyncMock(side_effect=httpx.ConnectError("x"))):
        resp = client.get("/deezer/album", params={"artist": "Daft Punk", "title": "Discovery"})
    assert resp.status_code == 502

    assert client.get("/deezer/album", params={"artist": "Daft Punk"}).status_code == 422


# ── Deezer failing ──────────────────────────────────────────────────────────


def _deezer_down():
    return patch.object(deezer._client, "get", AsyncMock(side_effect=httpx.ConnectError("x")))


@pytest.mark.parametrize(
    ("path", "params"),
    [
        ("/deezer/playlists", {"q": "jazz"}),
        ("/previews/song", {"artist": "Cher", "title": "Believe"}),
        ("/deezer/album", {"artist": "Cher", "title": "Believe"}),
        ("/deezer/genres", {"lang": "de"}),
    ],
)
def test_deezer_being_unreachable_is_a_502_not_an_empty_answer(client, path, params):
    with _deezer_down():
        assert client.get(path, params=params).status_code == 502


def test_an_album_deezer_does_not_carry_is_null(client):
    with _patch_get({"data": []}):
        resp = client.get("/deezer/album", params={"artist": "Nobody", "title": "Nothing"})
    assert resp.status_code == 200 and resp.json() == {"album": None}


async def test_an_answer_that_is_not_an_object_is_an_error():
    with _patch_get(["not", "an", "object"]):
        with pytest.raises(deezer.DeezerError):
            await deezer.get_genres("de")


async def test_genres_skip_entries_that_are_not_genres():
    with _patch_get({"data": ["junk", {"id": 0, "name": "Alle"}]}):
        assert await deezer.get_genres("de") == [{"id": 0, "name": "Alle"}]


async def test_an_artist_without_an_id_is_no_artist():
    with _patch_get({"data": [{"name": "Cher", "id": "not-an-int"}]}):
        with pytest.raises(deezer.DeezerError) as e:
            await deezer.get_artist_top("Cher", 5)
    assert e.value.not_found


async def test_a_share_link_that_cannot_be_followed_is_an_error():
    with _deezer_down(), pytest.raises(deezer.DeezerError):
        await deezer.search_playlists("https://link.deezer.com/s/abc")


async def test_a_share_link_that_does_not_redirect_is_no_playlist():
    page = httpx.Response(200, request=httpx.Request("GET", "https://link.deezer.com/s/abc"))
    with patch.object(deezer._client, "get", AsyncMock(return_value=page)):
        assert await deezer._playlist_id_from_link("https://link.deezer.com/s/abc") is None


# ── whether Deezer is still there ─────────────────────────────────────────


@pytest.mark.parametrize(
    ("answer", "available", "previews"),
    [
        ({"data": [{"id": 1, "preview": ""}, {"id": 2, "preview": "https://x"}]}, True, True),
        ({"data": [{"id": 1, "preview": ""}]}, True, False),
        ({"data": []}, False, False),
        (deezer.DeezerError("refused"), False, False),
        # The quota spent: still there.
        (deezer.DeezerError("quota", busy=True), True, True),
    ],
)
async def test_status_says_what_still_works(monkeypatch, answer, available, previews):
    monkeypatch.setattr(deezer, "_status", None)
    monkeypatch.setattr(deezer, "_status_until", 0.0)
    get = AsyncMock(side_effect=[answer])
    monkeypatch.setattr(deezer, "_get", get)

    expected = {"available": available, "previews": previews}
    assert await deezer.status() == expected
    # Kept: a second ask within minutes goes nowhere.
    assert await deezer.status() == expected
    get.assert_awaited_once()


async def test_a_spent_quota_is_told_from_a_refusal():
    for code, busy in ((4, True), (300, False)):
        body = {"error": {"message": "no", "code": code}}
        answer = httpx.Response(200, json=body, request=httpx.Request("GET", "https://x"))
        with patch.object(deezer, "_client") as client:
            client.get = AsyncMock(return_value=answer)
            with pytest.raises(deezer.DeezerError) as e:
                await deezer._get("/search")
        assert e.value.busy is busy


def test_status_route(client):
    assert client.get("/deezer/status").json() == {"available": True, "previews": True}


async def test_artist_top_of_a_shared_name_is_the_one_with_the_titles():
    search = {
        "data": [
            {"id": 1, "name": "Fergie", "nb_fan": 9000},
            {"id": 2, "name": "Fergie", "nb_fan": 5},
            {"id": 3, "name": "Fergie & Friend", "nb_fan": 1},
        ]
    }
    listed = [{"data": [{"title": "Fergie"}]}, {"data": [{"title": "Glamorous"}]}]
    listed += [{"data": [{"title": "Teknoise"}]}, {"data": []}]
    ours = ["Teknoise (Someone's remix)", "Fergie"]
    with _patch_get(search, *listed, {"data": [_track("Level Up", "Fergie")]}) as get:
        top = await deezer.get_artist_top("Fergie", 6, ours)
    assert get.call_args_list[-1].args[0].endswith("/artist/2/top")
    assert [t["title"] for t in top] == ["Level Up"]
    # Nobody has them: no songs rather than the wrong one's.
    with _patch_get(search, *listed):
        assert await deezer.get_artist_top("Fergie", 6, ["Something Else"]) == []


def test_the_link_of_a_shared_name_is_asked_for_once(client):
    page = "https://www.deezer.com/artist/"
    search = {
        "data": [
            {"id": 1, "name": "Sasha", "nb_fan": 9, "link": f"{page}1"},
            {"id": 2, "name": "Sasha", "link": f"{page}2"},
        ]
    }
    listed = [{"data": []}, {"data": [{"title": "If You Believe"}]}]
    listed += [{"data": [{"title": "Xpander"}]}, {"data": []}]
    asked = {"name": "Sasha", "title": ["Xpander (Edit)"]}
    with _patch_get(search, *listed) as get:
        for _ in range(2):
            link = client.get("/deezer/artist-link", params=asked).json()["link"]
            assert link == f"{page}2"
    assert get.await_count == 5
    with _patch_get(search):
        assert client.get("/deezer/artist-link", params={"name": "Sasha"}).json() == {"link": None}
