"""core/data_migration.py - from the data directory of Beacon 1 to today's.

Up to then every module kept a file of its own side by side in
CONNECT_DATA_DIR, some of them shared by all accounts. Now there is
beacon.json and secrets.json for the installation, a folder per server and
user (core/accounts.py), and the rest in folders by what it is
(docs/plans/data-directory.md). Beacon's own library moves its files itself.

run() is called once at startup, before anything reads a file:

1. Everything is written at its new place, the old files untouched.
2. It is read back through the modules that use it from now on, and compared.
   A difference stops connect with the old files as they were; the next start
   begins again.
3. beacon.json gets the number of the layout: from here on the new files
   count.
4. The old ones move to migration-backup-<date>/, for whoever wants to go
   back to the version before. Caches move to their new place instead.
"""

import json
import logging
import os
import shutil
import sqlite3
import time
from collections.abc import Callable

from core import (
    account_settings,
    accounts,
    api_keys,
    audiomuse,
    cast_permissions,
    client_id,
    external_source,
    log_level,
    radio_stations,
)
from core.paths import data_dir
from core.store import Document, installation, installation_secrets, section

logger = logging.getLogger("connect.data_migration")

LAYOUT = 2

# Old name -> new place. Copied, so that the old one can go into the backup.
_COPIED = {
    "airplay_credentials.json": ("pairings", "airplay.json"),
    "hue_lights.json": ("pairings", "hue.json"),
    "server_link.json": ("pairings", "server-link.json"),
    "external_items.sqlite": ("external-items.sqlite",),
}
_CACHES = {
    "fanart_cache.json": "fanart.json",
    "fanart_images": "fanart",
    "radio-favicons": "radio-favicons",
    "radio_station_info_cache.json": "radio-station-info.json",
    "recommendations_cache.json": "recommendations.json",
    "login_backdrops.json": "login-backdrops.json",
}
_KEY_FILES = {
    f"{service}_api_key{suffix}": (section_name, service)
    for service in api_keys.SERVICES
    for suffix, section_name in ((".txt", "api_keys"), (".shared.txt", "shared_api_keys"))
}
# Keys of services Beacon no longer uses: only into the backup.
_RETIRED_KEY_FILES = ("lastfm_api_key.txt", "lastfm_api_key.shared.txt")
_URL_FILES = {
    "audiomuse_url.txt": "audiomuse_url",
    "audiomuse_url.shared.txt": "shared_audiomuse_url",
}
# Merged into the new documents.
_MERGED = (
    "account_settings.json",
    "linked_servers.json",
    "login_addresses.json",
    "login_access.json",
    "cast_permissions.json",
    "radio_stations.json",
    "external_sources.json",
    "external_source.json",
    "log_level.txt",
    *client_id.OLD_FILES.values(),
    *_KEY_FILES,
    *_RETIRED_KEY_FILES,
    *_URL_FILES,
)
# What goes into the backup; in beacon.json while files are still to be moved.
_BACKUP = "migration_backup"


class MigrationFailed(Exception):
    """The old files are untouched, and the next start tries again."""


def _old(name: str) -> str:
    return os.path.join(data_dir(), name)


def _text(name: str) -> str:
    try:
        with open(_old(name), encoding="utf-8") as f:
            return f.read().strip()
    except FileNotFoundError:
        return ""
    except ValueError:
        logger.warning(f"[migration] {name} is damaged and stays in the backup only")
        return ""


def _json(name: str, kind: type):
    """The contents, or an empty `kind` for a file that is not there or was
    damaged before: that one had no effect any more either."""
    text = _text(name)
    if not text:
        return kind()
    try:
        data = json.loads(text)
    except ValueError:
        data = None
    if not isinstance(data, kind):
        logger.warning(f"[migration] {name} is damaged and stays in the backup only")
        return kind()
    return data


