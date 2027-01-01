"""routes/player_server.py - /device-link/v1/player on a server.

A server steers only casts: a browser tab is somebody sitting in front of
it. The player is the account's cast that can be heard, else the paused one,
else the newest (core/now_playing.py's audible_cast()), and commands act on
its session directly, whether or not the tab that started it is still open.
A tab that is open follows through its status, as it does after a reload.
"""

import asyncio
import logging
import random
import time
import weakref
from collections import OrderedDict
from collections.abc import Callable
from types import SimpleNamespace

from fastapi import HTTPException, Response

from core import (
    app_library,
    auth,
    cast_permissions,
    linked_servers,
    media_login,
    mix_cast,
    now_playing,
    queue_jump,
    session_keys,
)
from core.accounts import normalize_server_url
from core.cast_permissions import may_cast
from core.claims import claims
from core.device_keys import LIBRARY, KeyOwner
from core.session import SessionState, compute_position, holder_name, registry
from core.state import ctx, list_target_pairs
from delivery import credentials
from media import PlexClient, resolve_account
from routes import playback
from routes.coverart import cover_image
from routes.devices import stop_device
from routes.discovery import discover_all
from routes.join import JoinRequest, join_stream
from routes.player_commands import LIBRARY_COMMANDS, needs
from routes.radio import radio_favicon
from routes.volume import VolumeRequest, record_volume, set_device_volume

logger = logging.getLogger("connect.player_server")

# Same as the window's previous button (stores/playback.ts): further in than
# this, previous starts the song again.
_RESTART_THRESHOLD_SECONDS = 5.0

_SONG_COMMANDS = (
    "play",
    "pause",
    "next",
    "previous",
    "seek",
    "volume",
    "shuffle",
    "repeat",
    "autoplay",
    "queue_jump",
    "devices",
)
_RADIO_COMMANDS = ("play", "pause", "volume", "devices")

# The session's queue is ids only. Titles are looked up around the current
# song and kept, so a long queue costs a few lookups and not one per poll.
_TITLES_KEPT = 2000
_FILL_BEHIND = 10
_FILL_AHEAD = 50
_titles: OrderedDict[tuple[str, str], dict] = OrderedDict()
_filling: set[str] = set()

# The window's Song Radio asks for as many.
_SONG_RADIO_LENGTH = 100


# key id -> (checked at, admin). A key does not know whether its account is
# an admin; the media server is asked with the key's login, like /config
# does, and asked again after this long so a revoked admin role ends.
_ADMIN_TTL_SECONDS = 300
_admin_checked: dict[str, tuple[float, bool]] = {}
# The media login a key gave a session. A browser signing in there replaces it,
# and brings the role /config found.
_set_up_by_key: weakref.WeakKeyDictionary[SessionState, object] = weakref.WeakKeyDictionary()


def _remember(server: str, song: dict) -> None:
    _titles[(server, song["id"])] = song
    _titles.move_to_end((server, song["id"]))
    while len(_titles) > _TITLES_KEPT:
        _titles.popitem(last=False)


def _track_fields(track) -> dict:
    return {
        "id": track.id,
        "title": track.title,
        "artist": track.artist,
        "album": track.album,
        "duration": track.duration,
        "cover_art_id": track.cover_art_id,
    }


async def _fill_titles(session: SessionState, ids: list[str]) -> None:
    server = session.account_server_url
    try:
        for song_id in ids:
            try:
                track = await asyncio.to_thread(session.media.get_track, song_id)
            except Exception as e:
                logger.debug(f"[player] No title for {song_id}: {e}")
                continue
            _remember(server, _track_fields(track))
    finally:
        _filling.discard(session.session_id)


def _queue(session: SessionState) -> list[dict]:
    st = session.state
    server = session.account_server_url
    if st.current_track is not None:
        _remember(server, _track_fields(st.current_track))
    near = st.queue[max(0, st.queue_index - _FILL_BEHIND) : st.queue_index + _FILL_AHEAD]
    missing = [song_id for song_id in near if (server, song_id) not in _titles]
    if missing and session.session_id not in _filling:
        _filling.add(session.session_id)
        asyncio.get_running_loop().create_task(_fill_titles(session, missing))
    return [
        _titles.get((server, song_id))
        or {
            "id": song_id,
            "title": None,
            "artist": None,
            "album": None,
            "duration": None,
            "cover_art_id": None,
        }
        for song_id in st.queue
    ]


