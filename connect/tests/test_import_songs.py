"""Listening to a song of the own library's import folder before it is added."""

from urllib.parse import parse_qs, urlsplit

import pytest

from core import import_songs, loudness
from core.local_mixes import SongEntry
from core.mix_cast import source_url_fn
from core.preview import PreviewSongs
from core.session import SessionState
from media.subsonic import SubsonicClient


@pytest.fixture
def session():
    media = SubsonicClient(
        "http://library:4600", credential="u=admin&t=abc&s=salt&v=1.16.1&c=beacon"
    )
    media.server_software = "beacon"
    session = SessionState("s")
    session.media = media
    return session


async def test_a_preview_plays_an_excerpt_of_it_with_the_sessions_login(session):
    asked = []

    async def waveform_fn(song_id, url):
        asked.append(url)
        return []

    async def no_track(entry):
        raise LookupError("the server does not know it")

    entry = SongEntry(id="import:a1b2", queue_index=0, duration=300.0, title="T", artist="A")
    songs = PreviewSongs([entry], source_url_fn(session), waveform_fn, item_fn=no_track)
    item = await songs.item(0)
    assert (item.start, item.end) == (105.0, 125.0)
    assert (item.payload.title, item.payload.artist) == ("T", "A")
    url = urlsplit(asked[0])
    assert url.path == "/library/v1/import/songs/a1b2/audio"
    assert parse_qs(url.query)["t"] == ["abc"]
    assert loudness.measurable(entry.id)


@pytest.mark.parametrize("song_id", ["import:", "import:../users", "import:a/b", "import:a?x=1"])
def test_an_id_leads_nowhere_else(session, song_id):
    assert import_songs.stream_url(session.media, song_id) is None


def test_another_server_has_no_such_folder(session):
    session.media.server_software = "navidrome"
    assert import_songs.stream_url(session.media, "import:a1") is None
