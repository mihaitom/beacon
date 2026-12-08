"""core/media_gate.py - the way to a media server behind a login page, or
behind a proxy that asks for a certificate.

Authentik, Authelia or Cloudflare Access in front of a media server let a
program in with an app password or a service token, others want a client
certificate (see docs/plans/login-connection-options.md). Only this module
knows it. For a login that has one, connect opens a gate to itself,

    http://127.0.0.1:<port>/media-gate/<secret>/...

which passes every request on to the media server with the access added.
The media client gets that as its internal address, so the proxy, the
bridges and every ffmpeg go through it without knowing about it.

One gate per server and access, each with its own connections and its own
session at the login page: nobody's request can travel on somebody else's.
The access goes to that one origin only. These products answer with
redirects to a login page elsewhere, and none of those is followed.

Speakers load covers themselves and cannot be given the gate, which opens
the whole server. cover_for_device() hands them an address for one picture.
"""

import asyncio
import base64
import hashlib
import hmac
import json
import logging
import os
import re
import secrets
import ssl
import time
from collections import OrderedDict
from http.cookiejar import CookieJar, DefaultCookiePolicy
from urllib.parse import urljoin, urlsplit

import httpx

from core import client_cert
from core.local_address import for_device, get_local_ip
from media.login_errors import (
    REASON_ACCESS_INVALID,
    REASON_ACCESS_REJECTED,
    REASON_CERTIFICATE_REJECTED,
    REASON_CERTIFICATE_REQUIRED,
    REASON_LOGIN_PAGE,
    REASON_RATE_LIMITED,
    REASON_UNREACHABLE,
    LoginFailed,
    classify_login_error,
)

logger = logging.getLogger("connect.media_gate")

GATE_PATH = "/media-gate"
COVER_PATH = "/media-cover"
#: Says why the gate itself answered instead of the media server.
REASON_HEADER = "x-beacon-gate-reason"

_PORT = int(os.getenv("PORT", "7071"))
_LIMITS = httpx.Limits(max_connections=100, max_keepalive_connections=50, keepalive_expiry=120.0)
_TIMEOUT = httpx.Timeout(60.0, connect=10.0)

_HOP_BY_HOP = {
    "connection",
    "keep-alive",
    "proxy-authenticate",
    "proxy-authorization",
    "proxy-connection",
    "te",
    "trailer",
    "transfer-encoding",
    "upgrade",
}
_SKIP_REQUEST = _HOP_BY_HOP | {"host", "content-length", "cookie"}
# date: uvicorn writes its own.
_SKIP_RESPONSE = _HOP_BY_HOP | {"set-cookie", "location", "date", REASON_HEADER}
# Navidrome's player id, the one cookie that is the media server's business.
_PLAYER_COOKIE_PREFIX = "nd-player-"

# Not for a user to set: what makes up the request itself, and what the
# proxy tells the server about who is asking.
_RESERVED_HEADERS = (_HOP_BY_HOP - {"proxy-authorization"}) | {
    "accept-encoding",
    "content-length",
    "content-type",
    "cookie",
    "forwarded",
    "host",
    "if-range",
    "range",
    "set-cookie",
    "x-nd-authorization",
    "x-real-ip",
}
_RESERVED_PREFIXES = ("remote-", "x-authentik-", "x-forwarded-", "x-auth-request-", "x-beacon-")
_HEADER_NAME = re.compile(r"[A-Za-z0-9!#$%&'*+.^_`|~-]{1,100}")
_HEADER_VALUE = re.compile(r"[\x21-\x7e]([\x20-\x7e]*[\x21-\x7e])?")
_MAX_HEADERS = 10
_MAX_VALUE = 8192

