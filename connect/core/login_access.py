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
import logging
import os
import secrets
import threading

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf.scrypt import Scrypt

from core.cast_permissions import normalize_server_url
from core.party import RateLimiter
from core.paths import data_dir
from media.login_errors import REASON_RATE_LIMITED, LoginFailed

logger = logging.getLogger("connect.login_access")

_PATH = os.path.join(data_dir(), "login_access.json")
_lock = threading.Lock()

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


def _read() -> dict[str, list[dict]]:
    try:
        with open(_PATH, encoding="utf-8") as f:
            data = json.load(f)
    except FileNotFoundError:
        return {}
    except (OSError, ValueError) as e:
        logger.warning(f"[login-access] Load failed: {e}")
        return {}
    return data if isinstance(data, dict) else {}


def _write(accounts: dict[str, list[dict]]) -> None:
    tmp = f"{_PATH}.tmp"
    try:
        os.makedirs(os.path.dirname(_PATH), exist_ok=True)
        descriptor = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with open(descriptor, "w", encoding="utf-8") as f:
            json.dump(accounts, f, indent=2)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp, _PATH)
    except OSError as e:
        logger.error(f"[login-access] Save failed: {e}")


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
    with _lock:
        entries = [e for e in _read().get(account, []) if e.get("wrapped_key")]
    if not entries or not password:
        return None
    if _limiter.exceeded(account, _MAX_WRONG_PASSWORDS, _WRONG_PASSWORD_WINDOW):
        raise LoginFailed(REASON_RATE_LIMITED, "too many wrong passwords")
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
    with _lock:
        accounts = _read()
    for account, entries in accounts.items():
        if not account.startswith(f"{server}|"):
            continue
        for entry in entries:
            if entry["id"] == entry_id:
                opened = _open(key, entry["sealed"], _bound(entry_id, server))
                return json.loads(opened) if opened else None
    return None


def store(server_type: str, server_url: str, username: str, password: str, access: dict) -> str:
    """Keeps `access` for the account and returns the device key. An entry the
    password opens is changed in place, key and all: the account's other
    devices hold that key and get the new access with it."""
    server = _server(server_type, server_url)
    account = _account(server_type, server_url, username)
    data = json.dumps(access).encode()
    with _lock:
        accounts = _read()
        entries = accounts.setdefault(account, [])
        for entry in entries:
            key = _entry_key(entry, password)
            if key:
                entry["sealed"] = _seal(key, data, _bound(entry["id"], server))
                _write(accounts)
                return _device_key(entry["id"], key)
        entry_id, key = secrets.token_hex(8), secrets.token_bytes(32)
        entry = {"id": entry_id, "sealed": _seal(key, data, _bound(entry_id, server))}
        if password:
            entry["salt"] = base64.b64encode(os.urandom(16)).decode()
            entry["wrapped_key"] = _seal(_password_key(password, entry["salt"]), key, entry_id)
        # Apart, so that Quick Connect cannot push out the password's entry.
        same = [e for e in entries if ("salt" in e) == bool(password)]
        other = [e for e in entries if ("salt" in e) != bool(password)]
        accounts[account] = [*other, *[*same, entry][-_MAX_ENTRIES_PER_ACCOUNT:]]
        _write(accounts)
        return _device_key(entry_id, key)
