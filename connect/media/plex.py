"""media/plex.py — Plex API Client

Plex authenticates an *account* via plex.tv (PIN linking), not a per-server
URL+password like Subsonic/Jellyfin — see routes/plex_auth.py, which uses
the module-level functions below to get from "nothing" to an account token,
then a list of servers that account can reach, each with its own separate
server-scoped accessToken. Only once a server + its token are picked does
PlexClient (below) come into play, the same way JellyfinClient does once
/config has a real token (see media/jellyfin.py).

Field names for the plex.tv responses below are taken from Plex's public
API docs rather than from a live account. If the sign-in flow fails
against a real one, adjust the `data[...]` accesses here first — that is
the likeliest place for the docs and the actual payload to disagree.
"""

import logging
from typing import NamedTuple
from urllib.parse import quote

import httpx

from core import redirects
from core.client_id import PLEX, stable_id

from . import http_client
from .base import Track, routes_by_id, split_artwork_id
from .login_errors import json_answer, login_failed

logger = logging.getLogger("connect.plex")

_PLEX_TV = "https://plex.tv"
_PRODUCT = "Beacon"


def client_identifier() -> str:
    """Stable id Plex requires on every request (PIN linking, resource
    listing, and later the media server itself) to know which "app" is
    asking — a changing one would register a new device each time."""
    return stable_id(PLEX)


def _headers(token: str = "") -> dict:
    """Plex defaults to XML for every response — Accept: application/json
    is required on every single call, easy to forget on a new endpoint,
    hence this one shared helper rather than repeating it inline."""
    headers = {
        "Accept": "application/json",
        "X-Plex-Client-Identifier": client_identifier(),
        "X-Plex-Product": _PRODUCT,
    }
    if token:
        headers["X-Plex-Token"] = token
    return headers


def create_pin() -> dict:
    """Starts a Plex PIN-linking login — returns {id, code}. `code` is
    shown to the user embedded in an app.plex.tv/auth link (see
    routes/plex_auth.py, which builds that URL); `id` is polled with
    check_pin() until the user approves it there."""
    response = http_client.post(
        f"{_PLEX_TV}/api/v2/pins",
        params={"strong": "true"},
        headers=_headers(),
        timeout=10,
    )
    response.raise_for_status()
    data = response.json()
    return {"id": data["id"], "code": data["code"]}


def check_pin(pin_id: int) -> str | None:
    """Polls whether the PIN from create_pin() has been approved yet —
    returns the account's authToken once it has, None while still
    pending. Approval happens entirely in the browser tab the frontend
    opened; this just reads the current state."""
    response = http_client.get(
        f"{_PLEX_TV}/api/v2/pins/{pin_id}",
        headers=_headers(),
        timeout=10,
    )
    response.raise_for_status()
    return response.json().get("authToken") or None


def get_account_username(account_token: str) -> str:
    """The Plex account's display name — not in the PIN response itself
    (see check_pin() above, whose authToken is the whole point of that
    call), so this is a separate lookup. Called once, right after PIN
    approval (see routes/plex_auth.py's plex_pin_check()), purely for
    display (SettingsView.vue's account strip, "claimed by" labels
    elsewhere) — login itself doesn't depend on it, so a failure here
    shouldn't fail the login (see the caller's own try/except)."""
    response = http_client.get(
        f"{_PLEX_TV}/api/v2/user",
        headers=_headers(account_token),
        timeout=10,
    )
    response.raise_for_status()
    data = response.json()
    return data.get("username") or data.get("title") or data.get("email") or ""


def _pick_connection(connections: list[dict]) -> dict | None:
    """Prefers a local, plain-HTTP connection — no TLS cert to validate at
    all for a raw LAN IP, sidestepping both the DNS problem and the cert
    problem _connection_url() below is about. Falls back to any local
    connection, then any connection at all (matching Plex's own resource
    ordering)."""
    local = [c for c in connections if c.get("local")]
    for group in (local, connections):
        http = next((c for c in group if c.get("protocol") == "http"), None)
        if http:
            return http
    if local:
        return local[0]
    return connections[0] if connections else None