# How long a refused access is not tried again: a wrong app password must
# not become a series of failed logins that locks the account.
_REFUSED_SECONDS = 30.0
# Authentik lets a known app password through for 60 seconds without signing
# the new session in (measured, see the plan).
_BUSY_RETRY_SECONDS = 5.0
# Login pages that start on the server's own host and redirect from there.
_LOGIN_PATHS = ("/outpost.goauthentik.io/", "/cdn-cgi/access/")

# How long to wait for a server's word on the certificate. One that accepted it
# says nothing.
_VERDICT_SECONDS = 2.0

_MAX_GATES = 200
_MAX_COVERS = 5000


def checked_access(access: dict) -> dict:
    """`access` as it is stored: a user name with an app password, headers or
    neither, and a certificate with any of them. Raises LoginFailed for
    anything else."""
    upload = access.get("certificate")
    if access.get("kind") == "certificate" or upload:
        certificate = {"certificate": client_cert.from_upload(upload)}
        if access.get("kind") == "certificate":
            return {"kind": "certificate", **certificate}
        return {**_checked_login(access), **certificate}
    return _checked_login(access)


def _checked_login(access: dict) -> dict:

    def refuse(detail: str) -> LoginFailed:
        return LoginFailed(REASON_ACCESS_INVALID, detail)

    if access.get("kind") == "basic":
        username, password = access.get("username"), access.get("password")
        if not isinstance(username, str) or not isinstance(password, str):
            raise refuse("user name and app password")
        username = username.strip()
        if not username or not password or ":" in username:
            raise refuse("user name and app password")
        if len(username) + len(password) > _MAX_VALUE:
            raise refuse("too long")
        return {"kind": "basic", "username": username, "password": password}
    if access.get("kind") == "headers" and isinstance(access.get("headers"), dict):
        headers = {}
        for name, value in access["headers"].items():
            lower = str(name).strip().lower()
            if not _HEADER_NAME.fullmatch(lower):
                raise refuse("header name")
            if lower in _RESERVED_HEADERS or lower.startswith(_RESERVED_PREFIXES):
                raise refuse(f"reserved header {lower}")
            value = value.strip() if isinstance(value, str) else ""
            if len(value) > _MAX_VALUE or not _HEADER_VALUE.fullmatch(value):
                raise refuse(f"value of {lower}")
            headers[lower] = value
        if not headers or len(headers) > _MAX_HEADERS:
            raise refuse("headers")
        return {"kind": "headers", "headers": headers}
    raise refuse("kind")


def _cookies_set_by(response: httpx.Response) -> dict[str, str]:
    """Name and value only. Where else the cookie would be valid does not
    matter: it goes back to this gate's origin and nowhere else."""
    cookies = {}
    for line in response.headers.get_list("set-cookie"):
        name, separator, value = line.split(";", 1)[0].partition("=")
        if separator and name.strip():
            cookies[name.strip()] = value.strip()
    return cookies