def _volume(session: SessionState) -> float | None:
    """What the speaker last said, with exactly one. Never asked here: this
    runs once a second for every open event stream."""
    targets = list_target_pairs(session.state.active_delivery)
    if len(targets) != 1:
        return None
    volume, _ = session.state.device_volumes.get(f"{targets[0][0]}:{targets[0][1]}", (None, None))
    return None if volume is None else volume / 100


def _idle(owner: KeyOwner, now: float) -> dict:
    return {
        "available": True,
        "state": "idle",
        "source": None,
        "song": None,
        "radio": None,
        "position": None,
        "at": round(now, 3),
        "volume": None,
        "shuffle": None,
        "repeat": None,
        "autoplay": None,
        "queue": [],
        "queue_index": None,
        "devices": [],
        "interrupted": False,
        "party": None,
        "commands": list(LIBRARY_COMMANDS) if LIBRARY in owner.scopes else [],
    }


def state(owner: KeyOwner, now: float | None = None) -> dict:
    now = time.time() if now is None else now
    session = now_playing.audible_cast(owner.account)
    if session is None:
        return _idle(owner, now)
    st = session.state
    track = st.current_track
    library = list(LIBRARY_COMMANDS) if LIBRARY in owner.scopes else []
    return {
        "available": True,
        "state": "paused" if st.clock.is_paused else "playing",
        "source": "cast",
        "song": _track_fields(track) if track is not None else None,
        "radio": None
        if track is not None
        else {"station": st.radio_info["title"], "title": session.radio_title},
        "position": None if track is None else round(compute_position(session), 3),
        "at": round(now, 3),
        "volume": _volume(session),
        "shuffle": st.shuffle if track is not None else None,
        "repeat": st.repeat_mode if track is not None else None,
        "autoplay": st.autoplay_enabled if track is not None else None,
        "queue": _queue(session) if track is not None else [],
        "queue_index": mix_cast.heard_index(session) if track is not None else None,
        "devices": [
            {"type": kind, "name": name} for kind, name in list_target_pairs(st.active_delivery)
        ],
        "interrupted": False,
        "party": None,
        "commands": [*(_SONG_COMMANDS if track is not None else _RADIO_COMMANDS), *library],
    }


def _cast(owner: KeyOwner, kind: str) -> SessionState:
    session = now_playing.audible_cast(owner.account)
    if session is None:
        raise HTTPException(status_code=409, detail="nothing_playing")
    allowed = _SONG_COMMANDS if session.state.current_track is not None else _RADIO_COMMANDS
    if kind not in allowed:
        raise HTTPException(status_code=409, detail="not_available")
    return session


def _failed(answer) -> None:
    """The playback handlers answer a failure with an `error` body, as the
    window expects, rather than raising."""
    if isinstance(answer, dict) and answer.get("error"):
        raise HTTPException(status_code=502, detail=str(answer["error"]))


async def _edit_queue(session: SessionState, changes: Callable[[], dict]) -> None:
    """As /queue does it, so a mix hears about it and a window adopts it.
    `changes` is asked once the lock is held: a song being started may bring
    another queue, which this would put the old one back over."""
    async with session.play_lock:
        st = session.state
        if st.active_delivery is None or st.current_track is None:
            raise HTTPException(status_code=409, detail="nothing_playing")
        changed = changes()
        if not changed:
            return
        request = playback.QueueRequest(
            song_ids=changed.get("song_ids", st.queue),
            queue_index=changed.get("queue_index", st.queue_index),
            original_queue=changed.get("original_queue", st.original_queue),
            shuffle=changed.get("shuffle", st.shuffle),
            repeat_mode=changed.get("repeat_mode", st.repeat_mode),
            autoplay_enabled=changed.get("autoplay_enabled", st.autoplay_enabled),
            autoplay_batch_size=st.autoplay_batch_size,
            # Ahead of anything a window sent before: see queue_jump.jump_to().
            seq=_seq(session),
        )
        await playback.apply_queue(request, session)


def shuffled(queue: list[str], original: list[str], index: int, on: bool, settled: list[int]):
    """The queue and index after shuffle is switched, as the window does it
    (stores/playback.ts's toggleShuffle): the song playing stays where the
    listener is, followed by the ones at `settled`, which a mix has already
    lined up."""
    if not queue:
        return queue, index
    current = queue[index]
    locked = [queue[i] for i in settled]
    base = original or queue
    if on:
        rest = list(base)
        if current in rest:
            rest.remove(current)  # once: a song may be queued twice
        random.shuffle(rest)
        result, at = [current, *rest], 0
    else:
        result = list(base)
        at = result.index(current) if current in result else 0
    for song_id in locked:
        if song_id in result[at + 1 :]:
            result.pop(result.index(song_id, at + 1))
        elif song_id in result[:at]:
            result.remove(song_id)
            at -= 1
    result[at + 1 : at + 1] = locked
    return result, at


