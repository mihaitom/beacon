"""core/client_cert.py — the client certificate for a media server behind mTLS.

A reverse proxy in front of Navidrome, Jellyfin or Plex can require every
client to present a certificate before it lets a request through (nginx's
`ssl_verify_client`, Traefik's `clientAuth`, Caddy's `client_auth`). None
of the media servers do this themselves, so it is purely a TLS matter and
works the same for all three.

Everything connect fetches from the media server has to carry it: the
pooled httpx clients (proxy, bridges, media adapters, AirPlay) through
`ssl_context()`, and every ffmpeg that opens a track itself through
`ffmpeg_args()`. Speakers that load cover art straight from the media
server cannot present one; that stays a documented limitation.

Read once at import, like every other setting in this backend.

A login can also bring a certificate of its own, entered on the login page.
from_upload() reads what was chosen there, own_ssl_context() is for the
connections of that login alone (core/media_gate.py). The operator's comes
first.
"""

import base64
import binascii
import datetime
import logging
import os
import re
import secrets
import ssl
import tempfile

import certifi
from cryptography import x509
from cryptography.exceptions import UnsupportedAlgorithm
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.serialization import pkcs12

from media.login_errors import (
    REASON_CERTIFICATE_EXPIRED,
    REASON_CERTIFICATE_INVALID,
    REASON_CERTIFICATE_PASSWORD,
    LoginFailed,
)

logger = logging.getLogger("connect.client_cert")

CERT_FILE = os.getenv("MEDIA_SERVER_CLIENT_CERT", "").strip()
# Optional: a PEM holding both certificate and key needs only the first.
KEY_FILE = os.getenv("MEDIA_SERVER_CLIENT_KEY", "").strip()


def configured() -> bool:
    return bool(CERT_FILE)


def _trusting_context() -> ssl.SSLContext:
    return ssl.create_default_context(cafile=os.environ.get("SSL_CERT_FILE") or certifi.where())


def ssl_context() -> ssl.SSLContext | bool:
    """What to hand httpx as `verify=`: a context carrying the certificate,
    or True (httpx's own default) when none is configured.

    Trusts the same CA bundle httpx would on its own — SSL_CERT_FILE when
    set, which is also how a private CA for the proxy's server certificate
    gets in, otherwise certifi. Raises on a certificate that cannot be
    loaded; check_at_startup() is where that gets said out loud."""
    if not configured():
        return True
    ctx = _trusting_context()
    ctx.load_cert_chain(CERT_FILE, KEY_FILE or None)
    return ctx


def ffmpeg_args(url: str) -> list[str]:
    """Input options for an ffmpeg reading `url`, to go before its `-i`.

    Only for https: there is no TLS handshake to present anything in
    otherwise. ffmpeg's http protocol passes these on to the tls layer
    underneath it."""
    if not configured() or not url.lower().startswith("https://"):
        return []
    return ["-cert_file", CERT_FILE, "-key_file", KEY_FILE or CERT_FILE]


def check_at_startup() -> None:
    """Logs whether the configured certificate loads, naming the setting —
    the handshake errors every request would fail with otherwise never
    mention the file. Logged rather than raised, like a missing ffmpeg: a
    backend that does not start at all is harder to diagnose in the desktop
    app than one that says what is wrong."""
    if not configured():
        return
    try:
        ssl_context()
    except (OSError, ssl.SSLError) as e:
        logger.error(
            f"❌ MEDIA_SERVER_CLIENT_CERT/MEDIA_SERVER_CLIENT_KEY could not be loaded: {e}"
        )
        return
    logger.info(f"✅ Presenting client certificate {CERT_FILE} to the media server")


# ── a login's own certificate ────────────────────────────────────────────────

_MAX_FILES = 5
_MAX_FILE_BYTES = 256 * 1024
_PEM_KEY = re.compile(rb"-----BEGIN ([A-Z ]*PRIVATE KEY)-----.+?-----END \1-----", re.DOTALL)


def _pem_key(block: bytes, password: bytes | None):
    try:
        return serialization.load_pem_private_key(block, None)
    except TypeError:
        pass  # Encrypted.
    if not password:
        raise LoginFailed(REASON_CERTIFICATE_PASSWORD, "the key is encrypted")
    try:
        return serialization.load_pem_private_key(block, password)
    except ValueError as e:
        raise LoginFailed(REASON_CERTIFICATE_PASSWORD, str(e)) from e


