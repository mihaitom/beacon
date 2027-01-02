"""core/play_history.py - when each account listened to what.

The media servers only report a total per song, so anything dated (the Stats
page's listening year, streaks, chart movement) needs a log of our own.

One SQLite file holds every account: `listens` is Beacon's own plays and a
history imported from ListenBrainz (or from Last.fm, before Beacon dropped
it), told apart by `source`, and
`accounts` is who they belong to, the import's outcome and the milestones
already celebrated. A listen's id is random rather than a counter, so it still
names the same play on another machine.

The account always comes from the verified session (routes/play_history.py) or
a device key made by that session (routes/device_link.py), never from a
request: this is a dated record of what somebody listened to.
"""

import bisect
import json
import logging
import os
import sqlite3
import threading
import time
import uuid
from collections import Counter
from collections.abc import Iterable, Iterator
from contextlib import contextmanager
from functools import lru_cache
from typing import NamedTuple

from core.paths import data_dir
from core.title_match import normalize
from media import server_ids

logger = logging.getLogger("connect.play_history")

_DIR = os.path.join(data_dir(), "play-history")
_DATABASE = "play-history.db"

# No WAL: there is one writer, a write per song, and data directories on a
# network share, which WAL does not work on.
_SCHEMA = (
    """CREATE TABLE accounts (
        id INTEGER PRIMARY KEY,
        server_type TEXT NOT NULL,
        server_url TEXT NOT NULL,
        username TEXT NOT NULL,
        import_state TEXT,
        milestones TEXT,
        UNIQUE (server_type, server_url, username)
    )""",
    """CREATE TABLE listens (
        id TEXT PRIMARY KEY,
        account_id INTEGER NOT NULL REFERENCES accounts (id),
        ts INTEGER NOT NULL,
        source TEXT NOT NULL,
        song_id TEXT NOT NULL DEFAULT '',
        title TEXT NOT NULL DEFAULT '',
        artist TEXT NOT NULL DEFAULT '',
        artist_id TEXT NOT NULL DEFAULT '',
        album TEXT NOT NULL DEFAULT '',
        album_id TEXT NOT NULL DEFAULT '',
        cover_art_id TEXT NOT NULL DEFAULT '',
        genre TEXT NOT NULL DEFAULT '',
        duration REAL NOT NULL DEFAULT 0
    )""",
    "CREATE INDEX listens_by_account ON listens (account_id, ts)",
)

_DEVICE_LINK_SCHEMA = (
    # Null until the paired server has acknowledged the row.
    "ALTER TABLE listens ADD COLUMN sent_at INTEGER",
    "CREATE INDEX listens_unsent ON listens (account_id, ts) WHERE sent_at IS NULL",
    # settings_identity is null when the account settings cannot be tied to
    # the verified name (core/device_keys.py).
    """CREATE TABLE device_keys (
        id TEXT PRIMARY KEY,
        account_id INTEGER NOT NULL REFERENCES accounts (id),
        key_hash TEXT NOT NULL,
        label TEXT NOT NULL,
        settings_identity TEXT,
        created_at INTEGER NOT NULL,
        last_used_at INTEGER
    )""",
    "CREATE INDEX device_keys_by_account ON device_keys (account_id)",
)

# A row at zero is a correction taken back, which a device that still holds
# the old value has to hear about.
_LYRICS_OFFSETS_SCHEMA = (
    """CREATE TABLE lyrics_offsets (
        account_id INTEGER NOT NULL REFERENCES accounts (id),
        song_id TEXT NOT NULL,
        seconds REAL NOT NULL,
        PRIMARY KEY (account_id, song_id)
    )""",
)

_LYRICS_SHEETS_SCHEMA = (
    """CREATE TABLE IF NOT EXISTS lyrics_sheets (
        account_id INTEGER NOT NULL REFERENCES accounts (id),
        song_id TEXT NOT NULL,
        source TEXT NOT NULL,
        remote_id TEXT NOT NULL,
        picked INTEGER NOT NULL,
        PRIMARY KEY (account_id, song_id)
    )""",
)

# Noted when the key is made: a device has no session to ask later.
_KEY_RIGHTS_SCHEMA = (
    "ALTER TABLE device_keys ADD COLUMN may_read_api_keys INTEGER NOT NULL DEFAULT 0",
)

_KEY_SCOPES_SCHEMA = (
    "ALTER TABLE device_keys ADD COLUMN scopes TEXT NOT NULL DEFAULT 'sync'",
    "UPDATE device_keys SET scopes = 'api_keys,sync' WHERE may_read_api_keys = 1",
    "ALTER TABLE device_keys DROP COLUMN may_read_api_keys",
)

# A row with no preset is one deleted, kept so that a paired device still
# holding it hears it went (core/milkdrop_presets.py).
_MILKDROP_PRESETS_SCHEMA = (
    """CREATE TABLE milkdrop_presets (
        account_id INTEGER NOT NULL REFERENCES accounts (id),
        preset_id TEXT NOT NULL,
        name TEXT NOT NULL,
        preset TEXT,
        updated_at REAL NOT NULL,
        PRIMARY KEY (account_id, preset_id)
    )""",
)

_HISTORY_EPOCH_SCHEMA = (
    "ALTER TABLE accounts ADD COLUMN history_epoch INTEGER NOT NULL DEFAULT 0",
)

# Sealed with the key's own secret (core/media_login.py), null for a key
# without the library right.
_KEY_MEDIA_LOGIN_SCHEMA = ("ALTER TABLE device_keys ADD COLUMN media_login BLOB",)

# The connect session the key was made in: every device of an account
# shares it (core/session_keys.py), so what a key
# starts there is what a browser of that account sees.
_KEY_SESSION_SCHEMA = ("ALTER TABLE device_keys ADD COLUMN session_id TEXT",)

