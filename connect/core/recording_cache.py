"""core/recording_cache.py - what MusicBrainz says about recordings, and its
answers about whole albums (tag_match.from_disk), kept on disk: with one
question a second, looking up hundreds of songs takes minutes, and had to be
done again after every restart.

Kept as answered. What Beacon makes of it depends on the library and its
settings, and is worked out anew each time (core/song_match.py).
"""

import gzip
import json
import logging
import os
import sqlite3
import time
import zlib
from contextlib import closing

from core.paths import cache_dir

logger = logging.getLogger("connect.recording_cache")

# Long enough to go through a large library, short enough for corrections.
_KEPT_SECONDS = 30 * 24 * 3600
# What MusicBrainz does not have may be added any day.
_KEPT_MISSING_SECONDS = 24 * 3600


def _open() -> sqlite3.Connection:
    folder = cache_dir()
    os.makedirs(folder, exist_ok=True)
    db = sqlite3.connect(os.path.join(folder, "musicbrainz-recordings.sqlite"))
    db.execute(
        "CREATE TABLE IF NOT EXISTS recordings (id TEXT PRIMARY KEY, at INTEGER NOT NULL, answer BLOB)"
    )
    # Every write looks for those too old.
    db.execute("CREATE INDEX IF NOT EXISTS recordings_at ON recordings (at)")
    return db


def read(ids: list[str]) -> dict[str, dict | None]:
    """Those kept, None for one MusicBrainz did not have."""
    now = int(time.time())
    try:
        with closing(_open()) as db:
            rows = db.execute(
                "SELECT id, answer FROM recordings"
                " WHERE at > iif(answer IS NULL, ?, ?) AND id IN (SELECT value FROM json_each(?))",
                (now - _KEPT_MISSING_SECONDS, now - _KEPT_SECONDS, json.dumps(ids)),
            )
            return {id: json.loads(gzip.decompress(kept)) if kept else None for id, kept in rows}
    except (OSError, EOFError, ValueError, zlib.error, sqlite3.Error) as e:
        logger.warning(f"[tagging] kept recordings not read: {e}")
        return {}


def write(answers: dict[str, dict | None]) -> None:
    now = int(time.time())
    rows = [
        (id, now, gzip.compress(json.dumps(answer).encode()) if answer else None)
        for id, answer in answers.items()
    ]
    try:
        with closing(_open()) as db, db:
            db.executemany("INSERT OR REPLACE INTO recordings VALUES (?, ?, ?)", rows)
            db.execute("DELETE FROM recordings WHERE at <= ?", (now - _KEPT_SECONDS,))
    except (OSError, sqlite3.Error) as e:
        logger.warning(f"[tagging] recordings not kept: {e}")
