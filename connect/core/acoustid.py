"""core/acoustid.py - which recording a file is, by its sound, from AcoustID
(https://acoustid.org/webservice).

Two keys go with a lookup: Beacon's own, and one of the administrator's,
which AcoustID requires from 2027-01-01. That one is pasted, or asked for
here and approved on acoustid.org. It is kept once per library in
secrets.json (core/store.py) and never handed out again.
"""

import asyncio
import logging
import os
import re
import time
from collections import Counter
from dataclasses import dataclass, field
from datetime import UTC, datetime

import httpx

from core.accounts import normalize_server_url
from core.store import installation_secrets, put, section
from lyrics.shared import USER_AGENT

logger = logging.getLogger("connect.acoustid")

# Beacon's application key. It ships with the app and is no secret.
# Without one, nothing here is offered.
CLIENT_KEY = "YMXcHUR3qe"

_BASE_URL = "https://api.acoustid.org/v2/"
_LINK_PREFIX = "https://acoustid.org/"
_SECTION = "acoustid"

# Three requests a second, for everybody using this connect together.
_MIN_INTERVAL = 0.35
_ATTEMPTS = 3
_BUSY_SECONDS = 2.0
_AT_ONCE = 3

_TOO_MANY_REQUESTS = 14
_USER_KEY_REQUIRED = 21
# About the song that was asked for, not about the key or the service: no
# fingerprint (a song of three seconds has an empty one), no id, no length.
_ABOUT_THE_SONG = frozenset({3, 7, 8})

# Below this it is another song that sounds alike.
_MIN_SCORE = 0.6
# From here on it is that very recording, and may speak against a tag.
_SURE_SCORE = 0.9
_MAX_RECORDINGS = 20

_KEY = re.compile(r"[A-Za-z0-9_-]{1,64}")
_CODE = re.compile(r"[A-Za-z0-9-]{1,32}")

_client = httpx.AsyncClient(timeout=20.0, headers={"User-Agent": USER_AGENT})
_rate_lock = asyncio.Lock()
_last_call = 0.0
_link_lock = asyncio.Lock()


class Unavailable(Exception):
    """AcoustID did not answer, or not as documented."""


class KeyNeeded(Exception):
    """The administrator has no key there, or it is no longer good."""


class KeyRejected(Exception):
    """AcoustID does not know the key that was pasted."""


class Refused(Exception):
    """AcoustID answered with an error."""

    def __init__(self, code: int):
        super().__init__(f"error {code}")
        self.code = code


@dataclass
class Heard:
    recordings: list[str] = field(default_factory=list)
    # The id AcoustID has the sound under, and whether it is that without a
    # doubt.
    id: str = ""
    sure: bool = False
    # The recordings once more, {id, title, artists: [{id, name}]}: the first
    # with a title is what to call it.
    songs: list[dict] = field(default_factory=list)


def client_key() -> str:
    return os.getenv("ACOUSTID_CLIENT_KEY", "").strip() or CLIENT_KEY


# ── asking ──────────────────────────────────────────────────────────────────


async def _turn() -> None:
    global _last_call
    async with _rate_lock:
        wait = _MIN_INTERVAL - (time.monotonic() - _last_call)
        if wait > 0:
            await asyncio.sleep(wait)
        _last_call = time.monotonic()


async def _ask(path: str, user_key: str = "", *, params=None, form=None) -> dict:
    """One call; again after a pause while AcoustID is busy. The keys go in
    headers: a URL ends up in logs."""
    headers = {"Acoustid-App-Key": client_key()}
    if user_key:
        headers["Acoustid-User-Key"] = user_key
    for attempt in range(1, _ATTEMPTS + 1):
        await _turn()
        try:
            response = await _client.request(
                "POST" if form else "GET",
                f"{_BASE_URL}{path}",
                params=params,
                data=form,
                headers=headers,
            )
        except httpx.HTTPError as e:
            raise Unavailable(f"{path}: {type(e).__name__}") from e
        try:
            answer = response.json()
        except ValueError:
            answer = None  # a server in front of it that is busy sends a page
        busy = response.status_code in (429, 503)
        if not isinstance(answer, dict):
            if not busy:
                raise Unavailable(f"{path}: not its answer")
            answer = {}
        if answer.get("status") == "ok":
            return answer
        error = answer.get("error")
        code = error.get("code") if isinstance(error, dict) else None
        if not busy and code != _TOO_MANY_REQUESTS:
            if not isinstance(code, int):
                raise Unavailable(f"{path}: HTTP {response.status_code}")
            raise Refused(code)
        if attempt < _ATTEMPTS:
            await asyncio.sleep(_BUSY_SECONDS * 2 ** (attempt - 1))
    raise Unavailable(f"{path}: too many requests")