# On Beacon's own library a key with the library right gets an app password
# of its own there, revoked with the key (core/device_keys.py).
_KEY_LIBRARY_PASSWORD_SCHEMA = ("ALTER TABLE device_keys ADD COLUMN library_password_id TEXT",)

_OWN_SOURCE = "beacon"
_TEXT_FIELDS = (
    "song_id",
    "title",
    "artist",
    "artist_id",
    "album",
    "album_id",
    "cover_art_id",
    "genre",
)
_WIRE_FIELDS = ("id", "ts", "duration", *_TEXT_FIELDS)
# What an app sees of a play. No cover_art_id: without a session behind a key,
# no route could turn one into a picture.
_HISTORY_FIELDS = (
    "id",
    "ts",
    "source",
    "song_id",
    "title",
    "artist",
    "artist_id",
    "album",
    "album_id",
    "genre",
    "duration",
)
_FIND_ACCOUNT = "server_type = ? AND server_url = ? AND username = ?"

# Several windows can follow one cast, and each reports the same play. Longer
# than the seconds that separate those reports, shorter than a song played
# twice in a row.
_SAME_PLAY_SECONDS = 60

_TOP_N = 10
_RECENT_DAYS = 30
_DAY_SECONDS = 24 * 60 * 60

# The windows the Stats page offers for its charts, in days. "all_time" is
# absent on purpose: it means no cutoff rather than a very large one.
PERIOD_DAYS = {
    "week": 7,
    "month": 30,
    "quarter": 90,
    "half_yearly": 180,
    "year": 365,
}

_lock = threading.Lock()


class StaleCursor(Exception):
    pass


class Account(NamedTuple):
    server_type: str
    server_url: str
    username: str


_last_recorded: dict[Account, tuple[str, float]] = {}


def _insert_listens(conn: sqlite3.Connection, account_id: int, listens: Iterable[dict]) -> int:
    """How many were new. An id already stored is the same play sent again."""
    columns = ", ".join(_TEXT_FIELDS)
    marks = ", ".join("?" * (len(_TEXT_FIELDS) + 5))
    return conn.executemany(
        f"INSERT INTO listens (id, account_id, ts, source, duration, {columns}) VALUES ({marks})"
        " ON CONFLICT (id) DO NOTHING",
        (
            (
                entry.get("id") or uuid.uuid4().hex,
                account_id,
                entry["ts"],
                entry.get("source") or _OWN_SOURCE,
                entry.get("duration") or 0,
                *(entry.get(field) or "" for field in _TEXT_FIELDS),
            )
            for entry in listens
        ),
    ).rowcount


def _account_id(conn: sqlite3.Connection, account: Account) -> int:
    conn.execute(
        "INSERT INTO accounts (server_type, server_url, username) VALUES (?, ?, ?)"
        " ON CONFLICT DO NOTHING",
        account,
    )
    return conn.execute(f"SELECT id FROM accounts WHERE {_FIND_ACCOUNT}", account).fetchone()["id"]


def _delete_listens(conn: sqlite3.Connection, account_id: int, where: str, params: tuple) -> None:
    """Every removal goes here: a cursor from before it can no longer be
    trusted, see history_page()."""
    removed = conn.execute(
        f"DELETE FROM listens WHERE account_id = ? AND {where}", (account_id, *params)
    ).rowcount
    if removed:
        conn.execute(
            "UPDATE accounts SET history_epoch = history_epoch + 1 WHERE id = ?", (account_id,)
        )


def _write_account_field(conn: sqlite3.Connection, account_id: int, field: str, value) -> None:
    """`field` is one of the two JSON columns, never from outside."""
    conn.execute(
        f"UPDATE accounts SET {field} = ? WHERE id = ?",
        (None if value is None else json.dumps(value), account_id),
    )


def _read_account_field(conn: sqlite3.Connection, account: Account, field: str) -> dict | None:
    row = conn.execute(f"SELECT {field} FROM accounts WHERE {_FIND_ACCOUNT}", account).fetchone()
    return None if row is None or row[0] is None else json.loads(row[0])


def _read_old_log(path: str) -> list[dict]:
    """Every readable line. A crash mid-append left at most one broken line,
    which must not cost the rest of the log."""
    listens = []
    try:
        with open(path, encoding="utf-8") as f:
            for line in f:
                try:
                    entry = json.loads(line)
                except ValueError:
                    continue
                if isinstance(entry, dict) and isinstance(entry.get("ts"), int):
                    listens.append(entry)
    except FileNotFoundError:
        pass
    return listens


def _adopt_old_logs(conn: sqlite3.Connection) -> None:
    """Takes in the per-account folders of plain files that came before this
    database. They stay where they are; nothing reads them after this."""
    for entry in os.scandir(_DIR):
        if not entry.is_dir():
            continue
        try:
            with open(os.path.join(entry.path, "meta.json"), encoding="utf-8") as f:
                meta = json.load(f)
            account = Account(**meta["identity"])
        except (OSError, ValueError, KeyError, TypeError) as e:
            logger.warning(f"[play-history] skipping an old log without an owner: {e!r}")
            continue
        account_id = _account_id(conn, account)
        for name in ("listens.jsonl", "imported.jsonl"):
            _insert_listens(conn, account_id, _read_old_log(os.path.join(entry.path, name)))
        _write_account_field(conn, account_id, "import_state", meta.get("import"))
        _write_account_field(conn, account_id, "milestones", meta.get("milestones"))


def _create_log(conn: sqlite3.Connection) -> None:
    for statement in _SCHEMA:
        conn.execute(statement)
    _adopt_old_logs(conn)


def _add_device_links(conn: sqlite3.Connection) -> None:
    for statement in _DEVICE_LINK_SCHEMA:
        conn.execute(statement)


def _add_lyrics_offsets(conn: sqlite3.Connection) -> None:
    for statement in _LYRICS_OFFSETS_SCHEMA:
        conn.execute(statement)


