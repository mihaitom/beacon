"""core/store.py - the JSON files in the data directory.

Where each one lies: core/paths.py for the installation's two,
core/accounts.py for those of a server and its users.

A document is always replaced as a whole, never written in place, so a crash
or a full disk leaves the old one. One that does not parse is moved aside to
`<name>.corrupt` by the next write instead of being overwritten.
"""

import copy
import json
import logging
import os
import threading
from collections.abc import Callable

from core.paths import data_dir

logger = logging.getLogger("connect.store")

# One per file, for readers too: Windows refuses to replace a file somebody is
# just reading.
_locks: dict[str, threading.RLock] = {}


class DamagedFile(ValueError):
    """Parses, but is not what it should be."""


class Document:
    """One JSON object on disk. `private` for what holds credentials."""

    def __init__(self, path: str, private: bool = False):
        self.path = path
        self._lock = _locks.setdefault(path, threading.RLock())
        self._private = private

    def _parse(self) -> dict:
        """Raises ValueError for a damaged file, OSError for one that cannot
        be read just now."""
        try:
            with open(self.path, encoding="utf-8") as f:
                data = json.load(f)
        except FileNotFoundError:
            return {}
        if not isinstance(data, dict):
            raise DamagedFile("not a JSON object")
        return data

    def read(self) -> dict:
        """The contents, {} where there is nothing to read."""
        with self._lock:
            try:
                return self._parse()
            except (OSError, ValueError) as e:
                logger.warning(f"[store] Load failed: {self.path}: {e}")
                return {}

    def update(
        self,
        change: Callable[[dict], None],
        *,
        must_save: bool = False,
        keep_damaged: bool = False,
    ) -> dict:
        """Applies `change` to the contents, writes them if that made a
        difference, and returns what is on disk afterwards. A failure is
        logged, and raised with `must_save`: for what somebody set by hand
        and would otherwise take for saved. With `keep_damaged` a file that
        does not parse stays as it is and nothing is changed: for what is
        only noted in passing, which must not cost an administrator's rules."""
        with self._lock:
            try:
                data = self._parse()
            except ValueError as e:
                if keep_damaged:
                    logger.warning(f"[store] Load failed: {self.path}: {e}")
                    return {}
                self.move_aside()
                data = {}
            except OSError as e:
                # Nothing is written over what could not be read.
                logger.error(f"[store] Load failed: {self.path}: {e}")
                if must_save:
                    raise
                return {}
            before = copy.deepcopy(data)
            change(data)
            if data == before:
                return data
            try:
                self.replace(data)
            except OSError as e:
                logger.error(f"[store] Save failed: {self.path}: {e}")
                if must_save:
                    raise
                return before
            return data

    def is_damaged(self) -> bool:
        with self._lock:
            try:
                self._parse()
            except ValueError:
                return True
            except OSError:
                pass
            return False

    def move_aside(self) -> None:
        logger.error(f"[store] Damaged file, moving aside to {self.path}.corrupt")
        try:
            os.replace(self.path, f"{self.path}.corrupt")
        except OSError as e:
            logger.error(f"[store] Could not move it aside: {e}")

    def replace(self, data: dict) -> None:
        """Writes `data` as the whole contents. Raises OSError."""
        tmp = f"{self.path}.tmp"
        with self._lock:
            os.makedirs(os.path.dirname(self.path), exist_ok=True)
            try:
                # One left by a crash would keep the rights it had.
                if os.path.lexists(tmp):
                    os.unlink(tmp)
                mode = 0o600 if self._private else 0o644
                descriptor = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, mode)
                with open(descriptor, "w", encoding="utf-8") as f:
                    json.dump(data, f, indent=2)
                    f.flush()
                    os.fsync(f.fileno())
                os.replace(tmp, self.path)
            except OSError:
                try:
                    os.unlink(tmp)
                except OSError:
                    pass
                raise


def installation() -> Document:
    """What is set for the whole installation, and the layout's number
    (core/data_migration.py)."""
    return Document(os.path.join(data_dir(), "beacon.json"))


def installation_secrets() -> Document:
    """API keys and the external sources' tokens."""
    return Document(os.path.join(data_dir(), "secrets.json"), private=True)


def put(data: dict, section: str, name: str, value) -> None:
    """Sets `data[section][name]`, or removes it for an empty value, and the
    section with its last entry."""
    entries = data.get(section)
    entries = dict(entries) if isinstance(entries, dict) else {}
    if value:
        entries[name] = value
    else:
        entries.pop(name, None)
    if entries:
        data[section] = entries
    else:
        data.pop(section, None)


def section(data: dict, name: str) -> dict:
    """`data[name]` where it is an object, {} otherwise: a file edited by
    hand may hold anything."""
    value = data.get(name)
    return value if isinstance(value, dict) else {}