def _connection_url(connection: dict) -> str:
    """http: builds the URL from address/port directly — a raw IP, no DNS
    lookup needed. https must use the ready-made `uri`'s hostname instead:
    confirmed live (2026-08-17) that a bare IP over HTTPS fails certificate
    validation outright ("certificate is not valid for '<ip>'"), since
    Plex's cert for a local connection is issued for its own
    `*.plex.direct` hostname (a dynamic-DNS domain resolving to the LAN
    IP, so a browser gets a valid cert on a local address), not the raw
    IP — and that hostname itself failed DNS resolution once already (see
    _pick_connection() above, which is why http is preferred whenever it's
    on offer at all)."""
    if connection.get("protocol") == "http":
        address, port = connection.get("address"), connection.get("port")
        if address and port:
            return f"http://{address}:{port}"
    return connection.get("uri", "")


def list_resources(account_token: str) -> list[dict]:
    """Returns every Plex Media Server this account can reach — each with
    its own server-scoped accessToken (distinct from the account token
    passed in), not the account token itself. Picks one reachable
    Connection per server — see _pick_connection()/_connection_url() for
    the local-plain-HTTP-first reasoning. Deliberately simple beyond that:
    an account reachable only through Plex's own relay has never been
    tested here, and guessing at how to rank those connections without one
    to try it against would only look like it had been thought through.

    /api/v2/resources, not the legacy /api/resources — confirmed live
    (2026-08-17): the legacy path answered with an empty 200 body despite
    Accept: application/json (silently falling back to Plex's older
    XML-first behavior for that endpoint specifically), while the PIN
    endpoints above — already on /api/v2/* — worked fine. Consistent v2
    usage avoids the same trap resurfacing on a future endpoint."""
    response = http_client.get(
        f"{_PLEX_TV}/api/v2/resources",
        params={"includeHttps": "1"},
        headers=_headers(account_token),
        timeout=10,
    )
    response.raise_for_status()
    if not response.text.strip():
        logger.warning(
            f"[plex-resources] Empty body from {response.url} "
            f"(status={response.status_code}) — token likely not accepted for this call"
        )
        raise ValueError("Plex returned an empty response for the account's server list")
    servers = []
    for device in response.json():
        if device.get("provides") != "server":
            continue
        connections = device.get("connections") or []
        connection = _pick_connection(connections)
        if not connection:
            continue
        servers.append(
            {
                "name": device.get("name", "Plex Server"),
                "machine_identifier": device.get("clientIdentifier", ""),
                "url": _connection_url(connection),
                "token": device.get("accessToken", ""),
                "owned": bool(device.get("owned")),
            }
        )
    return servers


def track_artist(item: dict) -> str:
    """Who performs a track. grandparentTitle is the album artist, "Various
    Artists" on a compilation; originalTitle is only there where the track's
    own artist differs."""
    return item.get("originalTitle") or item.get("grandparentTitle") or "Unknown"


class PlexLogin(NamedTuple):
    username: str
    machine_identifier: str
    owned: bool


def login_behind_server_token(account_token: str, server_token: str) -> PlexLogin | None:
    """Whose login a server token is and for which server, in plex.tv's own
    words: None unless it is really one of the tokens plex.tv hands this
    account. A client could send any account token along, and a server could
    call itself by another one's id (see routes/devices.py's
    _resolve_plex_name())."""
    for server in list_resources(account_token):
        if server["token"] and server["token"] == server_token:
            name = get_account_username(account_token)
            return PlexLogin(name, server["machine_identifier"], server["owned"])
    return None