def _spellings() -> dict[tuple[str, str, str], str]:
    """(server type, address, casefolded name) -> the name, for every account
    the old files know unfolded; first the names the servers confirmed."""
    names: dict[tuple[str, str, str], str] = {}

    def add(server_type: object, address: object, name: object) -> None:
        if all(isinstance(part, str) for part in (server_type, address, name)):
            key = (server_type.lower(), accounts.normalize_server_url(address), name.casefold())
            names.setdefault(key, name)

    for server, known in section(_json("cast_permissions.json", dict), "known").items():
        server_type, _, address = server.partition("|")
        for name in known if isinstance(known, list) else []:
            add(server_type, address, name)
    for entry in _json("account_settings.json", dict).values():
        who = section(entry, "identity") if isinstance(entry, dict) else {}
        add(who.get("server_type"), who.get("server_url"), who.get("username"))
    return names


class _Contents:
    """What the old files say, as the documents it becomes."""

    def __init__(self) -> None:
        self._spellings = _spellings()
        self.documents: dict[str, tuple[Document, dict]] = {}
        #: What each module has to answer afterwards. Both sides are asked
        #: when checking: two old entries can end up in one new.
        self.expected: list[tuple[str, Callable[[], object], Callable[[], object]]] = []

    def document(self, document: Document) -> dict:
        return self.documents.setdefault(document.path, (document, {}))[1]

    def spelled(self, server_type: str, address: str, name: str) -> str:
        """The old files had the names casefolded, which is "strauss" for an
        account called "Strauß": as somebody signed in with it."""
        key = (server_type.lower(), accounts.normalize_server_url(address), name)
        return self._spellings.get(key, name)

    def expect(self, what: str, read: Callable[[], object], value: Callable[[], object]) -> None:
        self.expected.append((what, read, value))


def _account(key: str) -> tuple[str, str, str] | None:
    parts = key.split("|", 2)
    return (parts[0], parts[1], parts[2]) if len(parts) == 3 else None


def _settings(contents: _Contents) -> None:
    """One account could have two entries, its address once with http and
    once with https, or its name in capitals: joined, and where they differ
    the one made later counts."""
    for entry in _json("account_settings.json", dict).values():
        if not isinstance(entry, dict):
            continue
        who = section(entry, "identity")
        parts = [who.get(name) for name in ("server_type", "server_url", "username")]
        if not all(isinstance(part, str) for part in parts):
            logger.warning("[migration] Settings without an account stay in the backup only")
            continue
        data = contents.document(accounts.settings(*parts))
        data["identity"] = accounts.identity(*parts)
        own = {name: value for name, value in entry.items() if name != "identity"}
        data["settings"] = {**section(data, "settings"), **own}
        contents.expect(
            "account settings",
            lambda parts=parts: account_settings.load(*parts),
            lambda data=data: data["settings"],
        )


def _secrets(contents: _Contents) -> None:
    for key, value in _json("linked_servers.json", dict).items():
        _secret(contents, key, "linked_servers", value, list)
    for key, value in _json("login_access.json", dict).items():
        _secret(contents, key, "login_access", value, list)
    for key, value in _json("login_addresses.json", dict).items():
        _secret(contents, key, "login_address", value, dict)


def _secret(contents: _Contents, who: str, name: str, value, kind: type) -> None:
    account = _account(who)
    if account is None or not isinstance(value, kind) or not value:
        return
    account = (*account[:2], contents.spelled(*account))
    document = accounts.secrets(*account)
    data = contents.document(document)
    data["identity"] = accounts.identity(*account)
    data[name] = [*data.get(name, []), *value] if kind is list else value
    contents.expect(name.replace("_", " "), lambda: document.read().get(name), lambda: data[name])