def _add_lyrics_sheets(conn: sqlite3.Connection) -> None:
    for statement in _LYRICS_SHEETS_SCHEMA:
        conn.execute(statement)


def _add_offset_sheets(conn: sqlite3.Connection) -> None:
    """The sheet a correction was made for; NULL for one from before this was
    kept."""
    have = {row["name"] for row in conn.execute("PRAGMA table_info(lyrics_offsets)")}
    for column in ("source", "remote_id"):
        if column not in have:
            conn.execute(f"ALTER TABLE lyrics_offsets ADD COLUMN {column} TEXT")


def _add_lyrics_times(conn: sqlite3.Connection) -> None:
    """When each was chosen; 0 for one from before this was kept."""
    for table in ("lyrics_sheets", "lyrics_offsets"):
        if "at" not in {row["name"] for row in conn.execute(f"PRAGMA table_info({table})")}:
            conn.execute(f"ALTER TABLE {table} ADD COLUMN at INTEGER NOT NULL DEFAULT 0")


def _add_key_rights(conn: sqlite3.Connection) -> None:
    for statement in _KEY_RIGHTS_SCHEMA:
        conn.execute(statement)


def _add_key_scopes(conn: sqlite3.Connection) -> None:
    for statement in _KEY_SCOPES_SCHEMA:
        conn.execute(statement)


def _add_history_epoch(conn: sqlite3.Connection) -> None:
    for statement in _HISTORY_EPOCH_SCHEMA:
        conn.execute(statement)


def _add_key_media_login(conn: sqlite3.Connection) -> None:
    for statement in _KEY_MEDIA_LOGIN_SCHEMA:
        conn.execute(statement)


def _add_key_session(conn: sqlite3.Connection) -> None:
    for statement in _KEY_SESSION_SCHEMA:
        conn.execute(statement)


def _add_key_library_password(conn: sqlite3.Connection) -> None:
    for statement in _KEY_LIBRARY_PASSWORD_SCHEMA:
        conn.execute(statement)


def _add_milkdrop_presets(conn: sqlite3.Connection) -> None:
    for statement in _MILKDROP_PRESETS_SCHEMA:
        conn.execute(statement)


def _twin_key(entry) -> tuple:
    """Spelled as the charts group names (_name_key)."""
    return (entry["ts"], _name_key(entry["title"] or ""), _name_key(entry["artist"] or ""))


def _without_twins(listens: list[dict]) -> list[dict]:
    """One play however often a service holds it: ListenBrainz keeps a song
    twice when two players reported it (the album written once in capitals),
    and the same second with the same song is never two plays."""
    seen: set[tuple] = set()
    kept = []
    for entry in listens:
        key = _twin_key({"title": "", "artist": "", **entry})
        if key not in seen:
            seen.add(key)
            kept.append(entry)
    return kept


def _join_imported_twins(conn: sqlite3.Connection) -> None:
    """What earlier imports stored twice, joined once (see _without_twins).
    Grouped by SQLite, which spills to disk: an export holds millions."""
    for account_id in [row[0] for row in conn.execute("SELECT id FROM accounts")]:
        _join_twins_of(conn, account_id)


def _add_name_key(conn: sqlite3.Connection) -> None:
    """name_key(text) in SQL: what makes two imported plays twins."""
    conn.create_function("name_key", 1, lambda value: _name_key(value or ""), deterministic=True)


def _join_twins_of(conn: sqlite3.Connection, account_id: int) -> None:
    _add_name_key(conn)
    _delete_listens(
        conn,
        account_id,
        "source != ? AND rowid NOT IN (SELECT MIN(rowid) FROM listens"
        " WHERE account_id = ? AND source != ?"
        " GROUP BY ts, name_key(title), name_key(artist))",
        (_OWN_SOURCE, account_id, _OWN_SOURCE),
    )


# PRAGMA user_version counts how many of these have run. Append only.
_MIGRATIONS = (
    _create_log,
    _add_device_links,
    _add_lyrics_offsets,
    _add_key_rights,
    _add_key_scopes,
    _add_history_epoch,
    _add_key_media_login,
    _add_key_session,
    _add_milkdrop_presets,
    _add_key_library_password,
    _join_imported_twins,
    _add_lyrics_sheets,
    _add_offset_sheets,
    _add_lyrics_times,
)


def _prepare(conn: sqlite3.Connection) -> None:
    version = conn.execute("PRAGMA user_version").fetchone()[0]
    if version >= len(_MIGRATIONS):
        return
    # One transaction, so an interrupted upgrade simply happens again.
    conn.execute("BEGIN IMMEDIATE")
    for migrate in _MIGRATIONS[version:]:
        migrate(conn)
    conn.execute(f"PRAGMA user_version = {len(_MIGRATIONS)}")
    conn.commit()


@contextmanager
def _database() -> Iterator[sqlite3.Connection]:
    """One transaction: committed at the end, undone by an exception. Only
    under _lock."""
    os.makedirs(_DIR, exist_ok=True)
    conn = sqlite3.connect(os.path.join(_DIR, _DATABASE))
    conn.row_factory = sqlite3.Row
    try:
        with conn:
            _prepare(conn)
            yield conn
    finally:
        conn.close()


@contextmanager
def transaction() -> Iterator[sqlite3.Connection]:
    """For the other tables in this database (core/device_keys.py,
    core/lyrics_offsets.py, core/lyrics_sheets.py, core/lyrics_shared.py)."""
    with _lock, _database() as conn:
        yield conn


