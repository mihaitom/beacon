"""routes/tagging.py - what MusicBrainz, AcoustID, the Cover Art Archive,
Deezer and the iTunes Store know about files of Beacon's own library, for the
page tags are edited on.

  POST   /own-library/tagging/match      the releases they could be
  POST   /own-library/tagging/release    one of them beside the files
  POST   /own-library/tagging/fit        how many of the files one fits
  POST   /own-library/tagging/listen     what AcoustID hears in them
  POST   /own-library/tagging/songs      the songs heard, each with its albums
  POST   /own-library/tagging/songs/search
                                         the same for a song by its name, also
                                         from Deezer and the iTunes Store
  POST   /own-library/tagging/edition-cover
                                         a small one, to tell editions apart
  POST   /own-library/tagging/cover-preview
                                         a small one, of what a run would take
  POST   /own-library/tagging/cover      a release's cover, handed to the library
  GET, POST, DELETE
         /own-library/tagging/acoustid   the administrator's key at AcoustID

Nothing here writes tags: reading the files, saving and undoing are the
library's own API, passed on by routes/own_library.py. For administrators of
the library only, which it is asked before anything else happens.
"""

import asyncio
import json
import logging
from itertools import batched
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel, BeforeValidator, Field, StringConstraints

from core import (
    acoustid,
    cover_art,
    mb_ask,
    mb_release,
    shop_match,
    shop_releases,
    song_match,
    song_sound,
    tag_match,
)
from core.auth import require_token
from core.session import SessionState, require_authenticated_session

from .own_library import LIBRARY_LOGIN, UNREACHABLE, _error_key, _library

logger = logging.getLogger("connect.tagging")

router = APIRouter(prefix="/own-library/tagging", dependencies=[Depends(require_token)])

MUSICBRAINZ_UNREACHABLE = "musicbrainz_unreachable"
ACOUSTID_UNREACHABLE = "acoustid_unreachable"
ACOUSTID_KEY_NEEDED = "acoustid_key_needed"
COVER_UNREACHABLE = "cover_unreachable"
RELEASE_NOT_FOUND = "release_not_found"
SHOP_UNREACHABLE = "shop_unreachable"
SHOP_RELEASE_GONE = "shop_release_gone"

_MAX_FILES = 500
# As many as the library lists of those that sound like another song.
_MAX_BESIDE = 1000
# Forty bytes each, of releases and of groups, in the megabyte the library takes.
_EDITIONS_AT_ONCE = 10_000
_MAX_TEXT = 500
# The library decodes two minutes of every song for them.
_FINGERPRINT_SECONDS = 300
# As many as the library takes at once (api/tagging.go).
_FINGERPRINTS_AT_ONCE = 200
# The library takes a megabyte, and a sound can have twenty recordings.
_SOUNDS_AT_ONCE = 50
_COVER_SECONDS = 60


def _text(value) -> str:
    """Cut rather than refused: these only help to find the release, and a
    file may hold anything."""
    return "" if value is None else str(value)[:_MAX_TEXT]


Text = Annotated[str, BeforeValidator(_text)]
SongId = Annotated[str, StringConstraints(min_length=1, max_length=200)]


class HeardArtist(BaseModel):
    id: Text = ""
    name: Text = ""


class HeardSong(BaseModel):
    id: Text
    title: Text = ""
    artists: list[HeardArtist] = Field(default_factory=list, max_length=100)


class HeardSound(BaseModel):
    """An answer of /listen, handed back with what is asked next."""

    id: Text = ""
    sure: bool = False
    songs: list[HeardSong] = Field(default_factory=list, max_length=100)


# By file.
Sounds = Annotated[dict[SongId, HeardSound], Field(max_length=_MAX_FILES)]


class TaggedFile(BaseModel):
    id: SongId
    title: Text = ""
    artist: Text = ""
    album: Text = ""
    albumartist: Text = ""
    track: Text = ""
    disc: Text = ""
    duration: float = Field(default=0, ge=0, allow_inf_nan=False)
    mb_release: Text = ""
    mb_recording: Text = ""
    mb_releasetrack: Text = ""


