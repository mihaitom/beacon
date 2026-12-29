"""core/session_keys.py - which session a login gets, and the key to it.

The session id is worked out from the verified account, so that the devices
of one account share a session. It is a name, not a secret, and no request
is let in with it. What a device shows on every request is its key.

The key is the same for the same login, across restarts too: covers carry it
in their address, and a new one each time would empty the browser's cache.
Nobody can work it out without the secret in secrets.json.
"""

import hashlib
import hmac
import json
import logging
import secrets

from core.store import installation_secrets

logger = logging.getLogger("connect.session_keys")

_SECRET = "session_secret"
# For a data directory that cannot be written: the keys then last as long as
# this process.
_fallback = secrets.token_hex(32)


def _digest(*parts: str) -> str:
    return hashlib.sha256(json.dumps(parts).encode()).hexdigest()


def session_id_for(server_type: str, url: str, username: str, credential: str) -> str:
    """`username` is the name the server confirmed. Without one the login
    shares its session only with itself."""
    server = (server_type.lower(), url.rstrip("/"))
    if username:
        return "s-" + _digest(*server, "account", username)[:32]
    return "s-" + _digest(*server, "login", credential)[:32]


def _secret() -> str:
    stored = installation_secrets().read().get(_SECRET)
    if isinstance(stored, str) and stored:
        return stored

    def note(data: dict) -> None:
        if not data.get(_SECRET):
            data[_SECRET] = _fallback

    return installation_secrets().update(note, keep_damaged=True).get(_SECRET) or _fallback


def key_for(session_id: str, credential: str) -> str:
    """The same for the same login, so the addresses of covers stay the same
    and the browser keeps them. It follows that a login used on two devices
    has one key, and that signing in with it again brings an ended key back:
    what ends a login for good is the media server."""
    message = _digest(session_id, credential).encode()
    return hmac.new(_secret().encode(), message, hashlib.sha256).hexdigest()