def _shuffle_changes(session: SessionState, on: bool) -> dict:
    """For _edit_queue()."""
    st = session.state
    if on == st.shuffle:
        return {}
    playing, settled = mix_cast.settled_places(session)
    queue, index = shuffled(st.queue, st.original_queue, playing, on, settled)
    return {"song_ids": queue, "queue_index": index, "shuffle": on}


async def command(owner: KeyOwner, cmd, library=None) -> None:
    """`library` is the media client of the key's own login, for the
    commands that need the library right."""
    if cmd.type in LIBRARY_COMMANDS or cmd.type == "devices":
        await _start(owner, cmd, library)
        return
    session = _cast(owner, cmd.type)
    st = session.state
    kind = cmd.type
    if kind == "play":
        if st.clock.is_paused:
            _failed(await playback.resume_playback(session=session))
    elif kind == "pause":
        if not st.clock.is_paused:
            _failed(await playback.pause_session(session, "device-link app"))
    elif kind == "seek":
        position = needs(cmd, "position")
        _failed(await playback.seek_playback(playback.SeekRequest(position=position), session))
    elif kind == "next":
        if not await queue_jump.advance_now(session):
            raise HTTPException(status_code=409, detail="nothing_next")
    elif kind == "previous":
        back = st.queue_index - 1
        waiting = st.mix is not None and st.mix.picked is not None
        if waiting and back < 0:
            raise HTTPException(status_code=409, detail="nothing_before")
        # Back from a song that is still to fade in is always the one before.
        if not waiting and (compute_position(session) > _RESTART_THRESHOLD_SECONDS or back < 0):
            _failed(await playback.seek_playback(playback.SeekRequest(position=0), session))
        elif not await queue_jump.jump_to(session, back, "App previous"):
            raise HTTPException(status_code=409, detail="nothing_before")
    elif kind == "queue_jump":
        if not await queue_jump.jump_to(session, needs(cmd, "index"), "App queue jump"):
            raise HTTPException(status_code=409, detail="no_such_entry")
    elif kind == "volume":
        level = round(needs(cmd, "volume") * 100)
        for device_type, name in list_target_pairs(st.active_delivery):
            answer = await set_device_volume(
                device_type, name, VolumeRequest(volume=level), session
            )
            _failed(answer)
            record_volume(session, device_type, name, level, None)
    elif kind == "shuffle":
        on = needs(cmd, "on")
        await _edit_queue(session, lambda: _shuffle_changes(session, on))
    elif kind == "repeat":
        # connect repeats by itself at the end of a song (advance_or_end()).
        mode = needs(cmd, "mode")
        await _edit_queue(session, lambda: {"repeat_mode": mode})
    elif kind == "autoplay":
        on = needs(cmd, "on")
        await _edit_queue(session, lambda: {"autoplay_enabled": on})


async def _song_ids(library, cmd) -> tuple[list[str], int]:
    """The queue a library command plays, and where in it to start."""
    kind = cmd.type
    if kind == "play_song":
        return [needs(cmd, "song_id")], 0
    if kind == "play_album":
        found = await app_library.album(library, needs(cmd, "album_id"))
        ids = [song["id"] for song in found["songs"]] if found else []
        return ids, 0
    if kind == "play_playlist":
        found = await app_library.playlist(library, needs(cmd, "playlist_id"))
        ids = [song["id"] for song in found["songs"]] if found else []
        start = cmd.start_index or 0
        return ids, start if start < len(ids) else 0
    # play_song_radio: the window's Song Radio, the song and what is like it.
    seed = needs(cmd, "song_id")
    similar = await asyncio.to_thread(library.get_similar_songs2, seed, _SONG_RADIO_LENGTH)
    return [seed, *(track.id for track in similar if track.id != seed)], 0


def _refused(answer) -> None:
    """A /play, /play-url or /join refusal as the app's status code: a
    speaker somebody else is using stays theirs, there is no takeover."""
    if not isinstance(answer, dict) or not answer.get("error"):
        return
    error = answer["error"]
    if error == "device_in_use":
        raise HTTPException(status_code=409, detail="device_in_use")
    if error == "cast_forbidden":
        raise HTTPException(status_code=403, detail="cast_forbidden")
    raise HTTPException(status_code=502, detail=str(error))