Files = Annotated[list[TaggedFile], Field(min_length=1, max_length=_MAX_FILES)]


# Other songs known to have wrong tags, which say nothing about what is there.
Beside = Annotated[list[SongId], Field(default_factory=list, max_length=_MAX_BESIDE)]


# Where files of the import folder go, 0 for not known. Those of a library are
# in theirs.
Library = Annotated[int, Field(ge=0, lt=1 << 63)]


class MatchRequest(BaseModel):
    files: Files
    artist: Text = ""
    album: Text = ""
    release: Text = ""
    sounds: Sounds = Field(default_factory=dict)
    # The iTunes Store asked, as for previews.
    country: Annotated[str, Field(max_length=8)] = ""
    library: Library = 0


class ReleaseRequest(BaseModel):
    release: Text
    library: Library = 0
    files: Files
    chosen: dict[SongId, Text | None] = Field(default_factory=dict, max_length=_MAX_FILES)
    sounds: Sounds = Field(default_factory=dict)
    beside: Beside


class SongsRequest(BaseModel):
    files: Files
    sounds: Sounds
    beside: Beside
    # Those of the files whose tags another one has too, and whether they are
    # surely that one's (song_match.heard).
    rivals: dict[SongId, bool] = Field(default_factory=dict, max_length=_MAX_FILES)


class SongSearch(BaseModel):
    title: Text
    artist: Text = ""
    duration: float = Field(default=0, ge=0, allow_inf_nan=False)
    # The song it is for, which says nothing about what else is there.
    file: Text = ""
    beside: Beside
    # The iTunes Store asked, as for previews.
    country: Annotated[str, Field(max_length=8)] = ""


class ListenRequest(BaseModel):
    songs: list[SongId] = Field(min_length=1, max_length=_MAX_FILES)


class CoverRequest(BaseModel):
    release: Text
    releaseGroup: Text = ""
    # For the services that do not know the release by its id.
    artist: Text = ""
    album: Text = ""
    # The iTunes Store asked, as for previews.
    country: Annotated[str, Field(max_length=8)] = ""


class EditionRequest(BaseModel):
    release: Text


class KeyRequest(BaseModel):
    key: Text = ""


async def _ask_library(
    session: SessionState, method: str, path: str, body: bytes = b"", timeout: float = 15
) -> dict:
    media = _library(session)
    try:
        response = await asyncio.to_thread(
            media.own_library_request, method, path, body, None, timeout
        )
    except Exception as e:
        logger.warning(f"[tagging] the library failed: {e}")
        raise HTTPException(status_code=502, detail=UNREACHABLE) from e
    if response.status_code == 401:
        raise HTTPException(status_code=502, detail=LIBRARY_LOGIN)
    if response.status_code >= 500:
        raise HTTPException(status_code=502, detail=UNREACHABLE)
    if response.status_code != 200:
        raise HTTPException(status_code=response.status_code, detail=_error_key(response))
    try:
        answer = response.json()
    except ValueError:
        answer = None
    if not isinstance(answer, dict):
        raise HTTPException(status_code=502, detail=UNREACHABLE)
    return answer


async def _settings(session: SessionState = Depends(require_authenticated_session)) -> dict:
    """The library's settings, which only administrators may read."""
    return await _ask_library(session, "GET", "settings")


async def _administrator(
    session: SessionState = Depends(require_authenticated_session),
    _: dict = Depends(_settings),
) -> SessionState:
    """Who is an administrator is the library's to say, and may have changed
    since the sign-in: its answer about the settings tells."""
    return session


def _files(files: list[TaggedFile]) -> list[song_sound.File]:
    return [song_sound.File(**file.model_dump()) for file in files]


def _sounds(sounds: dict[str, HeardSound]) -> dict[str, song_sound.Sound]:
    return {id: song_sound.Sound(**sound.model_dump()) for id, sound in sounds.items()}


def _told(heard: dict[str, acoustid.Heard]) -> dict[str, dict]:
    return {
        id: {"id": found.id, "sure": found.sure, "songs": found.songs}
        for id, found in heard.items()
    }


