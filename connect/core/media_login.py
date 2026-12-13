"""core/media_login.py - a media server login a device key carries.

Browsing and starting music for an app need the media server, and on a
server nobody may be signed in when the app asks: a session lives in memory
and ends half an hour after its last tab. So a key with the library right
keeps the login of the session that made it - what that session itself
holds: Jellyfin's and Plex's access token, or Subsonic's prebuilt token
query, which is as good as the password for as long as the password stands.

Sealed with a key derived from the device key's own secret. The database
holds only that secret's hash, so the login opens only while an app presents
its key: a copy of the database, or a backup of it, gives nothing away.
"""

import json
import os
from urllib.parse import urlsplit

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

from core import login_access, login_addresses, media_gate
from media import JellyfinClient, PlexClient, SubsonicClient
from media.base import MediaClient
from media.login_errors import REASON_ACCESS_NEEDS_HTTPS, LoginFailed

_NONCE_BYTES = 12
_INFO = b"beacon device key media login"


# Separate on purpose: one shared variable once sent a Jellyfin session's
# ping to Navidrome's address.
_INTERNAL_URL_ENV = {
    "subsonic": "NAVIDROME_INTERNAL_URL",
    "jellyfin": "JELLYFIN_INTERNAL_URL",
}


def own_library_url() -> str:
    """Beacon's own library, which start.sh runs beside connect when music is
    mounted; "" where it does not run. Signed in to at this address by
    everyone, so it is every account's server address too."""
    if not os.getenv("BEACON_OWN_LIBRARY"):
        return ""
    return os.getenv("BEACON_LIBRARY_URL", "").rstrip("/")


def is_own_library_url(url: str) -> bool:
    own = own_library_url()
    return bool(own) and url.rstrip("/") == own


def configured_internal_url(server_type: str, url: str = "") -> str:
    """The operator's internal address for the server people sign in to. Not
    for any other server of the same type: it would be talked to at this
    address, and handed its login there. Never for the own library, which
    is reached where it is."""
    if url and is_own_library_url(url):
        return ""
    variable = _INTERNAL_URL_ENV.get(server_type.lower())
    return os.getenv(variable, "") if variable else ""


def server_locked() -> bool:
    """SERVER_LOCK: the operator alone decides how the server is reached."""
    return os.getenv("SERVER_LOCK", "").strip().lower() in ("1", "true", "yes", "on")


def locked_urls() -> set[str]:
    """The addresses SERVER_LOCK allows a login to. Empty when SERVER_URL is
    not set, so a deployment that has not been given one is not locked out."""
    return {
        u.rstrip("/")
        for u in (os.getenv("SERVER_URL", ""), os.getenv("NAVIDROME_INTERNAL_URL", ""))
        if u
    }


def takes_own_internal_url(server_type: str) -> bool:
    """Whether an account may choose an internal address itself, or bring an
    access for a login page in front of the server."""
    server_type = server_type.lower()
    return (
        server_type in _INTERNAL_URL_ENV
        and not server_locked()
        and not configured_internal_url(server_type)
    )


def internal_url_for(server_type: str, url: str, username: str) -> str:
    """Where connect reaches the server this account signs in to: the
    operator's address, or else the one the account chose."""
    if is_own_library_url(url):
        return ""
    if takes_own_internal_url(server_type):
        return login_addresses.chosen(server_type.lower(), url, username)
    return configured_internal_url(server_type)


def may_carry_access(url: str) -> bool:
    parts = urlsplit(url)
    return parts.scheme == "https" or parts.hostname in ("localhost", "127.0.0.1")