def _cast_rules(contents: _Contents) -> None:
    old = _json("cast_permissions.json", dict)

    def server(key: str) -> tuple[str, str, dict] | None:
        kind, separator, address = key.partition("|")
        if not separator:
            return None
        data = contents.document(accounts.server(kind, address))
        data.update(server_type=kind, server_url=address)
        return kind, address, data

    for key, entry in section(old, "servers").items():
        found = server(key)
        if found and isinstance(entry, dict):
            kind, address, data = found
            data["cast"] = entry
            contents.expect(
                "casting rules",
                lambda kind=kind, address=address: cast_permissions._server_entry(kind, address),
                lambda data=data: data["cast"],
            )
    for key, names in section(old, "known").items():
        found = server(key)
        if found and isinstance(names, list):
            kind, address, data = found
            data["known_accounts"] = names
            contents.expect(
                "known accounts",
                lambda kind=kind, address=address: cast_permissions.known_accounts(kind, address),
                lambda data=data: [n for n in data["known_accounts"] if isinstance(n, str) and n],
            )
    for token, entry in section(old, "plex_tokens").items():
        if not isinstance(entry, dict) or not isinstance(entry.get("server"), str):
            continue
        address, username = entry["server"], entry.get("username")
        document = accounts.server("plex", address)
        data = contents.document(document)
        data.update(server_type="plex", server_url=address)
        data.setdefault("plex_tokens", {})[token] = username
        contents.expect(
            "Plex accounts",
            lambda document=document, token=token: section(document.read(), "plex_tokens").get(
                token
            ),
            lambda username=username: username,
        )


def _installation(contents: _Contents) -> None:
    data = contents.document(installation())
    secrets = contents.document(installation_secrets())

    level = _text("log_level.txt").upper()
    if level in log_level.LEVELS:
        data["log_level"] = level
        contents.expect("log level", log_level._load_persisted, lambda: level)

    stations = _json("radio_stations.json", list)
    if stations:
        data["radio_stations"] = stations
        contents.expect("radio stations", radio_stations.list_stations, lambda: stations)

    for name, file in client_id.OLD_FILES.items():
        value = _text(file)
        if value:
            data["ids"] = {**section(data, "ids"), name: value}
            contents.expect(
                "ids", lambda name=name: client_id.stored_id(name), lambda value=value: value
            )

    for file, (kind, service) in _KEY_FILES.items():
        key = _text(file)
        if key:
            secrets.setdefault(kind, {})[service] = key
            contents.expect(
                "API keys",
                lambda kind=kind, service=service: api_keys._read(kind, service),
                lambda key=key: key,
            )
    for file, name in _URL_FILES.items():
        url = _text(file)
        if url:
            data[name] = url
            contents.expect(
                "AudioMuse address", lambda name=name: audiomuse._read(name), lambda url=url: url
            )

    _sources(contents, data, secrets)


def _sources(contents: _Contents, data: dict, secrets: dict) -> None:
    old = _json("external_sources.json", dict)
    if not old:
        # A single one, from before there could be several.
        single = _json("external_source.json", dict)
        if single.get("base_url"):
            old = {"sources": [{**single, "id": os.urandom(4).hex()}]}
    entries = old.get("sources")
    sources = [
        source
        for source in map(external_source._clean, entries if isinstance(entries, list) else [])
        if source
    ]
    removed = external_source._clean_removed(old.get("removed"), time.time())
    if not sources and not removed:
        return
    data["external_sources"] = {
        "sources": [{k: v for k, v in s.items() if k != "token"} for s in sources],
        "removed": removed,
    }
    tokens = {source["id"]: source["token"] for source in sources if source["token"]}
    if tokens:
        secrets["external_source_tokens"] = tokens
    contents.expect("external sources", external_source.load_sources, lambda: sources)


def _finish_interrupted_write(path: str) -> None:
    """Has SQLite take back what a crash left half written; a copy without
    the journal beside it would be a damaged one."""
    if not os.path.exists(f"{path}-journal"):
        return
    try:
        conn = sqlite3.connect(path)
        try:
            conn.execute("SELECT count(*) FROM sqlite_master").fetchone()
        finally:
            conn.close()
    except sqlite3.Error as e:
        logger.warning(f"[migration] {path} is damaged: {e}")


def _copy_files() -> None:
    for name, place in _COPIED.items():
        if not os.path.isfile(_old(name)):
            continue
        _finish_interrupted_write(_old(name))
        new = os.path.join(data_dir(), *place)
        os.makedirs(os.path.dirname(new), exist_ok=True)
        shutil.copy2(_old(name), new)
        with open(_old(name), "rb") as before, open(new, "rb") as after:
            if before.read() != after.read():
                raise MigrationFailed(f"{name} was not copied completely")