def carry_songs(server_type: str, server_url: str, moved: list[str], kept: dict) -> int:
    """Beacon's own library kept one copy of a duplicate and moved the
    others away (library/internal/duplicates): every account's plays of
    the others on that server become plays of the kept one, with all it
    shows of it (tags, cover, artist link, genre), so the charts, which
    count by name, see one song. Again for the same decision changes
    nothing. Answers how many."""
    if not moved:
        return 0
    marks = ",".join("?" * len(moved))
    with _lock, _database() as conn:
        return conn.execute(
            f"""UPDATE listens SET song_id = ?, album_id = ?, title = ?, artist = ?,
                album = ?, duration = ?, cover_art_id = ?, artist_id = ?, genre = ?
            WHERE song_id IN ({marks}) AND account_id IN
                (SELECT id FROM accounts WHERE server_type = ? AND server_url = ?)""",
            (
                kept["keptId"],
                kept["keptAlbumId"],
                kept["title"],
                kept["artist"],
                kept["album"],
                kept["duration"],
                kept.get("coverArtId", ""),
                kept.get("artistId", ""),
                kept.get("genre", ""),
                *moved,
                server_type,
                server_url,
            ),
        ).rowcount


def accounts() -> list[Account]:
    with transaction() as conn:
        rows = conn.execute(
            "SELECT server_type, server_url, username FROM accounts ORDER BY id"
        ).fetchall()
    return [Account(*row) for row in rows]


def _add_copy_id(conn: sqlite3.Connection, account: Account) -> None:
    """copy_id(id) in SQL: the id a play gets when copied to `account`, made
    from the original's, so copying again makes no second one."""
    conn.create_function(
        "copy_id",
        1,
        lambda listen: uuid.uuid5(uuid.NAMESPACE_OID, f"{account.username}|{listen}").hex,
        deterministic=True,
    )


def count_to_adopt(account: Account, sources: list[Account]) -> int:
    """How many plays adopt() would add. An imported play `account` already
    has, as a copy or from an import of its own, is joined with its twin
    there (_join_twins_of), so it adds nothing."""
    if not sources:
        return 0
    with transaction() as conn:
        target = _account_id(conn, account)
        ids = [_account_id(conn, source) for source in sources]
        marks = ", ".join("?" * len(ids))
        _add_copy_id(conn, account)
        _add_name_key(conn)
        first = conn.execute(
            f"SELECT MIN(ts) FROM listens WHERE account_id IN (?, {marks}) AND source = ?",
            (target, *ids, _OWN_SOURCE),
        ).fetchone()[0]
        own = conn.execute(
            f"SELECT COUNT(*) FROM listens WHERE account_id IN ({marks}) AND source = ?"
            " AND copy_id(id) NOT IN (SELECT id FROM listens WHERE account_id = ?)",
            (*ids, _OWN_SOURCE, target),
        ).fetchone()[0]
        imported = conn.execute(
            "SELECT COUNT(*) FROM (SELECT DISTINCT ts, name_key(title), name_key(artist)"
            f" FROM listens l WHERE account_id IN ({marks}) AND source != ?"
            " AND (? IS NULL OR ts < ?)"
            " AND NOT EXISTS (SELECT 1 FROM listens t WHERE t.account_id = ? AND t.ts = l.ts"
            " AND t.source != ? AND name_key(t.title) = name_key(l.title)"
            " AND name_key(t.artist) = name_key(l.artist)))",
            (*ids, _OWN_SOURCE, first, first, target, _OWN_SOURCE),
        ).fetchone()[0]
        return own + imported


def song_ids(account: Account) -> set[str]:
    """Every song the account's plays name by id."""
    with transaction() as conn:
        rows = conn.execute(
            "SELECT DISTINCT song_id FROM listens JOIN accounts ON accounts.id = account_id"
            f" WHERE {_FIND_ACCOUNT} AND song_id != ''",
            account,
        ).fetchall()
    return {row[0] for row in rows}


# What a play shows of its song, and where the library's answer has it.
_SHOWN = {
    "title": "title",
    "artist": "artist",
    "artist_id": "artistId",
    "album": "album",
    "album_id": "albumId",
    "cover_art_id": "coverArtId",
    "genre": "genre",
    "duration": "duration",
}


def adopt(account: Account, sources: list[Account], songs: dict[str, dict]) -> int:
    """Copies the sources' plays to `account`, which moved from there into
    Beacon's own library. `songs` says what a song became: its old id -> its
    song_id here and, where known, what the library shows of it, so that the
    charts see one song. A play of one not found keeps its names and loses
    its ids, which mean nothing here. Plays `account` made of those songs
    through the linked server become the library's too.

    A copy's id is made from the original's: copying again changes nothing
    but the songs found since. Answers how many copies are new."""
    columns = ("song_id", *_SHOWN)
    with _lock, _database() as conn:
        target = _account_id(conn, account)
        ids = [_account_id(conn, source) for source in sources if source != account]
        _add_copy_id(conn, account)
        conn.execute(
            f"CREATE TEMP TABLE moved (ref TEXT PRIMARY KEY, {', '.join(columns)}) WITHOUT ROWID"
        )
        conn.executemany(
            f"INSERT INTO moved VALUES (?{', ?' * len(columns)})",
            (
                (ref, song["song_id"], *(song.get(there) for there in _SHOWN.values()))
                for ref, song in songs.items()
            ),
        )
        shown = ", ".join(f"COALESCE(moved.{c}, listens.{c})" for c in _SHOWN)
        conn.execute(
            # Unsent again: a paired server has them by the old ids.
            f"UPDATE listens SET sent_at = NULL, ({', '.join(columns)}) ="
            f" (SELECT moved.song_id, {shown} FROM moved WHERE moved.ref = listens.song_id)"
            " WHERE account_id = ? AND song_id IN (SELECT ref FROM moved)",
            (target,),
        )
        if not ids:
            return 0
        marks = ", ".join("?" * len(ids))

        def copies() -> int:
            return conn.execute(
                "SELECT COUNT(*) FROM listens WHERE account_id = ? AND id IN"
                f" (SELECT copy_id(id) FROM listens WHERE account_id IN ({marks}))",
                (target, *ids),
            ).fetchone()[0]

        before = copies()
        dead = ("artist_id", "album_id", "cover_art_id")
        copied = ", ".join(
            f"CASE WHEN moved.ref IS NULL THEN '' ELSE COALESCE(moved.{c}, '') END"
            if c in dead
            else f"COALESCE(moved.{c}, l.{c})"
            for c in _SHOWN
        )
        conn.execute(
            f"INSERT INTO listens (id, account_id, ts, source, {', '.join(columns)})"
            f" SELECT copy_id(l.id), ?, l.ts, l.source, COALESCE(moved.song_id, ''), {copied}"
            " FROM listens l LEFT JOIN moved ON moved.ref = l.song_id"
            f" WHERE l.account_id IN ({marks}) ORDER BY l.ts"
            " ON CONFLICT (id) DO UPDATE SET "
            + ", ".join(f"{c} = excluded.{c}" for c in columns)
            # A paired server has to hear about a song found since.
            + ", sent_at = CASE WHEN listens.song_id != '' THEN listens.sent_at END"
            " WHERE listens.account_id = excluded.account_id AND excluded.song_id != ''",
            (target, *ids),
        )
        first = _first_own_play(conn, target)
        if first is not None:
            # replace_imported()'s rule: an import only covers what is older
            # than Beacon's first own play, which may just have moved.
            _delete_listens(conn, target, "source != ? AND ts >= ?", (_OWN_SOURCE, first))
        _join_twins_of(conn, target)
        _adopt_notes(conn, target, ids)
        return max(copies() - before, 0)