async def _key_state(key: str) -> tuple[str, str]:
    """(state, until when a request to approve it stands), as AcoustID names
    them: pending, approved, declined, expired, revoked or unknown."""
    try:
        answer = await _ask("user/link_status", key)
    except Refused as e:
        raise Unavailable(f"link_status: {e}") from e
    info = answer.get("key")
    state = info.get("state") if isinstance(info, dict) else None
    if not isinstance(state, str):
        raise Unavailable("link_status: no state")
    return state, info.get("expires") or ""


# ── the administrator's key ─────────────────────────────────────────────────


def _load(library: str) -> dict:
    entries = section(installation_secrets().read(), _SECTION)
    entry = entries.get(normalize_server_url(library))
    return entry if isinstance(entry, dict) and entry.get("key") else {}


def _save(library: str, entry: dict | None, instead_of: str | None = None) -> None:
    """With `instead_of` only while that key is still the one kept: AcoustID
    was asked in between, and somebody may have entered another."""
    name = normalize_server_url(library)

    def change(data: dict) -> None:
        kept = section(data, _SECTION).get(name)
        kept_key = kept.get("key") if isinstance(kept, dict) else None
        if instead_of is None or kept_key == instead_of:
            put(data, _SECTION, name, entry)

    installation_secrets().update(change, must_save=True)


def _shown(entry: dict) -> dict:
    """What may be told: everything but the key."""
    if not entry:
        return {"state": "unlinked", "url": "", "code": ""}
    if entry.get("state") != "linking":
        return {"state": "linked", "url": "", "code": ""}
    return {"state": "linking", "url": entry.get("url", ""), "code": entry.get("code", "")}


async def _settled(library: str, entry: dict) -> dict:
    """The entry after asking AcoustID what became of its key."""
    key = entry["key"]
    state, _ = await _key_state(key)
    if state == "pending":
        return entry
    kept = {"key": key, "state": "linked"} if state == "approved" else None
    await asyncio.to_thread(_save, library, kept, key)
    logger.info(f"[acoustid] key {state}")
    return await asyncio.to_thread(_load, library)


def _is_over(entry: dict) -> bool:
    try:
        until = datetime.fromisoformat(entry.get("expires") or "")
    except ValueError:
        return False
    return (until if until.tzinfo else until.replace(tzinfo=UTC)) < datetime.now(UTC)


async def state(library: str) -> dict:
    """{state, url, code}. Asks AcoustID only while a link waits."""
    if not client_key():
        return {"state": "unavailable", "url": "", "code": ""}
    entry = await asyncio.to_thread(_load, library)
    if entry.get("state") == "linking":
        try:
            entry = await _settled(library, entry)
        except Unavailable as e:
            logger.warning(f"[acoustid] link not looked up: {e}")
            if _is_over(entry):
                entry = {}
    return _shown(entry)


async def request_link(library: str) -> dict:
    """Asks AcoustID for a key the administrator approves there. One that
    works, or still waits, is kept instead."""
    async with _link_lock:
        now = await state(library)
        if now["state"] != "unlinked":
            return now
        try:
            answer = await _ask("user/request_link", params={"device": "Beacon"})
        except Refused as e:
            raise Unavailable(f"request_link: {e}") from e
        user = answer.get("user")
        user = user if isinstance(user, dict) else {}
        link = user.get("link")
        link = link if isinstance(link, dict) else {}
        key, url, code = user.get("apikey"), link.get("url"), link.get("code")
        if not isinstance(key, str) or not _KEY.fullmatch(key):
            raise Unavailable("request_link: no key")
        # The app opens it in the browser.
        if not isinstance(url, str) or not url.startswith(_LINK_PREFIX):
            raise Unavailable("request_link: a link that is not AcoustID's")
        entry = {
            "key": key,
            "state": "linking",
            "url": url,
            "code": code if isinstance(code, str) and _CODE.fullmatch(code) else "",
            "expires": link.get("expires") or "",
        }
        await asyncio.to_thread(_save, library, entry)
        return _shown(entry)


async def enter_key(library: str, key: str) -> dict:
    """Keeps a key copied from acoustid.org, once AcoustID knows it."""
    key = key.strip()
    if not client_key():
        return await state(library)
    if not _KEY.fullmatch(key):
        raise KeyRejected
    async with _link_lock:
        found, _ = await _key_state(key)
        if found != "approved":
            raise KeyRejected
        entry = {"key": key, "state": "linked"}
        await asyncio.to_thread(_save, library, entry)
        return _shown(entry)