def _write(contents: _Contents) -> None:
    for document, data in contents.documents.values():
        if data:
            document.replace(data)


def _same(a: object, b: object) -> bool:
    # As JSON: a NaN somewhere is not equal to itself.
    return json.dumps(a, sort_keys=True) == json.dumps(b, sort_keys=True)


def _check(contents: _Contents) -> None:
    for document, data in contents.documents.values():
        if not _same(document.read(), data):
            raise MigrationFailed(f"{document.path} does not hold what was written")
    for what, read, value in contents.expected:
        if not _same(read(), value()):
            raise MigrationFailed(f"{what} did not arrive as they were")


def _new_backup() -> str:
    """A folder nobody else can read: the old files held logins."""
    name = wanted = f"migration-backup-{time.strftime('%Y-%m-%d')}"
    number = 1
    while True:
        try:
            os.mkdir(_old(name), 0o700)
            return name
        except FileExistsError:
            number += 1
            name = f"{wanted}-{number}"


def _free(path: str) -> str:
    """`path`, or with a number where the backup has one by that name: an
    older version, started again in between, wrote the file anew."""
    number, free = 1, path
    while os.path.lexists(free):
        number += 1
        free = f"{path}.{number}"
    return free


def _remove(path: str) -> None:
    if os.path.isdir(path) and not os.path.islink(path):
        shutil.rmtree(path)
    else:
        os.unlink(path)


def _tidy_up(backup: str) -> None:
    """What is left of the old layout. Interrupted, or where a file will not
    move, the next start goes on."""
    left = False
    moves = [(name, (backup, name)) for name in (*_MERGED, *_COPIED)]
    moves += [(old, ("beacon-cache", new)) for old, new in _CACHES.items()]
    for name, place in moves:
        new = os.path.join(data_dir(), *place)
        if not os.path.lexists(_old(name)):
            continue
        try:
            os.makedirs(os.path.dirname(new), exist_ok=True)
            if name in _CACHES and os.path.lexists(new):
                # Started anew since; two are not worth keeping.
                _remove(_old(name))
            else:
                os.replace(_old(name), _free(new))
        except OSError as e:
            left = True
            logger.warning(f"[migration] {name} could not be moved: {e}")
    if left:
        logger.warning("[migration] What could not be moved is tried again at the next start")
    else:
        installation().update(lambda data: data.pop(_BACKUP, None))


def run() -> None:
    """Raises MigrationFailed, with the old files as they were."""
    document = installation()
    if document.is_damaged():
        # It said how far the migration got. Beside it lie today's files, and
        # old ones must not be written over them.
        document.move_aside()
        document.update(lambda data: data.update(layout=LAYOUT))
        return
    current = document.read()
    layout = current.get("layout")
    if isinstance(layout, int) and layout >= LAYOUT:
        if layout > LAYOUT:
            logger.warning("[migration] The data directory is from a newer version of Beacon")
        if isinstance(current.get(_BACKUP), str):
            _tidy_up(current[_BACKUP])
        return

    if not any(os.path.lexists(_old(name)) for name in (*_MERGED, *_COPIED, *_CACHES)):
        document.update(lambda data: data.update(layout=LAYOUT))
        return

    logger.info("[migration] Moving the data directory to its new layout")
    try:
        contents = _Contents()
        if layout is None:
            # Not from an attempt before: somebody wrote it, and it stays
            # where the old files say nothing else.
            contents.document(document).update(current)
        _settings(contents)
        _secrets(contents)
        _cast_rules(contents)
        _installation(contents)
        contents.document(installation())["layout"] = 1
        _write(contents)
        _copy_files()
        _check(contents)
        backup = _new_backup()
        installation().update(
            lambda data: data.update({"layout": LAYOUT, _BACKUP: backup}), must_save=True
        )
    except MigrationFailed:
        raise
    except Exception as e:
        raise MigrationFailed(repr(e)) from e
    _tidy_up(backup)
    logger.info(f"[migration] Done and checked. The old files are in {_old(backup)}")