class Gate:
    def __init__(self, origin: str, access: dict, key: str = ""):
        self.origin = origin
        self.key = key
        self.secret = secrets.token_urlsafe(32)
        self._host = urlsplit(origin).hostname
        self._headers: dict[str, str] = {}
        self._basic = ""
        if access["kind"] == "basic":
            pair = f"{access['username']}:{access['password']}".encode()
            self._basic = "Basic " + base64.b64encode(pair).decode()
        elif access["kind"] == "headers":
            self._headers = access["headers"]
        self._certificate: str = access.get("certificate", "")
        # The session at the login page. Jellyfin needs the Authorization
        # header for itself, so there the cookie alone has to do.
        self._cookies: dict[str, str] = {}
        self._signed_in = 0
        self._tried = False
        self._lock: asyncio.Lock | None = None
        self._refused_until = 0.0
        self._busy_until = 0.0
        self._client: httpx.AsyncClient | None = None
        self._ssl: ssl.SSLContext | None = None
        self._answered = False

    @property
    def address(self) -> str:
        return f"http://127.0.0.1:{_PORT}{GATE_PATH}/{self.secret}"

    def _get_client(self) -> httpx.AsyncClient:
        if self._client is None:
            verify = (
                client_cert.own_ssl_context(self._certificate)
                if self._certificate
                else client_cert.ssl_context()
            )
            self._ssl = verify if isinstance(verify, ssl.SSLContext) else None
            self._client = httpx.AsyncClient(
                follow_redirects=False,
                timeout=_TIMEOUT,
                limits=_LIMITS,
                verify=verify,
                cookies=CookieJar(DefaultCookiePolicy(allowed_domains=[])),
            )
        return self._client

    async def aclose(self) -> None:
        client, self._client = self._client, None
        if client is not None:
            await client.aclose()

    def _is_login_page(self, response: httpx.Response) -> bool:
        if response.has_redirect_location:
            # Any other host counts: a login page can be anywhere. A server
            # handing its files out from somewhere else (a CDN) would be taken
            # for one too; none of those Beacon speaks to does that.
            target = urlsplit(urljoin(str(response.request.url), response.headers["location"]))
            return target.hostname != self._host or target.path.startswith(_LOGIN_PATHS)
        # Authelia's answer to a wrong password. No media server asks for Basic.
        challenge = response.headers.get("www-authenticate", "").lower()
        if response.status_code == 401 and challenge.startswith("basic"):
            return True
        # Nothing Beacon asks a media server for is a web page.
        html = response.headers.get("content-type", "").lower().startswith("text/html")
        return html and response.status_code in (200, 401, 403)

    async def _refuses_certificate(self, error: Exception) -> bool:
        """Whether `error` is about the client certificate. With TLS 1.3 the
        server says so after the handshake and hangs up. A request written in
        that moment fails with a broken pipe that names no reason, so a
        connection that only listens asks again."""
        if classify_login_error(error) == REASON_CERTIFICATE_REQUIRED:
            return True
        lost = isinstance(error, (httpx.ReadError, httpx.WriteError, httpx.RemoteProtocolError))
        if not lost or self._answered or self._ssl is None:
            return False
        writer = None
        try:
            async with asyncio.timeout(_VERDICT_SECONDS):
                reader, writer = await asyncio.open_connection(
                    self._host, urlsplit(self.origin).port or 443, ssl=self._ssl
                )
                await reader.read(1)
        except (OSError, TimeoutError) as e:
            return classify_login_error(e) == REASON_CERTIFICATE_REQUIRED
        finally:
            if writer is not None:
                writer.close()
        return False

    async def _send(
        self, method: str, target: str, headers: list[tuple[str, str]], body: bytes, cookies: dict
    ) -> httpx.Response:
        if cookies:
            headers = [*headers, ("cookie", "; ".join(f"{k}={v}" for k, v in cookies.items()))]
        client = self._get_client()
        request = client.build_request(
            method, self.origin + target, headers=headers, content=body or None
        )
        try:
            response = await client.send(request, stream=True)
        except (httpx.TransportError, ssl.SSLError) as e:
            if await self._refuses_certificate(e):
                shown = self._certificate or client_cert.configured()
                reason = REASON_CERTIFICATE_REJECTED if shown else REASON_CERTIFICATE_REQUIRED
                raise LoginFailed(reason, str(e)) from e
            raise
        self._answered = True
        html = response.headers.get("content-type", "").lower().startswith("text/html")
        if self._certificate and response.status_code == 400 and html:
            # nginx's way of saying it. No media server answers with a page.
            await response.aclose()
            raise LoginFailed(REASON_CERTIFICATE_REJECTED, self._host or "")
        return response

    async def _probe(self, target: str, cookies: dict, basic: bool) -> tuple[bool, dict]:
        """Whether the login page lets this through, and the cookies it set."""
        headers = [("accept", "*/*")]
        if basic:
            headers.append(("authorization", self._basic))
        response = await self._send("GET", target, headers, b"", cookies)
        try:
            return not self._is_login_page(response), _cookies_set_by(response)
        finally:
            await response.aclose()

    async def _sign_in(self, target: str, seen: int, first: bool = False) -> None:
        """Opens a session at the login page. `seen` is the session the
        caller was turned away with: several requests run into an expired
        one together, and one of them renews it for all.

        The cookie comes with the redirect to the login page, and signing in
        with it makes its session valid. A reverse proxy asking the login
        page (Traefik's forwardAuth) does not pass on the cookie of a
        successful check, so it cannot be had in one step."""
        if self._lock is None:
            self._lock = asyncio.Lock()
        async with self._lock:
            now = time.monotonic()
            if self._signed_in != seen or now < self._refused_until or now < self._busy_until:
                return
            if first and self._tried:
                return
            path = target.split("?", 1)[0]
            open_already, cookies = await self._probe(path, {}, basic=False)
            self._tried = True
            if open_already:
                return
            accepted, more = await self._probe(path, cookies, basic=True)
            if not accepted:
                self._refused_until = time.monotonic() + _REFUSED_SECONDS
                logger.warning(f"[media-gate] {self._host} does not accept the access")
                return
            # From here on the app password itself, where the server leaves
            # the header free, until there is a session again.
            self._cookies = {}
            cookies |= more
            if not cookies:
                return
            by_cookie, _ = await self._probe(path, cookies, basic=False)
            if not by_cookie:
                self._busy_until = time.monotonic() + _BUSY_RETRY_SECONDS
                return
            self._cookies = cookies
            self._signed_in += 1
            logger.info(f"[media-gate] Signed in at the login page of {self._host}")

    def _refusal(self, needs_session: bool) -> LoginFailed | None:
        now = time.monotonic()
        if now < self._refused_until:
            return LoginFailed(REASON_ACCESS_REJECTED, self._host or "")
        if needs_session and now < self._busy_until:
            return LoginFailed(REASON_RATE_LIMITED, "the login page signs nobody in right now")
        return None

    async def request(
        self, method: str, target: str, headers: list[tuple[str, str]], body: bytes = b""
    ) -> httpx.Response:
        """The media server's answer, unread; the caller closes it. Raises
        LoginFailed if the login page answered instead."""
        passed = [(k, v) for k, v in headers if k.lower() not in _SKIP_REQUEST]
        own_login = any(k.lower() == "authorization" for k, _ in passed)
        player = {}
        for name, value in headers:
            if name.lower() == "cookie":
                for part in value.split(";"):
                    key, _, content = part.strip().partition("=")
                    if key.startswith(_PLAYER_COOKIE_PREFIX):
                        player[key] = content
        for name, value in self._headers.items():
            if name == "authorization" and own_login:
                continue
            passed = [(k, v) for k, v in passed if k.lower() != name]
            passed.append((name, value))
        if not any(k.lower() == "accept-encoding" for k, _ in passed):
            # ffmpeg asks for none and could not read what httpx would add.
            passed.append(("accept-encoding", "identity"))

        # Before the first request, not after it: an app password used
        # without a session keeps Authentik from opening one for a minute.
        if self._basic and not self._tried:
            await self._sign_in(target, self._signed_in, first=True)
        for attempt in (1, 2):
            refusal = self._refusal(needs_session=own_login and not self._cookies)
            if refusal:
                raise refusal
            seen = self._signed_in
            # Not both: the app password next to a session that has just run
            # out would get in by itself and keep the next one from opening.
            by_password = self._basic and not own_login and not self._cookies
            sent = [*passed, ("authorization", self._basic)] if by_password else passed
            response = await self._send(method, target, sent, body, {**player, **self._cookies})
            if not self._is_login_page(response):
                return response
            await response.aclose()
            # The media server never saw the request, so it can be repeated.
            if attempt == 2 or not self._basic:
                break
            await self._sign_in(target, seen)
        has_login = self._basic or self._headers
        raise self._refusal(needs_session=own_login) or LoginFailed(
            REASON_ACCESS_REJECTED if has_login else REASON_LOGIN_PAGE, self._host or ""
        )

    def response_headers(self, response: httpx.Response) -> list[tuple[str, str]]:
        """What the caller gets to see: not the login page's cookies, and a
        redirect within the server as one within the gate."""
        headers = [
            (k, v) for k, v in response.headers.multi_items() if k.lower() not in _SKIP_RESPONSE
        ]
        headers += [
            ("set-cookie", line)
            for line in response.headers.get_list("set-cookie")
            if line.startswith(_PLAYER_COOKIE_PREFIX)
        ]
        if response.has_redirect_location:
            target = urljoin(str(response.request.url), response.headers["location"])
            # A redirect to another port or scheme of the same host stays
            # what it is, and is followed without the access.
            if origin_of(target) == self.origin:
                target = self.address + target[len(_origin_text(target)) :]
            headers.append(("location", target))
        return headers