async def forget_key(library: str) -> dict:
    await asyncio.to_thread(_save, library, None)
    return await state(library)


async def usable_key(library: str) -> str:
    """The key to look up with. Raises KeyNeeded."""
    if (await state(library))["state"] != "linked":
        raise KeyNeeded
    return (await asyncio.to_thread(_load, library)).get("key") or ""


# ── looking up ──────────────────────────────────────────────────────────────


def _ids(entries) -> list[str]:
    return [e["id"] for e in entries or [] if isinstance(e, dict) and isinstance(e.get("id"), str)]


def _song(recording: dict) -> dict:
    artists = [a for a in recording.get("artists") or [] if isinstance(a, dict)]
    return {
        "id": recording["id"],
        "title": recording.get("title") or "",
        "artists": [{"id": a.get("id") or "", "name": a.get("name") or ""} for a in artists],
    }


def _plainest_first(songs: list[dict]) -> list[dict]:
    """What most of them are called first, as another song is filed with it now
    and then, by whom most of those are, and of that the shortest: remixes
    have longer titles."""

    def name(song: dict) -> str:
        return re.split(r"\s*[(\[]", song["title"].strip(), maxsplit=1)[0].casefold()

    def by(song: dict) -> tuple:
        return name(song), *(a["id"] or a["name"] for a in (song.get("artists") or [])[:1])

    times = Counter(name(s) for s in songs)
    times_by = Counter(by(s) for s in songs)
    return sorted(
        songs,
        key=lambda s: (not s["title"], -times[name(s)], -times_by[by(s)], len(s["title"])),
    )


def _read(answer: dict) -> Heard:
    results = [r for r in answer.get("results") or [] if isinstance(r, dict)]
    results = [
        r for r in results if isinstance(r.get("score"), int | float) and r["score"] >= _MIN_SCORE
    ]
    heard = Heard()
    for result in sorted(results, key=lambda r: -r["score"]):
        recordings = [r for r in result.get("recordings") or [] if isinstance(r, dict)]
        if not heard.id and recordings and isinstance(result.get("id"), str):
            heard.id, heard.sure = result["id"], result["score"] >= _SURE_SCORE
        heard.recordings += _ids(recordings)
        room = _MAX_RECORDINGS - len(heard.songs)
        songs = [_song(r) for r in recordings if isinstance(r.get("id"), str)][:room]
        heard.songs += _plainest_first(songs)
    heard.recordings = list(dict.fromkeys(heard.recordings))[:_MAX_RECORDINGS]
    return heard


async def _lookup(library: str, key: str, what: dict[str, str]) -> Heard:
    form = {**what, "meta": "recordings"}
    try:
        return _read(await _ask("lookup", key, form=form))
    except Refused as e:
        if e.code == _USER_KEY_REQUIRED:
            raise KeyNeeded from e
        if e.code in _ABOUT_THE_SONG:
            logger.info(f"[acoustid] a song cannot be looked up: {e}")
            return Heard()
        # A withdrawn key is refused like a wrong one. Its state says which
        # it is, so a key is not thrown away over some other error.
        entry = await asyncio.to_thread(_load, library)
        if not entry or entry["key"] != key:
            raise KeyNeeded from e
        if not await _settled(library, entry):
            raise KeyNeeded from e
        raise Unavailable(f"lookup: {e}") from e


async def listen(library: str, songs: list[dict]) -> dict[str, Heard]:
    """What AcoustID hears in each of {id, fingerprint, duration}, or knows
    under the id a file names, {id, acoustid}. Nothing for one with neither."""
    key = await usable_key(library)
    room = asyncio.Semaphore(_AT_ONCE)

    async def one(song: dict) -> Heard:
        fingerprint, duration = song.get("fingerprint"), song.get("duration") or 0
        if known := song.get("acoustid"):
            what = {"trackid": known}
        elif fingerprint and duration >= 1:
            what = {"duration": str(round(duration)), "fingerprint": fingerprint}
        else:
            return Heard()
        async with room:
            return await _lookup(library, key, what)

    tasks = [asyncio.create_task(one(song)) for song in songs]
    try:
        heard = await asyncio.gather(*tasks)
    finally:
        # The first failure answers for all; the rest need not be asked.
        for task in tasks:
            task.cancel()
        await asyncio.gather(*tasks, return_exceptions=True)
    return {song["id"]: found for song, found in zip(songs, heard, strict=True)}