def _refusal(e: Exception) -> HTTPException:
    if isinstance(e, shop_releases.NotFound):
        return HTTPException(status_code=404, detail=SHOP_RELEASE_GONE)
    if isinstance(e, shop_releases.Unavailable):
        return HTTPException(status_code=502, detail=SHOP_UNREACHABLE)
    if isinstance(e, mb_ask.ReleaseNotFound):
        return HTTPException(status_code=404, detail=RELEASE_NOT_FOUND)
    return HTTPException(status_code=502, detail=MUSICBRAINZ_UNREACHABLE)


_NO_RELEASE = (
    mb_ask.ReleaseNotFound,
    mb_ask.Unavailable,
    shop_releases.NotFound,
    shop_releases.Unavailable,
)


def _release_id(text: str) -> str:
    """A release at MusicBrainz or of a shop, '' for neither."""
    return text if shop_releases.shop_of(text) else mb_ask.release_id(text)


async def _release(req: ReleaseRequest, for_tags: bool = False) -> dict:
    id = _release_id(req.release)
    if shop_releases.shop_of(id):
        chosen = [track for track in req.chosen.values() if track]
        # Which tracks the other files are is only known with the album.
        whole = for_tags and any(file.id not in req.chosen for file in req.files)
        return await shop_releases.fetch(id, [] if whole else chosen, whole)
    return await mb_ask.fetch_release(id)


def _library_of(
    session: SessionState, files: list[str], beside: list[str] | None = None, library: int = 0
) -> tag_match.Library:
    """What the library the files are in has of releases, beside the files
    themselves and those named."""
    without = mb_release.once(files + (beside or []))

    async def there(releases: list[str], groups: list[str]) -> list[tag_match.There]:
        found: dict[str, tag_match.There] = {}
        for start in range(0, max(len(releases), len(groups), 1), _EDITIONS_AT_ONCE):
            some = slice(start, start + _EDITIONS_AT_ONCE)
            asked = {
                "songs": files,
                "library": library,
                "releases": releases[some],
                "groups": groups[some],
                "without": without,
            }
            body = json.dumps(asked).encode()
            try:
                answer = await _ask_library(session, "POST", "tagging/editions", body)
            except HTTPException as e:
                logger.warning(
                    f"[tagging] the matches are listed without the albums there: {e.detail}"
                )
                return []
            for edition in answer.get("editions") or []:
                there = tag_match.There(edition["release"], edition["songs"])
                found[there.release] = there
        return list(found.values())

    return there


async def _songs_there(
    session: SessionState, release: str, files: list[str], beside: list[str], library: int = 0
) -> list[dict]:
    without = mb_release.once(files + beside)
    asked = {"songs": files, "library": library, "release": release, "without": without}
    try:
        answer = await _ask_library(
            session, "POST", "tagging/editions/songs", json.dumps(asked).encode()
        )
    except HTTPException as e:
        logger.warning(f"[tagging] the edition is shown without the songs there: {e.detail}")
        return []
    return answer.get("songs") or []


async def _by_library(session: SessionState, files: list) -> list[list]:
    """The files of each library: only those can be of one album."""
    if len(files) < 2:
        return [files]
    body = json.dumps({"songs": [file.id for file in files]}).encode()
    try:
        answer = await _ask_library(session, "POST", "tagging/libraries", body)
    except HTTPException as e:
        logger.warning(f"[tagging] the songs are taken for those of one library: {e.detail}")
        return [files]
    libraries = answer.get("libraries") or {}
    parts: dict[int, list] = {}
    for file in files:
        parts.setdefault(libraries.get(file.id, 0), []).append(file)
    return list(parts.values())


def _shelves(session: SessionState, files: list[str], beside: list[str]) -> song_match.Shelves:
    async def songs(release: str) -> list[dict]:
        return await _songs_there(session, release, files, beside)

    async def heard(asked: list[dict]) -> dict[str, dict]:
        body = json.dumps({"songs": asked}).encode()
        try:
            answer = await _ask_library(session, "POST", "tagging/heard", body)
        except HTTPException as e:
            logger.warning(f"[tagging] the songs are listed without those there: {e.detail}")
            return {}
        return answer.get("there") or {}

    return song_match.Shelves(_library_of(session, files, beside), songs, heard)


