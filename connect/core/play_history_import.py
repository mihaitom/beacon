"""core/play_history_import.py - fills the Stats page's history from elsewhere.

Three ways in, all in the background, once per account unless the listener
asks again:

- Last.fm by username: the whole public history, page by page.
- ListenBrainz by username: the past year only. ListenBrainz asks clients not
  to page through a whole history with its listens endpoint and points to
  its export instead, which needs the account's own token.
- A ListenBrainz export the listener downloaded and uploaded here: the whole
  history, without Beacon ever holding that token.

Everything is held in memory until the last page has arrived and then written
in one go (core/play_history.py), so a failure leaves no partial history.
"""

import asyncio
import json
import logging
import os
import re
import time
import zipfile
from typing import NamedTuple

from core import lastfm, listenbrainz, play_history
from core.play_history import Account

logger = logging.getLogger("connect.play_history")

# The 53 weeks the listening year shows, what a ListenBrainz username import
# reaches back.
_WINDOW_SECONDS = 371 * 24 * 60 * 60

# A ListenBrainz export keeps a month per file.
_EXPORT_MONTH = re.compile(r"(?:^|/)listens/\d{4}/\d{1,2}\.jsonl$")
# A listen is well under a kilobyte. Longer lines are skipped rather than
# read, so a crafted archive cannot fill the memory with a single one.
_MAX_LINE = 64 * 1024
# Far beyond anyone's lifetime of listening, a stop for a crafted archive.
_MAX_EXPORT_LISTENS = 5_000_000


class ExportError(Exception):
    """The upload is not a ListenBrainz export."""


class _Run(NamedTuple):
    source: str
    task: asyncio.Task
    fetched: list[int]


_runs: dict[Account, _Run] = {}


def status(account: Account, saved: dict) -> dict:
    """`saved` is core/play_history.py's import_state(), read by the caller
    off the event loop."""
    run = _runs.get(account)
    if run and not run.task.done():
        return {"status": "running", "source": run.source, "fetched": run.fetched[0]}
    return saved


def is_running(account: Account) -> bool:
    run = _runs.get(account)
    return bool(run and not run.task.done())


def read_export(path: str, on_listen=None) -> list[dict]:
    """Every listen in a ListenBrainz export archive. Raises ExportError for
    anything else. Blocking: run it off the event loop."""
    try:
        archive = zipfile.ZipFile(path)
    except (zipfile.BadZipFile, OSError) as e:
        raise ExportError(str(e)) from e
    listens: list[dict] = []
    with archive:
        months = [name for name in archive.namelist() if _EXPORT_MONTH.search(name)]
        if not months:
            raise ExportError("no listens/<year>/<month>.jsonl in the archive")
        for name in months:
            with archive.open(name) as month:
                for line in _lines(month):
                    try:
                        listen = listenbrainz.to_listen(json.loads(line))
                    except ValueError:
                        continue
                    if listen is None:
                        continue
                    listens.append(listen)
                    if len(listens) > _MAX_EXPORT_LISTENS:
                        raise ExportError("more listens than any export holds")
                    if on_listen and len(listens) % 1000 == 0:
                        on_listen(len(listens))
    # Months but nothing readable in them: a format Beacon does not know,
    # which must not replace a history with nothing.
    if not listens:
        raise ExportError("no readable listens in the archive")
    if on_listen:
        on_listen(len(listens))
    return listens


def _lines(stream):
    while line := stream.readline(_MAX_LINE):
        if line.endswith(b"\n") or len(line) < _MAX_LINE:
            yield line
            continue
        # Too long: drop the rest of it.
        while (rest := stream.readline(_MAX_LINE)) and not rest.endswith(b"\n"):
            pass


async def _fetch(source: str, username: str, since: int, until: int, on_page) -> list[dict]:
    fetch = lastfm.get_recent_listens if source == "lastfm" else listenbrainz.get_listens
    return await fetch(username, since, until, on_page)


async def _run(account: Account, source: str, username: str, fetched: list[int]) -> None:
    now = int(time.time())
    # Last.fm has no objection to being read whole.
    since = 0 if source == "lastfm" else now - _WINDOW_SECONDS

    def on_page(count: int) -> None:
        fetched[0] = count

    try:
        listens = await _fetch(source, username, since, now, on_page)
    except (lastfm.LastfmError, listenbrainz.ListenbrainzError) as e:
        logger.warning(f"[play-history] import from {source} failed: {e}")
        if isinstance(e, lastfm.LastfmError) and e.pro_required:
            code = "pro_required"
        else:
            code = "not_found" if e.not_found else "unavailable"
        await asyncio.to_thread(play_history.mark_import_failed, account, source, code)
        return
    window = None if source == "lastfm" else since
    kept = await asyncio.to_thread(play_history.replace_imported, account, source, listens, window)
    logger.info(f"[play-history] imported {kept} listens from {source}")


async def _run_export(account: Account, path: str, fetched: list[int]) -> None:
    def on_listen(count: int) -> None:
        fetched[0] = count

    try:
        listens = await asyncio.to_thread(read_export, path, on_listen)
        kept = await asyncio.to_thread(
            play_history.replace_imported, account, "listenbrainz", listens
        )
        logger.info(f"[play-history] imported {kept} listens from a ListenBrainz export")
    except ExportError as e:
        logger.warning(f"[play-history] the uploaded file is no ListenBrainz export: {e}")
        await asyncio.to_thread(
            play_history.mark_import_failed, account, "listenbrainz", "not_an_export"
        )
    finally:
        await asyncio.to_thread(os.remove, path)


def start(account: Account, source: str, username: str, saved: dict, again: bool = False) -> None:
    """Starts unless one is running or has already finished. A failed one may
    run again, and a finished one when the listener asks (`again`): what is
    there stays until the new history has arrived whole."""
    if is_running(account) or (saved.get("status") == "done" and not again):
        return
    fetched = [0]
    task = asyncio.create_task(_run(account, source, username, fetched))
    _runs[account] = _Run(source, task, fetched)


def start_export(account: Account, path: str) -> None:
    """Reads an uploaded export at `path`, which it removes when done. The
    caller has made sure nothing else is running."""
    fetched = [0]
    task = asyncio.create_task(_run_export(account, path, fetched))
    _runs[account] = _Run("listenbrainz", task, fetched)