def _adopt_notes(conn: sqlite3.Connection, target: int, sources: list[int]) -> None:
    """The last import's outcome, and what was celebrated already, so that a
    history moved along brings no moment back."""

    def read(account_id: int, field: str) -> dict | None:
        row = conn.execute(f"SELECT {field} FROM accounts WHERE id = ?", (account_id,)).fetchone()
        return None if row[0] is None else json.loads(row[0])

    if read(target, "import_state") is None:
        for source in sources:
            state = read(source, "import_state")
            if state:
                _write_account_field(conn, target, "import_state", state)
                break
    # A streak nobody celebrated yet came in bulk: nothing to celebrate.
    _forget_streak(conn, target)
    seen = read(target, "milestones") or {}
    for source in sources:
        for name, value in (read(source, "milestones") or {}).items():
            seen[name] = max(value, seen.get(name, 0))
    if seen:
        _write_account_field(conn, target, "milestones", seen)


def account_row(conn: sqlite3.Connection, account: Account) -> int:
    """The account's id in this database, created if it is new."""
    return _account_id(conn, account)


def record(account: Account, listen: dict, now: float | None = None) -> bool:
    """Stores one play, a cast's from core/cast_plays.py and a device's own
    from routes/play_history.py, stamped here so a wrong client clock cannot damage the
    log. False when it was the same play again or could not be written.
    Never raises: a log that cannot be written is not a reason to fail.

    Only the last play in memory is compared, not the database: a play
    must reach the log either through here or through receive_listens,
    never both. The own library holds to this by handing over only the
    plays of apps other than Beacon (library/internal/subsonic/plays.go)."""
    now = time.time() if now is None else now
    song_id = listen.get("song_id", "")
    with _lock:
        last = _last_recorded.get(account)
        if last and last[0] == song_id and now - last[1] < _SAME_PLAY_SECONDS:
            return False
        try:
            with _database() as conn:
                entry = {**listen, "ts": int(now), "source": _OWN_SOURCE}
                _insert_listens(conn, _account_id(conn, account), [entry])
        except (OSError, sqlite3.Error) as e:
            logger.warning(f"[play-history] writing a play failed: {e}")
            return False
        _last_recorded[account] = (song_id, now)
    return True


# Sources Beacon no longer imports from. What came from them cannot be fetched
# again, so no other import replaces it; a failed attempt with one is no import
# at all, since it cannot be tried again.
_RETIRED_SOURCES = ("lastfm",)

# Two services rarely note the same play in the same second.
_SAME_IMPORTED_PLAY_SECONDS = 120


def _without_retired(conn: sqlite3.Connection, account_id: int, listens: list[dict]) -> list[dict]:
    """`listens` less the plays a retired source has brought already."""
    there: dict[tuple, list[int]] = {}
    marks = ", ".join("?" * len(_RETIRED_SOURCES))
    for ts, title, artist in conn.execute(
        f"SELECT ts, title, artist FROM listens WHERE account_id = ? AND source IN ({marks})"
        " ORDER BY ts",
        (account_id, *_RETIRED_SOURCES),
    ):
        there.setdefault((_name_key(title or ""), _name_key(artist or "")), []).append(ts)
    if not there:
        return listens

    def is_there(entry: dict) -> bool:
        key = (_name_key(entry.get("title") or ""), _name_key(entry.get("artist") or ""))
        times = there.get(key, [])
        at = bisect.bisect_left(times, entry["ts"] - _SAME_IMPORTED_PLAY_SECONDS)
        return at < len(times) and times[at] <= entry["ts"] + _SAME_IMPORTED_PLAY_SECONDS

    return [entry for entry in listens if not is_there(entry)]


def replace_imported(
    account: Account, source: str, listens: list[dict], since: int | None = None
) -> int:
    """Stores an import, keeping only what is older than Beacon's first own
    entry. Decided here, at the moment of writing, so that plays logged while
    the import ran cannot be counted twice. Returns how many were kept.

    An import covering only the time from `since` on replaces only that time:
    fetching a year again must not throw away the whole history an earlier
    import brought. One that found nothing replaces nothing."""
    with _lock, _database() as conn:
        account_id = _account_id(conn, account)
        cutoff = conn.execute(
            "SELECT MIN(ts) FROM listens WHERE account_id = ? AND source = ?",
            (account_id, _OWN_SOURCE),
        ).fetchone()[0]
        kept = _without_twins(
            [
                entry
                for entry in listens
                if (cutoff is None or entry["ts"] < cutoff)
                and (since is None or entry["ts"] >= since)
            ]
        )
        kept = _without_retired(conn, account_id, kept)
        if listens:
            stays = (_OWN_SOURCE, *_RETIRED_SOURCES)
            replaced = f"source NOT IN ({', '.join('?' * len(stays))})"
            if since is None:
                _delete_listens(conn, account_id, replaced, stays)
            else:
                _delete_listens(conn, account_id, f"{replaced} AND ts >= ?", (*stays, since))
        _insert_listens(conn, account_id, ({**entry, "source": source} for entry in kept))
        _write_account_field(conn, account_id, "import_state", {"status": "done", "source": source})
        _forget_streak(conn, account_id)
    return len(kept)