class LinkedGate(Gate):
    """The way to a linked server (core/linked_servers.py), which is not the
    one the installation was set up for: it gets nothing of the operator's,
    no request leaves its origin, and a slow or dead one costs nobody else."""

    _LIMITS = httpx.Limits(max_connections=24, max_keepalive_connections=12, keepalive_expiry=120.0)
    _TIMEOUT = httpx.Timeout(60.0, connect=5.0, pool=15.0)
    _FAILURES_ALLOWED = 3
    _PAUSE_SECONDS = 30.0

    def __init__(self, origin: str, access: dict, key: str = ""):
        super().__init__(origin, access, key)
        self._failures = 0
        self._paused_until = 0.0

    def _get_client(self) -> httpx.AsyncClient:
        if self._client is None:
            own = client_cert.own_ssl_context(self._certificate) if self._certificate else None
            self._ssl = own
            self._client = httpx.AsyncClient(
                follow_redirects=False,
                timeout=self._TIMEOUT,
                limits=self._LIMITS,
                verify=own or True,
                cookies=CookieJar(DefaultCookiePolicy(allowed_domains=[])),
            )
        return self._client

    def _is_login_page(self, response: httpx.Response) -> bool:
        if response.has_redirect_location:
            target = urljoin(str(response.request.url), response.headers["location"])
            # Port and scheme included: whoever follows it sends the login.
            if origin_of(target) != self.origin:
                return True
        return super()._is_login_page(response)

    async def request(
        self, method: str, target: str, headers: list[tuple[str, str]], body: bytes = b""
    ) -> httpx.Response:
        if time.monotonic() < self._paused_until:
            raise LoginFailed(REASON_UNREACHABLE, f"{self._host}, not asked again yet")
        try:
            response = await super().request(method, target, headers, body)
        except httpx.PoolTimeout:
            # Our own limit, which says nothing about the server.
            raise
        except httpx.TransportError:
            self._failures += 1
            if self._failures >= self._FAILURES_ALLOWED:
                self._paused_until = time.monotonic() + self._PAUSE_SECONDS
            raise
        self._failures = 0
        return response


