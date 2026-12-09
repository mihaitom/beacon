"""What connect can add to the setup summary a user copies into a bug report
(Settings > System, services/diagnosticsReport.ts on the frontend).

Types, versions, models and on/off states only: the summary ends up in
public, so no address, name, account or speaker name ever leaves here. The
user picks which of the parts to share; this only answers what they could.
"""

import asyncio
import functools
import logging
import os
import platform
import re
import subprocess

from core import api_keys, audiomuse, lastfm, paths
from core.ffmpeg import FFMPEG_BIN, ffmpeg_available
from core.log_level import current_level
from core.state import ctx
from core.trusted_proxies import DEFAULT_TRUSTED_PROXIES
from media import server_type_name

logger = logging.getLogger("connect.diagnostics")

#: How long one media server may take to say its version. A dead linked
#: server must not hold the whole summary up.
_VERSION_TIMEOUT = 5.0


def _server_version(media) -> str:
    """The media server's own version, asked of the server. Empty when it
    does not say or cannot be reached."""
    kind = server_type_name(media)
    if kind == "jellyfin":
        return str(media._get("/System/Info/Public").get("Version") or "")
    if kind == "plex":
        return str(media._get("/identity").get("MediaContainer", {}).get("version") or "")
    # OpenSubsonic servers (Navidrome among them) name their version here;
    # older Subsonic ones only the API version, which says nothing useful.
    return str(media._get("ping.view").get("serverVersion") or "")


async def _version(media) -> str:
    try:
        return await asyncio.wait_for(
            asyncio.to_thread(_server_version, media), timeout=_VERSION_TIMEOUT
        )
    except Exception as e:
        logger.debug(f"[diagnostics] No server version: {e}")
        return ""


async def servers(media) -> dict:
    """The main server's version, and each linked server's by its key (the
    app already knows their types and states)."""
    linked = getattr(media, "linked", {}) or {}
    keys = list(linked)
    versions = await asyncio.gather(_version(media), *(_version(linked[k]) for k in keys))
    return {"main_version": versions[0], "linked_versions": dict(zip(keys, versions[1:]))}


def _sonos_model(device: dict) -> str:
    """Asked of the speaker, since discovery only lists names. SoCo keeps one
    instance per address and caches its answer, so this costs one request
    per speaker per run of connect."""
    import soco

    info = soco.SoCo(device["ip"]).get_speaker_info()
    return str(info.get("model_name") or "")


async def _sonos_models(devices: list[dict]) -> list[str]:
    async def one(device: dict) -> str:
        try:
            return await asyncio.wait_for(
                asyncio.to_thread(_sonos_model, device), timeout=_VERSION_TIMEOUT
            )
        except Exception:
            return ""

    return list(await asyncio.gather(*(one(d) for d in devices if d.get("ip"))))


def _airplay_model(raw: str) -> str:
    # pyatv's enum spelt out: "DeviceModel.AirPortExpressGen2".
    return raw.removeprefix("DeviceModel.") if raw not in ("", "DeviceModel.Unknown") else ""


async def speakers() -> dict[str, list[str]]:
    """The models of the speakers the last search found, per type, from what
    discovery already holds - no new search. "" where a model is unknown, so
    the count stays right."""
    found = ctx.discovered or {}
    return {
        "sonos": await _sonos_models(found.get("sonos") or []),
        "airplay": [_airplay_model(d.get("model", "")) for d in found.get("airplay") or []],
        "chromecast": [d.get("model", "") for d in found.get("chromecast") or []],
        "dlna": [d.get("model", "") for d in found.get("dlna") or []],
    }


@functools.cache
def _ffmpeg_version() -> str:
    if not ffmpeg_available():
        return ""
    try:
        out = subprocess.run(
            [FFMPEG_BIN, "-version"], check=False, capture_output=True, text=True, timeout=5
        ).stdout
    except Exception:
        return ""
    match = re.match(r"ffmpeg version (\S+)", out)
    return match.group(1) if match else ""


def install() -> dict:
    """How this connect runs and what is set up on it."""
    return {
        "docker": os.path.exists("/.dockerenv"),
        "os": f"{platform.system()} {platform.machine()}".strip(),
        "python": platform.python_version(),
        "ffmpeg": _ffmpeg_version(),
        "log_level": current_level(),
        "trusted_proxies_custom": os.getenv("TRUSTED_PROXIES", DEFAULT_TRUSTED_PROXIES).replace(
            " ", ""
        )
        != DEFAULT_TRUSTED_PROXIES,
        "audiomuse": audiomuse.is_configured(),
        "lastfm": lastfm.is_configured(),
        "fanart_key": api_keys.is_configured("fanart"),
    }


async def report(media) -> dict:
    found_servers, found_speakers = await asyncio.gather(servers(media), speakers())
    return {
        "servers": found_servers,
        "speakers": found_speakers,
        "install": await asyncio.to_thread(install),
    }


# ── The log ──────────────────────────────────────────────────────────────────

#: How much of the end of the log the view gets: enough for the minutes
#: around a problem at Debug, small enough to render in a dialog.
TAIL_BYTES = 256 * 1024


def log_files() -> list[str]:
    """The log, oldest part first: the rotated file, then the current one."""
    current = paths.log_file()
    return [p for p in (f"{current}.1", current) if os.path.isfile(p)]


def log_tail(limit: int = TAIL_BYTES) -> dict:
    """The last `limit` bytes of the log as lines, starting at a whole line,
    and the size of the whole log for the download button."""
    files = log_files()
    size = sum(os.path.getsize(p) for p in files)
    chunks: list[bytes] = []
    wanted = limit
    for path in reversed(files):
        with open(path, "rb") as f:
            f.seek(0, os.SEEK_END)
            length = f.tell()
            start = max(0, length - wanted)
            f.seek(start)
            chunks.insert(0, f.read())
        wanted -= length - start
        if wanted <= 0:
            break
    data = b"".join(chunks)
    truncated = len(data) < size
    if truncated and b"\n" in data:
        data = data[data.index(b"\n") + 1 :]
    return {
        "lines": data.decode("utf-8", errors="replace").splitlines(),
        "truncated": truncated,
        "size": size,
    }


def log_chunks(chunk_size: int = 64 * 1024):
    """The whole log for the download, rotated part first, read as it goes
    so twenty megabytes never sit in memory at once."""
    for path in log_files():
        with open(path, "rb") as f:
            while chunk := f.read(chunk_size):
                yield chunk