def mark_import_failed(account: Account, source: str, error: str) -> None:
    with _lock, _database() as conn:
        state = {"status": "failed", "source": source, "error": error}
        _write_account_field(conn, _account_id(conn, account), "import_state", state)


def import_state(account: Account) -> dict:
    with _lock, _database() as conn:
        state = _read_account_field(conn, account, "import_state")
    if not state or (state.get("status") == "failed" and state.get("source") in _RETIRED_SOURCES):
        return {"status": "none"}
    return state


def _forget_streak(conn: sqlite3.Connection, account_id: int) -> None:
    """For when old plays arrive in bulk: a streak that comes with them is
    nothing to celebrate, so the next visit takes it in silently. Only the
    streak - plays, hours and records are the media server's counts, which no
    import changes, and dropping them too would swallow whatever is passed
    before that visit."""
    row = conn.execute("SELECT milestones FROM accounts WHERE id = ?", (account_id,)).fetchone()
    if row is None or row[0] is None:
        return
    seen = json.loads(row[0])
    seen.pop("streak", None)
    _write_account_field(conn, account_id, "milestones", seen)


def milestones(account: Account) -> dict | None:
    """What has been celebrated so far, None before the first visit."""
    with _lock, _database() as conn:
        return _read_account_field(conn, account, "milestones")


def save_milestones(account: Account, seen: dict) -> None:
    """Merged upwards, so a device with an older view cannot lower them and
    bring a moment back."""
    with _lock, _database() as conn:
        current = _read_account_field(conn, account, "milestones") or {}
        merged = {name: max(value, current.get(name, 0)) for name, value in seen.items()}
        _write_account_field(conn, _account_id(conn, account), "milestones", merged)


def _first_own_play(conn: sqlite3.Connection, account_id: int) -> int | None:
    return conn.execute(
        "SELECT MIN(ts) FROM listens WHERE account_id = ? AND source = ?",
        (account_id, _OWN_SOURCE),
    ).fetchone()[0]


def _is_same_play(conn: sqlite3.Connection, account_id: int, entry: dict) -> bool:
    """One play reported through two paths has two ids, so only song and time
    can tell. Plays without a song id cannot be compared and are kept."""
    if not entry.get("song_id"):
        return False
    return (
        conn.execute(
            "SELECT 1 FROM listens WHERE account_id = ? AND source = ? AND song_id = ?"
            # Spelled as a range, which the index on (account_id, ts) can
            # serve: ABS() around ts would read the account's whole history.
            " AND id != ? AND ts > ? AND ts < ? LIMIT 1",
            (
                account_id,
                _OWN_SOURCE,
                entry["song_id"],
                entry["id"],
                entry["ts"] - _SAME_PLAY_SECONDS,
                entry["ts"] + _SAME_PLAY_SECONDS,
            ),
        ).fetchone()
        is not None
    )


def _name_song(conn: sqlite3.Connection, account_id: int, entry: dict) -> None:
    """A play known here, sent again because a desktop moved into the own
    library (adopt()): its song was not found before, or went by a linked
    server's id. Any other play stays as it was first told."""
    if not entry.get("song_id") or server_ids.server_of(entry["song_id"]):
        return
    conn.execute(
        f"UPDATE listens SET duration = ?, {', '.join(f'{field} = ?' for field in _TEXT_FIELDS)}"
        " WHERE id = ? AND account_id = ? AND (song_id = '' OR song_id LIKE 'srv:%')",
        (
            entry.get("duration") or 0,
            *(entry.get(field) or "" for field in _TEXT_FIELDS),
            entry["id"],
            account_id,
        ),
    )


def receive_listens(
    account: Account, listens: list[dict], backfill: bool = False, now: float | None = None
) -> int:
    """Stores plays a paired device made, returning how many were new.

    `ts` comes from outside here, unlike record(): it was stamped by the
    device's own connect, and anything further ahead than a day is a broken
    clock rather than a play."""
    now = time.time() if now is None else now
    latest = now + _DAY_SECONDS
    stored = 0
    with _lock, _database() as conn:
        account_id = _account_id(conn, account)
        first_before = _first_own_play(conn, account_id)
        for entry in listens:
            if entry["ts"] > latest or _is_same_play(conn, account_id, entry):
                continue
            new = _insert_listens(conn, account_id, [{**entry, "source": _OWN_SOURCE}])
            stored += new
            if not new:
                _name_song(conn, account_id, entry)
        first_after = _first_own_play(conn, account_id)
        if first_after is not None and first_after != first_before:
            # The rule replace_imported() applies: an import only ever covers
            # what is older than Beacon's first own play, and that just moved.
            _delete_listens(conn, account_id, "source != ? AND ts >= ?", (_OWN_SOURCE, first_after))
        if backfill and stored:
            # A desktop's whole past arriving is not a moment either.
            _forget_streak(conn, account_id)
    return stored


def unsent_listens(account: Account, limit: int) -> list[dict]:
    """Beacon's own plays the paired server has not acknowledged, oldest
    first. Only this account's: a desktop can have held another login."""
    with _lock, _database() as conn:
        rows = conn.execute(
            "SELECT listens.* FROM listens JOIN accounts ON accounts.id = account_id"
            f" WHERE {_FIND_ACCOUNT} AND source = ? AND sent_at IS NULL ORDER BY ts LIMIT ?",
            (*account, _OWN_SOURCE, limit),
        ).fetchall()
    return [{field: row[field] for field in _WIRE_FIELDS} for row in rows]