def _origin_text(url: str) -> str:
    parts = urlsplit(url)
    return f"{parts.scheme}://{parts.netloc}"


def origin_of(url: str) -> str:
    """Scheme, host and port, spelled one way."""
    parts = urlsplit(url)
    host = (parts.hostname or "").lower()
    if ":" in host:
        host = f"[{host}]"
    default = {"http": 80, "https": 443}.get(parts.scheme)
    port = parts.port
    return f"{parts.scheme}://{host}" + (f":{port}" if port and port != default else "")


def linked_access(access: dict | None) -> dict:
    """What makes gate_for() open a LinkedGate, with or without a login page
    or a certificate on the way."""
    return {**(access or {"kind": "none"}), "linked": True}


# By server and access, so that a reload finds its gate again instead of
# signing in anew. The least recently used one comes first.
_gates: OrderedDict[str, Gate] = OrderedDict()
_by_secret: dict[str, Gate] = {}
# Dropped, with connections still to be closed on the event loop.
_dropped: list[Gate] = []


def gate_for(url: str, access: dict) -> Gate:
    origin = origin_of(url)
    raw = json.dumps([origin, access], sort_keys=True)
    key = hashlib.sha256(raw.encode()).hexdigest()
    gate = _gates.get(key)
    if gate is None:
        kind = LinkedGate if access.get("linked") else Gate
        gate = _gates[key] = kind(origin, access, key)
        _by_secret[gate.secret] = gate
        while len(_gates) > _MAX_GATES:
            _, oldest = _gates.popitem(last=False)
            _by_secret.pop(oldest.secret, None)
            _dropped.append(oldest)
    _gates.move_to_end(key)
    return gate


