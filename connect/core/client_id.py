"""core/client_id.py — stable per-install ids

The Jellyfin and Plex client ids, and the id this Beacon announces itself
with over mDNS (core/mdns.py). Jellyfin and Plex register a new
device/session for every client id they have not seen before, so an id has
to be the same on every request and across restarts. They live in
beacon.json (core/store.py).
"""

import hashlib
import json
import os
import secrets
import threading

from core.store import installation, put, section

# Beside the code, where the ids lay before there was a data directory.
_LEGACY_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

INSTANCE = "instance"
JELLYFIN = "jellyfin_device"
PLEX = "plex_client"
#: The file each had to itself before beacon.json.
OLD_FILES = {
    INSTANCE: ".beacon-instance-id",
    JELLYFIN: ".jellyfin-device-id",
    PLEX: ".plex-client-id",
}

_cache: dict[str, str] = {}
_lock = threading.Lock()


def stable_id(name: str) -> str:
    """Held in memory once resolved, so an id that cannot be saved still stays
    the same until the next restart instead of changing on every request."""
    with _lock:
        if name not in _cache:
            _cache[name] = _load_or_create(name)
        return _cache[name]


def jellyfin_login_device(*login: str) -> str:
    """The DeviceId for one kept Jellyfin login, `login` saying which. Jellyfin
    keeps one token per user and device: with a second login of the same user
    under the same id, the first one's answers 401 from then on (10.9.11 and
    12.4.0). The same login made again gets the same id, and so ends its old
    token rather than adding a device to Jellyfin's list."""
    return hashlib.sha256(json.dumps([stable_id(JELLYFIN), *login]).encode()).hexdigest()[:32]


def _read_legacy(name: str) -> str:
    try:
        with open(os.path.join(_LEGACY_DIR, OLD_FILES[name])) as f:
            return f.read().strip()
    except OSError:
        return ""


def stored_id(name: str) -> str:
    value = section(installation().read(), "ids").get(name)
    return value if isinstance(value, str) else ""


def _load_or_create(name: str) -> str:
    existing = stored_id(name)
    if existing:
        return existing
    value = _read_legacy(name) or secrets.token_hex(16)
    installation().update(lambda data: put(data, "ids", name, value))
    return value


def forget_cached_ids() -> None:
    """For tests, each with a data directory of its own."""
    with _lock:
        _cache.clear()
