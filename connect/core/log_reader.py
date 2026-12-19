"""connect's log for the log view under Settings > System, read as entries
and filtered here rather than in the browser: a filter has to cover the
whole 20 MB (`connect.log`, rotated once to `.1`), not the end that would
fit through to a phone. The desktop app's own log is the window's to read
(src/renderer/src/services/appLog.ts), on whichever machine it runs.

Times are the log's own wall clock, compared as text: a server in another
time zone filters by its time, which is also what its lines say.
"""

import os
import re
from dataclasses import dataclass, field
from datetime import datetime

from core import paths

#: The line connect writes first on every start (main.py), so the view can
#: show where it restarted. services/appLog.ts looks for it too.
START_MARKER = "[start] connect is starting"

#: The newest this many matching entries go out at once.
LIMIT = 3000

#: Bars in the timeline over the log: one per ~10 minutes of a busy evening,
#: still a readable width in a 960px dialog.
HISTOGRAM_BUCKETS = 72

_PROBLEMS = {"WARNING", "ERROR", "CRITICAL"}
# main.py's _LOG_FORMAT with a dated timestamp. The logger name is padded
# to nine, so the message follows after one space or several.
_LINE = re.compile(
    r"^(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2}:\d{2}) (TRACE|DEBUG|INFO|WARNING|ERROR|CRITICAL)"
    r"\s+(\S+)(?:\s+(.*))?$"
)

#: The file a live view follows; the rotated part gets file index -1.
_CURRENT = 0


@dataclass
class Entry:
    #: `YYYY-MM-DDTHH:MM:SS`; empty for lines before the first dated one.
    t: str
    level: str
    source: str
    message: str
    more: list[str] = field(default_factory=list)
    #: Where it starts: which file, and the byte there.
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


def log_files() -> list[str]:
    """The log, oldest part first, only the files that exist."""
    current = paths.log_file()
    return [p for p in (f"{current}.1", current) if os.path.isfile(p)]


# ── Reading lines into entries ──────────────────────────────────────────────


class _Parser:
    def __init__(self):
        self.entries: list[Entry] = []

    def feed(self, line: str, file: int, pos: int) -> None:
        m = _LINE.match(line)
        if m:
            date, time, level, source, message = m.groups()
            self.entries.append(
                Entry(f"{date}T{time}", level, source, message or "", file=file, pos=pos)
            )
        elif self.entries:
            # A traceback, or anything else logged over several lines.
            self.entries[-1].more.append(line)
        else:
            self.entries.append(Entry("", "", "", line, file=file, pos=pos))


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

    def passes(self, e: Entry) -> bool:
        return self.in_range(e) and self.found(e) and self.category_ok(e) and self.level_ok(e)


def _filter(entries: list[Entry], filters: Filters, since: int | None = None):
    """The entries that pass every filter, and for each filter the count it
    would give with the others applied - so the numbers beside the choices
    say what picking one would show. With `since`, only entries from that
    byte of the current file on are counted, for a view adding to what it
    has."""
    matched: list[Entry] = []
    categories: dict[str, int] = {}
    problems = 0
    for e in entries:
        if not (filters.in_range(e) and filters.found(e)):
            continue
        new = since is None or (e.file == _CURRENT and e.pos >= since)
        if new and filters.level_ok(e) and e.source:
            categories[e.source] = categories.get(e.source, 0) + 1
        if filters.category_ok(e):
            if new and e.level in _PROBLEMS:
                problems += 1
            if filters.level_ok(e):
                matched.append(e)
    return matched, categories, problems


def _histogram(entries: list[Entry], filters: Filters) -> list[list[int]]:
    """The whole log's span cut into equal slices, and per slice how many
    entries, warnings and errors pass the filters other than the time span
    and the level: the timeline is where a span is picked, and it shows
    the problems in colour whatever the level filter says."""
    dated = [e for e in entries if e.t]
    buckets = [[0, 0, 0] for _ in range(HISTOGRAM_BUCKETS)]
    if not dated:
        return []
    first = datetime.fromisoformat(dated[0].t).timestamp()
    span = max(1.0, datetime.fromisoformat(dated[-1].t).timestamp() - first)
    for e in dated:
        if not (filters.category_ok(e) and filters.found(e)):
            continue
        at = (datetime.fromisoformat(e.t).timestamp() - first) / span
        # Clamped: an hour that happens twice when the clocks go back puts
        # a line before the first one.
        bucket = buckets[min(HISTOGRAM_BUCKETS - 1, max(0, int(at * HISTOGRAM_BUCKETS)))]
        bucket[2 if e.level in ("ERROR", "CRITICAL") else 1 if e.level == "WARNING" else 0] += 1
    return buckets


def _cursor(path: str, end: int) -> str:
    # The inode tells a rotation apart: after one, the same name is a new
    # file, and an offset into the old one means nothing there.
    return f"{os.stat(path).st_ino}:{end}"


def read(filters: Filters, limit: int = LIMIT) -> dict:
    """The newest `limit` entries that pass the filters, with the counts."""
    files = log_files()
    parser = _Parser()
    end = 0
    for i, path in enumerate(files):
        end = _read(path, parser, _CURRENT if i == len(files) - 1 else -1)

    matched, categories, problems = _filter(parser.entries, filters)

    dated = [e.t for e in parser.entries if e.t]
    return {
        "entries": [e.as_dict() for e in matched[-limit:]],
        "matched": len(matched),
        "truncated": len(matched) > limit,
        "categories": dict(sorted(categories.items())),
        "problems": problems,
        "first": dated[0] if dated else "",
        "last": dated[-1] if dated else "",
        # Over `first` to `last`; normal entries, warnings, errors.
        "histogram": _histogram(parser.entries, filters),
        "restarts": [e.t for e in parser.entries if e.message == START_MARKER],
        "size": sum(os.path.getsize(p) for p in files),
        "cursor": _cursor(files[-1], end) if files else None,
    }


def read_since(cursor: str, filters: Filters) -> dict:
    """What was written after `cursor`, through the same filters. The view
    replaces its own entries from `from_pos` on with these, which is how an
    entry whose traceback was still being written gets the rest of it."""
    files = log_files()
    if not files:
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
    start = _last_entry_start(path, offset)
    parser = _Parser()
    end = _read(path, parser, _CURRENT, start)
    # Counted once: only what starts past the cursor is new to the view.
    fresh, categories, problems = _filter(parser.entries, filters, since=offset)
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


def _last_entry_start(path: str, offset: int) -> int:
    begin = max(0, offset - _LOOKBACK)
    with open(path, "rb") as f:
        f.seek(begin)
        data = f.read(offset - begin)
    parser = _Parser()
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


def chunks(chunk_size: int = 64 * 1024):
    """The whole log for the download, oldest part first, read as it goes
    so twenty megabytes never sit in memory at once."""
    for path in log_files():
        with open(path, "rb") as f:
            while chunk := f.read(chunk_size):
                yield chunk


def filtered_chunks(filters: Filters):
    """The entries that pass the filters, all of them and not only the
    newest, as they stand in the file: each from its first byte to where
    the next one starts, so a traceback comes along unchanged."""
    for path in log_files():
        parser = _Parser()
        end = _read(path, parser, _CURRENT)
        with open(path, "rb") as f:
            data = f.read(end)
        starts = [e.pos for e in parser.entries[1:]] + [end]
        for e, stop in zip(parser.entries, starts, strict=True):
            if filters.passes(e):
                yield data[e.pos : stop]