def _read_file(data: bytes, password: bytes | None) -> tuple[list, list]:
    """The private keys and certificates in one file."""
    if b"-----BEGIN " in data:
        keys = [_pem_key(match.group(0), password) for match in _PEM_KEY.finditer(data)]
        has_certs = b"-----BEGIN CERTIFICATE-----" in data
        return keys, x509.load_pem_x509_certificates(data) if has_certs else []
    try:
        return [], [x509.load_der_x509_certificate(data)]
    except ValueError:
        pass
    # An empty password and none at all are two different things in there.
    for attempt in (password,) if password else (None, b""):
        try:
            bundle = pkcs12.load_pkcs12(data, attempt)
        except ValueError:
            continue
        certs = [bundle.cert, *bundle.additional_certs]
        return [bundle.key] if bundle.key else [], [c.certificate for c in certs if c]
    # What a wrong password looks like, and a file that is none of these too.
    looks_like_one = data[:1] == b"\x30"
    raise LoginFailed(
        REASON_CERTIFICATE_PASSWORD if looks_like_one else REASON_CERTIFICATE_INVALID, "PKCS#12"
    )


def _public(key) -> bytes:
    return key.public_bytes(
        serialization.Encoding.DER, serialization.PublicFormat.SubjectPublicKeyInfo
    )


def from_upload(upload: object) -> str:
    """The certificate, its chain and its key as one PEM, from the files chosen
    on the login page: a .p12/.pfx, or PEM files in any order. Raises
    LoginFailed for anything a server could not be shown."""

    def refuse(detail: str) -> LoginFailed:
        return LoginFailed(REASON_CERTIFICATE_INVALID, detail)

    files = upload.get("files") if isinstance(upload, dict) else None
    if not isinstance(files, list) or not 0 < len(files) <= _MAX_FILES:
        raise refuse("files")
    password = str(upload.get("password") or "").encode() or None
    keys, certs = [], []
    for encoded in files:
        try:
            data = base64.b64decode(encoded, validate=True)
            if len(data) > _MAX_FILE_BYTES:
                raise refuse("too large")
            more_keys, more_certs = _read_file(data, password)
        except (binascii.Error, TypeError, ValueError, UnsupportedAlgorithm) as e:
            raise refuse(str(e)) from e
        keys += more_keys
        certs += more_certs
    for key in keys:
        own = next((c for c in certs if _public(c.public_key()) == _public(key.public_key())), None)
        if own is not None:
            break
    else:
        raise refuse("no certificate with its key")
    if own.not_valid_after_utc < datetime.datetime.now(datetime.UTC):
        raise LoginFailed(REASON_CERTIFICATE_EXPIRED, str(own.not_valid_after_utc))
    chain = [own, *(c for c in certs if c != own)]
    pem = b"".join(c.public_bytes(serialization.Encoding.PEM) for c in chain)
    pem += key.private_bytes(
        serialization.Encoding.PEM,
        serialization.PrivateFormat.PKCS8,
        serialization.NoEncryption(),
    )
    try:
        own_ssl_context(pem.decode())
    except (ssl.SSLError, ValueError) as e:
        raise refuse(str(e)) from e
    return pem.decode()


def own_ssl_context(pem: str) -> ssl.SSLContext | bool:
    """For the connections of the login that brought `pem`. Python only loads
    a certificate from a file, so the key goes there encrypted, with a
    password that never leaves this function."""
    if configured():
        return ssl_context()
    data = pem.encode()
    match = _PEM_KEY.search(data)
    if match is None:
        raise ValueError("no key")
    password = secrets.token_hex(32).encode()
    key = serialization.load_pem_private_key(match.group(0), None).private_bytes(
        serialization.Encoding.PEM,
        serialization.PrivateFormat.PKCS8,
        serialization.BestAvailableEncryption(password),
    )
    ctx = _trusting_context()
    with tempfile.TemporaryDirectory(prefix="beacon-cert-") as folder:
        path = os.path.join(folder, "client.pem")
        with open(path, "wb") as f:
            f.write(data[: match.start()] + key)
        ctx.load_cert_chain(path, password=password)
    return ctx
