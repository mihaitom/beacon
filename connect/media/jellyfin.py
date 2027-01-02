"""media/jellyfin.py — Jellyfin API Client

Uses the simple `/Items/{id}/Download` endpoint for streaming (raw file, no
transcoding) — robust for FFmpeg re-streaming to Sonos / AirPlay / Chromecast.
"""

import logging
from urllib.parse import quote, urlencode

from core import redirects
from core.client_id import JELLYFIN, stable_id
from lyrics.shared import CONNECT_VERSION

from . import http_client
from .base import ReplayGain, Track, routes_by_id, split_artwork_id
from .login_errors import json_answer, login_failed

logger = logging.getLogger("connect.jellyfin")

# Jellyfin reports RunTimeTicks in units of 100 ns.
TICKS_PER_SECOND = 10_000_000


def _client_auth_header(device: str = "") -> dict:
    """For what comes before there is a token. `device` is the login's own
    (core/client_id.py's jellyfin_login_device()). Without one it is the
    install's: Jellyfin registers a new session per unique DeviceId, so a
    changing one piles up phantom "Beacon" sessions in its dashboard (and in
    anything mirroring them, like Home Assistant)."""
    return {
        "Authorization": (
            'MediaBrowser Client="Beacon", Device="Beacon", '
            f'DeviceId="{device or stable_id(JELLYFIN)}", Version="{CONNECT_VERSION}"'
        )
    }


def authenticate_by_name(url: str, username: str, password: str, device: str = "") -> dict:
    """Exchanges a Jellyfin username/password for an AccessToken + user id via
    POST /Users/AuthenticateByName. The frontend never talks to Jellyfin
    directly (see routes/jellyfin_auth.py) — this is the one place a raw
    password briefly exists server-side, mirroring how Subsonic's own
    salt+md5 hashing keeps a raw password from ever leaving the client for
    that server type. Raises httpx.HTTPStatusError on rejected credentials
    (4xx) — callers turn that into a clean 401."""
    base = url.rstrip("/")
    response = http_client.post(
        f"{base}/Users/AuthenticateByName",
        json={"Username": username, "Pw": password},
        headers=_client_auth_header(device),
        timeout=10,
    )
    response.raise_for_status()
    data = json_answer(response)
    return {"token": data["AccessToken"], "user_id": data["User"]["Id"]}


def initiate_quick_connect(url: str, device: str = "") -> dict:
    """Starts a Jellyfin Quick Connect flow: returns a short `code` the user
    enters on another already-authenticated device/app (or Jellyfin's own
    web UI, under their account's Quick Connect settings) to authorize this
    login, and a `secret` used to poll for completion (see
    check_quick_connect_authenticated()) and to exchange for a real token
    once authorized (see authenticate_with_quick_connect()). Raises
    httpx.HTTPStatusError if Quick Connect isn't enabled on this server —
    routes/jellyfin_auth.py turns that into a clean error for the login
    screen rather than a generic 500. The token belongs to the `device` named
    here, whatever the later calls say."""
    base = url.rstrip("/")
    response = http_client.post(
        f"{base}/QuickConnect/Initiate",
        headers=_client_auth_header(device),
        timeout=10,
    )
    response.raise_for_status()
    data = json_answer(response)
    return {"secret": data["Secret"], "code": data["Code"]}


def check_quick_connect_authenticated(url: str, secret: str) -> bool:
    """Polls whether the user has approved the Quick Connect request yet
    (see initiate_quick_connect()) — approval itself happens entirely on
    another device; this just reads the current state."""
    base = url.rstrip("/")
    response = http_client.get(
        f"{base}/QuickConnect/Connect",
        params={"secret": secret},
        headers=_client_auth_header(),
        timeout=10,
    )
    response.raise_for_status()
    return bool(json_answer(response).get("Authenticated"))