class PlexClient:
    def __init__(
        self, url: str, token: str = "", internal_url: str = "", machine_identifier: str = ""
    ):
        self.base_url = url.rstrip("/")
        self.internal_url = (internal_url or url).rstrip("/")
        self.token = token
        # The *server's* clientIdentifier (from list_resources(), plumbed
        # through /config — see routes/devices.py) — distinct from
        # client_identifier() above, which identifies Beacon itself as an
        # app. Needed by media/plex_bridge.py's playlist writes: Plex
        # addresses playlist items via a `server://{machineIdentifier}/...`
        # URI, not a plain id.
        self.machine_identifier = machine_identifier
        # Resolved lazily and cached here by media/plex_bridge.py's
        # _music_sections(), as (section key, title) - every
        # /library/sections/{key}/... browsing call needs them, and a server
        # can hold several music sections next to films and series. One
        # PlexClient instance lives for a whole session, so this only needs
        # resolving once.
        self.music_sections: list[tuple[str, str]] | None = None
        # Further servers of this account by key (core/linked_servers.py).
        self.linked: dict = {}

    def auth_headers(self) -> dict:
        """Public accessor for media/plex_bridge.py, mirroring
        JellyfinClient.auth_headers()."""
        return _headers(self.token)

    def _get(self, path: str, **params) -> dict:
        url = f"{self.internal_url}{path}"
        response = http_client.get(url, headers=_headers(self.token), params=params, timeout=10)
        response.raise_for_status()
        return response.json() if response.content else {}

    @routes_by_id
    def get_track(self, track_id: str) -> Track:
        data = self._get(f"/library/metadata/{quote(str(track_id), safe='')}")
        items = data.get("MediaContainer", {}).get("Metadata", [])
        if not items:
            raise RuntimeError(f"Plex track {track_id} not found")
        item = items[0]
        return Track(
            id=str(item["ratingKey"]),
            title=item.get("title", "Unknown"),
            artist=track_artist(item),
            duration=int((item.get("duration") or 0) / 1000),
            # Tracks rarely carry their own art — the album's usually does.
            cover_art_id=str(item.get("parentRatingKey") or item["ratingKey"]),
            album=item.get("parentTitle", ""),
        )

    # /nearest + limit/maxDistance matches python-plexapi's own
    # Audio.sonicallySimilar() (the library every other unofficial Plex
    # client's equivalent feature is built on) — see
    # https://python-plexapi.readthedocs.io/en/latest/modules/audio.html.
    # Confirmed live against a real server (2026-08-20): the endpoint is
    # real (403, not 404), and per Plex's own support article
    # (https://support.plex.tv/articles/sonic-analysis-music/), "Sonic
    # analysis for music is a premium feature and requires an active Plex
    # Pass subscription for the Server admin account" — exactly the 403 a
    # non-Pass test account got back. The server itself having
    # musicAnalysis enabled isn't enough on its own without that
    # subscription. The success-path *response shape* was never actually
    # seen against a Pass-holding account, but there's no real reason to
    # expect it differs from the MediaContainer.Metadata[] list every other
    # Plex track-listing endpoint already confirmed uses (search, album/
    # playlist children — see media/plex_bridge.py's _map_song()) — Plex is
    # consistent about that shape everywhere else, so this reuses
    # get_track()'s own field mapping above rather than inventing a second
    # one. Worth a quick sanity check the first time this actually runs
    # against a Pass account, but not blocked on it.
    #
    # 403 specifically returns [] rather than raising — core/queue_advance.py's
    # maybe_autoplay_topup() would otherwise log a real warning on every
    # single top-up attempt for every non-Pass Plex account, forever, for a
    # permanent/expected condition rather than a transient failure worth
    # flagging. Anything else (network error, malformed response, a genuine
    # server problem) still raises, same as get_track()/get_stream_url()
    # above — that caller's own except Exception already logs those.
    @routes_by_id
    def get_similar_songs2(self, seed_id: str, count: int = 10) -> list[Track]:
        try:
            data = self._get(
                f"/library/metadata/{quote(str(seed_id), safe='')}/nearest",
                excludeFields="summary",
                limit=count,
                maxDistance=0.25,
            )
        except httpx.HTTPStatusError as e:
            if e.response.status_code == 403:
                logger.debug(
                    f"[Plex] Sonic Analysis unavailable (no Plex Pass?) for {seed_id}: {e}"
                )
                return []
            raise
        items = data.get("MediaContainer", {}).get("Metadata", [])
        return [
            Track(
                id=str(item["ratingKey"]),
                title=item.get("title", "Unknown"),
                artist=track_artist(item),
                duration=int((item.get("duration") or 0) / 1000),
                cover_art_id=str(item.get("parentRatingKey") or item["ratingKey"]),
                album=item.get("parentTitle", ""),
            )
            for item in items
        ]

    @routes_by_id
    def get_stream_url(self, track_id: str) -> str:
        # Direct play, not the universal transcode endpoint. Beacon
        # transcodes on its own side anyway when a device needs it (see
        # core/streamer.py), so asking Plex to do it too would add a second
        # conversion — and a large set of parameters that can only really
        # be got right by trying them against a live server.
        #
        # Unlike Jellyfin's fixed /Items/{id}/Download pattern, there's no
        # way to construct a Plex track's real streamable path from
        # track_id alone — it's Media[0].Part[0].key, only known after
        # fetching /library/metadata/{id}. That makes this method a real
        # network call, not the pure string builder every caller used to
        # assume (routes/stream.py, routes/waveform.py) — both now wrap
        # their call in asyncio.to_thread() so this blocks a worker thread,
        # not the whole event loop.
        data = self._get(f"/library/metadata/{quote(str(track_id), safe='')}")
        items = data.get("MediaContainer", {}).get("Metadata", [])
        if not items:
            raise RuntimeError(f"Plex track {track_id} not found")
        media_list = items[0].get("Media") or []
        parts = media_list[0].get("Part") if media_list else None
        part_key = parts[0].get("key") if parts else None
        if not part_key:
            raise RuntimeError(f"Plex track {track_id} has no playable Part")
        return f"{self.internal_url}{part_key}?X-Plex-Token={quote(self.token, safe='')}"

    def get_download_url(self, track_id: str) -> str:
        # The stream already is the media part's original file (see above).
        return self.get_stream_url(track_id)

    @routes_by_id
    def get_cover_art_url(
        self, cover_art_id: str, internal: bool = False, size: int = 300
    ) -> str | None:
        # size: accepted for parity with SubsonicClient/JellyfinClient (see
        # MediaClient.get_cover_art_url's docstring) but not otherwise used —
        # Plex always returns its one fixed thumbnail size.
        if not cover_art_id or not self.base_url:
            return None
        base = self.internal_url if internal else self.base_url
        # Plex's own artwork path carries the time the art last changed
        # (/thumb/<changed-at>); plex_bridge.py keeps it on the id (see
        # media/base.py's artwork_id) and it goes straight back into the
        # path here. An id without one still resolves — /thumb on its own is
        # a valid Plex path and answers with the current art.
        rating_key, version = split_artwork_id(str(cover_art_id))
        path = f"/library/metadata/{quote(rating_key, safe='')}/thumb"
        if version:
            path += f"/{quote(version, safe='')}"
        return f"{base}{path}?X-Plex-Token={quote(self.token, safe='')}"

    def ping(self) -> bool:
        """Verifies the server-scoped token actually authenticates against
        this specific server — /library/sections requires a valid token,
        unlike an anonymous-reachable endpoint. True, or raises LoginFailed
        saying why."""
        try:
            response = http_client.get(
                f"{self.internal_url}/library/sections",
                headers=_headers(self.token),
                timeout=10,
            )
            response.raise_for_status()
            if response.history and "MediaContainer" in json_answer(response):
                redirects.remember(response)
            return True
        except Exception as e:
            logger.warning(f"[ping] {self.internal_url}/library/sections failed: {e}")
            raise login_failed(e) from e