@router.post("/match")
async def match(
    req: MatchRequest,
    settings: dict = Depends(_settings),
    session: SessionState = Depends(require_authenticated_session),
):
    try:
        files = _files(req.files)
        found = await tag_match.candidates(
            files,
            req.artist,
            req.album,
            req.release.strip(),
            tag_match.heard_in(_sounds(req.sounds)),
            tag_match.Preferences.of(settings),
            beside=True,
            library=_library_of(session, [f.id for f in req.files], library=req.library),
        )
    except (mb_ask.ReleaseNotFound, mb_ask.Unavailable) as e:
        raise _refusal(e) from e
    if not req.release.strip():
        found += await shop_match.beside(found, files, req.artist, req.album, req.country)
    return {"candidates": found}


@router.post("/release")
async def release(req: ReleaseRequest, session: SessionState = Depends(_administrator)):
    try:
        found = await _release(req, for_tags=True)
    except _NO_RELEASE as e:
        raise _refusal(e) from e
    shown = await asyncio.to_thread(
        tag_match.compared, found, _files(req.files), req.chosen, _sounds(req.sounds)
    )
    files = [f.id for f in req.files]
    # The library knows releases by their id at MusicBrainz.
    known = not shop_releases.shop_of(found["id"])
    songs = []
    if known:
        songs = await _songs_there(session, found["id"], files, req.beside, req.library)
    return shown | {"there": tag_match.tracks_there(found, songs)}


@router.post("/fit")
async def fit(req: ReleaseRequest, session: SessionState = Depends(_administrator)):
    try:
        found = await _release(req)
    except _NO_RELEASE as e:
        raise _refusal(e) from e
    return await asyncio.to_thread(tag_match.fitting, found, _files(req.files), _sounds(req.sounds))


@router.post("/songs")
async def songs(
    req: SongsRequest,
    settings: dict = Depends(_settings),
    session: SessionState = Depends(require_authenticated_session),
):
    preferences = tag_match.Preferences.of(settings)
    try:
        sounds, found = _sounds(req.sounds), {}
        for files in await _by_library(session, _files(req.files)):
            ids = [f.id for f in files]
            here = {id: sounds[id] for id in ids if id in sounds}
            shelves = _shelves(session, ids, req.beside)
            found |= await song_match.heard(files, here, preferences, shelves, req.rivals)
    except mb_ask.Unavailable as e:
        raise _refusal(e) from e
    return {"songs": found}


@router.post("/songs/search")
async def search_song(
    req: SongSearch,
    settings: dict = Depends(_settings),
    session: SessionState = Depends(require_authenticated_session),
):
    preferences = tag_match.Preferences.of(settings)
    try:
        shelves = _shelves(session, [req.file], req.beside)
        found, answered = await song_match.called(
            req.title, req.artist, req.duration, preferences, shelves, req.country
        )
    except mb_ask.Unavailable as e:
        raise _refusal(e) from e
    return {"songs": found, "musicbrainz": answered}


@router.post("/listen")
async def listen(req: ListenRequest, session: SessionState = Depends(_administrator)):
    library = session.account_server_url
    try:
        # Before the library works on fingerprints nobody could look up.
        await acoustid.usable_key(library)
        songs = []
        for start in range(0, len(req.songs), _FINGERPRINTS_AT_ONCE):
            some = req.songs[start : start + _FINGERPRINTS_AT_ONCE]
            answer = await _ask_library(
                session,
                "POST",
                "tagging/fingerprints",
                json.dumps({"songs": some}).encode(),
                _FINGERPRINT_SECONDS,
            )
            songs += [s for s in answer.get("songs") or [] if isinstance(s, dict) and s.get("id")]
        heard = await acoustid.listen(library, songs)
    except acoustid.KeyNeeded as e:
        raise HTTPException(status_code=409, detail=ACOUSTID_KEY_NEEDED) from e
    except acoustid.Unavailable as e:
        logger.warning(f"[tagging] AcoustID: {e}")
        raise HTTPException(status_code=502, detail=ACOUSTID_UNREACHABLE) from e
    sounds = _told(heard)
    await _keep_sounds(session, songs, sounds)
    return {"sounds": sounds}