def authenticate_with_quick_connect(url: str, secret: str) -> dict:
    """Exchanges an approved Quick Connect secret for a real AccessToken +
    user id, the same way authenticate_by_name() does for a password — only
    meaningful after check_quick_connect_authenticated() has returned True
    (Jellyfin itself still rejects it otherwise). Also returns the
    username, unlike authenticate_by_name() (where the frontend already
    has it from the login form) — Quick Connect never collects one
    directly, so this is the only place to get it from."""
    base = url.rstrip("/")
    response = http_client.post(
        f"{base}/Users/AuthenticateWithQuickConnect",
        json={"Secret": secret},
        headers=_client_auth_header(),
        timeout=10,
    )
    response.raise_for_status()
    data = json_answer(response)
    return {
        "token": data["AccessToken"],
        "user_id": data["User"]["Id"],
        "username": data["User"].get("Name", ""),
    }


def replay_gain_of(item: dict) -> dict | None:
    """Jellyfin exposes loudness-normalization data directly on the item
    (NormalizationGain/AlbumNormalizationGain, dB — populated from the
    file's own embedded ReplayGain tags when present) rather than nesting it
    the way OpenSubsonic's `replayGain` object does — reshaped into that
    same {trackGain, albumGain} shape here, which is what the frontend reads
    from the bridge and connect's own Track.replay_gain is built from. LUFS
    is Jellyfin's own loudness-scan fallback for files with no embedded
    ReplayGain tag, converted to a dB gain against ReplayGain's -18 LUFS
    reference target."""
    track_gain = item.get("NormalizationGain")
    if track_gain is None and item.get("LUFS") is not None:
        track_gain = -18 - item["LUFS"]
    album_gain = item.get("AlbumNormalizationGain")
    if track_gain is None and album_gain is None:
        return None
    gain: dict = {}
    if track_gain is not None:
        gain["trackGain"] = track_gain
    if album_gain is not None:
        gain["albumGain"] = album_gain
    return gain