def _key_session_id(owner: KeyOwner, library) -> str:
    """Where a key starts a cast: the account's own session, which every
    browser of that account shares, so they show it. The one signed in with
    the key's login is the first choice, then the account's session most
    recently in use, at another address of the server."""
    login = media_login.capture(library)
    session_id = session_keys.session_id_for(
        login["server_type"],
        # As /config files it: a Plex server by its id, any other by address.
        normalize_server_url(
            owner.account.server_url if login["server_type"] == "plex" else login["url"]
        ),
        owner.account.username,
        login["credential"],
    )
    for wanted in (owner.session_id, session_id):
        stored = registry.get(wanted) if wanted else None
        if stored is not None and _signed_in_as(stored, owner.account):
            return stored.session_id
    own = [session for session in registry.all() if _signed_in_as(session, owner.account)]
    if own:
        return max(own, key=lambda session: session.last_seen).session_id
    return session_id


def forget_key(key_id: str) -> None:
    _admin_checked.pop(key_id, None)


async def _is_admin(owner: KeyOwner, library) -> bool:
    return await _admin_role(owner, library) is True


async def _admin_role(owner: KeyOwner, library) -> bool | None:
    """Whether the media server calls the key's account an admin, which is
    what lets it cast where the cast permissions allow only admins. None
    without a login to ask with, or when the server does not answer."""
    if library is None:
        return None
    checked = _admin_checked.get(owner.key_id)
    if checked is not None and time.monotonic() - checked[0] < _ADMIN_TTL_SECONDS:
        return checked[1]
    try:
        account = await resolve_account(media_login.at_login_address(library), owner.account[2])
    except Exception as e:
        logger.warning(f"[player] Could not ask the media server about the key's account: {e}")
        return None
    is_admin = account.is_admin
    if is_admin and auth.HOSTED and isinstance(library, PlexClient):
        # Not what the server at the login's address says, see routes/devices.py.
        is_admin = (
            await asyncio.to_thread(
                cast_permissions.owns_plex_server, library.token, owner.account.server_url
            )
            is True
        )
    _admin_checked[owner.key_id] = (time.monotonic(), is_admin)
    return is_admin


def _signed_in_as(session: SessionState, account) -> bool:
    signed_in = (
        session.account_server_type,
        session.account_server_url,
        session.account_username,
    )
    return session.authenticated and session.media is not None and signed_in == account


async def _key_session(owner: KeyOwner, library) -> SessionState:
    session = await registry.get_or_create(_key_session_id(owner, library))
    # A browser signed in there keeps its own, fresher login and the admin
    # role /config found.
    if not _signed_in_as(session, owner.account):
        server_type, server_url, username = owner.account
        await asyncio.to_thread(linked_servers.attach, library, owner.account)
        session.media = library
        session.account_server_type = server_type
        session.account_server_url = server_url
        session.account_username = username
        session.settings_identity = owner.settings_identity
        session.account_is_admin = False
        session.display_name = username
        session.authenticated = True
        _set_up_by_key[session] = library
    await _refresh_role(session, owner, library)
    session.touch()
    return session


async def _refresh_role(session: SessionState, owner: KeyOwner, library) -> None:
    """Asked with every command, as nobody signs in again on such a session.
    Without an answer the last one stands."""
    if session.media is None or _set_up_by_key.get(session) is not session.media:
        return
    media = session.media
    role = await _admin_role(owner, library)
    if role is not None and session.media is media:
        session.account_is_admin = role


def _seq(session: SessionState) -> int:
    return max(session.play_seq + 1, int(time.time() * 1000))


def _wanted_targets(cmd) -> list[dict]:
    return [{"type": d.type, "name": d.name} for d in cmd.devices or []]


async def _play(session: SessionState, ids: list[str], index: int, targets: list[dict]) -> None:
    st = session.state
    request = playback.PlayRequest(
        song_ids=ids,
        queue_index=index,
        original_queue=ids,
        repeat_mode=st.repeat_mode,
        autoplay_enabled=st.autoplay_enabled,
        autoplay_batch_size=st.autoplay_batch_size,
        targets=targets,
        seq=_seq(session),
        transitions=st.transitions if st.mix is not None else None,
    )
    _refused(await playback.play_tracks(request, session))


async def _play_station(session: SessionState, station: dict, targets: list[dict]) -> None:
    request = playback.PlayUrlRequest(
        url=station["stream_url"],
        title=station["name"],
        targets=targets,
        seq=_seq(session),
    )
    _refused(await playback.play_url(request, session))


