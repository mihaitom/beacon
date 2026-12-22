"""core/album_editions.py - an album's fullest tracklist, for the album page's
missing tracks.

The largest edition of whoever brings previews along first: Deezer, or the
iTunes Store once Deezer has none (core/previews.py). MusicBrainz where that
one does not carry the album or does not answer. All come back in the same
shape, MusicBrainz's with no preview on any track.
"""

import logging

from core import deezer, itunes, recommendations

logger = logging.getLogger("connect.album_editions")


class Unavailable(Exception):
    """Nobody who might know the album answered."""


# The media an ordinary release comes on. A box set repeats the same songs on
# vinyl and a USB stick, or adds films: "Random Access Memories" has one of 34
# tracks where the largest real edition has 22, "Abbey Road" one of 92 for 40.
_PLAIN_MEDIA = ("CD", "Digital Media")

# What MusicBrainz lists as a track that is no song.
_NO_SONG = {"[silence]", "[data track]"}


def _is_plain(release: dict) -> bool:
    media = release.get("media") or []
    return bool(media) and all(
        (medium.get("format") or "").endswith(_PLAIN_MEDIA) for medium in media
    )


def _credit(entity: dict) -> str:
    """A credit as printed: "A feat. B"."""
    return "".join(
        (part.get("name") or "") + (part.get("joinphrase") or "")
        for part in entity.get("artist-credit") or []
        if isinstance(part, dict)
    ).strip()


def _is_by(release: dict, artist: str) -> bool:
    """By the credit as printed, or by the artist's own name behind it, which
    tells a renamed artist."""
    credit = release.get("artist-credit") or []
    names = [_credit(release)]
    if len(credit) == 1:
        names.append((credit[0].get("artist") or {}).get("name") or "")
    return deezer.plain(artist) in {deezer.plain(name) for name in names}


def _pick(releases: list, artist: str, title: str) -> dict | None:
    """The release with the most tracks, box sets only where there is nothing
    else, the exact title winning a tie. None rather than another album."""
    base = deezer.album_base(title)
    pool = [
        release
        for release in releases
        if isinstance(release, dict)
        and release.get("id")
        and deezer.album_base(release.get("title") or "") == base
        and _is_by(release, artist)
    ]
    pool = [release for release in pool if _is_plain(release)] or pool
    return max(
        pool,
        key=lambda r: (
            r.get("track-count") or 0,
            deezer.plain(r.get("title") or "") == deezer.plain(title),
        ),
        default=None,
    )


def _tracks(release: dict, album: str) -> list[dict]:
    """A title that comes a second time (the album again in mono) is left out:
    it is no other song."""
    tracks = []
    seen = set()
    for medium in release.get("media") or []:
        for track in medium.get("tracks") or []:
            title = (track.get("title") or "").strip()
            key = title.casefold()
            video = (track.get("recording") or {}).get("video")
            if not title or video or key in _NO_SONG or key in seen:
                continue
            seen.add(key)
            length = track.get("length")
            tracks.append(
                {
                    "title": title,
                    "titleShort": title,
                    "artist": _credit(track) or _credit(release),
                    "duration": round(length / 1000) if isinstance(length, int) else 0,
                    "discNumber": medium.get("position") or 1,
                    "trackNumber": track.get("position") or 0,
                    "previewId": "",
                    "album": album,
                }
            )
    return tracks


async def _ask(path: str, params: dict[str, str]) -> dict:
    try:
        data = await recommendations.mb_get(path, params)
    except recommendations.MbNotFound:
        return {}
    if data is None:
        raise Unavailable("MusicBrainz did not answer")
    return data


async def _from_musicbrainz(artist: str, title: str) -> dict | None:
    phrase = recommendations.phrase
    query = (
        f"artist:{phrase(artist)} AND release:{phrase(deezer.without_edition(title))}"
        " AND status:official"
    )
    found = await _ask("release", {"query": query, "limit": "100"})
    picked = _pick(found.get("releases") or [], artist, title)
    if not picked:
        return None
    release = await _ask(f"release/{picked['id']}", {"inc": "recordings+artist-credits"})
    name = (picked.get("title") or "").strip()
    tracks = _tracks(release, name)
    if not tracks:
        return None
    link = f"https://musicbrainz.org/release/{picked['id']}"
    return {"id": 0, "title": name, "link": link, "tracks": tracks}


async def get_album(artist: str, title: str, country: str = "") -> dict | None:
    """{id, title, link, tracks}, or None when nobody carries the album.
    Raises Unavailable when nobody could say. `country` is the store's."""
    answered = False
    status = await deezer.status()
    if not status["previews"]:
        try:
            album = await itunes.get_album(artist, title, country)
            answered = True
        except itunes.ItunesError:
            album = None
        if album:
            return album
    if status["available"]:
        try:
            album = await deezer.get_album(artist, title)
            answered = True
        except deezer.DeezerError as e:
            answered = answered or e.not_found
            album = None
        if album:
            return album
    try:
        return await _from_musicbrainz(artist, title)
    except Unavailable as e:
        logger.warning(f"[album-editions] {artist!r} - {title!r}: {e}")
        if answered:
            return None
        raise
