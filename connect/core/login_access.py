"""core/login_access.py - the access through a login page, kept for an account.

What core/media_gate.py needs has to be known before the media server can be
asked who is signing in. Finding it by address and user name alone would not
do: a login page can turn the access into a user name for the server behind
it, and Navidrome trusting that (ND_EXTAUTH_TRUSTEDSOURCES) asks for no
password at all. Knowing somebody's name would be enough.

So it is sealed. Each entry has a random key, and that key is stored only
wrapped with one derived from the media server password. A new device opens
it by signing in as usual; a device that has signed in keeps the key and
sends it with every /config. An entry made with Quick Connect has no
password to wrap it with and opens with the device's key alone.

Every entry is bound to the server it was made for, so a key cannot be used
to have the access sent somewhere else.
"""

import base64
import json
import os
import secrets

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf.scrypt import Scrypt

from core import accounts
from core.accounts import normalize_server_url
from core.party import RateLimiter
from media.login_errors import REASON_TOO_MANY_TRIES, LoginFailed

_NONCE_BYTES = 12
# 32 MB and well under a tenth of a second, on the parameters' usual scale.
_SCRYPT = {"length": 32, "n": 2**15, "r": 8, "p": 1}
# Each device signed in with Quick Connect has an entry of its own.
_MAX_ENTRIES_PER_ACCOUNT = 10

_limiter = RateLimiter()
_MAX_WRONG_PASSWORDS = 10
_WRONG_PASSWORD_WINDOW = 300.0


def _server(server_type: str, server_url: str) -> str:
    return f"{server_type.lower()}|{normalize_server_url(server_url)}"


def _account(server_type: str, server_url: str, username: str) -> str:
    return f"{_server(server_type, server_url)}|{username.strip().casefold()}"


def _seal(key: bytes, data: bytes, bound_to: str) -> str:
    nonce = os.urandom(_NONCE_BYTES)
    return base64.b64encode(nonce + AESGCM(key).encrypt(nonce, data, bound_to.encode())).decode()


def _open(key: bytes, sealed: str, bound_to: str) -> bytes | None:
    try:
        raw = base64.b64decode(sealed)
        return AESGCM(key).decrypt(raw[:_NONCE_BYTES], raw[_NONCE_BYTES:], bound_to.encode())
    except (InvalidTag, ValueError):
        return None


def _password_key(password: str, salt: str) -> bytes:
    return Scrypt(salt=base64.b64decode(salt), **_SCRYPT).derive(password.encode())


def _entries(data: dict) -> list[dict]:
    entries = data.get("login_access")
    return entries if isinstance(entries, list) else []


def _device_key(entry_id: str, key: bytes) -> str:
    return f"{entry_id}.{base64.urlsafe_b64encode(key).decode()}"


def _entry_key(entry: dict, password: str) -> bytes | None:
    if not password or not entry.get("wrapped_key"):
        return None
    return _open(_password_key(password, entry["salt"]), entry["wrapped_key"], entry["id"])


def _bound(entry_id: str, server: str) -> str:
    return f"{entry_id}|{server}"


def open_with_password(
    server_type: str, server_url: str, username: str, password: str
) -> tuple[dict, str] | None:
    """(access, device key) of the account's entry this password opens. Says
    "try later" after too many wrong ones for an account that has any."""
    account = _account(server_type, server_url, username)
    stored = _entries(accounts.secrets(server_type, server_url, username.strip()).read())
    entries = [e for e in stored if e.get("wrapped_key")]
    if not entries or not password:
        return None
    if _limiter.exceeded(account, _MAX_WRONG_PASSWORDS, _WRONG_PASSWORD_WINDOW):
        raise LoginFailed(REASON_TOO_MANY_TRIES, "too many wrong passwords")
    server = _server(server_type, server_url)
    for entry in reversed(entries):
        key = _entry_key(entry, password)
        opened = _open(key, entry["sealed"], _bound(entry["id"], server)) if key else None
        if key and opened:
            return json.loads(opened), _device_key(entry["id"], key)
    _limiter.hit(account, _MAX_WRONG_PASSWORDS, _WRONG_PASSWORD_WINDOW)
    return None


def open_with_key(server_type: str, server_url: str, device_key: str) -> dict | None:
    entry_id, _, encoded = device_key.partition(".")
    try:
        key = base64.urlsafe_b64decode(encoded)
        if len(key) != 32:
            return None
    except ValueError:
        return None
    server = _server(server_type, server_url)
    for document in accounts.secrets_on(server_type, server_url):
        for entry in _entries(document.read()):
            if entry["id"] == entry_id:
                opened = _open(key, entry["sealed"], _bound(entry_id, server))
                return json.loads(opened) if opened else None
    return None


def store(server_type: str, server_url: str, username: str, password: str, access: dict) -> str:
    """Keeps `access` for the account and returns the device key. An entry the
    password opens is changed in place, key and all: the account's other
    devices hold that key and get the new access with it."""
    server = _server(server_type, server_url)
    sealed = json.dumps(access).encode()
    device_key = ""

    def change(data: dict) -> None:
        nonlocal device_key
        entries = _entries(data)
        for entry in entries:
            key = _entry_key(entry, password)
            if key:
                entry["sealed"] = _seal(key, sealed, _bound(entry["id"], server))
                device_key = _device_key(entry["id"], key)
                return
        entry_id, key = secrets.token_hex(8), secrets.token_bytes(32)
        entry = {"id": entry_id, "sealed": _seal(key, sealed, _bound(entry_id, server))}
        if password:
            entry["salt"] = base64.b64encode(os.urandom(16)).decode()
            entry["wrapped_key"] = _seal(_password_key(password, entry["salt"]), key, entry_id)
        # Apart, so that Quick Connect cannot push out the password's entry.
        same = [e for e in entries if ("salt" in e) == bool(password)]
        other = [e for e in entries if ("salt" in e) != bool(password)]
        data["identity"] = accounts.identity(server_type, server_url, username)
        data["login_access"] = [*other, *[*same, entry][-_MAX_ENTRIES_PER_ACCOUNT:]]
        device_key = _device_key(entry_id, key)

    accounts.secrets(server_type, server_url, username.strip()).update(change)
    return device_key
