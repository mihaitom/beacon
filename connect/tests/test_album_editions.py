"""Tests for core/album_editions.py and Deezer's status - an album's fullest
tracklist from MusicBrainz where Deezer has none or is gone."""

from unittest.mock import AsyncMock

import pytest

from core import album_editions, deezer, itunes, recommendations


def release(id, title, media, artist="Daft Punk", **more):
    """`media`: (format, number of tracks) each."""
    return {
        "id": id,
        "title": title,
        "track-count": sum(n for _, n in media),
        "media": [{"format": f, "track-count": n} for f, n in media],
        "artist-credit": [{"name": artist, "artist": {"name": artist}}],
        **more,
    }


def track(title, position=1, **more):
    return {"title": title, "position": position, "length": 200400, **more}


@pytest.fixture(autouse=True)
def answers(monkeypatch):
    """Deezer there but without the album, Apple too; MusicBrainz per test."""
    monkeypatch.setattr(
        deezer, "status", AsyncMock(return_value={"available": True, "previews": True})
    )
    monkeypatch.setattr(deezer, "get_album", AsyncMock(return_value=None))
    monkeypatch.setattr(itunes, "get_album", AsyncMock(return_value=None))


def musicbrainz(monkeypatch, releases, media):
    async def answer(path, params):
        if path == "release":
            return {"releases": releases}
        return {"media": media, "artist-credit": [{"name": "Daft Punk"}]}

    mock = AsyncMock(side_effect=answer)
    monkeypatch.setattr(recommendations, "mb_get", mock)
    return mock


async def test_deezers_edition_comes_first(monkeypatch):
    asked = musicbrainz(monkeypatch, [], [])
    deezer.get_album.return_value = {"id": 1}
    assert await album_editions.get_album("Daft Punk", "Discovery") == {"id": 1}
    asked.assert_not_awaited()


async def test_the_largest_release_wins_but_no_box_set(monkeypatch):
    # Random Access Memories as MusicBrainz has it (2026-12-21).
    box = [('12" Vinyl', 13), ('10" Vinyl', 2), ("USB Flash Drive", 19)]
    asked = musicbrainz(
        monkeypatch,
        [
            release("box", "Random Access Memories", box),
            release("cd", "Random Access Memories", [("CD", 13)]),
            release("tenth", "Random Access Memories", [("CD", 13), ("CD", 9)]),
            release("other", "Random Access Memories Remixed", [("CD", 40)]),
            release("tribute", "Random Access Memories", [("CD", 50)], artist="Someone"),
        ],
        [{"position": 1, "tracks": [track("Contact", 13)]}],
    )
    album = await album_editions.get_album("daft punk", "Random Access Memories (Deluxe Edition)")
    assert album["link"].endswith("/tenth")
    # The edition is no part of what is searched for.
    assert 'release:"Random Access Memories"' in asked.await_args_list[0].args[1]["query"]


async def test_a_box_set_where_there_is_nothing_else(monkeypatch):
    musicbrainz(
        monkeypatch,
        [release("lp", "Discovery", [("Vinyl", 14)])],
        [{"tracks": [track("Aerodynamic")]}],
    )
    assert (await album_editions.get_album("Daft Punk", "Discovery"))["link"].endswith("/lp")


async def test_tracks_are_the_albums_songs_each_once(monkeypatch):
    media = [
        {
            "position": 1,
            "tracks": [
                track("One More Time", 1),
                track("[silence]", 2),
                track("One More Time (reprise)", 3, length=None),
            ],
        },
        {
            "position": 2,
            "tracks": [
                track("One more time", 1),
                track("The Film", 2, recording={"video": True}),
                track(
                    "Guests",
                    3,
                    **{"artist-credit": [{"name": "A", "joinphrase": " feat. "}, {"name": "B"}]},
                ),
            ],
        },
    ]
    musicbrainz(monkeypatch, [release("x", "Discovery", [("CD", 6)])], media)
    tracks = (await album_editions.get_album("Daft Punk", "Discovery"))["tracks"]

    assert [(t["title"], t["discNumber"], t["trackNumber"]) for t in tracks] == [
        ("One More Time", 1, 1),
        ("One More Time (reprise)", 1, 3),
        ("Guests", 2, 3),
    ]
    assert [t["artist"] for t in tracks] == ["Daft Punk", "Daft Punk", "A feat. B"]
    assert [t["duration"] for t in tracks] == [200, 0, 200]
    # Nothing to preview, and the edition named.
    assert all(t["previewId"] == "" and t["album"] == "Discovery" for t in tracks)


async def test_a_renamed_artist_is_the_same_artist(monkeypatch):
    renamed = release("x", "Ye", [("CD", 7)], artist="Kanye West")
    renamed["artist-credit"][0]["artist"]["name"] = "Ye"
    musicbrainz(monkeypatch, [renamed], [{"tracks": [track("Yikes")]}])
    assert await album_editions.get_album("Ye", "Ye")


async def test_a_deezer_that_is_gone_is_not_waited_for(monkeypatch):
    musicbrainz(
        monkeypatch, [release("x", "Discovery", [("CD", 1)])], [{"tracks": [track("Aerodynamic")]}]
    )
    deezer.status.return_value = {"available": False, "previews": False}
    assert (await album_editions.get_album("Daft Punk", "Discovery"))["tracks"]
    deezer.get_album.assert_not_awaited()


async def test_nobody_answering_is_not_an_unknown_album(monkeypatch):
    monkeypatch.setattr(recommendations, "mb_get", AsyncMock(return_value=None))
    # Deezer said it does not carry it: an answer.
    assert await album_editions.get_album("Daft Punk", "Discovery") is None
    deezer.get_album.side_effect = deezer.DeezerError("refused")
    with pytest.raises(album_editions.Unavailable):
        await album_editions.get_album("Daft Punk", "Discovery")


async def test_apples_edition_comes_first_once_deezer_has_no_previews(monkeypatch):
    asked = musicbrainz(monkeypatch, [], [])
    itunes.get_album.return_value = {"id": 2}
    # Not while Deezer still has them.
    assert await album_editions.get_album("Daft Punk", "Discovery", "de") is None
    itunes.get_album.assert_not_awaited()
    asked.reset_mock()
    deezer.status.return_value = {"available": True, "previews": False}
    assert await album_editions.get_album("Daft Punk", "Discovery", "de") == {"id": 2}
    itunes.get_album.assert_awaited_once_with("Daft Punk", "Discovery", "de")
    asked.assert_not_awaited()


async def test_an_apple_that_is_away_leaves_the_others(monkeypatch):
    itunes.get_album.side_effect = itunes.ItunesError("away")
    deezer.status.return_value = {"available": True, "previews": False}
    deezer.get_album.return_value = {"id": 1}
    assert await album_editions.get_album("Daft Punk", "Discovery") == {"id": 1}
