"""core/previews.py - the 30-second preview of a song that is not in the
library: Deezer's while it has any, else the iTunes Store's.

A preview stands in a preview run (core/preview.py) as a song whose id names
its source ("deezer:42", "itunes:de:42"), so the mix engine, a cast and the
waveform can tell it from a library song and fetch its audio there. The
address behind an id is asked for whenever it is played.
"""

from collections.abc import Sequence

from core import deezer, itunes


class Unavailable(Exception):
    """The source did not answer, which says nothing about the song."""


def is_preview_id(song_id: str | None) -> bool:
    return deezer.is_preview_id(song_id) or itunes.is_preview_id(song_id)


async def stream_url(song_id: str) -> str | None:
    if itunes.is_preview_id(song_id):
        return await itunes.preview_stream_url(song_id)
    return await deezer.preview_stream_url(song_id)


async def available() -> bool:
    return (await deezer.status())["previews"] or itunes.available()


async def find(artist: str, title: str, preview_id: str, country: str) -> str | None:
    """The preview id to play for a song, or None when there is none.
    `preview_id` is the one it came with, if any; one of Deezer's is of no
    use once Deezer has no previews, and the song is looked up by name."""
    if itunes.is_preview_id(preview_id):
        return preview_id
    try:
        if (await deezer.status())["previews"]:
            return await deezer.get_preview(artist, title, preview_id)
        if not (artist and title):
            return None
        return await itunes.get_preview(artist, title, country)
    except deezer.DeezerError as e:
        if e.not_found:
            return None
        raise Unavailable(str(e)) from e
    except itunes.ItunesError as e:
        raise Unavailable(str(e)) from e


async def artist_top(
    artist: str, limit: int, country: str, titles: Sequence[str] = ()
) -> list[dict]:
    """{title, artist, album, previewId} of an artist's top songs; empty for
    an artist the source does not know. With `titles`, some of the artist's
    own, it is the one of that name who has them."""
    try:
        if (await deezer.status())["previews"]:
            return await deezer.get_artist_top(artist, limit, titles)
        return await itunes.get_artist_top(artist, limit, country, titles)
    except deezer.DeezerError as e:
        if e.not_found:
            return []
        raise Unavailable(str(e)) from e
    except itunes.ItunesError as e:
        raise Unavailable(str(e)) from e
