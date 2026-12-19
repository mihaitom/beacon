"""routes/library_audiomuse.py - AudioMuse-AI's address and key, for the library.

  GET /library-audiomuse    from the library only (library/internal/audiomuse)

Other apps ask the library for OpenSubsonic's sonic similarity, which it
answers through AudioMuse as Navidrome does through its plugin. Address and
key are set once in Beacon's settings (core/audiomuse.py); the library asks
for them here rather than keeping a copy that could go stale. Empty while
AudioMuse is not set up.

Behind the library's own token, as /library-plays: the key is a secret.
"""

from fastapi import APIRouter, Header

from core import api_keys, audiomuse
from routes.library_plays import check_library_token

router = APIRouter()


@router.get("/library-audiomuse")
def library_audiomuse(x_library_token: str | None = Header(default=None)) -> dict:
    check_library_token(x_library_token)
    if not audiomuse.is_configured():
        return {"url": "", "key": ""}
    return {"url": audiomuse.base_url(), "key": api_keys.get(audiomuse.SERVICE)}