def mark_sent(ids: list[str], now: float | None = None) -> None:
    stamp = int(time.time() if now is None else now)
    with _lock, _database() as conn:
        conn.executemany(
            "UPDATE listens SET sent_at = ? WHERE id = ?", ((stamp, id_) for id_ in ids)
        )


def forget_sent(account: Account) -> None:
    """A new pairing may be with a different server. Sending a play again to
    the same one changes nothing, so this needs no way of telling them apart."""
    with _lock, _database() as conn:
        conn.execute(
            "UPDATE listens SET sent_at = NULL WHERE account_id ="
            f" (SELECT id FROM accounts WHERE {_FIND_ACCOUNT})",
            account,
        )


def count_unsent(account: Account) -> int:
    with _lock, _database() as conn:
        return conn.execute(
            "SELECT COUNT(*) FROM listens JOIN accounts ON accounts.id = account_id"
            f" WHERE {_FIND_ACCOUNT} AND source = ? AND sent_at IS NULL",
            (*account, _OWN_SOURCE),
        ).fetchone()[0]


# A log holds far fewer distinct names than plays, and normalising every play
# afresh was nearly all of a Stats page's wait: 6 s for 200k plays, under 2 s
# cached. Bounded so an endless stream of new names cannot grow it forever.
@lru_cache(maxsize=1 << 16)
def _name_key(value: str) -> str:
    return normalize(value) or value.casefold().strip()


def _top(listens: list[dict], key_of, describe) -> list[dict]:
    """The most played groups. The newest entry describes a group, and only
    Beacon's own entries carry ids, so a group is described by one of those
    wherever it has one."""
    counts: Counter[str] = Counter()
    described: dict[str, dict] = {}
    for entry in listens:
        key = key_of(entry)
        if not key:
            continue
        counts[key] += 1
        if key not in described or entry.get("source") == "beacon":
            described[key] = entry
    return [
        {"id": key, "value": value, **describe(described[key])}
        for key, value in counts.most_common(_TOP_N)
    ]


def _charts(listens: list[dict]) -> dict:
    def pair(entry: dict, field: str) -> str | None:
        name = entry.get(field) or ""
        artist = entry.get("artist") or ""
        return f"{_name_key(artist)}|{_name_key(name)}" if name and artist else None

    return {
        "songs": _top(
            listens,
            lambda e: pair(e, "title"),
            lambda e: {
                "label": e.get("title", ""),
                "sublabel": e.get("artist", ""),
                "album_id": e.get("album_id", ""),
                "cover_art_id": e.get("cover_art_id", ""),
            },
        ),
        "artists": _top(
            listens,
            lambda e: _name_key(e.get("artist") or ""),
            lambda e: {"label": e.get("artist", ""), "artist_id": e.get("artist_id", "")},
        ),
        "albums": _top(
            listens,
            lambda e: pair(e, "album"),
            lambda e: {
                "label": e.get("album", ""),
                "sublabel": e.get("artist", ""),
                "album_id": e.get("album_id", ""),
                "cover_art_id": e.get("cover_art_id", ""),
            },
        ),
        "genres": _top(
            listens,
            lambda e: _name_key(e.get("genre") or ""),
            lambda e: {"label": e.get("genre", "")},
        ),
    }


def history_page(
    account: Account,
    cursor: str | None = None,
    since: int | None = None,
    until: int | None = None,
    limit: int = 100,
) -> dict:
    """Plays in order of arrival, for an app following the log. By time played
    would be wrong: a desktop that was offline delivers plays days old, and
    someone paging by date would never see them.

    The position is the rowid, which only holds while rows are not removed
    (SQLite reuses the highest ones, and an import can be replaced). So a
    cursor carries the account's epoch and raises StaleCursor once rows have
    gone. Nothing in connect may VACUUM this table: on one without an INTEGER
    PRIMARY KEY, that may renumber the rowids.

    Raises StaleCursor for a cursor from before a removal."""
    where = ["listens.rowid > ?", "account_id = ?"]
    with _lock, _database() as conn:
        row = conn.execute(
            f"SELECT id, history_epoch FROM accounts WHERE {_FIND_ACCOUNT}", account
        ).fetchone()
        if row is None:
            return {"items": [], "next_cursor": "0.0", "more": False}
        account_id, epoch = row["id"], row["history_epoch"]
        after = 0
        if cursor is not None:
            cursor_epoch, _, position = cursor.partition(".")
            if int(cursor_epoch) != epoch:
                raise StaleCursor
            after = int(position)
        params: list[int] = [after, account_id]
        if since is not None:
            where.append("ts >= ?")
            params.append(since)
        if until is not None:
            where.append("ts <= ?")
            params.append(until)
        rows = conn.execute(
            "SELECT rowid AS position, * FROM listens WHERE "
            + " AND ".join(where)
            + " ORDER BY rowid LIMIT ?",
            (*params, limit + 1),
        ).fetchall()
    page = rows[:limit]
    last = page[-1]["position"] if page else after
    return {
        "items": [{field: row[field] for field in _HISTORY_FIELDS} for row in page],
        "next_cursor": f"{epoch}.{last}",
        "more": len(rows) > limit,
    }


# What the summary and the charts read of a play. Only these: with years
# imported, every column more is a noticeable part of the Stats page's wait.
_STATS_FIELDS = ("ts", "source", *_TEXT_FIELDS)