async def _keep_sounds(session: SessionState, songs: list[dict], sounds: dict[str, dict]) -> None:
    """In the library, so that no song has to be heard twice. Without that
    the answer is as good."""
    heard = [
        {"id": s["id"], "duration": s.get("duration") or 0, "sound": sounds[s["id"]]} for s in songs
    ]
    try:
        for some in batched(heard, _SOUNDS_AT_ONCE):
            body = json.dumps({"songs": some}).encode()
            await _ask_library(session, "POST", "tagging/sounds", body)
    except HTTPException as e:
        logger.warning(f"[tagging] sounds not kept: {e.detail}")


@router.post("/cover")
async def cover(req: CoverRequest, session: SessionState = Depends(_administrator)):
    id = _release_id(req.release)
    if not id:
        raise HTTPException(status_code=404, detail=RELEASE_NOT_FOUND)
    group = mb_ask.mbid(req.releaseGroup) or mb_ask.kept_release_group(id)
    try:
        if shop_releases.shop_of(id):
            image, thumbnail, source = await cover_art.of_shop_release(id)
        else:
            image, thumbnail, source = await cover_art.find(
                id, group, req.artist, req.album, req.country
            )
    except cover_art.NoCover as e:
        raise HTTPException(status_code=404, detail="no_cover") from e
    except cover_art.Unavailable as e:
        logger.warning(f"[tagging] cover of {id}: {e}")
        raise HTTPException(status_code=502, detail=COVER_UNREACHABLE) from e
    kept = await _ask_library(session, "POST", "tagging/covers", image, _COVER_SECONDS)
    return {"id": kept.get("id") or "", "thumbnail": thumbnail, "source": source}


@router.post("/cover-preview")
async def cover_preview(req: CoverRequest, session: SessionState = Depends(_administrator)):
    id = _release_id(req.release)
    if not id:
        raise HTTPException(status_code=404, detail=RELEASE_NOT_FOUND)
    group = mb_ask.mbid(req.releaseGroup)
    try:
        if shop := shop_releases.shop_of(id):
            thumbnail, source = await cover_art.of_edition(id), shop
        else:
            thumbnail, source = await cover_art.preview(id, group, req.artist, req.album)
    except cover_art.NoCover as e:
        raise HTTPException(status_code=404, detail="no_cover") from e
    except cover_art.Unavailable as e:
        logger.info(f"[tagging] small cover of {id}: {e}")
        raise HTTPException(status_code=502, detail=COVER_UNREACHABLE) from e
    return {"thumbnail": thumbnail, "source": source}


@router.post("/edition-cover")
async def edition_cover(req: EditionRequest, session: SessionState = Depends(_administrator)):
    id = _release_id(req.release)
    if not id:
        raise HTTPException(status_code=404, detail=RELEASE_NOT_FOUND)
    try:
        return {"thumbnail": await cover_art.of_edition(id)}
    except cover_art.Unavailable as e:
        logger.info(f"[tagging] small cover of {id}: {e}")
        raise HTTPException(status_code=502, detail=COVER_UNREACHABLE) from e


@router.get("/acoustid")
async def acoustid_state(session: SessionState = Depends(_administrator)):
    return await acoustid.state(session.account_server_url)


@router.post("/acoustid")
async def acoustid_link(req: KeyRequest, session: SessionState = Depends(_administrator)):
    """Keeps a pasted key, or asks AcoustID for a link to approve one."""
    library = session.account_server_url
    try:
        if req.key.strip():
            return await acoustid.enter_key(library, req.key)
        return await acoustid.request_link(library)
    except acoustid.KeyRejected as e:
        raise HTTPException(status_code=400, detail="acoustid_key_rejected") from e
    except acoustid.Unavailable as e:
        logger.warning(f"[tagging] AcoustID: {e}")
        raise HTTPException(status_code=502, detail=ACOUSTID_UNREACHABLE) from e


@router.delete("/acoustid")
async def acoustid_unlink(session: SessionState = Depends(_administrator)):
    return await acoustid.forget_key(session.account_server_url)
