"""routes/tagging.py - what MusicBrainz, AcoustID and the Cover Art Archive
know about files of Beacon's own library, for the page tags are edited on.

  POST   /own-library/tagging/match      the releases they could be
  POST   /own-library/tagging/release    one of them beside the files
  POST   /own-library/tagging/listen     their recordings, by their sound
  POST   /own-library/tagging/edition-cover
                                         a small one, to tell editions apart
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
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel, BeforeValidator, Field, StringConstraints

from core import acoustid, cover_art, tag_match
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

_MAX_FILES = 500
_MAX_TEXT = 500
# The library decodes two minutes of every song for them.
_FINGERPRINT_SECONDS = 300
# As many as the library takes at once (api/tagging.go).
_FINGERPRINTS_AT_ONCE = 200
_COVER_SECONDS = 60


def _text(value) -> str:
    """Cut rather than refused: these only help to find the release, and a
    file may hold anything."""
    return "" if value is None else str(value)[:_MAX_TEXT]


Text = Annotated[str, BeforeValidator(_text)]
SongId = Annotated[str, StringConstraints(min_length=1, max_length=200)]
Recordings = Annotated[
    dict[SongId, Annotated[list[Text], Field(max_length=100)]], Field(max_length=_MAX_FILES)
]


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


class MatchRequest(BaseModel):
    files: Files
    artist: Text = ""
    album: Text = ""
    release: Text = ""
    recordings: Recordings = Field(default_factory=dict)


class ReleaseRequest(BaseModel):
    release: Text
    files: Files
    chosen: dict[SongId, Text | None] = Field(default_factory=dict, max_length=_MAX_FILES)
    recordings: Recordings = Field(default_factory=dict)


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


def _files(files: list[TaggedFile]) -> list[tag_match.File]:
    return [tag_match.File(**file.model_dump()) for file in files]


def _heard(recordings: dict[str, list[str]]) -> dict[str, list[str]]:
    valid = {
        file: [id for r in ids if (id := tag_match.mbid(r))] for file, ids in recordings.items()
    }
    return {file: ids for file, ids in valid.items() if ids}


def _musicbrainz_refusal(e: Exception) -> HTTPException:
    if isinstance(e, tag_match.ReleaseNotFound):
        return HTTPException(status_code=404, detail=RELEASE_NOT_FOUND)
    return HTTPException(status_code=502, detail=MUSICBRAINZ_UNREACHABLE)


@router.post("/match")
async def match(req: MatchRequest, settings: dict = Depends(_settings)):
    try:
        found = await tag_match.candidates(
            _files(req.files),
            req.artist,
            req.album,
            req.release.strip(),
            _heard(req.recordings),
            tag_match.Preferences.of(settings),
        )
    except (tag_match.ReleaseNotFound, tag_match.Unavailable) as e:
        raise _musicbrainz_refusal(e) from e
    return {"candidates": found}


@router.post("/release")
async def release(req: ReleaseRequest, session: SessionState = Depends(_administrator)):
    try:
        found = await tag_match.fetch_release(tag_match.release_id(req.release))
    except (tag_match.ReleaseNotFound, tag_match.Unavailable) as e:
        raise _musicbrainz_refusal(e) from e
    return await asyncio.to_thread(
        tag_match.matched, found, _files(req.files), req.chosen, _heard(req.recordings)
    )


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
    return {
        "recordings": {id: found.recordings for id, found in heard.items()},
        "releases": acoustid.releases_of(heard),
    }


@router.post("/cover")
async def cover(req: CoverRequest, session: SessionState = Depends(_administrator)):
    id = tag_match.release_id(req.release)
    if not id:
        raise HTTPException(status_code=404, detail=RELEASE_NOT_FOUND)
    group = tag_match.mbid(req.releaseGroup) or tag_match.kept_release_group(id)
    try:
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


@router.post("/edition-cover")
async def edition_cover(req: EditionRequest, session: SessionState = Depends(_administrator)):
    id = tag_match.release_id(req.release)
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
