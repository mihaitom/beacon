"""Tests for core/recording_cache.py: MusicBrainz is asked once."""

# ruff: noqa: F811 - the shared fixture is named as a parameter

import os

import pytest

from core import recording_cache, song_match, tag_match
from core.paths import cache_dir
from core.tag_match import Preferences
from tests.test_song_match import on, recording, sound
from tests.test_tag_match import file, musicbrainz, uid  # noqa: F401


async def look_up(*numbers):
    sounds = {str(n): sound((n, "Harbour", "The Piers")) for n in numbers}
    files = [file(id, seconds=200) for id in sounds]
    return await song_match.heard(files, sounds, Preferences())


async def test_only_what_is_not_known_yet_is_asked(musicbrainz):
    asked, answers = musicbrainz
    answers["recording"] = {"recordings": [recording(1, on(1))]}
    first = await look_up(1, 2)
    assert set(first) == {"1"}
    # The one MusicBrainz does not have is not asked for again either.
    assert await look_up(1, 2) == first
    assert len(asked) == 1
    await look_up(1, 3)
    assert asked[1][1]["query"] == f"rid:({uid(3)})"


async def test_after_a_while_it_is_asked_again(musicbrainz, monkeypatch):
    asked, answers = musicbrainz
    answers["recording"] = {"recordings": [recording(1, on(1))]}
    await look_up(1)
    now = recording_cache.time.time()
    monkeypatch.setattr(recording_cache.time, "time", lambda: now + 31 * 24 * 3600)
    await look_up(1)
    assert len(asked) == 2


async def test_a_failure_is_not_kept(musicbrainz):
    _, answers = musicbrainz
    answers["recording"] = None
    with pytest.raises(tag_match.Unavailable):
        await look_up(1)
    answers["recording"] = {"recordings": [recording(1, on(1))]}
    assert set(await look_up(1)) == {"1"}


async def test_a_broken_file_only_costs_the_time(musicbrainz):
    musicbrainz[1]["recording"] = {"recordings": [recording(1, on(1))]}
    os.makedirs(cache_dir(), exist_ok=True)
    with open(os.path.join(cache_dir(), "musicbrainz-recordings.sqlite"), "w") as f:
        f.write("no database at all, " * 100)
    assert set(await look_up(1)) == {"1"}
