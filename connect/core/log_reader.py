"""The logs for the log view under Settings > System, read as entries and
filtered here rather than in the browser: a filter has to cover the whole
20 MB, not the end that would fit through to a phone.

Three files can be there. connect's own (`connect.log`, rotated once to
`.1`), and in the desktop app the window's (`main.log` for this start,
`main.log.old` for the one before - src/main/index.ts), which carries
connect's output too, plus what the app itself had to say. They share a
folder, since the desktop app points connect's data folder at its own.

Times are the log's own wall clock, compared as text: a server in another
time zone filters by its time, which is also what its lines say.
"""

import os
import re
from dataclasses import dataclass, field
from datetime import datetime

from core import paths

#: The line connect writes first on every start (main.py), so the view can
#: show where it restarted.
START_MARKER = "[start] connect is starting"

#: The newest this many matching entries go out at once.
LIMIT = 3000

_LEVELS = "TRACE|DEBUG|INFO|WARNING|ERROR|CRITICAL"
_PROBLEMS = {"WARNING", "ERROR", "CRITICAL"}
# connect.log: main.py's _LOG_FORMAT with a dated timestamp. The logger name
# is padded to nine, so the message follows after one space or several.
_CONNECT_LINE = re.compile(
    rf"^(\d{{4}}-\d{{2}}-\d{{2}}) (\d{{2}}:\d{{2}}:\d{{2}}) ({_LEVELS})\s+(\S+)(?:\s+(.*))?$"
)
# main.log: an ISO time in UTC and the console method, then the text.
_APP_LINE = re.compile(
    r"^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z) \[(log|warn|error)\] (.*)$"
)
# ...where connect's own lines arrive whole, behind a "[connect]" tag.
_APP_CONNECT = re.compile(rf"^\[connect\] \d{{2}}:\d{{2}}:\d{{2}} ({_LEVELS})\s+(\S+)(?:\s+(.*))?$")
_APP_TAG = re.compile(r"^\[([\w-]+)\]\s*(.*)$")
_APP_LEVELS = {"log": "INFO", "warn": "WARNING", "error": "ERROR"}
# Colour codes, when connect's output reached the app with them.
_ANSI = re.compile(r"\x1b\[[0-9;]*m")


@dataclass
class Entry:
    #: `YYYY-MM-DDTHH:MM:SS`; empty for lines before the first dated one.
    t: str
    level: str
    source: str
    message: str
    more: list[str] = field(default_factory=list)
    #: Where it starts: which file of the source, and the byte there.
    file: int = 0
    pos: int = 0

    def as_dict(self) -> dict:
        return {
            "key": f"{self.file}:{self.pos}",
            "t": self.t,
            "level": self.level,
            "source": self.source,
            "message": self.message,
            "more": self.more,
            "restart": self.message == START_MARKER,
            "live": self.file == _CURRENT,
            "pos": self.pos,
        }


# ── Which files ─────────────────────────────────────────────────────────────

#: The file a live view follows; older parts get file index -1.
_CURRENT = 0


def _folder() -> str:
    return os.path.dirname(paths.log_file())


def source_files(source: str) -> list[str]:
    """A source's files, oldest first, only those that exist."""
    folder = _folder()
    names = {
        "connect": ["connect.log.1", "connect.log"],
        "app": ["main.log"],
        "app-previous": ["main.log.old"],
    }.get(source, [])
    return [p for p in (os.path.join(folder, n) for n in names) if os.path.isfile(p)]


def sources() -> list[dict]:
    """What there is to choose from: connect's log always (even before it
    has a line), the app's only in the desktop app."""
    found = []
    for source in ("connect", "app", "app-previous"):
        files = source_files(source)
        if files or source == "connect":
            found.append({"id": source, "size": sum(os.path.getsize(p) for p in files)})
    return found


def _follows(source: str) -> bool:
    """Whether the source still grows: the previous start's file does not."""
    return source in ("connect", "app")