def address_for(url: str, access: dict) -> str:
    """The internal address that leads to `url` with `access`."""
    path = urlsplit(url).path.rstrip("/")
    return gate_for(url, access).address + path


async def enter(secret: str) -> Gate | None:
    """The gate for a request that came to its address."""
    while _dropped:
        await _dropped.pop().aclose()
    gate = _by_secret.get(secret)
    if gate is not None:
        _gates.move_to_end(gate.key)
    return gate


def is_gate_address(url: str) -> bool:
    return url.startswith(f"http://127.0.0.1:{_PORT}{GATE_PATH}/")


def source_address(media) -> str:
    """Where the media server's data comes from, as a key that outlives a
    restart: a gate leads to the address signed in with."""
    internal = getattr(media, "internal_url", "")
    if isinstance(internal, str) and is_gate_address(internal):
        return media.base_url
    return internal


def through_gate(url: str, media) -> str:
    """`url` by way of the gate if it is on the media server's own origin and
    the login has an access: an artist picture the server links to."""
    access = getattr(media, "access", None)
    if not access or origin_of(url) != origin_of(media.base_url):
        return url
    return gate_for(media.base_url, access).address + url[len(_origin_text(url)) :]


def behind_gate(url: str) -> str:
    """The media server's own address for one through a gate, undoing
    through_gate(): a redirect within the server comes back as the latter."""
    if not is_gate_address(url):
        return url
    secret = urlsplit(url).path[len(GATE_PATH) + 1 :].partition("/")[0]
    gate = _by_secret.get(secret)
    return gate.origin + url[len(gate.address) :] if gate else url


# ── covers for speakers ──────────────────────────────────────────────────────

_cover_key = secrets.token_bytes(32)
_covers: OrderedDict[str, tuple[Gate, str]] = OrderedDict()


def cover_for_device(url: str | None, device_host: str | None) -> str | None:
    """`url` as the speaker at `device_host` can load it. Behind a gate that
    is an address for this one picture on connect's own port, the same every
    time so the speaker's cache works; anything else stays as it is."""
    if not url or not is_gate_address(url):
        return url
    prefix = f"http://127.0.0.1:{_PORT}{GATE_PATH}/"
    secret, _, rest = url[len(prefix) :].partition("/")
    gate = _by_secret.get(secret)
    if gate is None:
        return None
    token = hmac.new(_cover_key, url.encode(), hashlib.sha256).hexdigest()[:40]
    _covers[token] = (gate, f"/{rest}")
    _covers.move_to_end(token)
    while len(_covers) > _MAX_COVERS:
        _covers.popitem(last=False)
    return for_device(f"http://{get_local_ip()}:{_PORT}{COVER_PATH}/{token}", device_host)


def cover_by_token(token: str) -> tuple[Gate, str] | None:
    return _covers.get(token)


async def close() -> None:
    gates = [*_gates.values(), *_dropped]
    _gates.clear()
    _dropped.clear()
    _by_secret.clear()
    _covers.clear()
    for gate in gates:
        await gate.aclose()
