"""core/shop_match.py - whole albums from Deezer and the iTunes Store, for
files MusicBrainz has no album for.

MusicBrainz always goes first: only its albums have ids that mean anything
elsewhere. A shop is asked once MusicBrainz has answered and has nothing that
could be the album; while it is merely away, nobody asks here.
"""

import asyncio
import logging

from core import deezer, mb_release, shop_releases, song_names, song_sound, tag_match
from core.tag_match import Wanted

logger = logging.getLogger("connect.shop_match")

# Compared with the files in full, of each shop.
_MAX_COMPARED = 2
# Listed for somebody to choose from.
_MAX_LISTED = 5


def _is_named(release: dict, want: Wanted) -> bool:
    """Whether it is called what the files say. The score alone would take
    another album of the artist with as many songs."""
    title = tag_match._title_score(release, want.album)
    artist = tag_match._artist_score(release, want)
    return min(title or 0, artist or 0) >= song_names.SAME_TITLE


def _as_release(shape: dict) -> dict:
    """tag_match.candidate() undone, as far as a name goes."""
    id = mb_release.VARIOUS_ARTISTS if shape["artist"] == "Various Artists" else ""
    credit = {"name": shape["artist"], "artist": {"id": id}}
    return {"title": shape["title"], "artist-credit": [credit]}


def _is_searchable(want: Wanted) -> bool:
    return bool(want.album and (want.artist or want.various))


async def _named_in(shop: str, want: Wanted, files: list[song_sound.File], country: str):
    """The shop's albums of that name, the likeliest first."""
    artist = "" if want.various else want.artist
    found = await shop_releases.search_albums(shop, artist, want.album, country)
    named = [release for release in found if _is_named(release, want)]
    return sorted(named, key=lambda r: -tag_match.score(r, files, want))


# ── without anybody looking ─────────────────────────────────────────────────


def _is_likely(found: dict | None, want: Wanted) -> bool:
    """Whether MusicBrainz' match may be the album, if only somebody looks. It
    is not when it has another name, fewer songs than there are, or mostly
    other ones: then it is likely the single called like a new album."""
    if not found:
        return False
    if found["clear"] or found["incomplete"] or found["release"]["own"]:
        return True
    if not _is_named(_as_release(found["release"]), want):
        return False
    doubts = {doubt["kind"]: doubt for doubt in found["doubts"]}
    unsure = doubts.get("pairs", {"have": 0, "of": 1})
    return not doubts.keys() & {"extra", "lengths"} and unsure["have"] * 2 <= unsure["of"]


async def best(
    found: dict | None,
    files: list[song_sound.File],
    artist: str = "",
    album: str = "",
    sounds: dict[str, song_sound.Sound] | None = None,
) -> dict | None:
    """`found` is what tag_match.best() has for the files; a shop's album
    instead where that cannot be it. A shop's is never clear: without ids
    somebody is to look at it first."""
    want = tag_match.wanted(files, artist, album)
    if _is_likely(found, want) or not _is_searchable(want):
        return found
    likeliest = None
    # One after the other: the store allows few questions, and there may be
    # thousands of albums.
    for shop in shop_releases.SHOPS:
        verdict = await _verdict_in(shop, files, want, sounds)
        if verdict and (verdict["clear"] or verdict["incomplete"]):
            return _to_look_at(verdict, shop)
        if verdict and (not likeliest or _points(verdict) > _points(likeliest[0])):
            likeliest = verdict, shop
    # Of two in doubt MusicBrainz' is the better one.
    return found or (_to_look_at(*likeliest) if likeliest else None)


def _points(verdict: dict) -> int:
    return verdict["release"]["score"]


def _to_look_at(verdict: dict, shop: str) -> dict:
    only = {"kind": shop, "have": 0, "of": 0}
    return verdict | {
        "clear": False,
        "incomplete": False,
        "doubts": [only, *verdict["doubts"]],
    }


async def _verdict_in(
    shop: str,
    files: list[song_sound.File],
    want: Wanted,
    sounds: dict[str, song_sound.Sound] | None,
) -> dict | None:
    likeliest = None
    try:
        for listed in (await _named_in(shop, want, files, ""))[:_MAX_COMPARED]:
            try:
                release = await shop_releases.fetch(listed["id"], whole=True)
            except shop_releases.NotFound:
                continue
            verdict = await asyncio.to_thread(tag_match._verdict, release, files, want, sounds)
            if verdict and (verdict["clear"] or verdict["incomplete"]):
                return verdict
            if verdict and (not likeliest or _points(verdict) > _points(likeliest)):
                likeliest = verdict
    except shop_releases.Unavailable as e:
        logger.warning(f"[shop-match] {shop} is left out: {e}")
    return likeliest


# ── for somebody to choose from ─────────────────────────────────────────────


async def beside(
    listed: list[dict],
    files: list[song_sound.File],
    artist: str = "",
    album: str = "",
    country: str = "",
) -> list[dict]:
    """The shops' albums to list after MusicBrainz' (tag_match.candidates),
    none where one of those has the name and enough songs."""
    want = tag_match.wanted(files, artist, album)
    if not _is_searchable(want):
        return []

    def may_be(shape: dict) -> bool:
        return shape["own"] or (
            _is_named(_as_release(shape), want)
            and shape["trackCount"] >= len(tag_match._songs(files))
        )

    if any(map(may_be, listed)):
        return []

    async def ask(shop: str) -> list[dict]:
        try:
            return await _named_in(shop, want, files, country)
        except shop_releases.Unavailable as e:
            logger.warning(f"[shop-match] {shop} is left out: {e}")
            return []

    found = await asyncio.gather(*map(ask, shop_releases.SHOPS))
    # Deezer comes first, and says more about an album both have.
    once: dict[tuple, dict] = {}
    for release in (release for releases in found for release in releases):
        key = (
            deezer.plain(release["title"]),
            mb_release.track_count(release),
            *mb_release.types_of(release)[:1],
        )
        once.setdefault(key, release)
    shapes = [
        tag_match.candidate(r, tag_match.score(r, files, want), False) | {"there": None}
        for r in once.values()
    ]
    return sorted(shapes, key=lambda shape: -shape["score"])[:_MAX_LISTED]