# ── Reading lines into entries ──────────────────────────────────────────────


def _app_time(iso: str) -> str:
    moment = datetime.fromisoformat(iso).astimezone()
    return moment.strftime("%Y-%m-%dT%H:%M:%S")


class _Parser:
    def __init__(self, app: bool):
        self.app = app
        self.entries: list[Entry] = []
        # main.log has no continuation lines of its own: a traceback comes
        # as more "[connect] ..." lines from the same write, which share
        # their timestamp to the millisecond with the line they belong to.
        self._last_stamp = ""
        self._last_from_connect = False

    def feed(self, line: str, file: int, pos: int) -> None:
        entry = self._app(line, file, pos) if self.app else self._connect(line, file, pos)
        if entry is not None:
            self.entries.append(entry)

    def _continue(self, text: str, file: int, pos: int) -> None:
        if self.entries:
            self.entries[-1].more.append(text)
        else:
            self.entries.append(Entry("", "", "", text, file=file, pos=pos))

    def _connect(self, line: str, file: int, pos: int) -> Entry | None:
        m = _CONNECT_LINE.match(line)
        if not m:
            self._continue(line, file, pos)
            return None
        date, time, level, source, message = m.groups()
        return Entry(f"{date}T{time}", level, source, message or "", file=file, pos=pos)

    def _app(self, line: str, file: int, pos: int) -> Entry | None:
        line = _ANSI.sub("", line)
        m = _APP_LINE.match(line)
        if not m:
            self._continue(line, file, pos)
            return None
        stamp, method, text = m.groups()
        inner = _APP_CONNECT.match(text)
        same_write = stamp == self._last_stamp
        self._last_stamp = stamp
        if inner:
            self._last_from_connect = True
            level, source, message = inner.groups()
            return Entry(_app_time(stamp), level, source, message or "", file=file, pos=pos)
        if same_write and self._last_from_connect and text.startswith("[connect] "):
            self._continue(text.removeprefix("[connect] "), file, pos)
            return None
        self._last_from_connect = False
        tag = _APP_TAG.match(text)
        source, message = tag.groups() if tag else ("app", text)
        return Entry(_app_time(stamp), _APP_LEVELS[method], source, message, file=file, pos=pos)


def _read(path: str, parser: _Parser, file: int, start: int = 0) -> int:
    """Feeds the file's whole lines from `start` on; returns where the last
    whole line ended, so a line still being written is read next time."""
    with open(path, "rb") as f:
        f.seek(start)
        data = f.read()
    end = data.rfind(b"\n") + 1
    pos = start
    for raw in data[:end].split(b"\n")[:-1]:
        parser.feed(raw.decode("utf-8", errors="replace").rstrip("\r"), file, pos)
        pos += len(raw) + 1
    return start + end


# ── Filtering ───────────────────────────────────────────────────────────────


@dataclass
class Filters:
    start: str = ""
    end: str = ""
    problems: bool = False
    categories: tuple[str, ...] = ()
    query: str = ""

    def in_range(self, e: Entry) -> bool:
        if not e.t:
            return not (self.start or self.end)
        return (not self.start or e.t >= self.start) and (not self.end or e.t <= self.end)

    def found(self, e: Entry) -> bool:
        wanted = self.query.strip().lower()
        return not wanted or any(wanted in part.lower() for part in (e.source, e.message, *e.more))

    def level_ok(self, e: Entry) -> bool:
        return not self.problems or e.level in _PROBLEMS

    def category_ok(self, e: Entry) -> bool:
        return not self.categories or e.source in self.categories


def _cursor(path: str, end: int) -> str:
    # The inode tells a rotation apart: after one, the same name is a new
    # file, and an offset into the old one means nothing there.
    return f"{os.stat(path).st_ino}:{end}"