def _queued(session: SessionState, song_id: str, next_up: bool) -> dict:
    """For _edit_queue(): the queue with `song_id` added, next or at the end.
    Next comes after a song a mix has already lined up, as in the window."""
    st = session.state
    queue = list(st.queue)
    at = len(queue)
    if next_up:
        at = st.queue_index + (2 if st.mix is not None else 1)
        at = max(at, mix_cast.settled_range(session)[1] + 1)
    queue.insert(min(at, len(queue)), song_id)
    original = [*st.original_queue, song_id] if st.original_queue else []
    return {"song_ids": queue, "original_queue": original}


async def _start(owner: KeyOwner, cmd, library) -> None:
    """Library commands, and `devices`: what can start a cast from here."""
    cast = now_playing.audible_cast(owner.account)
    if cast is not None:
        await _refresh_role(cast, owner, library)
    kind = cmd.type
    if kind == "devices":
        if cast is None:
            raise HTTPException(status_code=409, detail="nothing_playing")
        await _move(cast, _wanted_targets(cmd))
        return
    if kind in ("queue_next", "queue_add"):
        song_id = needs(cmd, "song_id")
        if cast is None or cast.state.current_track is None:
            raise HTTPException(status_code=409, detail="nothing_playing")
        await _edit_queue(cast, lambda: _queued(cast, song_id, kind == "queue_next"))
        return

    if cast is not None:
        session = cast
        targets = [{"type": t, "name": n} for t, n in list_target_pairs(cast.state.active_delivery)]
    else:
        targets = _wanted_targets(cmd)
        if not targets:
            raise HTTPException(status_code=409, detail="no_speaker")
        session = await _key_session(owner, library)

    if kind == "play_radio":
        station = await app_library.radio_station(library, needs(cmd, "station_id"))
        if station is None:
            raise HTTPException(status_code=404, detail="No such station")
        await _play_station(session, station, targets)
        return
    ids, index = await _song_ids(library, cmd)
    if not ids:
        raise HTTPException(status_code=404, detail="Nothing to play there")
    await _play(session, ids, index, targets)


async def _move(session: SessionState, targets: list[dict]) -> None:
    """The cast onto exactly `targets`: joins the new ones, then lets go of
    the rest, so the music never stops in between. None at all stops it."""
    if not targets:
        await playback.stop_playback(session)
        return
    playing = set(list_target_pairs(session.state.active_delivery))
    wanted = [(t["type"], t["name"]) for t in targets]
    for device_type, name in wanted:
        if (device_type, name) not in playing:
            join = JoinRequest(target_type=device_type, target_name=name)
            _refused(await join_stream(join, session))
    for device_type, name in playing - set(wanted):
        _refused(await stop_device(device_type, name, session))


async def devices(owner: KeyOwner, rescan: bool, library=None) -> dict:
    found = await discover_all(verbose=True) if rescan or not ctx.discovered else ctx.discovered
    account = SimpleNamespace(
        account_server_type=owner.account[0],
        account_server_url=owner.account[1],
        account_username=owner.account[2],
        account_is_admin=await _is_admin(owner, library),
        display_name=owner.account[2],
    )
    if not await asyncio.to_thread(may_cast, account):
        return {"items": []}
    items = []
    for device_type in ("sonos", "airplay", "chromecast", "dlna"):
        for device in found.get(device_type) or []:
            holder = claims.holder_of(device_type, device["name"])
            items.append(
                {
                    "type": device_type,
                    "name": device["name"],
                    "in_use_by": holder_name(holder, device_type, device["name"]),
                    "needs_pairing": bool(device.get("needs_pairing"))
                    and device["name"] not in credentials.list_paired(),
                }
            )
    return {"items": items}


async def cover(owner: KeyOwner, size: int) -> Response:
    """The song's cover, or the station's logo, looked up with the cast's
    own login like the window does."""
    session = now_playing.audible_cast(owner.account)
    if session is None:
        raise HTTPException(status_code=404, detail="Nothing is playing")
    st = session.state
    if st.current_track is not None and st.current_track.cover_art_id:
        return await cover_image(session.media, st.current_track.cover_art_id)
    if st.current_track is None and st.radio_info is not None:
        try:
            station = await app_library.station_playing(
                session.media, st.radio_info["url"], st.radio_info["title"]
            )
        except Exception as e:
            logger.debug(f"[player] No station list for the logo: {e}")
            station = None
        if station and station["home_page_url"]:
            return await radio_favicon(url=station["home_page_url"], min_size=size, hint="")
    raise HTTPException(status_code=404, detail="No cover for what is playing")
