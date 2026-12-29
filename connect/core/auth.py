"""core/auth.py - Token-based auth for the Connect API.

The token is not configuration: whatever starts connect hands one over in
CONNECT_INTERNAL_TOKEN (the desktop app, the Docker image's start.sh), and
otherwise connect generates its own and persists it to .connect-token
(gitignored), where `pnpm dev`'s Electron and vite read it. Scripts and
apps of your own use a device key (routes/device_link.py) instead.
"""

import logging
import os
import secrets
from pathlib import Path
from urllib.parse import urlsplit

from fastapi import Header, HTTPException, Query, Request

logger = logging.getLogger("connect.auth")

_TOKEN_FILE = Path(__file__).resolve().parent.parent / ".connect-token"
_HANDOFF_ENV = "CONNECT_INTERNAL_TOKEN"


def _resolve_token() -> str:
    """The launcher's token, then a previously persisted one, then a freshly
    generated and persisted one."""
    handed_over = os.getenv(_HANDOFF_ENV)
    if handed_over:
        return handed_over

    try:
        existing = _TOKEN_FILE.read_text().strip()
        if existing:
            return existing
    except FileNotFoundError:
        pass

    generated = secrets.token_hex(32)
    try:
        _TOKEN_FILE.write_text(generated)
    except OSError:
        pass  # Falls back to a fresh token next restart — not fatal, just loses stability.
    return generated


TOKEN = _resolve_token()


# The Docker image, whose nginx adds the token to every request under /api/.
HOSTED = bool(os.getenv("BEACON_HOSTED"))


def _refuse_other_pages(request: Request) -> None:
    """Behind nginx the token says nothing about who asks, so another web page
    open in the same browser would have it too. A caller that is no browser
    sends neither header."""
    if request.headers.get("sec-fetch-site") == "same-origin":
        return  # also where a proxy in front changes Host
    origin = request.headers.get("origin")
    if origin is None:
        refused = request.headers.get("sec-fetch-site") == "cross-site"
    else:
        # A page cannot send X-Forwarded-Host itself without being asked first.
        hosts = [request.headers.get("host", "")]
        hosts += request.headers.get("x-forwarded-host", "").split(",")
        refused = urlsplit(origin).netloc.lower() not in {h.strip().lower() for h in hosts if h}
    if refused:
        logger.warning(
            f"[auth] Refused {request.method} {request.url.path} from another address: "
            f"{origin or 'cross-site'}. If that is Beacon's own, the reverse proxy in front "
            "has to pass the Host header on unchanged"
        )
        raise HTTPException(status_code=403, detail="Cross-origin request refused")


def require_token(
    request: Request,
    x_connect_token: str | None = Header(default=None),
    token: str | None = Query(default=None),
) -> None:
    """FastAPI dependency — enforces the Connect API token."""
    provided = x_connect_token or token
    if not provided or not secrets.compare_digest(provided, TOKEN):
        raise HTTPException(status_code=401, detail="Unauthorized")
    if HOSTED:
        _refuse_other_pages(request)
