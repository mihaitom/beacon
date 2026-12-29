"""media/subsonic.py — Navidrome / Subsonic API Client"""

import hashlib
import json
import logging
import secrets
from urllib.parse import parse_qs, urlencode

from core import redirects

from . import http_client
from .base import ReplayGain, Track, routes_by_id
from .login_errors import SubsonicError, json_answer, login_failed

logger = logging.getLogger("connect.subsonic")


# What the Subsonic API reads as who is calling and how (u, p, t, s, apiKey)
# and in what form (v, c, f).
_SUBSONIC_PARAMS = frozenset({"u", "p", "t", "s", "apiKey", "v", "c", "f"})


class SubsonicClient:
    def __init__(
        self,
        url: str,
        user: str = "",
        password: str = "",
        credential: str = "",
        internal_url: str = "",
    ):
        self.base_url = url.rstrip("/")
        self.internal_url = (internal_url or url).rstrip("/")
        # What gets past a login page in front of the server, if this login
        # has one (core/media_gate.py).
        self.access: dict | None = None
        # Further servers of this account by key (core/linked_servers.py).
        self.linked: dict = {}
        # Where requests actually ended up, once redirects were followed —
        # see _get(). Empty until the first successful call.
        self.resolved_url = ""
        self.user = user
        self.password = password
        self._credential = credential  # pre-built Subsonic auth query string
        self.app_name = "navispot"
        self.api_version = "1.16.1"
        # What the server says it is (OpenSubsonic's `type`, "navidrome" for
        # Navidrome), learnt from the first ping. Empty for a server that
        # predates OpenSubsonic.
        self.server_software = ""

    def _auth_params(self) -> dict:
        if self._credential:
            parsed = parse_qs(self._credential, keep_blank_values=True)
            params = {k: v[0] for k, v in parsed.items()}
            params.setdefault("v", self.api_version)
            params.setdefault("c", self.app_name)
            params.setdefault("f", "json")
            return params
        salt = secrets.token_hex(6)
        token = hashlib.md5(f"{self.password}{salt}".encode()).hexdigest()
        return {
            "u": self.user,
            "t": token,
            "s": salt,
            "v": self.api_version,
            "c": self.app_name,
            "f": "json",
        }

    def token_login(self) -> dict | None:
        """The login as user, token and salt, for handing on without the
        password itself; None for a credential that has neither a token nor
        a password (an apiKey)."""
        params = self._auth_params()
        user = params.get("u", "")
        if not user:
            return None
        if params.get("t") and params.get("s"):
            return {"u": user, "t": params["t"], "s": params["s"]}
        password = params.get("p", "")
        if password.startswith("enc:"):
            try:
                password = bytes.fromhex(password[4:]).decode()
            except ValueError:
                return None
        if not password:
            return None
        salt = secrets.token_hex(6)
        token = hashlib.md5(f"{password}{salt}".encode()).hexdigest()
        return {"u": user, "t": token, "s": salt}

    def _get(self, endpoint: str, **params) -> dict:
        url = f"{self.internal_url}/rest/{endpoint}"
        response = http_client.get(url, params={**self._auth_params(), **params}, timeout=10)
        response.raise_for_status()
        data = json_answer(response)

        subsonic = data.get("subsonic-response") if isinstance(data, dict) else None
        if not isinstance(subsonic, dict):
            raise SubsonicError(None, "not a Subsonic response")
        if subsonic.get("status") != "ok":
            error = subsonic.get("error", {})
            raise SubsonicError(error.get("code"), error.get("message", ""))

        redirects.remember(response)
        # A server behind a reverse proxy commonly answers http:// with a 301
        # to https://, and every client here follows redirects (see
        # media/http_client.py) — so a login typed with the wrong scheme
        # works, but pays an extra round trip on every single request from
        # then on. Recording where the request really landed lets /config
        # hand the frontend the address that actually answered. Only
        # meaningful when we asked the login URL itself: with an internal
        # override in play, this resolves to a LAN address the browser may
        # not be able to reach at all. After the checks above: a login page the
        # request was redirected to is not the server's address.
        if self.internal_url == self.base_url:
            self.resolved_url = str(response.url).split("/rest/")[0]
        return subsonic

    @routes_by_id
    def get_track(self, track_id: str) -> Track:
        data = self._get("getSong.view", id=track_id)
        song = data.get("song", {})
        return Track(
            id=song["id"],
            title=song.get("title", "Unknown"),
            artist=song.get("artist", "Unknown"),
            duration=song.get("duration", 0),
            cover_art_id=song.get("coverArt", ""),
            album=song.get("album", ""),
            replay_gain=ReplayGain.from_opensubsonic(song.get("replayGain")),
        )

    # Not part of the MediaClient Protocol — genuinely optional (Plex has no
    # equivalent, see media/plex.py's absence of this method and
    # capabilities.ts's songRadio: false for it), so callers duck-type via
    # hasattr() rather than this being declared (and needing a
    # NotImplementedError stub) on every adapter. Used by both
    # stores/playback.ts's Song/Artist Radio (via the getSimilarSongs2.view
    # passthrough in routes/proxy.py, which never touches this method at
    # all) and, the actual reason this exists as a *client* method rather
    # than only ever a raw proxied endpoint, routes/stream.py's own
    # Autoplay fallback top-up, which needs to call this from inside
    # connect itself — see AppState.autoplay_enabled's comment.
    @routes_by_id
    def get_similar_songs2(self, seed_id: str, count: int = 10) -> list[Track]:
        data = self._get("getSimilarSongs2.view", id=seed_id, count=count)
        songs = data.get("similarSongs2", {}).get("song", [])
        return [
            Track(
                id=song["id"],
                title=song.get("title", "Unknown"),
                artist=song.get("artist", "Unknown"),
                duration=song.get("duration", 0),
                cover_art_id=song.get("coverArt", ""),
                album=song.get("album", ""),
                replay_gain=ReplayGain.from_opensubsonic(song.get("replayGain")),
            )
            for song in songs
        ]

    @routes_by_id
    def get_stream_url(self, track_id: str) -> str:
        # urlencode (not a naive f-string join) so auth param values with
        # reserved characters (e.g. a username containing '&' or a space)
        # can't corrupt the query string — see _auth_params()'s credential
        # branch, which decodes the frontend's percent-encoded values via
        # parse_qs and would otherwise hand back raw unsafe characters here.
        params = {"id": track_id, **self._auth_params()}
        return f"{self.internal_url}/rest/stream.view?{urlencode(params)}"

    def get_download_url(self, track_id: str) -> str:
        # download, not stream: a server may transcode a stream for this
        # player, and refuses download where downloads are not allowed.
        params = {"id": track_id, **self._auth_params()}
        return f"{self.internal_url}/rest/download.view?{urlencode(params)}"

    @routes_by_id
    def get_cover_art_url(
        self, cover_art_id: str, internal: bool = False, size: int = 300
    ) -> str | None:
        if not cover_art_id or not self.base_url:
            return None
        base = self.internal_url if internal else self.base_url
        params = {"id": cover_art_id, "size": size, **self._auth_params()}
        return f"{base}/rest/getCoverArt.view?{urlencode(params)}"

    def ping(self) -> bool:
        """True, or raises LoginFailed saying why the server refused."""
        try:
            self.server_software = self._get("ping.view").get("type", "")
            return True
        except Exception as e:
            logger.warning(f"[ping] {self.internal_url}/rest/ping.view failed: {e}")
            raise login_failed(e) from e

    def checks_password(self) -> bool:
        """False for a server that takes the user from the proxy in front of
        it (Navidrome's ExtAuth) and accepts a request without any login."""
        params = {"v": self.api_version, "c": self.app_name, "f": "json"}
        response = http_client.get(f"{self.internal_url}/rest/ping.view", params=params, timeout=10)
        response.raise_for_status()
        return json_answer(response).get("subsonic-response", {}).get("status") != "ok"

    def get_user(self, username: str) -> dict:
        """The server's own record for `username`, authenticated with this
        client's credential. Used by /config to learn the canonical
        username and admin flag from the server rather than from the
        request body (see media/__init__.py's resolve_account()).

        Subsonic's getUser.view requires a username parameter, and servers
        only answer about the caller's own account, so a mismatched or
        missing value fails rather than reporting someone else — which is
        exactly what makes the returned name trustworthy."""
        return self._get("getUser.view", username=username).get("user", {})

    def get_users(self) -> list[dict]:
        """Every account this server is willing to report (admin-only per
        the OpenSubsonic spec). Used by the cast-permissions admin UI for
        its account picker.

        Not every server honours the spec here: Navidrome (verified v0.50
        through master) answers `getUsers.view` with the *calling* user
        alone, never the other accounts, so a caller cannot tell a genuine
        one-account server from Navidrome's truncated answer. The route
        treats a single result as "no usable list" for exactly that reason
        (see routes/cast_permissions.py)."""
        users = self._get("getUsers.view").get("users", {}).get("user", [])
        # Some servers collapse a one-element list into a bare object.
        if isinstance(users, dict):
            users = [users]
        return users if isinstance(users, list) else []

    # ── Navidrome's own API ──────────────────────────────────────────────
    # Smart playlist rules exist only there (see
    # docs/plans/smart-playlist-builder.md). It takes a JWT issued for a
    # username and password instead of the Subsonic credential above.

    @property
    def username(self) -> str:
        return self.user or self._auth_params().get("u", "")

    def navidrome_login(self, username: str, password: str) -> str | None:
        """The JWT for these credentials, or None when Navidrome refuses
        them. Any other failure raises."""
        response = http_client.post(
            f"{self.internal_url}/auth/login",
            json={"username": username, "password": password},
            timeout=10,
        )
        if response.status_code == 401:
            return None
        response.raise_for_status()
        return response.json()["token"]

    def own_library_request(
        self,
        method: str,
        path: str,
        body: bytes = b"",
        query: dict | None = None,
        timeout: float = 15,
    ):
        """One call to Beacon's own library's API (/library/v1/), signed in
        as this session's account, the Subsonic way; query is passed on
        without Subsonic's own parameters, so it can neither replace the
        credential nor bring another kind (a password over the token).
        Returns the raw response: the caller decides what the library's
        answers mean."""
        return http_client.strict_client().request(
            method,
            f"{self.internal_url}/library/v1/{path}",
            params={
                **{k: v for k, v in (query or {}).items() if k not in _SUBSONIC_PARAMS},
                **self._auth_params(),
            },
            headers={"content-type": "application/json"} if body else None,
            content=body or None,
            timeout=timeout,
        )

    def own_library_url(self, path: str) -> str:
        """The address of one GET there with the credential in it, for a
        player that fetches it itself."""
        return f"{self.internal_url}/library/v1/{path}?{urlencode(self._auth_params())}"

    def own_library_app_password(self, name: str) -> tuple[str, str]:
        """A password of its own on Beacon's own library, for a device key,
        which outlives this sign-in. Marked as a paired Beacon's, so the
        library always sends it the file: Beacon transcodes itself. Returns
        its id and the Subsonic credential built from it; raises if the
        library made none."""
        response = self.own_library_request(
            "POST",
            "account/passwords",
            json.dumps({"name": name, "forBeacon": True}).encode(),
        )
        response.raise_for_status()
        made = response.json()
        username = self._auth_params().get("u", "")
        salt = secrets.token_hex(6)
        token = hashlib.md5(f"{made['password']}{salt}".encode()).hexdigest()
        credential = urlencode(
            {"u": username, "t": token, "s": salt, "v": self.api_version, "c": self.app_name}
        )
        return made["id"], credential

    def navidrome_request(
        self, method: str, path: str, token: str, body: dict | None = None, params=None
    ):
        """One call to Navidrome's /api, authorised by `token`. Returns the
        raw response: the caller decides what a 401 means, and picks up the
        refreshed token Navidrome sends back with every answer."""
        return http_client.strict_client().request(
            method,
            f"{self.internal_url}/api/{path}",
            headers={"X-ND-Authorization": f"Bearer {token}"},
            json=body,
            params=params,
            timeout=15,
        )
