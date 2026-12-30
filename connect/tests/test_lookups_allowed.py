"""core/lookups_allowed.py: what connect looks up by itself keeps to the
account's settings."""

from unittest.mock import AsyncMock, patch

import pytest

from core import account_settings, lookups_allowed, mix_cast
from core.mix_engine import MixItem
from lyrics import ACTIVE_SOURCES, LyricSource
from lyrics import lookup as lyrics_lookup

ALICE = ("subsonic", "https://music.example", "alice")
EVERY = list(ACTIVE_SOURCES)


@pytest.mark.parametrize(
    ("chosen", "asked"),
    [
        ({}, EVERY),
        ({"lyricsProviders": ["NetEase"]}, [LyricSource.NETEASE]),
        ({"lyricsProviders": []}, []),
        ({"lyricsProviders": ["SimpMusic", "NetEase"]}, [LyricSource.NETEASE]),
        ({"lyricsProviders": ["of a newer version"]}, EVERY),
        ({"lyricsProviders": "damaged"}, EVERY),
    ],
)
def test_lyrics_come_from_the_services_chosen(chosen, asked):
    account_settings.save(*ALICE, chosen)
    assert lookups_allowed.lyric_sources(ALICE) == asked


def test_an_account_without_settings_asks_as_the_app_does_by_default():
    assert lookups_allowed.lyric_sources(None) == EVERY
    assert lookups_allowed.fanart(None) is True


def test_fanart_is_asked_unless_switched_off():
    assert lookups_allowed.fanart(ALICE) is True
    account_settings.save(*ALICE, {"fanartEnabled": False})
    assert lookups_allowed.fanart(ALICE) is False


async def test_nobody_is_asked_with_every_service_switched_off():
    song = {"title": "Song", "artist": "Artist"}
    item = MixItem("s", 0, title="Song", artist="Artist")
    with patch.object(lyrics_lookup, "auto", AsyncMock()) as asked:
        assert await lyrics_lookup.auto_for_party(song, []) is None
        assert await lyrics_lookup.first_sung_line(item, []) is None
    asked.assert_not_awaited()


async def test_a_mix_asks_the_services_chosen_by_then(default_session):
    default_session.settings_identity = ALICE
    engine = mix_cast.new_mix(default_session, MixItem("s", 0), 0.0)
    item = MixItem("s", 0, title="Song", artist="Artist")
    account_settings.save(*ALICE, {"lyricsProviders": ["NetEase"]})
    with patch.object(lyrics_lookup, "auto", AsyncMock(return_value=None)) as asked:
        await engine._vocals_fn(item)
        assert asked.await_args.args[1] == [LyricSource.NETEASE]
        asked.reset_mock()
        account_settings.save(*ALICE, {"lyricsProviders": []})
        await engine._vocals_fn(item)
        asked.assert_not_awaited()