def read(source: str, filters: Filters, limit: int = LIMIT) -> dict:
    """The newest `limit` entries that pass every filter, and for each
    filter the count it would give with the others applied - so the numbers
    beside the choices say what picking one would show."""
    files = source_files(source)
    parser = _Parser(app=source != "connect")
    end = 0
    for i, path in enumerate(files):
        file = _CURRENT if i == len(files) - 1 else -1
        end = _read(path, parser, file)

    categories: dict[str, int] = {}
    problems = 0
    matched: list[Entry] = []
    first = last = ""
    for e in parser.entries:
        if e.t:
            first = first or e.t
            last = e.t
        if not (filters.in_range(e) and filters.found(e)):
            continue
        if filters.level_ok(e) and e.source:
            categories[e.source] = categories.get(e.source, 0) + 1
        if filters.category_ok(e):
            if e.level in _PROBLEMS:
                problems += 1
            if filters.level_ok(e):
                matched.append(e)

    return {
        "entries": [e.as_dict() for e in matched[-limit:]],
        "matched": len(matched),
        "truncated": len(matched) > limit,
        "categories": dict(sorted(categories.items())),
        "problems": problems,
        "first": first,
        "last": last,
        "size": sum(os.path.getsize(p) for p in files),
        "cursor": _cursor(files[-1], end) if files and _follows(source) else None,
        "sources": sources(),
    }


def read_since(source: str, cursor: str, filters: Filters) -> dict:
    """What was written after `cursor`, through the same filters. The view
    replaces its own entries from `from_pos` on with these, which is how an
    entry whose traceback was still being written gets the rest of it."""
    files = source_files(source)
    if not files or not _follows(source):
        return {"reset": True}
    path = files[-1]
    try:
        inode, offset = (int(part) for part in cursor.split(":"))
    except ValueError:
        return {"reset": True}
    if os.stat(path).st_ino != inode or os.path.getsize(path) < offset:
        return {"reset": True}

    # From the start of the last entry already sent, not from the cursor:
    # lines appended to it since belong to it.
    start = _last_entry_start(path, offset, app=source != "connect")
    parser = _Parser(app=source != "connect")
    end = _read(path, parser, _CURRENT, start)
    fresh: list[Entry] = []
    # Counted once: only what starts past the cursor is new to the view.
    categories: dict[str, int] = {}
    problems = 0
    for e in parser.entries:
        if not (filters.in_range(e) and filters.found(e)):
            continue
        new = e.pos >= offset
        if new and filters.level_ok(e) and e.source:
            categories[e.source] = categories.get(e.source, 0) + 1
        if filters.category_ok(e):
            if new and e.level in _PROBLEMS:
                problems += 1
            if filters.level_ok(e):
                fresh.append(e)
    return {
        "from_pos": start,
        "entries": [e.as_dict() for e in fresh],
        "categories": categories,
        "problems": problems,
        "cursor": _cursor(path, end),
        "size": sum(os.path.getsize(p) for p in files),
    }


#: How far back a live read looks for the start of the last entry. A
#: traceback longer than this arrives as an entry of its own.
_LOOKBACK = 64 * 1024


def _last_entry_start(path: str, offset: int, app: bool) -> int:
    begin = max(0, offset - _LOOKBACK)
    with open(path, "rb") as f:
        f.seek(begin)
        data = f.read(offset - begin)
    parser = _Parser(app=app)
    pos = begin
    lines = data.split(b"\n")
    if begin > 0:
        # The first piece is part of a line: skip it.
        pos += len(lines[0]) + 1
        lines = lines[1:]
    for raw in lines[:-1]:
        parser.feed(raw.decode("utf-8", errors="replace").rstrip("\r"), _CURRENT, pos)
        pos += len(raw) + 1
    dated = [e for e in parser.entries if e.t]
    return dated[-1].pos if dated else offset


def chunks(source: str, chunk_size: int = 64 * 1024):
    """A whole source for the download, oldest part first, read as it goes
    so twenty megabytes never sit in memory at once."""
    for path in source_files(source):
        with open(path, "rb") as f:
            while chunk := f.read(chunk_size):
                yield chunk