def _read_listens(account: Account, since: float | None = None) -> list[dict]:
    """Oldest first, from `since` on if given. An unreadable database reads as
    an empty log: a page of statistics is no reason to fail."""
    window, params = ("", account) if since is None else (" AND ts >= ?", (*account, since))
    try:
        with _lock, _database() as conn:
            rows = conn.execute(
                f"SELECT {', '.join(_STATS_FIELDS)} FROM listens"
                f" JOIN accounts ON accounts.id = account_id WHERE {_FIND_ACCOUNT}{window}"
                " ORDER BY ts",
                params,
            ).fetchall()
    except (OSError, sqlite3.Error) as e:
        logger.warning(f"[play-history] reading the log failed: {e}")
        return []
    return [dict(row) for row in rows]


# A day with more plays than this is a party left running, and nobody
# scrolls past the first thousand of it.
MAX_PLAYS_LISTED = 1000
_PLAY_FIELDS = (*_HISTORY_FIELDS, "cover_art_id")


def plays_between(account: Account, since: int, until: int) -> dict:
    """Every play from `since` up to but not including `until`, in the order
    played, for the Stats page's look at one day. The bounds come from the
    browser: only it knows where the listener's day begins."""
    try:
        with _lock, _database() as conn:
            rows = conn.execute(
                "SELECT listens.* FROM listens JOIN accounts ON accounts.id = account_id"
                f" WHERE {_FIND_ACCOUNT} AND ts >= ? AND ts < ? ORDER BY ts LIMIT ?",
                (*account, since, until, MAX_PLAYS_LISTED + 1),
            ).fetchall()
    except (OSError, sqlite3.Error) as e:
        logger.warning(f"[play-history] reading the log failed: {e}")
        rows = []
    return {
        "items": [{field: row[field] for field in _PLAY_FIELDS} for row in rows[:MAX_PLAYS_LISTED]],
        "more": len(rows) > MAX_PLAYS_LISTED,
    }


def summary(account: Account, now: float | None = None) -> dict:
    """Timestamps rather than days: only the browser knows the listener's
    time zone."""
    now = time.time() if now is None else now
    listens = _read_listens(account)
    own = [entry for entry in listens if entry["source"] == _OWN_SOURCE]
    since = now - _RECENT_DAYS * _DAY_SECONDS
    recent = Counter(e["song_id"] for e in own if e["ts"] >= since and e.get("song_id"))
    return {
        "available": True,
        "total": len(listens),
        "timestamps": [e["ts"] for e in listens],
        "live_since": min((e["ts"] for e in own), default=None),
        "recent_plays": dict(recent),
        "top": _charts(listens),
    }


def period_charts(account: Account, period: str, now: float | None = None) -> dict:
    """The charts over one window of the log, for the Stats page's period
    picker. Rolling windows counted back from now, not calendar periods: the
    page's whole year view is rolling too, and a "this month" that resets on
    the first would make the charts jump for no musical reason. An unknown
    period falls back to all-time rather than returning nothing."""
    now = time.time() if now is None else now
    days = PERIOD_DAYS.get(period)
    listens = _read_listens(account, None if days is None else now - days * _DAY_SECONDS)
    return {"period": period, "total": len(listens), "top": _charts(listens)}


def _merged_top(server: list[dict], unsent: list[dict]) -> list[dict]:
    merged = {item["id"]: dict(item) for item in server}
    for item in unsent:
        if item["id"] in merged:
            merged[item["id"]]["value"] += item["value"]
        else:
            merged[item["id"]] = item
    return sorted(merged.values(), key=lambda item: -item["value"])[:_TOP_N]


def with_unsent(account: Account, server: dict, now: float | None = None) -> dict:
    """The server's summary plus what it has not received yet, so a song just
    played counts at once."""
    now = time.time() if now is None else now
    unsent = unsent_listens(account, limit=-1)
    if not unsent:
        return server
    recent = Counter(server.get("recent_plays") or {})
    since = now - _RECENT_DAYS * _DAY_SECONDS
    recent.update(e["song_id"] for e in unsent if e["ts"] >= since and e.get("song_id"))
    earliest = min(e["ts"] for e in unsent)
    live_since = server.get("live_since")
    charts = _charts([{**entry, "source": _OWN_SOURCE} for entry in unsent])
    top = server.get("top") or {}
    return {
        **server,
        "total": server.get("total", 0) + len(unsent),
        "timestamps": sorted([*server.get("timestamps", []), *(e["ts"] for e in unsent)]),
        "live_since": earliest if live_since is None else min(live_since, earliest),
        "recent_plays": dict(recent),
        "top": {name: _merged_top(top.get(name, []), items) for name, items in charts.items()},
    }


def with_unsent_charts(
    account: Account, server: dict, period: str, now: float | None = None
) -> dict:
    """The server's charts for one window plus what it has not received yet:
    the same rule with_unsent() applies to the summary."""
    now = time.time() if now is None else now
    days = PERIOD_DAYS.get(period)
    unsent = unsent_listens(account, limit=-1)
    if days is not None:
        since = now - days * _DAY_SECONDS
        unsent = [entry for entry in unsent if entry["ts"] >= since]
    if not unsent:
        return {**server, "period": period}
    charts = _charts([{**entry, "source": _OWN_SOURCE} for entry in unsent])
    top = server.get("top") or {}
    return {
        **server,
        "period": period,
        "total": server.get("total", 0) + len(unsent),
        "top": {name: _merged_top(top.get(name, []), items) for name, items in charts.items()},
    }


def with_unsent_plays(account: Account, server: dict, since: int, until: int) -> dict:
    """The server's plays of a window plus this desktop's not yet received
    ones. A listen keeps its id across machines, so one the server already
    has but not acknowledged yet is not listed twice."""
    items = list(server.get("items") or [])
    known = {item.get("id") for item in items}
    for entry in unsent_listens(account, limit=-1):
        if since <= entry["ts"] < until and entry["id"] not in known:
            items.append({**entry, "source": _OWN_SOURCE})
    items.sort(key=lambda item: item.get("ts", 0))
    more = bool(server.get("more")) or len(items) > MAX_PLAYS_LISTED
    return {"items": items[:MAX_PLAYS_LISTED], "more": more}
