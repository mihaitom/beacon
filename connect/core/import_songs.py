"""core/import_songs.py - a song that waits in the own library's import
folder (docs/plans/tagging.md, C), to listen to before it is added.

It stands in a preview (core/preview.py) as a song whose id says so, like one
of core/previews.py: no media server knows it.
"""

import re

from media.subsonic import SubsonicClient

_ID = re.compile(r"import:([A-Za-z0-9_-]+)")


def is_import_id(song_id: str | None) -> bool:
    return bool(song_id) and song_id.startswith("import:")


def stream_url(media: object, song_id: str) -> str | None:
    """None where the session's server is no library of Beacon's own, which
    alone has that folder; the library lets only administrators listen."""
    match = _ID.fullmatch(song_id)
    if not match or not isinstance(media, SubsonicClient) or media.server_software != "beacon":
        return None
    return media.own_library_url(f"import/songs/{match[1]}/audio")