def access_for(
    server_type: str,
    url: str,
    username: str,
    entered: dict | None = None,
    device_key: str = "",
    password: str = "",
) -> tuple[dict | None, str]:
    """What gets this login past a login page in front of the server, and the
    key a device opens it with: just entered (which has no key yet), or
    stored for the account (core/login_access.py). Never for the own
    library, which nothing stands in front of."""
    if not takes_own_internal_url(server_type) or is_own_library_url(url):
        return None, ""
    if entered is None:
        # A stored one is found by host alone, whatever the scheme. Left out
        # rather than refused: the http:// address may have no login page.
        if not may_carry_access(url):
            return None, ""
        stored = login_access.open_with_key(server_type, url, device_key) if device_key else None
        if stored:
            return stored, device_key
        opened = login_access.open_with_password(server_type, url, username, password)
        return opened or (None, "")
    access = media_gate.checked_access(entered)
    if not may_carry_access(url):
        raise LoginFailed(REASON_ACCESS_NEEDS_HTTPS, url)
    return access, ""


def build_client(
    server_type: str,
    url: str,
    credential: str,
    user_id: str = "",
    machine_identifier: str = "",
    internal_url: str = "",
    access: dict | None = None,
) -> JellyfinClient | PlexClient | SubsonicClient:
    """The client for one login. `internal_url` is where connect reaches the
    server if that is not `url`; for the server people sign in to, see
    internal_url_for(). Plex takes none: its address comes from Plex's
    own discovery, which already prefers a local connection.

    `access` is for a login page in front of `url` (core/media_gate.py); an
    internal address lies behind it and needs none."""
    server_type = server_type.lower()
    if server_type == "plex":
        return PlexClient(url, token=credential, machine_identifier=machine_identifier)
    if not takes_own_internal_url(server_type):
        access = None
    if access and not internal_url:
        internal_url = media_gate.address_for(url, access)
    if server_type == "jellyfin":
        media = JellyfinClient(
            url,
            token=credential,
            user_id=user_id,
            internal_url=internal_url,
        )
    else:
        media = SubsonicClient(url, credential=credential, internal_url=internal_url)
    media.access = access
    return media


def capture(media: MediaClient) -> dict:
    """What build_client() needs to make `media` again."""
    access = getattr(media, "access", None)
    extra = {"access": access} if access else {}
    if isinstance(media, JellyfinClient):
        return {
            "server_type": "jellyfin",
            "url": media.base_url,
            "credential": media.token,
            "user_id": media.user_id,
            **extra,
        }
    if isinstance(media, PlexClient):
        return {
            "server_type": "plex",
            "url": media.base_url,
            "credential": media.token,
            "machine_identifier": media.machine_identifier,
        }
    return {
        "server_type": "subsonic",
        "url": media.base_url,
        "credential": media._credential,
        **extra,
    }


def client_for(login: dict, internal_url: str = "") -> MediaClient:
    """The client for a login capture() took from a signed-in session."""
    return build_client(
        login["server_type"],
        login["url"],
        login["credential"],
        login.get("user_id", ""),
        login.get("machine_identifier", ""),
        internal_url=internal_url,
        access=login.get("access"),
    )


def at_login_address(media: MediaClient) -> MediaClient:
    """The client to ask who somebody is. An internal address the account
    chose may be any server, and that one could call them an admin."""
    login = capture(media)
    if media_gate.is_gate_address(media.internal_url) or media.internal_url in (
        media.base_url,
        configured_internal_url(login["server_type"]).rstrip("/"),
    ):
        return media
    return client_for(login)


def _cipher(key_id: str, secret: str) -> AESGCM:
    derived = HKDF(algorithm=hashes.SHA256(), length=32, salt=key_id.encode(), info=_INFO).derive(
        secret.encode()
    )
    return AESGCM(derived)


def seal(login: dict, key_id: str, secret: str) -> bytes:
    nonce = os.urandom(_NONCE_BYTES)
    # The key id as associated data: a sealed login moved to another row
    # does not open there.
    sealed = _cipher(key_id, secret).encrypt(nonce, json.dumps(login).encode(), key_id.encode())
    return nonce + sealed


def unseal(blob: bytes, key_id: str, secret: str) -> dict | None:
    """None for a login sealed with something else."""
    try:
        plain = _cipher(key_id, secret).decrypt(
            blob[:_NONCE_BYTES], blob[_NONCE_BYTES:], key_id.encode()
        )
    except (InvalidTag, ValueError):
        return None
    return json.loads(plain)
