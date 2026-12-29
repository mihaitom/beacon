"""core/sort_worker.py - works out where a library's songs belong in a process
of its own.

For thousands of songs that is a minute of plain Python, which holds the GIL:
on a thread it kept the event loop from the speakers just as it would have on
the loop itself, until their buffers ran dry
(docs/investigations/casting/cast-stops-while-songs-are-sorted.md).

The worker is connect itself, started with WORKER_ARG (main.py), since that is
all there is to start in the packaged desktop app. It reads one request and
answers with one result. MusicBrainz allows one question a second for all of
connect, so the worker has connect ask in its place and waits.

Both ways a message is its length and then JSON: `{"ask": [path, params]}` is
answered with `{"answer": ...}` or `{"unavailable": true}`. The last one is
empty or `{"unavailable": true}`, and an empty one is followed by the result.
"""

import asyncio
import json
import os
import struct
import subprocess
import sys
from pathlib import Path
from typing import Any, BinaryIO

from . import mb_ask

WORKER_ARG = "--sort-worker"
_LENGTH = struct.Struct(">Q")
_NICENESS = 10


def _command() -> list[str]:
    if getattr(sys, "frozen", False):
        return [sys.executable, WORKER_ARG]
    return [sys.executable, str(Path(__file__).parent.parent / "main.py"), WORKER_ARG]


def _packed(message: bytes) -> bytes:
    return _LENGTH.pack(len(message)) + message


# ── connect's side ─────────────────────────────────────────────────────────


async def places(request: bytes) -> bytes:
    """The answer to a PlacesRequest (routes/library_sort.py), both as JSON.
    Raises mb_ask.Unavailable."""
    proc = await asyncio.create_subprocess_exec(
        *_command(),
        stdin=asyncio.subprocess.PIPE,
        stdout=asyncio.subprocess.PIPE,
        # Windows has no niceness to set from within.
        creationflags=getattr(subprocess, "BELOW_NORMAL_PRIORITY_CLASS", 0),
    )
    assert proc.stdin is not None and proc.stdout is not None

    async def tell(message: bytes) -> None:
        proc.stdin.write(_packed(message))
        await proc.stdin.drain()

    async def told() -> bytes:
        (length,) = _LENGTH.unpack(await proc.stdout.readexactly(_LENGTH.size))
        return await proc.stdout.readexactly(length)

    try:
        await tell(request)
        while message := json.loads(await told() or b"{}"):
            if "ask" not in message:
                raise mb_ask.Unavailable("recording")
            try:
                answer = {"answer": await mb_ask.ask(*message["ask"])}
            except mb_ask.Unavailable:
                answer = {"unavailable": True}
            await tell(json.dumps(answer).encode())
        return await told()
    except (asyncio.IncompleteReadError, ConnectionError) as e:
        raise RuntimeError(f"the sort worker ended early (exit {await proc.wait()})") from e
    finally:
        if proc.returncode is None:
            try:
                proc.kill()
            except ProcessLookupError:
                pass
            await proc.wait()


# ── the worker's side ──────────────────────────────────────────────────────


def _read(source: BinaryIO) -> bytes:
    (length,) = _LENGTH.unpack(source.read(_LENGTH.size))
    return source.read(length)


def run() -> None:
    from routes import library_sort

    if hasattr(os, "nice"):
        os.nice(_NICENESS)
    source, sink = sys.stdin.buffer, sys.stdout.buffer
    # A stray print must not end up between the messages.
    sys.stdout = sys.stderr

    def tell(message: bytes) -> None:
        sink.write(_packed(message))
        sink.flush()

    async def ask(path: str, params: dict[str, str]) -> dict[str, Any] | None:
        tell(json.dumps({"ask": [path, params]}).encode())
        answer = json.loads(_read(source))
        if "answer" not in answer:
            raise mb_ask.Unavailable(path)
        return answer["answer"]

    mb_ask.ask = ask
    request = library_sort.PlacesRequest.model_validate_json(_read(source))
    try:
        result = asyncio.run(library_sort.placed(request))
    except mb_ask.Unavailable:
        tell(b'{"unavailable": true}')
        return
    tell(b"")
    tell(json.dumps(result).encode())