class JellyfinClient:
    def __init__(
        self,
        url: str,
        token: str = "",
        user_id: str = "",
        internal_url: str = "",
    ):
        self.base_url = url.rstrip("/")
        self.internal_url = (internal_url or url).rstrip("/")
        self.token = token
        self.user_id = user_id
        # The user's music libraries as {"id", "name"}, filled by
        # media/jellyfin_bridge.py on the first musicFolderId it has to check
        # and kept for the session instead of a lookup per scoped call.
        self.music_folders: list[dict] | None = None
        # What gets past a login page in front of the server, if this login
        # has one (core/media_gate.py).
        self.access: dict | None = None
        # Further servers of this account by key (core/linked_servers.py).
        self.linked: dict = {}

    def _auth_header(self) -> dict:
        if not self.token:
            return {}
        # The token travels in the same MediaBrowser Authorization header the
        # login calls above use, not in X-Emby-Token: Jellyfin 12 dropped the
        # inherited Emby auth surface, and that header (like the `api_key`
        # query parameter) now answers 401 on every route. Jellyfin 10.x has
        # always accepted this form too, so there is one header for both.
        # No DeviceId: Jellyfin takes the one the token was given out for.
        return {
            "Authorization": (
                'MediaBrowser Client="Beacon", Device="Beacon", '
                f'Version="{CONNECT_VERSION}", '
                f'Token="{self.token}"'
            )
        }

    def auth_headers(self) -> dict:
        """Public accessor for media/jellyfin_bridge.py, which calls several
        Jellyfin endpoints this class itself has no method for."""
        return self._auth_header()

    def _get(self, path: str, **params) -> dict:
        url = f"{self.internal_url}{path}"
        response = http_client.get(url, headers=self._auth_header(), params=params, timeout=10)
        response.raise_for_status()
        return json_answer(response)

    @routes_by_id
    def get_track(self, track_id: str) -> Track:
        if not self.user_id:
            raise RuntimeError("Jellyfin user_id missing — re-send /config")
        # /Items/{id}?userId=, not /Users/{id}/Items/{id}: Jellyfin 10.9
        # marked the user-scoped form obsolete and 12 removed it. quote() on
        # the id for the same reason get_stream_url() below does it.
        item = self._get(f"/Items/{quote(track_id, safe='')}", userId=self.user_id)
        artists = item.get("Artists") or []
        return Track(
            id=item["Id"],
            title=item.get("Name", "Unknown"),
            artist=", ".join(artists) if artists else item.get("AlbumArtist", "Unknown"),
            duration=int((item.get("RunTimeTicks") or 0) / TICKS_PER_SECOND),
            # For Jellyfin the cover art id IS the item id (Primary image endpoint).
            cover_art_id=item["Id"],
            album=item.get("Album", ""),
            replay_gain=ReplayGain.from_opensubsonic(replay_gain_of(item)),
        )

    # See SubsonicClient.get_similar_songs2's identical comment on why this
    # isn't declared on the MediaClient Protocol. Reimplements InstantMix
    # directly (rather than reusing media/jellyfin_bridge.py's own
    # get_similar_songs2(), which does the exact same request) for the same
    # reason get_track() above duplicates jellyfin_bridge.get_song() rather
    # than calling it: the bridge's handlers are async and shaped for the
    # getSimilarSongs2.view proxy surface specifically (routes/proxy.py),
    # while this needs a synchronous call connect's own internal code
    # (routes/stream.py's Autoplay fallback) can make directly.
    @routes_by_id
    def get_similar_songs2(self, seed_id: str, count: int = 10) -> list[Track]:
        if not self.user_id:
            raise RuntimeError("Jellyfin user_id missing — re-send /config")
        data = self._get(
            f"/Items/{quote(seed_id, safe='')}/InstantMix", userId=self.user_id, Limit=count
        )
        tracks = []
        for item in data.get("Items", []):
            artists = item.get("Artists") or []
            tracks.append(
                Track(
                    id=item["Id"],
                    title=item.get("Name", "Unknown"),
                    artist=", ".join(artists) if artists else item.get("AlbumArtist", "Unknown"),
                    duration=int((item.get("RunTimeTicks") or 0) / TICKS_PER_SECOND),
                    cover_art_id=item["Id"],
                    album=item.get("Album", ""),
                    replay_gain=ReplayGain.from_opensubsonic(replay_gain_of(item)),
                )
            )
        return tracks

    @routes_by_id
    def get_stream_url(self, track_id: str) -> str:
        # `/Items/{id}/Download` returns the original file unchanged — FFmpeg
        # handles container/codec conversion downstream. quote() on the id
        # (not a naive f-string join) so a malformed/adversarial track_id
        # can't escape the /Items/{id}/ path segment — see get_cover_art_url
        # below and media/bridge.py's quote_id() for the same reasoning.
        # Both spellings of the token parameter, because the two Jellyfin
        # generations share none: 10.x reads `api_key`, 12 reads `ApiKey`
        # (case-insensitively, but the underscore keeps them apart) and
        # rejects the old name outright. A header would avoid the duplication,
        # but this is a bare URL handed to FFmpeg.
        return (
            f"{self.internal_url}/Items/{quote(track_id, safe='')}/Download"
            f"?{urlencode({'api_key': self.token, 'ApiKey': self.token})}"
        )

    def get_download_url(self, track_id: str) -> str:
        # The stream already is the download (see above).
        return self.get_stream_url(track_id)

    @routes_by_id
    def get_cover_art_url(
        self, cover_art_id: str, internal: bool = False, size: int = 300
    ) -> str | None:
        if not cover_art_id or not self.base_url:
            return None
        base = self.internal_url if internal else self.base_url
        # The image tag jellyfin_bridge.py attached to the id (see
        # media/base.py's artwork_id) travels back to Jellyfin as `tag`,
        # which is both what makes the id itself version-bearing for our own
        # caches and what lets Jellyfin answer from its own.
        item_id, version = split_artwork_id(cover_art_id)
        url = f"{base}/Items/{quote(item_id, safe='')}/Images/Primary?maxHeight={size}"
        return f"{url}&tag={quote(version, safe='')}" if version else url

    def ping(self) -> bool:
        """Verifies the token actually authenticates — hits an endpoint that
        requires it (unlike /System/Info/Public, which any anonymous caller
        can reach), so this can't be satisfied by an unrelated/garbage token.
        True, or raises LoginFailed saying why."""
        try:
            response = http_client.get(
                f"{self.internal_url}/Users/Me",
                headers=self._auth_header(),
                timeout=10,
            )
            response.raise_for_status()
            if response.history and json_answer(response).get("ServerId"):
                redirects.remember(response)
            return True
        except Exception as e:
            logger.warning(f"[ping] {self.internal_url}/Users/Me failed: {e}")
            raise login_failed(e) from e
