"""core/api_keys.py — installation-wide API keys for external services.

One place for the credentials Beacon stores on behalf of a whole
installation rather than one account: Fanart.tv's personal key and
AudioMuse-AI's API token. They lie in
secrets.json in the data directory (core/store.py, mode 0600), which survives
an Electron app update and a Docker container recreation. An environment variable
(`<SERVICE>_API_KEY`) overrides it, so a deployment can set the key without
anyone typing it in.

Stored in plain text with the file mode restricted to the owner: connect
has to read a key back unattended on every start, so any key it could
decrypt with would have to sit next to it and be readable by the same
process - which protects against nobody who can read the file in the first
place. What the mode does buy is the other accounts on a shared machine.

Which services exist is a fixed list below, not a free-form argument: a
route that accepted any name would let a caller fill secrets.json.
"""

import logging
import os
import threading

from core.store import installation_secrets, put, section

logger = logging.getLogger("connect.api_keys")

# Every service a key may be stored for. The route only accepts these.
SERVICES = ("fanart", "audiomuse")
# Services Beacon no longer uses: forget_retired() takes their keys away.
RETIRED = ("lastfm",)

# Never read at import time: Settings can change a key while the process
# runs, and an import-time constant would keep serving the old one until a
# restart. None means "not resolved yet", '' means "resolved to nothing".
_cache: dict[str, str | None] = {}
_lock = threading.Lock()


# Where in secrets.json a key lies: entered here, or lent by a paired server.
_OWN = "api_keys"
_SHARED = "shared_api_keys"


def _env(service: str) -> str:
    return f"{service.upper()}_API_KEY"


def _read(kind: str, service: str) -> str:
    key = section(installation_secrets().read(), kind).get(service)
    return key.strip() if isinstance(key, str) else ""


def _store(kind: str, service: str, key: str, must_save: bool = False) -> None:
    installation_secrets().update(lambda data: put(data, kind, service, key), must_save=must_save)


def _load_shared(service: str) -> str:
    """A key a paired Beacon server lent this desktop (core/server_link.py).
    Kept apart from the one entered here, which it must never replace and
    which outlives the pairing."""
    return _read(_SHARED, service)


def set_shared(service: str, key: str) -> None:
    """Remembers the server's key, or forgets it when given ''."""
    with _lock:
        _store(_SHARED, service, key)
        _cache[service] = None


def _load_stored(service: str) -> str:
    return _read(_OWN, service)


def get(service: str) -> str:
    """The key in effect: whatever Settings stored, else the environment.

    A value entered in the app wins over the environment, so a Docker
    deployment that sets the variable still gets a sensible starting point
    while anyone can change it later without touching the container."""
    with _lock:
        if _cache.get(service) is None:
            _cache[service] = (
                _load_stored(service)
                or os.getenv(_env(service), "").strip()
                or _load_shared(service)
            )
        return _cache[service]


def forget_retired() -> None:
    """Drops the keys of retired services, entered here or lent by a server.
    Writes only when there was one."""

    def drop(data: dict) -> None:
        for kind in (_OWN, _SHARED):
            keys = data.get(kind)
            if isinstance(keys, dict):
                for service in RETIRED:
                    keys.pop(service, None)

    installation_secrets().update(drop, keep_damaged=True)


def stored(service: str) -> str:
    """Only what Settings persisted, ignoring the environment - what the
    status needs to tell the two sources apart."""
    return _load_stored(service)


def is_configured(service: str) -> bool:
    return bool(get(service))


def set(service: str, key: str) -> None:
    """Stores a key entered in Settings, or clears it when given ''. An
    empty value falls back to the environment rather than to nothing, which
    is what makes clearing the field in a Docker deployment return to the
    environment's key instead of switching the feature off."""
    cleaned = key.strip()
    with _lock:
        _store(_OWN, service, cleaned, must_save=True)
        # Re-resolved on the next get() rather than set straight to
        # `cleaned`, so clearing it picks the environment's key back up.
        _cache[service] = None
    logger.info(f"[api-keys] {service} key {'stored' if cleaned else 'cleared'}")


def status(service: str) -> dict:
    """Whether the service has a key at all, and where it came from if not
    from Settings. The key itself is never part of
    this: Settings only ever needs to know whether one is set, and an
    installation-wide credential has no business being readable by every
    logged-in account."""
    configured = is_configured(service)
    from_settings = bool(stored(service))
    from_environment = bool(os.getenv(_env(service), "").strip())
    return {
        "configured": configured,
        "fromEnvironment": configured and not from_settings and from_environment,
        "fromServer": configured and not from_settings and not from_environment,
    }
